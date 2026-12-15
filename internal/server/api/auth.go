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
// under "Sign-in", and as https://github.com/nebari-dev/nebi/issues/744
// changes it. The server issues nothing: a request carries a token whose
// claims the server applies with core.SignIn. With auth.type oidc it is an
// access token of the identity provider, which the server verifies
// (signature, issuer, audience, expiry). With auth.type dummy it is any
// JWT with a user claim, and nothing in it is verified.

// authenticator works out who a request's caller is.
type authenticator interface {
	authenticate(r *http.Request) (core.Caller, error)
	// start starts what the authenticator runs in the background until
	// ctx is done. It returns when that has stopped.
	start(ctx context.Context)
}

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

// tokenSignIn is what both authenticators share: the token cache, and the
// flight that applies a new token once when requests arrive together with
// it.
type tokenSignIn struct {
	core   *core.Service
	now    func() time.Time
	logger *slog.Logger

	cache tokenCache
	// flight makes requests that arrive together with the same new token
	// apply it once. Its key is the token's SHA-256.
	flight singleflight.Group
	// applied counts the tokens whose claims were applied, for tests.
	applied atomic.Int64
}

func newTokenSignIn(svc *core.Service, now func() time.Time, logger *slog.Logger) tokenSignIn {
	return tokenSignIn{
		core:   svc,
		now:    now,
		logger: logger,
		cache:  tokenCache{entries: map[[sha256.Size]byte]cachedToken{}},
	}
}

// verifyFunc reads a token the cache does not know: it returns the claims
// to apply and when the token expires (zero for never), or the error to
// answer with.
type verifyFunc func(ctx context.Context) (core.Claims, time.Time, error)

// caller returns the caller of the raw token. A token the cache knows is
// not read again: its user is loaded. Any other is read with verify, and
// its claims are applied with core.SignIn and remembered until claimsTTL
// has passed or it expires, whichever is first.
func (t *tokenSignIn) caller(ctx context.Context, raw string, verify verifyFunc) (core.Caller, error) {
	// The raw token is never kept: the cache and the flight are keyed by
	// its SHA-256.
	key := sha256.Sum256([]byte(raw))
	if userID, ok := t.cache.get(key, t.now()); ok {
		return t.loadCaller(ctx, userID)
	}
	v, err, _ := t.flight.Do(string(key[:]), func() (any, error) {
		// The requests of the flight share this call, so one request
		// that is cancelled does not fail it for the others.
		ctx := context.WithoutCancel(ctx)
		// A flight for the same token may have finished just before.
		if userID, ok := t.cache.get(key, t.now()); ok {
			return t.loadCaller(ctx, userID)
		}
		claims, expiry, err := verify(ctx)
		if err != nil {
			return nil, err
		}
		return t.signIn(ctx, claims, expiry, key)
	})
	if err != nil {
		return core.Caller{}, err
	}
	return v.(core.Caller), nil
}

// signIn applies the claims of a token with core.SignIn and remembers the
// token.
func (t *tokenSignIn) signIn(ctx context.Context, claims core.Claims, expiry time.Time, key [sha256.Size]byte) (core.Caller, error) {
	t.applied.Add(1)
	caller, err := t.core.SignIn(ctx, claims)
	if errors.Is(err, core.ErrInvalidClaims) {
		t.logger.Debug("request not authenticated", "reason", err)
		return core.Caller{}, errUnauthorized
	}
	if errors.Is(err, core.ErrDatabaseBusy) {
		// The sign-in writes the user's row, and can be sent again.
		return core.Caller{}, toAPIError(err)
	}
	if err != nil {
		return core.Caller{}, internalError(err)
	}
	now := t.now()
	until := now.Add(claimsTTL)
	if !expiry.IsZero() && expiry.Before(until) {
		until = expiry
	}
	t.cache.put(key, caller.User.ID, until, now)
	return caller, nil
}

// oidcAuth is the authenticator of a server whose identity provider
// issues the access tokens.
type oidcAuth struct {
	tokenSignIn
	opts AuthOptions

	// verifier is nil until discovery has succeeded once.
	verifier atomic.Pointer[oidc.IDTokenVerifier]
	// tokenEndpoint is the token_endpoint of the discovery document, nil
	// until discovery has succeeded once. Discovery runs once, so it does
	// not change after that.
	tokenEndpoint atomic.Pointer[string]
}

func newOIDCAuth(opts AuthOptions, svc *core.Service, now func() time.Time, logger *slog.Logger) *oidcAuth {
	return &oidcAuth{tokenSignIn: newTokenSignIn(svc, now, logger), opts: opts}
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
	return a.caller(r.Context(), raw, func(ctx context.Context) (core.Claims, time.Time, error) {
		return a.verify(ctx, verifier, raw)
	})
}

// verify verifies a token the cache does not know and reads its claims.
func (a *oidcAuth) verify(ctx context.Context, verifier *oidc.IDTokenVerifier, raw string) (core.Claims, time.Time, error) {
	// go-oidc wraps the key set's error in text, so the key set records
	// a failed fetch of the keys here instead.
	var keysErr error
	token, err := verifier.Verify(withKeyFetchError(ctx, &keysErr), raw)
	if keysErr != nil {
		// keySet logged the failed fetch, at most once per
		// keyRefetchInterval.
		a.logger.Debug("request not authenticated: the identity provider's signing keys cannot be fetched", "reason", keysErr)
		return core.Claims{}, time.Time{}, errSigningKeysUnavailable
	}
	if err != nil {
		a.logger.Debug("request not authenticated", "reason", err)
		return core.Claims{}, time.Time{}, errUnauthorized
	}
	var claims accessTokenClaims
	if err := token.Claims(&claims); err != nil {
		a.logger.Debug("request not authenticated", "reason", fmt.Errorf("reading the token's claims: %w", err))
		return core.Claims{}, time.Time{}, errUnauthorized
	}
	return core.Claims{
		Issuer:            token.Issuer,
		Subject:           token.Subject,
		PreferredUsername: claims.PreferredUsername,
		Email:             claims.Email,
		EmailVerified:     claims.EmailVerified,
		Picture:           claims.Picture,
		Groups:            claims.Groups,
	}, token.Expiry, nil
}

// loadCaller is the caller of a token the cache knows: the user, with
// admin worked out from the group rows as they are now.
func (t *tokenSignIn) loadCaller(ctx context.Context, userID uuid.UUID) (core.Caller, error) {
	c, err := t.core.LoadCaller(ctx, userID)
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
	// Before the verifier, so a server that is Ready knows it.
	tokenEndpoint := provider.Endpoint().TokenURL
	a.tokenEndpoint.Store(&tokenEndpoint)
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
