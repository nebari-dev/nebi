package api_test

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/coreos/go-oidc/v3/oidc/oidctest"
	jose "github.com/go-jose/go-jose/v4"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// keyRefetchInterval is the shortest time between two fetches of the
// identity provider's keys, as keyset.go sets it.
const keyRefetchInterval = 10 * time.Second

// keyTransport is the server's HTTP client to the identity provider. It
// counts the fetches of the provider's keys (authtest serves them at
// /keys), can make them fail, and can add keys to the set, as a provider
// that rotates a key in does.
type keyTransport struct {
	fetches atomic.Int64
	// fail makes a fetch of the keys fail as an unreachable host does.
	fail atomic.Bool

	mu    sync.Mutex
	extra []jose.JSONWebKey
}

func (kt *keyTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	if req.URL.Path != "/keys" {
		return http.DefaultTransport.RoundTrip(req)
	}
	kt.fetches.Add(1)
	if kt.fail.Load() {
		return nil, errors.New("dial tcp: connect: connection refused")
	}
	resp, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	kt.mu.Lock()
	extra := kt.extra
	kt.mu.Unlock()
	if len(extra) == 0 {
		return resp, nil
	}
	defer func() { _ = resp.Body.Close() }()
	var set jose.JSONWebKeySet
	if err := json.NewDecoder(resp.Body).Decode(&set); err != nil {
		return nil, err
	}
	set.Keys = append(set.Keys, extra...)
	body, err := json.Marshal(set)
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	resp.ContentLength = int64(len(body))
	resp.Header.Del("Content-Length")
	return resp, nil
}

// addKey publishes a new signing key with the key ID, and returns its
// private key.
func (kt *keyTransport) addKey(t *testing.T, kid string) *rsa.PrivateKey {
	t.Helper()
	priv := newRSAKey(t)
	kt.mu.Lock()
	defer kt.mu.Unlock()
	kt.extra = append(kt.extra, jose.JSONWebKey{Key: priv.Public(), KeyID: kid, Algorithm: oidc.RS256, Use: "sig"})
	return priv
}

func newRSAKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return priv
}

// startWithKeyTransport starts a server whose HTTP client to the identity
// provider is a keyTransport.
func startWithKeyTransport(t *testing.T, d coretest.Database) (*servertest.Server, *keyTransport) {
	t.Helper()
	kt := &keyTransport{}
	srv := servertest.Start(t, d, servertest.Options{
		Configure: func(o *api.Options) {
			o.Auth.HTTPClient = &http.Client{Transport: kt, Timeout: 10 * time.Second}
		},
	})
	return srv, kt
}

// signedToken is a token of the server's issuer and audience for the
// username, signed with priv under the key ID.
func signedToken(t *testing.T, srv *servertest.Server, priv *rsa.PrivateKey, kid, username string) string {
	t.Helper()
	claims, err := json.Marshal(map[string]any{
		"iss":                srv.IdP.URL,
		"aud":                servertest.ClientID,
		"sub":                "sub-" + username,
		"preferred_username": username,
		"exp":                time.Now().Add(24 * time.Hour).Unix(),
	})
	if err != nil {
		t.Fatal(err)
	}
	return oidctest.SignIDToken(priv, kid, oidc.RS256, string(claims))
}

// tampered is token with its claims replaced by ones of the server's
// issuer and audience for the username: the header, and so the key ID,
// stay, and the signature no longer matches.
func tampered(srv *servertest.Server, token, username string) string {
	parts := strings.Split(token, ".")
	parts[1] = base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf(
		`{"iss":%q,"aud":%q,"sub":"sub-%s","exp":%d}`, srv.IdP.URL, servertest.ClientID, username, time.Now().Add(time.Hour).Unix())))
	return strings.Join(parts, ".")
}

// requestAll sends GET /auth/me with each token at once and returns the
// statuses.
func requestAll(t *testing.T, srv *servertest.Server, tokens []string) []int {
	t.Helper()
	statuses := make([]int, len(tokens))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i, token := range tokens {
		wg.Go(func() {
			<-start
			resp, err := srv.Client().Do(newRequest(t, http.MethodGet, srv.BaseURL+"/auth/me", token, nil))
			if err != nil {
				t.Error(err)
				return
			}
			_ = resp.Body.Close()
			statuses[i] = resp.StatusCode
		})
	}
	close(start)
	wg.Wait()
	return statuses
}

// TestForgedTokensDoNotFetchKeys checks that tokens the provider did not
// sign make the server fetch the provider's keys at most once per
// interval: never for a token whose key ID names a key the server has,
// and once per interval, shared, for tokens whose key ID names none.
func TestForgedTokensDoNotFetchKeys(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv, kt := startWithKeyTransport(t, d)
		valid := srv.Token("kim")
		if r := call(t, srv, http.MethodGet, "/auth/me", valid); !passed(r) {
			t.Fatalf("a valid token: %d %s", r.status, r.body)
		}
		if got := kt.fetches.Load(); got != 1 {
			t.Fatalf("%d fetches of the keys for the first token, want 1", got)
		}

		// Signed with a key the server has, or claiming to be: refused with
		// no fetch, however many arrive and however much time passes.
		other := newRSAKey(t)
		for i := range 20 {
			srv.Clock.Advance(keyRefetchInterval)
			for _, token := range []string{
				tampered(srv, valid, fmt.Sprintf("mallory%d", i)),
				signedToken(t, srv, other, "authtest-key", fmt.Sprintf("mallory%d", i)),
			} {
				wantError(t, "a forged token with a known key ID", call(t, srv, http.MethodGet, "/auth/me", token),
					http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
			}
		}
		if got := kt.fetches.Load(); got != 1 {
			t.Errorf("forged tokens with a known key ID made %d fetches of the keys, want none", got-1)
		}

		// Key IDs the server does not have: one fetch per interval, shared
		// by the requests that arrive together.
		unknown := func(n int) []string {
			tokens := make([]string, n)
			for i := range tokens {
				tokens[i] = signedToken(t, srv, other, fmt.Sprintf("unknown-%d", i), "mallory")
			}
			return tokens
		}
		before := kt.fetches.Load()
		for round := range 3 {
			srv.Clock.Advance(keyRefetchInterval)
			for i, status := range append(requestAll(t, srv, unknown(16)), requestAll(t, srv, unknown(16))...) {
				if status != http.StatusUnauthorized {
					t.Errorf("round %d, token %d with an unknown key ID: %d, want 401", round, i, status)
				}
			}
			srv.Clock.Advance(keyRefetchInterval - time.Millisecond)
			for _, token := range unknown(8) {
				wantError(t, "an unknown key ID within the interval", call(t, srv, http.MethodGet, "/auth/me", token),
					http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
			}
			if got := kt.fetches.Load() - before; got != int64(round+1) {
				t.Fatalf("round %d: %d fetches of the keys so far, want %d (one per interval)", round, got, round+1)
			}
		}

		// The valid token still works, and fetches nothing.
		if r := call(t, srv, http.MethodGet, "/auth/me", srv.Token("kim")); !passed(r) {
			t.Fatalf("a valid token after the forged ones: %d %s", r.status, r.body)
		}
		if got := kt.fetches.Load() - before; got != 3 {
			t.Errorf("a token with a known key fetched the keys")
		}
	})
}

// TestKeyRotation checks that a token signed with a key the provider has
// added since the server fetched its keys is taken after one fetch.
func TestKeyRotation(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv, kt := startWithKeyTransport(t, d)
		if r := call(t, srv, http.MethodGet, "/auth/me", srv.Token("lena")); !passed(r) {
			t.Fatalf("a valid token: %d %s", r.status, r.body)
		}
		rotated := kt.addKey(t, "rotated")
		srv.Clock.Advance(keyRefetchInterval)

		before := kt.fetches.Load()
		if r := call(t, srv, http.MethodGet, "/auth/me", signedToken(t, srv, rotated, "rotated", "lena")); !passed(r) {
			t.Fatalf("a token signed with the new key: %d %s", r.status, r.body)
		}
		if got := kt.fetches.Load() - before; got != 1 {
			t.Errorf("%d fetches of the keys for the new key, want 1", got)
		}
		// The new key is known now: other tokens signed with it, and the
		// old key's, fetch nothing.
		for _, token := range []string{signedToken(t, srv, rotated, "rotated", "mona"), srv.Token("nina")} {
			if r := call(t, srv, http.MethodGet, "/auth/me", token); !passed(r) {
				t.Fatalf("after the rotation: %d %s", r.status, r.body)
			}
		}
		if got := kt.fetches.Load() - before; got != 1 {
			t.Errorf("%d fetches of the keys in all, want 1", got)
		}

		// A key added right after a fetch is refused until the interval
		// has passed, and then taken.
		again := kt.addKey(t, "rotated-again")
		token := signedToken(t, srv, again, "rotated-again", "lena")
		wantError(t, "a key added within the interval", call(t, srv, http.MethodGet, "/auth/me", token),
			http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
		srv.Clock.Advance(keyRefetchInterval)
		if r := call(t, srv, http.MethodGet, "/auth/me", token); !passed(r) {
			t.Fatalf("a key added within the interval, after it: %d %s", r.status, r.body)
		}
		if got := kt.fetches.Load() - before; got != 2 {
			t.Errorf("%d fetches of the keys in all, want 2", got)
		}
	})
}
