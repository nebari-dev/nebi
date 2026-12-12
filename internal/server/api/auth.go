package api

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/google/uuid"
	"golang.org/x/sync/singleflight"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// Sign-in, as https://github.com/nebari-dev/nebi/issues/737 specifies it
// under "Sign-in". The server issues nothing: a request carries an access
// token of the identity provider, which the server verifies (signature,
// issuer, audience, expiry) and whose claims it applies with
// core.SignIn. With authentication disabled, no header is read and every
// request runs as core's built-in user.

// authenticator works out who a request's caller is.
type authenticator interface {
	authenticate(r *http.Request) (core.Caller, error)
	// start starts what the authenticator runs in the background until
	// ctx is done. It returns when that has stopped.
	start(ctx context.Context)
}

// noAuth is the authenticator of a server with authentication disabled:
// every request runs as core's built-in user, anonymous, an admin.
type noAuth struct {
	core *core.Service
}

func (a *noAuth) authenticate(r *http.Request) (core.Caller, error) {
	c, err := a.core.Anonymous(r.Context())
	if errors.Is(err, core.ErrDatabaseBusy) {
		return core.Caller{}, toAPIError(err)
	}
	if err != nil {
		return core.Caller{}, internalError(err)
	}
	return c, nil
}

// start has nothing to run. Server.Start logs that authentication is
// disabled.
func (a *noAuth) start(context.Context) {}

// errSigningKeysUnavailable refuses a token the server cannot verify
// because it cannot fetch the identity provider's keys: the provider, or
// the jwks_uri of its discovery document, cannot be reached. It is not
// the client's fault, so it is not a 401, which a client reads as "sign in
// again".
var errSigningKeysUnavailable = &apiError{
	status: http.StatusServiceUnavailable, code: apigen.ErrorCodeIdentityProviderUnavailable,
	message: "the server cannot fetch its identity provider's signing keys",
}

// The sign-in rules.
const (
	// claimsTTL is the longest a verified token is remembered before its
	// claims are applied again. A change in the identity provider, such as
	// a user's groups, takes effect within it only for tokens that live no
	// longer than it: a token issued before the change, still valid when
	// its entry runs out, is applied again on its next request and
	// restores the claims it carries, groups and so admin included, until
	// it expires. A newer token undoes that when it is applied. The design
	// (https://github.com/nebari-dev/nebi/issues/737, "Sign-in") states
	// the five minutes without that condition.
	claimsTTL = 5 * time.Minute
	// maxCachedTokens caps the token cache.
	maxCachedTokens = 10000
	// firstDiscoveryRetry and maxDiscoveryRetry bound the wait between two
	// discovery attempts, which doubles after each failure.
	firstDiscoveryRetry = 2 * time.Second
	maxDiscoveryRetry   = 30 * time.Second
	// providerTimeout bounds every call to the identity provider.
	providerTimeout = 10 * time.Second
)

// oidcAuth is the authenticator of a server whose identity provider
// issues the access tokens.
type oidcAuth struct {
	opts   AuthOptions
	core   *core.Service
	now    func() time.Time
	logger *slog.Logger

	// verifier is nil until discovery has succeeded once.
	verifier atomic.Pointer[oidc.IDTokenVerifier]
	cache    tokenCache
	// flight makes requests that arrive together with the same new token
	// apply it once. Its key is the token's SHA-256.
	flight singleflight.Group
	// applied counts the tokens whose claims were applied, for tests.
	applied atomic.Int64
}

func newOIDCAuth(opts AuthOptions, svc *core.Service, now func() time.Time, logger *slog.Logger) *oidcAuth {
	return &oidcAuth{
		opts:   opts,
		core:   svc,
		now:    now,
		logger: logger,
		cache:  tokenCache{entries: map[[sha256.Size]byte]cachedToken{}},
	}
}

// accessTokenClaims are the claims the server reads besides iss and sub,
// which go-oidc reads. The name claim is not read.
type accessTokenClaims struct {
	PreferredUsername string   `json:"preferred_username"`
	Email             string   `json:"email"`
	EmailVerified     bool     `json:"email_verified"`
	Picture           string   `json:"picture"`
	Groups            []string `json:"groups"`
}

func (a *oidcAuth) authenticate(r *http.Request) (core.Caller, error) {
	verifier := a.verifier.Load()
	if verifier == nil {
		return core.Caller{}, errIdentityProviderUnavailable
	}
	raw, err := bearerToken(r.Header.Get("Authorization"))
	if err != nil {
		a.logger.Debug("request not authenticated", "reason", err)
		return core.Caller{}, errUnauthorized
	}
	// The raw token is never kept: the cache and the flight are keyed by
	// its SHA-256.
	key := sha256.Sum256([]byte(raw))
	ctx := r.Context()
	if userID, ok := a.cache.get(key, a.now()); ok {
		return a.loadCaller(ctx, userID)
	}
	v, err, _ := a.flight.Do(string(key[:]), func() (any, error) {
		// The requests of the flight share this call, so one request
		// that is cancelled does not fail it for the others.
		ctx := context.WithoutCancel(ctx)
		// A flight for the same token may have finished just before.
		if userID, ok := a.cache.get(key, a.now()); ok {
			return a.loadCaller(ctx, userID)
		}
		return a.signIn(ctx, verifier, raw, key)
	})
	if err != nil {
		return core.Caller{}, err
	}
	return v.(core.Caller), nil
}

// signIn verifies a token the cache does not know, applies its claims
// with core.SignIn and remembers it until claimsTTL has passed or it
// expires, whichever is first.
func (a *oidcAuth) signIn(ctx context.Context, verifier *oidc.IDTokenVerifier, raw string, key [sha256.Size]byte) (core.Caller, error) {
	// go-oidc wraps the key set's error in text, so the key set records
	// a failed fetch of the keys here instead.
	var keysErr error
	token, err := verifier.Verify(withKeyFetchError(ctx, &keysErr), raw)
	if keysErr != nil {
		// keySet logged the failed fetch, at most once per
		// keyRefetchInterval.
		a.logger.Debug("request not authenticated: the identity provider's signing keys cannot be fetched", "reason", keysErr)
		return core.Caller{}, errSigningKeysUnavailable
	}
	if err != nil {
		a.logger.Debug("request not authenticated", "reason", err)
		return core.Caller{}, errUnauthorized
	}
	var claims accessTokenClaims
	if err := token.Claims(&claims); err != nil {
		a.logger.Debug("request not authenticated", "reason", fmt.Errorf("reading the token's claims: %w", err))
		return core.Caller{}, errUnauthorized
	}
	a.applied.Add(1)
	caller, err := a.core.SignIn(ctx, core.Claims{
		Issuer:            token.Issuer,
		Subject:           token.Subject,
		PreferredUsername: claims.PreferredUsername,
		Email:             claims.Email,
		EmailVerified:     claims.EmailVerified,
		Picture:           claims.Picture,
		Groups:            claims.Groups,
	})
	if errors.Is(err, core.ErrInvalidClaims) {
		a.logger.Debug("request not authenticated", "reason", err)
		return core.Caller{}, errUnauthorized
	}
	if errors.Is(err, core.ErrDatabaseBusy) {
		// The sign-in writes the user's row, and can be sent again.
		return core.Caller{}, toAPIError(err)
	}
	if err != nil {
		return core.Caller{}, internalError(err)
	}
	now := a.now()
	until := now.Add(claimsTTL)
	if token.Expiry.Before(until) {
		until = token.Expiry
	}
	a.cache.put(key, caller.User.ID, until, now)
	return caller, nil
}

// loadCaller is the caller of a token the cache knows: the user, with
// admin worked out from the group rows as they are now.
func (a *oidcAuth) loadCaller(ctx context.Context, userID uuid.UUID) (core.Caller, error) {
	c, err := a.core.LoadCaller(ctx, userID)
	if err != nil {
		// Users are never deleted, so this is not the caller's fault.
		return core.Caller{}, internalError(err)
	}
	return c, nil
}

// bearerToken returns the token of an Authorization header.
func bearerToken(header string) (string, error) {
	if header == "" {
		return "", errors.New("no Authorization header")
	}
	scheme, token, ok := strings.Cut(header, " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || token == "" {
		return "", errors.New("the Authorization header is not a bearer token")
	}
	return token, nil
}

// start runs discovery until it has succeeded once or ctx is done,
// retrying with a doubling wait. Until it succeeds, every authenticated
// request is a 503 identity_provider_unavailable. The key set keeps ctx
// to fetch the provider's keys later, so ctx lives as long as the server.
func (a *oidcAuth) start(ctx context.Context) {
	wait := a.opts.DiscoveryRetry
	if wait <= 0 {
		wait = firstDiscoveryRetry
	}
	for {
		err := a.discover(ctx)
		if err == nil {
			a.logger.Info("signing in with the identity provider", "issuer", a.opts.IssuerURL)
			return
		}
		if ctx.Err() != nil {
			return
		}
		a.logger.Warn("cannot reach the identity provider; authenticated requests answer 503 until it is reached",
			"issuer", a.opts.IssuerURL, "error", err, "retry_in", wait)
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-t.C:
		}
		wait = min(wait*2, max(maxDiscoveryRetry, a.opts.DiscoveryRetry))
	}
}

// discover fetches the provider's configuration and makes the verifier.
// When DiscoveryURL is set, the configuration is fetched from it, for a
// provider the server reaches under another host name than users do, and
// the issuer of tokens is still checked against IssuerURL. The signing
// keys are fetched later, by keySet, from the document's jwks_uri.
func (a *oidcAuth) discover(ctx context.Context) error {
	client := a.opts.HTTPClient
	if client == nil {
		client = &http.Client{Timeout: providerTimeout}
	}
	discoveryCtx := oidc.ClientContext(ctx, client)
	url := a.opts.IssuerURL
	if a.opts.DiscoveryURL != "" && a.opts.DiscoveryURL != a.opts.IssuerURL {
		url = a.opts.DiscoveryURL
		discoveryCtx = oidc.InsecureIssuerURLContext(discoveryCtx, a.opts.IssuerURL)
	}
	provider, err := oidc.NewProvider(discoveryCtx, url)
	if err != nil {
		return err
	}
	var doc struct {
		JWKSURL    string   `json:"jwks_uri"`
		Algorithms []string `json:"id_token_signing_alg_values_supported"`
	}
	if err := provider.Claims(&doc); err != nil {
		return fmt.Errorf("reading the discovery document: %w", err)
	}
	if doc.JWKSURL == "" {
		return errors.New("the discovery document has no jwks_uri")
	}
	algs := signingAlgs(doc.Algorithms)
	keys := newKeySet(ctx, doc.JWKSURL, client, algs, a.now, a.logger)
	a.verifier.Store(oidc.NewVerifier(a.opts.IssuerURL, keys, &oidc.Config{
		ClientID:             a.opts.ClientID,
		SupportedSigningAlgs: algs,
		Now:                  a.now,
	}))
	return nil
}

// cachedToken is a token whose claims were applied: the user they name,
// and until when the token is taken without applying them again.
type cachedToken struct {
	userID uuid.UUID
	until  time.Time
}

// tokenCache remembers tokens by their SHA-256, never the raw token.
type tokenCache struct {
	mu      sync.Mutex
	entries map[[sha256.Size]byte]cachedToken
}

func (c *tokenCache) get(key [sha256.Size]byte, now time.Time) (uuid.UUID, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	e, ok := c.entries[key]
	if !ok || !now.Before(e.until) {
		return uuid.Nil, false
	}
	return e.userID, true
}

// put remembers a token. When the cache is full it drops the entries that
// have run out, and all of them when that is not enough: a dropped token
// is verified and applied again on its next request.
func (c *tokenCache) put(key [sha256.Size]byte, userID uuid.UUID, until, now time.Time) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.entries) >= maxCachedTokens {
		for k, e := range c.entries {
			if !now.Before(e.until) {
				delete(c.entries, k)
			}
		}
		if len(c.entries) >= maxCachedTokens {
			clear(c.entries)
		}
	}
	c.entries[key] = cachedToken{userID: userID, until: until}
}
