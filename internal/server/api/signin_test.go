package api_test

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// authenticate runs the server's authenticator on a request with the
// token.
func authenticate(t *testing.T, srv *servertest.Server, token string) (core.Caller, error) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, srv.BaseURL+"/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	return srv.API.Authenticate(req)
}

func mustAuthenticate(t *testing.T, srv *servertest.Server, token string) core.Caller {
	t.Helper()
	c, err := authenticate(t, srv, token)
	if err != nil {
		t.Fatalf("authenticate: %v", err)
	}
	return c
}

// countRows counts the rows of model's table that match where.
func countRows(t *testing.T, srv *servertest.Server, model any, where string, args ...any) int64 {
	t.Helper()
	var n int64
	if err := srv.DB.Model(model).Where(where, args...).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

// TestSignInRefusals checks each refusal of a token: a 401 unauthorized
// with WWW-Authenticate: Bearer, and the token nowhere in the log.
func TestSignInRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		id := servertest.Identity("dave")
		other, err := authtest.NewServer(servertest.ClientID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(other.Close)
		now := srv.Clock.Now()

		// Tokens a dummy server takes, or that look like the provider's
		// with no valid signature: an oidc server refuses each
		// (https://github.com/nebari-dev/nebi/issues/744). forged carries
		// every claim the server checks, with an admin group.
		forged := fmt.Sprintf(`{"iss":%q,"aud":%q,"sub":"root","preferred_username":"root","exp":%d,"groups":["admins"],"user":"root"}`,
			srv.IdP.URL, servertest.ClientID, now.Add(time.Hour).Unix())
		realParts := strings.Split(srv.IdP.Token(id), ".")
		realHeader, err := base64.RawURLEncoding.DecodeString(realParts[0])
		if err != nil {
			t.Fatal(err)
		}
		var kid struct {
			KID string `json:"kid"`
		}
		if err := json.Unmarshal(realHeader, &kid); err != nil || kid.KID == "" {
			t.Fatalf("the provider's token has no kid: %s, %v", realHeader, err)
		}

		headers := map[string]string{
			"no header":           "",
			"another scheme":      "Basic ZGF2ZTpzZWNyZXQ=",
			"bearer with nothing": "Bearer",
			"bearer with spaces":  "Bearer   ",
			"not a JWT":           "Bearer not-a-jwt",
			"another audience":    "Bearer " + srv.IdP.TokenWithClaims(id, map[string]any{"aud": "another-client"}),
			"another issuer":      "Bearer " + srv.IdP.TokenWithClaims(id, map[string]any{"iss": "https://idp.example.com"}),
			"signed by another provider, claiming the server's issuer": "Bearer " +
				other.TokenWithClaims(id, map[string]any{"iss": srv.IdP.URL}),
			"expired":    "Bearer " + srv.IdP.TokenWithClaims(id, map[string]any{"exp": now.Add(-time.Second).Unix()}),
			"no subject": "Bearer " + srv.IdP.TokenWithClaims(id, map[string]any{"sub": ""}),
			"tampered": "Bearer " + func() string {
				parts := strings.Split(srv.IdP.Token(id), ".")
				parts[1] = base64.RawURLEncoding.EncodeToString([]byte(`{"iss":"` + srv.IdP.URL + `","aud":"nebi","sub":"root","exp":9999999999}`))
				return strings.Join(parts, ".")
			}(),
			"a dummy token naming an admin group": "Bearer " + api.DummyToken("root", []string{"admins"}),
			"alg none with the server's claims":   "Bearer " + jwt(`{"alg":"none","typ":"JWT"}`, forged, ""),
			"alg none with the provider's kid":    "Bearer " + jwt(fmt.Sprintf(`{"alg":"none","typ":"JWT","kid":%q}`, kid.KID), forged, ""),
			"HS256 with an empty signature":       "Bearer " + jwt(`{"alg":"HS256","typ":"JWT"}`, forged, ""),
			"the provider's header over a forged payload, unsigned": "Bearer " + realParts[0] + "." +
				base64.RawURLEncoding.EncodeToString([]byte(forged)) + ".",
			"unsigned, issuer dummy": "Bearer " + jwt(`{"alg":"none","typ":"JWT"}`,
				fmt.Sprintf(`{"iss":%q,"aud":%q,"sub":"root","exp":%d,"user":"root","groups":["admins"]}`, api.DummyIssuer, servertest.ClientID, now.Add(time.Hour).Unix()), ""),
			"signed by the provider, issuer dummy": "Bearer " + srv.IdP.TokenWithClaims(id, map[string]any{"iss": api.DummyIssuer}),
		}
		for name, header := range headers {
			req := newRequest(t, http.MethodGet, srv.BaseURL+"/auth/me", "", nil)
			if header != "" {
				req.Header.Set("Authorization", header)
			}
			wantError(t, name, send(t, srv, req), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
			if token := strings.TrimSpace(strings.TrimPrefix(header, "Bearer")); len(token) > 8 && strings.Contains(srv.Logs(), token) {
				t.Errorf("%s: the token is in the log", name)
			}
		}
		if n := countRows(t, srv, &core.User{}, "1 = 1"); n != 0 {
			t.Errorf("refused tokens made %d users", n)
		}

		// A token that runs out between two requests is refused once it
		// has: the server's clock decides.
		short := srv.IdP.TokenWithClaims(id, map[string]any{"exp": now.Add(2 * time.Minute).Unix()})
		if r := call(t, srv, http.MethodGet, "/auth/me", short); !passed(r) {
			t.Fatalf("a valid token: %d %s", r.status, r.body)
		}
		srv.Clock.Advance(2 * time.Minute)
		wantError(t, "a token that ran out", call(t, srv, http.MethodGet, "/auth/me", short), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
	})
}

// TestSignInFirstSight checks that a token's claims make the user and its
// groups, and that the identity, not the username, names the user.
func TestSignInFirstSight(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
		c := mustAuthenticate(t, srv, srv.Token("erin", "/admins", "data"))
		if c.User.Username != "erin" || c.User.Email != "erin@example.com" || !c.Admin {
			t.Errorf("caller = %+v", c)
		}
		var id core.Identity
		if err := srv.DB.Take(&id, "user_id = ?", c.User.ID).Error; err != nil {
			t.Fatal(err)
		}
		if id.Issuer != srv.IdP.URL || id.Subject != "sub-erin" {
			t.Errorf("identity = %+v", id)
		}
		if n := countRows(t, srv, &core.GroupMember{}, "user_id = ?", c.User.ID); n != 2 {
			t.Errorf("%d group rows, want 2", n)
		}
		// Another subject with the same username is another user.
		other := servertest.Identity("erin")
		other.Subject = "sub-another-erin"
		c2 := mustAuthenticate(t, srv, srv.TokenFor(other))
		if c2.User.ID == c.User.ID || c2.User.Username == "erin" {
			t.Errorf("a second identity with the username erin: %+v", c2.User)
		}
	})
}

// TestSignInAppliesConcurrentTokenOnce sends one new token in many
// requests at once: its claims are applied once.
func TestSignInAppliesConcurrentTokenOnce(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		token := srv.Token("frank", "data")
		const n = 32
		var wg sync.WaitGroup
		var refused atomic.Int64
		start := make(chan struct{})
		for range n {
			wg.Go(func() {
				<-start
				req := newRequest(t, http.MethodGet, srv.BaseURL+"/auth/me", token, nil)
				resp, err := srv.Client().Do(req)
				if err != nil {
					refused.Add(1)
					return
				}
				_ = resp.Body.Close()
				if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusServiceUnavailable || resp.StatusCode == http.StatusInternalServerError {
					refused.Add(1)
				}
			})
		}
		close(start)
		wg.Wait()
		if refused.Load() != 0 {
			t.Fatalf("%d requests failed", refused.Load())
		}
		if got := srv.API.AppliedClaims(); got != 1 {
			t.Errorf("claims applied %d times, want once", got)
		}
		if got := countRows(t, srv, &core.User{}, "username = ?", "frank"); got != 1 {
			t.Errorf("%d users frank", got)
		}
		if got := countRows(t, srv, &core.AuditEntry{}, "action = ?", string(core.ActionUserCreate)); got != 1 {
			t.Errorf("%d user.create entries", got)
		}
	})
}

// TestSignInAppliesClaimsAgainAfterFiveMinutes checks the five-minute
// rule with the server's clock, and that a change of groups takes effect
// with the next new token. It also shows the limit of the rule: a token
// issued before the change, and still valid, restores its groups when it
// is applied again, so the change holds within five minutes only for
// tokens that live no longer than that.
func TestSignInAppliesClaimsAgainAfterFiveMinutes(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
		withAdmins := srv.Token("grace", "admins")
		if c := mustAuthenticate(t, srv, withAdmins); !c.Admin {
			t.Fatal("a member of admins is not an admin")
		}
		applied := srv.API.AppliedClaims()

		srv.Clock.Advance(5*time.Minute - time.Microsecond)
		mustAuthenticate(t, srv, withAdmins)
		if got := srv.API.AppliedClaims(); got != applied {
			t.Fatalf("claims applied again within five minutes")
		}

		// The identity provider drops grace from admins: her next token
		// says so, and is applied at once, as it is new.
		without := srv.Token("grace")
		if c := mustAuthenticate(t, srv, without); c.Admin {
			t.Error("grace is still an admin after a token without admins")
		}
		applied = srv.API.AppliedClaims()
		// Her old token is still remembered, and the caller is worked out
		// from the group rows as they are now.
		if c := mustAuthenticate(t, srv, withAdmins); c.Admin {
			t.Error("a remembered token keeps the groups it was applied with")
		}
		if got := srv.API.AppliedClaims(); got != applied {
			t.Error("a remembered token was applied again")
		}

		// Five minutes after it was applied, the old token is applied again.
		srv.Clock.Advance(time.Microsecond)
		if c := mustAuthenticate(t, srv, withAdmins); !c.Admin {
			t.Error("the old token, applied again, does not make grace an admin")
		}
		if got := srv.API.AppliedClaims(); got != applied+1 {
			t.Errorf("claims applied %d times since, want once", got-applied)
		}
		var groups []string
		if err := srv.DB.Table("group_members").
			Joins(`JOIN "groups" ON "groups".id = group_members.group_id`).
			Joins("JOIN users ON users.id = group_members.user_id").
			Where("users.username = ?", "grace").
			Pluck(`"groups".name`, &groups).Error; err != nil {
			t.Fatal(err)
		}
		if fmt.Sprint(groups) != "[admins]" {
			t.Errorf("group rows = %v, want [admins]", groups)
		}
	})
}

// TestRawTokenIsNotKept checks that the token cache holds the SHA-256 of
// a token and never the token, and that no log line holds it.
func TestRawTokenIsNotKept(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		token := srv.Token("heidi")
		for range 3 {
			if r := call(t, srv, http.MethodGet, "/auth/me", token); !passed(r) {
				t.Fatalf("%d %s", r.status, r.body)
			}
		}
		if srv.API.TokenCacheLen() != 1 {
			t.Fatalf("%d tokens cached", srv.API.TokenCacheLen())
		}
		dump := srv.API.TokenCacheDump()
		for i, part := range strings.Split(token, ".") {
			if strings.Contains(dump, part) {
				t.Errorf("the cache holds part %d of the token", i)
			}
		}
		if strings.Contains(srv.Logs(), token) {
			t.Error("the log holds the token")
		}
	})
}

// TestIdentityProviderDownAtStart starts the server while the identity
// provider cannot be reached, through auth.oidc_discovery_url: every
// authenticated route is a 503 until it can, and then tokens are taken.
func TestIdentityProviderDownAtStart(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		var up atomic.Bool
		var idpURL atomic.Pointer[url.URL]
		proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !up.Load() {
				http.Error(w, "down", http.StatusBadGateway)
				return
			}
			httputil.NewSingleHostReverseProxy(idpURL.Load()).ServeHTTP(w, r)
		}))
		t.Cleanup(proxy.Close)
		srv := servertest.Start(t, d, servertest.Options{
			NoWait: true,
			Configure: func(o *api.Options) {
				o.Auth.DiscoveryURL = proxy.URL
			},
		})
		u, err := url.Parse(srv.IdP.URL)
		if err != nil {
			t.Fatal(err)
		}
		idpURL.Store(u)
		token := srv.Token("ivan")

		if srv.API.Ready() {
			t.Fatal("ready before the identity provider is reached")
		}
		if got := srv.API.TokenEndpoint(); got != "" {
			t.Errorf("a token endpoint before the identity provider is reached: %q", got)
		}
		for _, tok := range []string{token, ""} {
			for _, path := range []string{"/auth/me", "/admin/audit-log", "/projects"} {
				wantError(t, "GET "+path+" while the identity provider is down", call(t, srv, http.MethodGet, path, tok),
					http.StatusServiceUnavailable, apigen.ErrorCodeIdentityProviderUnavailable)
			}
		}
		if r := call(t, srv, http.MethodGet, "/auth/config", ""); r.status == http.StatusServiceUnavailable {
			t.Error("a public route answers 503 while the identity provider is down")
		}

		up.Store(true)
		deadline := time.Now().Add(10 * time.Second)
		for !srv.API.Ready() {
			if time.Now().After(deadline) {
				t.Fatalf("discovery did not succeed after the provider came back:\n%s", srv.Logs())
			}
			time.Sleep(5 * time.Millisecond)
		}
		// The token endpoint is the discovery document's, as the server
		// read it.
		if got, want := srv.API.TokenEndpoint(), srv.IdP.URL+"/token"; got != want {
			t.Errorf("token endpoint once ready = %q, want %q", got, want)
		}
		if r := call(t, srv, http.MethodGet, "/auth/me", token); !passed(r) {
			t.Fatalf("after the provider came back: %d %s", r.status, r.body)
		}
		if !strings.Contains(srv.Logs(), "cannot reach the identity provider") {
			t.Error("the failed discovery is not logged")
		}
	})
}
