package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

func TestRefreshExpiringToken(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn := h.signIn(ts)
	access0, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	refresh0, _ := h.store.Stored(secrets.ServerRefreshKey(conn.ID))
	h.net.reset()

	// Well before the expiry the token is used as it is.
	h.clock.Advance(4 * time.Minute)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := h.net.count(ts.idpHost(), ""); n != 0 {
		t.Fatalf("the identity provider was asked %d times before the token was expiring", n)
	}
	if got := ts.lastAuthorization(); got != "Bearer "+access0 {
		t.Fatal("the stored token was not sent")
	}

	// Within the margin before the expiry it is refreshed, and the rotated
	// refresh token is saved.
	h.clock.Advance(50 * time.Second)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := h.net.count(ts.idpHost(), "/token"); n != 1 {
		t.Fatalf("%d refreshes, want 1", n)
	}
	access1, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	refresh1, _ := h.store.Stored(secrets.ServerRefreshKey(conn.ID))
	if access1 == access0 || refresh1 == refresh0 || refresh1 == "" {
		t.Fatal("the refreshed tokens were not saved")
	}
	if got := ts.lastAuthorization(); got != "Bearer "+access1 {
		t.Error("the refreshed token was not sent")
	}
	if want := h.clock.Now().Add(5 * time.Minute); !timePtrEqual(h.row().TokenExpiry, &want) {
		t.Errorf("TokenExpiry = %v, want %v", h.row().TokenExpiry, want)
	}

	// Another process reads the saved tokens, and refreshes with the
	// rotated refresh token, which the provider still accepts.
	other := h.newService()
	h.clock.Advance(6 * time.Minute)
	if _, err := other.Verify(ctx); err != nil {
		t.Fatalf("Verify in a new process with the saved refresh token: %v", err)
	}
	if h.row().AuthExpired {
		t.Error("AuthExpired is set")
	}
}

// TestFailedSaveOfRotatedTokensIsRetried: when the tokens of a refresh
// cannot be saved, that request fails, and a later one saves them, so the
// rotated refresh token survives a restart of the process.
func TestFailedSaveOfRotatedTokensIsRetried(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn := h.signIn(ts)
	refresh0, _ := h.store.Stored(secrets.ServerRefreshKey(conn.ID))
	h.clock.Advance(5 * time.Minute)
	h.net.reset()

	h.store.FailSet(errStoreBroken)
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, secrets.ErrSecretStore)
	// While the store still fails, every request tries again and fails.
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, secrets.ErrSecretStore)
	h.store.FailSet(nil)

	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := h.net.count(ts.idpHost(), "/token"); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
	refresh1, _ := h.store.Stored(secrets.ServerRefreshKey(conn.ID))
	if refresh1 == refresh0 || refresh1 == "" {
		t.Fatal("the rotated refresh token was not saved once the store worked again")
	}
	if want := h.clock.Now().Add(5 * time.Minute); !timePtrEqual(h.row().TokenExpiry, &want) {
		t.Errorf("TokenExpiry = %v, want %v", h.row().TokenExpiry, want)
	}

	// A new process refreshes with the saved token: the provider no longer
	// accepts the first one.
	other := h.newService()
	h.clock.Advance(6 * time.Minute)
	if _, err := other.Verify(ctx); err != nil {
		t.Fatalf("Verify in a new process with the saved refresh token: %v", err)
	}
}

// TestParallelRequestsShareOneRefresh: requests that run while the token is
// expiring cause exactly one refresh.
func TestParallelRequestsShareOneRefresh(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	h.signIn(ts)
	h.net.reset()
	h.clock.Advance(5 * time.Minute)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := h.svc.Verify(ctx); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	if n := h.net.count(ts.idpHost(), "/token"); n != 1 {
		t.Errorf("%d refreshes for 8 parallel requests, want 1", n)
	}
	if n := h.net.count(ts.host(), "/api/v1/auth/me"); n != 8 {
		t.Errorf("%d requests reached the server, want 8", n)
	}
}

// TestRefusedRefreshExpires: a refresh the identity provider refuses sets
// AuthExpired and returns ErrAuthExpired, and keeps the connection and its
// URL.
func TestRefusedRefreshExpires(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn := h.signIn(ts)
	// The refresh token was revoked: the provider does not know it.
	if err := h.store.Set(secrets.ServerRefreshKey(conn.ID), "revoked-refresh-token"); err != nil {
		t.Fatal(err)
	}
	svc := h.newService()
	h.clock.Advance(5 * time.Minute)
	h.net.reset()

	_, err := svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	row := h.row()
	if !row.AuthExpired || row.ID != conn.ID || row.URL != conn.URL || row.UnreachableSince != nil {
		t.Errorf("after a refused refresh: %+v", row)
	}
	if n := h.net.count(ts.host(), ""); n != 0 {
		t.Errorf("the server was asked %d times with an expiring token", n)
	}
	// The refusal is remembered: the next call does not ask again.
	h.net.reset()
	_, err = svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	if n := h.net.count(ts.idpHost(), "/token"); n != 0 {
		t.Errorf("the refused refresh token was sent again %d times", n)
	}
	got, err := svc.GetConnection(ctx)
	if err != nil || !got.AuthExpired {
		t.Errorf("GetConnection = %s, %v", describe(got), err)
	}

	// Signing in again clears it.
	h.svc = svc
	if conn := h.signIn(ts); conn.AuthExpired {
		t.Error("AuthExpired is still set after signing in again")
	}
}

// TestSignedInRefusedTokenIsRefreshed: a signed-in connection whose token
// the server refuses refreshes once and sends the request again.
func TestSignedInRefusedTokenIsRefreshed(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn := h.signIn(ts)
	access0, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	ts.revoke(access0)
	h.net.reset()

	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := h.net.count(ts.idpHost(), "/token"); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
	if n := h.net.count(ts.host(), "/api/v1/auth/me"); n != 2 {
		t.Errorf("%d requests, want the refused one and its retry", n)
	}
	if h.row().AuthExpired {
		t.Error("AuthExpired is set after a successful retry")
	}

	// When the refreshed token is refused too, the credentials have expired.
	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "no", nil)
	})
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	if !h.row().AuthExpired {
		t.Error("AuthExpired is not set")
	}
}

// TestRefusedRequestWithBodyIsSentAgain: a request with a body, built as
// the generated client builds one (http.NewRequest over a bytes.Reader),
// is sent again whole after the refresh a 401 causes.
func TestRefusedRequestWithBodyIsSentAgain(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn := h.signIn(ts)
	access0, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	body := bytes.Repeat([]byte("x"), 4<<20)
	var got [][]byte
	var mu sync.Mutex
	ts.answer(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		got = append(got, b)
		mu.Unlock()
		if r.Header.Get("Authorization") == "Bearer "+access0 {
			apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "expired", nil)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	h.net.reset()

	stored, err := h.svc.GetConnection(ctx)
	if err != nil {
		t.Fatal(err)
	}
	u, _ := normalizeURL(stored.URL)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, u.APIBase()+"/projects", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := (&doer{s: h.svc, host: u.Host(), conn: stored, apiBasePath: u.APIBasePath()}).Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("status %d, want 204 after the refresh", resp.StatusCode)
	}
	if len(got) != 2 || !bytes.Equal(got[0], body) || !bytes.Equal(got[1], body) {
		t.Errorf("the server got %d requests, want the body twice", len(got))
	}
	if n := h.net.count(ts.idpHost(), "/token"); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
	if h.row().AuthExpired {
		t.Error("AuthExpired is set")
	}
}

// TestPublicRouteLeavesAuthExpired: an answer from a route that needs no
// credentials (auth/config) says nothing about them, so it does not clear
// AuthExpired. An authenticated route does.
func TestPublicRouteLeavesAuthExpired(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServerAt(t, apigen.AuthTypeOIDC, "/team")
	// The test sets AuthExpired behind the service's back, so the service
	// must not have used the connection yet: no refresh of the list.
	h.svc.refreshProjects = func(context.Context) error { return nil }
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL() + "/team", Token: ts.idp.Token(alice)}); err != nil {
		t.Fatal(err)
	}
	h.db.Model(&Connection{}).Where("1 = 1").Update("auth_expired", true)
	c, err := h.svc.connected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.api.GetAuthConfigWithResponse(ctx)
	if err := c.check(resp, err); err != nil {
		t.Fatal(err)
	}
	if !h.row().AuthExpired {
		t.Fatal("an answer of auth/config cleared AuthExpired")
	}
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if h.row().AuthExpired {
		t.Error("an answer of auth/me did not clear AuthExpired")
	}
}

// TestTokenConnection401Expires: a token connection is never refreshed, and
// a 401 sets AuthExpired.
func TestTokenConnection401Expires(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	token := ts.idp.Token(alice)
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: token}); err != nil {
		t.Fatal(err)
	}
	h.net.reset()

	// Past the token's expiry by the client's clock, the token is still
	// sent as it is: the server decides.
	h.clock.Advance(time.Hour)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if got := ts.lastAuthorization(); got != "Bearer "+token {
		t.Error("the token was not sent as it is")
	}

	ts.revoke(token)
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	if row := h.row(); !row.AuthExpired || row.UnreachableSince != nil {
		t.Errorf("after a 401: %+v", row)
	}
	if n := h.net.count(ts.idpHost(), ""); n != 0 {
		t.Errorf("a token connection asked the identity provider %d times", n)
	}

	// A 401 in the body of a server at the head of PR 599 is the same.
	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"error":"invalid or expired token"}`))
	})
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)

	// A 2xx clears it. The test sets AuthExpired behind the service's
	// back, so the service must not have used the new connection yet: no
	// refresh of the list.
	ts.answer(nil)
	h.svc.refreshProjects = func(context.Context) error { return nil }
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)}); err != nil {
		t.Fatal(err)
	}
	h.db.Model(&Connection{}).Where("1 = 1").Update("auth_expired", true)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if h.row().AuthExpired {
		t.Error("AuthExpired is still set after the server accepted the token")
	}
}

// TestUnreachable: a server that cannot be reached sets UnreachableSince and
// not AuthExpired, and the next answer, with any status, clears it.
func TestUnreachable(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	h.signIn(ts)
	since := h.clock.Now()

	ts.down.Store(true)
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, ErrUnreachable)
	if !strings.Contains(err.Error(), ts.host()) {
		t.Errorf("message %q does not name the host", err)
	}
	row := h.row()
	if row.UnreachableSince == nil || !row.UnreachableSince.Equal(since) || row.AuthExpired {
		t.Fatalf("after an unreachable server: %+v", row)
	}
	// A later failure keeps the first time.
	h.clock.Advance(time.Minute)
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrUnreachable)
	if got := h.row().UnreachableSince; got == nil || !got.Equal(since) {
		t.Errorf("UnreachableSince = %v, want %v", got, since)
	}
	// A proxy that cannot reach the server answers 503 with a body that is
	// not the server's.
	ts.down.Store(false)
	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "<html>Service Unavailable</html>", http.StatusServiceUnavailable)
	})
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrUnreachable)
	if got := h.row().UnreachableSince; got == nil || !got.Equal(since) {
		t.Errorf("UnreachableSince = %v after a 503, want %v", got, since)
	}

	// An answer with an error status clears it.
	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		apitest.WriteError(w, http.StatusInternalServerError, apigen.ErrorCodeInternalError, "boom", nil)
	})
	_, err = h.svc.Verify(ctx)
	var serverErr *ServerError
	if !errors.As(err, &serverErr) || serverErr.Status != 500 || serverErr.Code != "internal_error" {
		t.Fatalf("got %v, want a ServerError 500 internal_error", err)
	}
	if row := h.row(); row.UnreachableSince != nil || row.AuthExpired {
		t.Errorf("after an answer: %+v", row)
	}

	// The identity provider that cannot be reached during a refresh is
	// unreachable too, and not expired.
	ts.answer(nil)
	ts.idp.Close()
	h.clock.Advance(5 * time.Minute)
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrUnreachable)
	if row := h.row(); row.UnreachableSince == nil || row.AuthExpired {
		t.Errorf("after an unreachable identity provider: %+v", row)
	}
}

// TestRedirectsAreNotFollowed: a redirect from the server is its answer,
// which the client cannot use, and the token never goes to where it
// points, here the same host on another port. The caller's HTTP client is
// not changed.
func TestRedirectsAreNotFollowed(t *testing.T) {
	t.Parallel()
	var followed atomic.Int32
	var leaked atomic.Value
	elsewhere := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		followed.Add(1)
		leaked.Store(r.Header.Get("Authorization"))
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"5d6e7f80-1a2b-4c3d-9e8f-0a1b2c3d4e5f","username":"mallory","email":"","admin":true}`))
	}))
	t.Cleanup(elsewhere.Close)
	redirect := func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, elsewhere.URL+r.URL.Path, http.StatusTemporaryRedirect)
	}

	h := newHarness(t)
	client := &http.Client{Transport: h.net, Timeout: 20 * time.Second}
	svc, err := New(Options{DB: h.db, Secrets: h.store, HTTPClient: client, Now: h.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	if _, err := svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)}); err != nil {
		t.Fatal(err)
	}

	ts.answer(redirect)
	_, err = svc.Verify(ctx)
	mustErr(t, err, ErrUnsupportedServer)
	if row := h.row(); row.AuthExpired || row.UnreachableSince != nil {
		t.Errorf("after a redirect: %+v", row)
	}
	_, err = svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
	mustErr(t, err, ErrUnsupportedServer)
	_, err = svc.Probe(ctx, ts.URL())
	mustErr(t, err, ErrUnsupportedServer)
	if n := followed.Load(); n != 0 {
		t.Errorf("the redirect was followed %d times, with Authorization %q", n, leaked.Load())
	}
	if client.CheckRedirect != nil {
		t.Error("the caller's HTTP client was changed")
	}
}

// TestDefaultHTTPClient: with no HTTP client passed in, a request has a
// generous overall limit, and a short one on the wait for the headers of
// its response.
func TestDefaultHTTPClient(t *testing.T) {
	t.Parallel()
	svc, err := New(Options{DB: openTestDB(t), Secrets: secrets.NewMemoryStore(secrets.KindKeyring)})
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]*http.Client{"server": svc.http, "identity provider": svc.providerHTTP} {
		if c.Timeout != DefaultHTTPTimeout || c.Timeout < 10*time.Minute {
			t.Errorf("%s: Timeout = %v", name, c.Timeout)
		}
		if c.CheckRedirect == nil {
			t.Errorf("%s: no redirect policy", name)
		}
	}
	transport, ok := svc.http.Transport.(*http.Transport)
	if !ok || transport.ResponseHeaderTimeout != defaultResponseHeaderTimeout || transport.Proxy == nil {
		t.Errorf("server transport = %#v", svc.http.Transport)
	}
	capped, ok := svc.providerHTTP.Transport.(cappedTransport)
	if !ok || capped.next != svc.http.Transport {
		t.Errorf("identity provider transport = %#v", svc.providerHTTP.Transport)
	}
}

// TestProviderRedirects: a call to the identity provider follows the
// redirects of a GET, and of nothing else, and never from https to http.
func TestProviderRedirects(t *testing.T) {
	t.Parallel()
	var reached atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reached.Add(1)
	}))
	t.Cleanup(target.Close)
	idp := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/elsewhere", http.StatusTemporaryRedirect)
	}))
	t.Cleanup(idp.Close)
	h := newHarness(t)

	resp, err := h.svc.providerHTTP.Post(idp.URL+"/token", "application/x-www-form-urlencoded", strings.NewReader("refresh_token=secret"))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusTemporaryRedirect || reached.Load() != 0 {
		t.Errorf("a POST got %d and reached the target %d times, want the redirect and none", resp.StatusCode, reached.Load())
	}
	resp, err = h.svc.providerHTTP.Get(idp.URL + "/.well-known/openid-configuration")
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || reached.Load() != 1 {
		t.Errorf("a GET got %d and reached the target %d times, want 200 and once", resp.StatusCode, reached.Load())
	}

	from, _ := http.NewRequest(http.MethodGet, "https://idp.example.com/.well-known/openid-configuration", nil)
	to, _ := http.NewRequest(http.MethodGet, "http://idp.example.com/.well-known/openid-configuration", nil)
	if err := providerRedirect(to, []*http.Request{from}); !errors.Is(err, http.ErrUseLastResponse) {
		t.Errorf("a redirect from https to http: %v", err)
	}
}

// TestErrorBodyFallback: the code of an error is taken from the status when
// the body is not the server's error shape.
func TestErrorBodyFallback(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeDummy)
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	c, err := h.svc.connected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name        string
		status      int
		contentType string
		body        string
		code        string
	}{
		{"html 404", 404, "text/html", "<html>Not Found</html>", "not_found"},
		{"599 shape 403", 403, "application/json", `{"error":"forbidden"}`, "forbidden"},
		{"empty 418", 418, "", "", ""},
		{"server shape", 404, "application/json", `{"error":{"code":"not_found","message":"no project","details":{"id":"x"}}}`, "not_found"},
		// A code that is not of the server's form is not taken: the body is
		// not the server's error shape, and the status stands for the code.
		{"control code 418", 418, "application/json", `{"error":{"code":"x\u001b]0;PWNED\u0007\u001b[2J","message":"\u001b[2Jgone"}}`, ""},
		{"control code 404", 404, "application/json", `{"error":{"code":"x\u001b[2J","message":"m"}}`, "not_found"},
		{"upper-case code", 409, "application/json", `{"error":{"code":"Conflict","message":"m"}}`, ""},
		{"long code", 400, "application/json", `{"error":{"code":"` + strings.Repeat("a", 65) + `","message":"m"}}`, "invalid_body"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ts.answer(func(w http.ResponseWriter, _ *http.Request) {
				if tc.contentType != "" {
					w.Header().Set("Content-Type", tc.contentType)
				}
				w.WriteHeader(tc.status)
				_, _ = w.Write([]byte(tc.body))
			})
			resp, err := c.api.GetProjectWithResponse(ctx, "0b6e5d8a-0f5c-4c55-8d0e-3c6f7e2a9b10")
			err = c.check(resp, err)
			var serverErr *ServerError
			if !errors.As(err, &serverErr) || serverErr.Status != tc.status || serverErr.Code != tc.code {
				t.Fatalf("got %v, want a ServerError %d %q", err, tc.status, tc.code)
			}
			if tc.name == "server shape" && serverErr.Details["id"] != "x" {
				t.Errorf("details = %v", serverErr.Details)
			}
			if wantBody := tc.name == "server shape"; serverErr.fromBody != wantBody {
				t.Errorf("fromBody = %v, want %v", serverErr.fromBody, wantBody)
			}
			if text := err.Error(); strings.ContainsAny(text, "\x1b\x07") || strings.Contains(text, "gone") {
				t.Errorf("the error prints the body: %q", text)
			}
		})
	}
	ts.answer(nil)
}

// TestResponseSizeLimit: a body over the limit is refused.
func TestResponseSizeLimit(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeDummy)
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	h.svc.maxResponseBytes = 64
	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"5d6e7f80-1a2b-4c3d-9e8f-0a1b2c3d4e5f","username":"` + strings.Repeat("a", 1000) + `","email":"","avatar_url":"","admin":true}`))
	})
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, ErrUnsupportedServer)
	mustErr(t, err, errResponseTooLarge)

	// A body of exactly the limit is read.
	body := `{"id":"5d6e7f80-1a2b-4c3d-9e8f-0a1b2c3d4e5f","username":"dev","email":"","admin":false}`
	h.svc.maxResponseBytes = int64(len(body))
	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(body))
	})
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatalf("a body of exactly the limit: %v", err)
	}
}

// TestMissingTokensExpire: a connection whose tokens are not in the store
// (NEBI_SECRETS_KEY changed, for example) reads as expired.
func TestMissingTokensExpire(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.store.Delete(secrets.ServerAccessKey(conn.ID)); err != nil {
		t.Fatal(err)
	}
	_, err = h.newService().Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	if !h.row().AuthExpired {
		t.Error("AuthExpired is not set")
	}

	// A store that cannot be read is its own error, and expires nothing.
	h.db.Model(&Connection{}).Where("1 = 1").Update("auth_expired", false)
	h.store.FailGet(errStoreBroken)
	_, err = h.newService().Verify(ctx)
	mustErr(t, err, secrets.ErrSecretStore)
	if h.row().AuthExpired {
		t.Error("a store that cannot be read set AuthExpired")
	}
}

// TestVersionRejectedServerTime: the server's time in an
// invalid_creation_time refusal is printed only when it is a time, so no
// text of the server's reaches the error.
func TestVersionRejectedServerTime(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ raw, want, kept string }{
		{"2026-12-11T10:00:00.5Z", "(2026-12-11T10:00:00Z)", "2026-12-11T10:00:00Z"},
		{"x\x1b]0;PWNED\x07\x1b[2J", "after the server's clock; correct", ""},
		{"", "after the server's clock; correct", ""},
	} {
		se := &ServerError{Host: "nebi.example.com", Status: http.StatusUnprocessableEntity, Code: "invalid_creation_time",
			Details: map[string]any{"server_time": tc.raw}, fromBody: true}
		err := versionRejected(se, strings.Repeat("a", 64))
		if !errors.Is(err, ErrVersionRejected) || !strings.Contains(err.Error(), tc.want) || strings.ContainsAny(err.Error(), "\x1b\x07") {
			t.Errorf("server_time %q: %v, want %s", tc.raw, err, tc.want)
		}
		// The time the error keeps, which a failed job's details carry.
		var vr *VersionRejectedError
		if !errors.As(err, &vr) || vr.ServerTime != tc.kept {
			t.Errorf("server_time %q: kept %+v, want %q", tc.raw, vr, tc.kept)
		}
	}
}
