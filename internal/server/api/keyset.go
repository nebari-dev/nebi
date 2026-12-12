package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	jose "github.com/go-jose/go-jose/v4"
	"golang.org/x/sync/singleflight"
)

// The identity provider's signing keys. go-oidc's remote key set fetches
// the keys again whenever a signature does not verify against the ones it
// has, and it checks the signature before any claim, so any token that
// parses, forged or not, made the server fetch the keys, each request
// waiting for the fetch. keySet fetches them on the rules below instead.

const (
	// keyRefetchInterval is the shortest time between two fetches of the
	// keys, successful or not. Within it a token whose key the server does
	// not have is refused without a fetch: a 401, or a 503 when the last
	// fetch failed. It bounds what unauthenticated requests can make the
	// server fetch to one fetch per interval, and an unreachable provider
	// to one attempt per interval. It is also how long a token signed with
	// a key the provider has just added can be refused, when a fetch has
	// just run without that key: providers publish a new key before they
	// sign with it, so that is rare and short.
	keyRefetchInterval = 10 * time.Second
	// maxKeySetBytes caps the provider's key set document.
	maxKeySetBytes = 1 << 20
)

// supportedSigningAlgs are the algorithms go-oidc can verify. A provider
// that lists others for its tokens has those ignored, as go-oidc does.
var supportedSigningAlgs = []string{
	oidc.RS256, oidc.RS384, oidc.RS512,
	oidc.ES256, oidc.ES384, oidc.ES512,
	oidc.PS256, oidc.PS384, oidc.PS512,
	oidc.EdDSA,
}

// errKeyNotFound says that no key the server has verifies the token's
// signature. The token is refused.
var errKeyNotFound = errors.New("no signing key of the identity provider verifies the token")

// keySet is the identity provider's signing keys, from its jwks_uri. It
// implements oidc.KeySet for oidc.NewVerifier. The rules:
//
//   - The keys are fetched when a token is first verified, not at
//     discovery, and kept until a fetch succeeds again. A failed fetch
//     keeps the keys the server has.
//   - A token whose key ID (kid) names a key the server has is verified
//     with that key, and refused when it does not verify: no fetch.
//   - A token whose kid names no key the server has, or that has no kid
//     and that no key verifies, makes the server fetch the keys again,
//     which is how a key the provider has rotated in is learnt. A fetch
//     runs at most once per keyRefetchInterval, and requests that need one
//     at the same time share it.
//   - A fetch that fails is logged as a warning, so at most once per
//     keyRefetchInterval, and the token that needed it is refused with a
//     503 identity_provider_unavailable, as is every token that needs a
//     key the server does not have until a fetch succeeds. Tokens signed
//     with a key the server has are still taken.
type keySet struct {
	url    string
	client *http.Client
	// ctx lives as long as the server: a fetch is shared by requests, so
	// it does not run on any one of theirs.
	ctx    context.Context
	algs   []jose.SignatureAlgorithm
	now    func() time.Time
	logger *slog.Logger

	// flight makes requests that need a fetch at the same time share it.
	flight singleflight.Group

	mu   sync.Mutex
	keys []jose.JSONWebKey
	// fetchedAt is when the last fetch ended, successful or not. Zero
	// until the first fetch.
	fetchedAt time.Time
	// fetchErr is the error of the last fetch, nil when it succeeded.
	fetchErr error
}

func newKeySet(ctx context.Context, url string, client *http.Client, algs []string, now func() time.Time, logger *slog.Logger) *keySet {
	k := &keySet{url: url, client: client, ctx: ctx, now: now, logger: logger}
	for _, a := range algs {
		k.algs = append(k.algs, jose.SignatureAlgorithm(a))
	}
	if len(k.algs) == 0 {
		// What go-oidc's verifier takes when the provider lists none.
		k.algs = []jose.SignatureAlgorithm{jose.RS256}
	}
	return k
}

// keyFetchErrorKey is the context key of withKeyFetchError.
type keyFetchErrorKey struct{}

// withKeyFetchError returns a context in which VerifySignature sets *dst
// when the keys a token needs cannot be fetched. go-oidc's Verify passes
// on the context and wraps the key set's error in text, so this is how its
// caller tells an unreachable provider from a bad token.
func withKeyFetchError(ctx context.Context, dst *error) context.Context {
	return context.WithValue(ctx, keyFetchErrorKey{}, dst)
}

// VerifySignature returns the token's payload when its signature verifies
// with one of the provider's keys. The verifier calls it after checking
// the token's algorithm against the provider's. When the keys the token
// needs cannot be fetched, it also sets the error of withKeyFetchError.
func (k *keySet) VerifySignature(ctx context.Context, jwt string) ([]byte, error) {
	jws, err := jose.ParseSigned(jwt, k.algs)
	if err != nil {
		return nil, fmt.Errorf("malformed token: %w", err)
	}
	if len(jws.Signatures) != 1 {
		return nil, errors.New("the token does not have one signature")
	}
	kid := jws.Signatures[0].Header.KeyID

	k.mu.Lock()
	keys := k.keys
	k.mu.Unlock()
	candidates := keysFor(keys, kid)
	if payload, ok := verifyWith(jws, candidates); ok {
		return payload, nil
	}
	if kid != "" && len(candidates) > 0 {
		// The key the token names is the one the server has: the token is
		// not signed by the provider.
		return nil, errKeyNotFound
	}
	keys, err = k.refresh()
	if err != nil {
		if dst, ok := ctx.Value(keyFetchErrorKey{}).(*error); ok {
			*dst = err
		}
		return nil, err
	}
	if payload, ok := verifyWith(jws, keysFor(keys, kid)); ok {
		return payload, nil
	}
	return nil, errKeyNotFound
}

// keysFor are the keys a token with the kid may be signed with: those with
// that kid, or all of them when the token has none.
func keysFor(keys []jose.JSONWebKey, kid string) []jose.JSONWebKey {
	if kid == "" {
		return keys
	}
	var out []jose.JSONWebKey
	for _, key := range keys {
		if key.KeyID == kid {
			out = append(out, key)
		}
	}
	return out
}

func verifyWith(jws *jose.JSONWebSignature, keys []jose.JSONWebKey) ([]byte, bool) {
	for _, key := range keys {
		if payload, err := jws.Verify(&key); err == nil {
			return payload, true
		}
	}
	return nil, false
}

// refresh fetches the keys again, unless a fetch ended less than
// keyRefetchInterval ago: then it returns the keys the server has, or the
// error of that fetch when it failed. Requests that call it while a fetch
// runs wait for that fetch.
func (k *keySet) refresh() ([]jose.JSONWebKey, error) {
	v, err, _ := k.flight.Do("", func() (any, error) {
		k.mu.Lock()
		if !k.fetchedAt.IsZero() && k.now().Before(k.fetchedAt.Add(keyRefetchInterval)) {
			keys, err := k.keys, k.fetchErr
			k.mu.Unlock()
			return keys, err
		}
		k.mu.Unlock()

		keys, err := k.fetch()

		k.mu.Lock()
		defer k.mu.Unlock()
		failedBefore := k.fetchErr != nil
		k.fetchedAt = k.now()
		k.fetchErr = err
		if err != nil {
			k.logger.Warn("cannot fetch the identity provider's signing keys; tokens signed with a key the server does not have answer 503",
				"jwks_uri", k.url, "error", err, "retry_after", keyRefetchInterval)
			return k.keys, err
		}
		if failedBefore {
			k.logger.Info("fetched the identity provider's signing keys again", "jwks_uri", k.url)
		}
		k.keys = keys
		return keys, nil
	})
	keys, _ := v.([]jose.JSONWebKey)
	return keys, err
}

// fetch gets the provider's key set.
func (k *keySet) fetch() ([]jose.JSONWebKey, error) {
	ctx, cancel := context.WithTimeout(k.ctx, providerTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, k.url, nil)
	if err != nil {
		return nil, fmt.Errorf("fetching the identity provider's signing keys from %s: %w", k.url, err)
	}
	resp, err := k.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetching the identity provider's signing keys: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxKeySetBytes+1))
	if err != nil {
		return nil, fmt.Errorf("reading the identity provider's signing keys from %s: %w", k.url, err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("fetching the identity provider's signing keys from %s: %s", k.url, resp.Status)
	}
	if len(body) > maxKeySetBytes {
		return nil, fmt.Errorf("the identity provider's signing keys at %s are over %d bytes", k.url, maxKeySetBytes)
	}
	var set jose.JSONWebKeySet
	if err := json.Unmarshal(body, &set); err != nil {
		return nil, fmt.Errorf("decoding the identity provider's signing keys from %s: %w", k.url, err)
	}
	return set.Keys, nil
}

// signingAlgs are the algorithms the provider's discovery document lists
// for its tokens that go-oidc can verify.
func signingAlgs(listed []string) []string {
	var algs []string
	for _, a := range listed {
		if slices.Contains(supportedSigningAlgs, a) {
			algs = append(algs, a)
		}
	}
	return algs
}
