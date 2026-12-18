package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// testClientID is the client ID the test identity providers issue tokens
// for, and the test servers publish.
const testClientID = "nebi"

var alice = authtest.Identity{Subject: "sub-alice", Username: "alice", Email: "alice@example.com", EmailVerified: true}

// openTestDB opens a fresh SQLite file database, as setup.OpenDatabase
// opens the client database, with the tables of sdk/local and of this
// package.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nebi.db")
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)&_txlock=immediate"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := local.Migrate(db); err != nil {
		t.Fatalf("migrate sdk/local: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// clock is a clock the test moves.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Date(2026, 12, 11, 9, 0, 0, 0, time.UTC)} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// network is the HTTP transport of the service under test. It records every
// request, and fails the test on any while it is forbidden.
type network struct {
	t      *testing.T
	forbid atomic.Bool
	// before, when set, runs before each request is sent, and may block it.
	before atomic.Pointer[func(*http.Request)]

	mu       sync.Mutex
	requests []*url.URL
}

func (n *network) RoundTrip(r *http.Request) (*http.Response, error) {
	if n.forbid.Load() {
		n.t.Errorf("unexpected network call: %s %s", r.Method, r.URL.Path)
		return nil, errors.New("the network is forbidden in this test")
	}
	n.mu.Lock()
	n.requests = append(n.requests, r.URL)
	n.mu.Unlock()
	if f := n.before.Load(); f != nil {
		(*f)(r)
	}
	return http.DefaultTransport.RoundTrip(r)
}

// onRequest makes f run before each request is sent, until it is called
// with nil.
func (n *network) onRequest(f func(*http.Request)) {
	if f == nil {
		n.before.Store(nil)
		return
	}
	n.before.Store(&f)
}

// holdRefresh makes the next refreshes to ts's identity provider wait until
// the returned release is called or their request is cancelled. started
// receives one value per refresh that reached the provider.
func (h *harness) holdRefresh(ts *testServer) (started <-chan struct{}, release func()) {
	ch := make(chan struct{}, 16)
	gate := make(chan struct{})
	var once sync.Once
	h.net.onRequest(func(r *http.Request) {
		if r.URL.Host != ts.idpHost() || r.URL.Path != "/token" {
			return
		}
		ch <- struct{}{}
		select {
		case <-gate:
		case <-r.Context().Done():
		}
	})
	return ch, func() { once.Do(func() { close(gate) }) }
}

// wait waits for a value on ch, and fails the test after a while.
func wait[T any](t *testing.T, ch <-chan T, what string) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for %s", what)
		var zero T
		return zero
	}
}

// count is the number of requests to host (host:port) whose path is path,
// or any path when path is "".
func (n *network) count(host, path string) int {
	n.mu.Lock()
	defer n.mu.Unlock()
	c := 0
	for _, u := range n.requests {
		if u.Host == host && (path == "" || u.Path == path) {
			c++
		}
	}
	return c
}

func (n *network) reset() {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.requests = nil
}

// harness is a Service over a fresh database and a memory secret store,
// with a clock and a network the test controls.
type harness struct {
	t     *testing.T
	db    *gorm.DB
	store *secrets.MemoryStore
	clock *clock
	net   *network
	svc   *Service
	// local and publications are the Options.Local and
	// Options.Publications of the services newService builds; see
	// newLinkHarness.
	local        *local.Service
	publications func(ctx context.Context, projectID uuid.UUID) ([]PublishedRef, error)
	// tokenSource is the Options.TokenSource of the services newService
	// builds; see tokensource_test.go.
	tokenSource func(ctx context.Context) (string, error)
}

func newHarness(t *testing.T) *harness {
	return newHarnessWithStore(t, secrets.KindKeyring)
}

func newHarnessWithStore(t *testing.T, kind string) *harness {
	t.Helper()
	h := &harness{t: t, db: openTestDB(t), store: secrets.NewMemoryStore(kind), clock: newClock(), net: &network{t: t}}
	h.svc = h.newService()
	return h
}

// newService is another process over the same database and secret store:
// it holds no tokens in memory.
func (h *harness) newService() *Service {
	h.t.Helper()
	svc, err := New(Options{
		DB:           h.db,
		Local:        h.local,
		Secrets:      h.store,
		HTTPClient:   &http.Client{Transport: h.net, Timeout: 20 * time.Second},
		Now:          h.clock.Now,
		Publications: h.publications,
		TokenSource:  h.tokenSource,
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return svc
}

// rows returns every stored connection.
func (h *harness) rows() []Connection {
	h.t.Helper()
	var conns []Connection
	if err := h.db.Find(&conns).Error; err != nil {
		h.t.Fatal(err)
	}
	return conns
}

// row returns the one stored connection.
func (h *harness) row() Connection {
	h.t.Helper()
	conns := h.rows()
	if len(conns) != 1 {
		h.t.Fatalf("%d connections stored, want 1", len(conns))
	}
	return conns[0]
}

// assertNothingStored fails the test when a connection or a token is
// stored.
func (h *harness) assertNothingStored() {
	h.t.Helper()
	if n := len(h.rows()); n != 0 {
		h.t.Errorf("%d connections stored, want none", n)
	}
	if n := h.store.Len(); n != 0 {
		h.t.Errorf("%d secrets stored, want none", n)
	}
}

func ctxT(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

// identityKey carries the caller's identity from the test server's
// authentication to its operations.
type identityKey struct{}

// testServer is a nebi server built from the generated server interface
// (apitest), with the authentication of the reworked server in front:
// a server with type oidc accepts the access tokens its identity provider
// signed, unless they were revoked.
type testServer struct {
	t    *testing.T
	srv  *httptest.Server
	stub *apitest.Stub
	idp  *authtest.Server
	// verifier checks a token's signature, issuer, audience and expiry,
	// with the real clock: the tokens authtest signs live five minutes.
	verifier *oidc.IDTokenVerifier

	auth    atomic.Value // apigen.AuthType
	down    atomic.Bool
	revoked sync.Map // token -> true
	// override, when set, answers a request instead of the server.
	override atomic.Pointer[http.HandlerFunc]

	mu   sync.Mutex
	seen []string // the Authorization header of each request
}

// newTestServer starts a server whose authentication type is auth, and, for
// oidc, its identity provider. prefix is the server's base path.
func newTestServer(t *testing.T, auth apigen.AuthType) *testServer {
	return newTestServerAt(t, auth, "")
}

func newTestServerAt(t *testing.T, auth apigen.AuthType, prefix string) *testServer {
	t.Helper()
	ts := &testServer{t: t}
	ts.auth.Store(auth)
	if auth == apigen.AuthTypeOIDC {
		idp, err := authtest.NewServer(testClientID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(idp.Close)
		ts.idp = idp
		provider, err := oidc.NewProvider(context.Background(), idp.URL)
		if err != nil {
			t.Fatal(err)
		}
		ts.verifier = provider.Verifier(&oidc.Config{ClientID: testClientID})
	}
	ts.stub = &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			cfg := apigen.GetAuthConfig200JSONResponse{Type: ts.auth.Load().(apigen.AuthType)}
			if ts.idp != nil && cfg.Type == apigen.AuthTypeOIDC {
				cfg.IssuerURL, cfg.ClientID, cfg.Scopes = ts.idp.URL, testClientID, []string{"openid", "profile", "email"}
			}
			return cfg, nil
		},
		GetCurrentUserFunc: func(ctx context.Context, _ apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error) {
			if id, ok := ctx.Value(identityKey{}).(authtest.Identity); ok {
				return apigen.GetCurrentUser200JSONResponse{ID: "5f1c0f8e-7a43-4b55-9a51-1d3c1b2b0a01", Username: id.Username, Email: id.Email}, nil
			}
			return apigen.GetCurrentUser401JSONResponse{UnauthorizedJSONResponse: apigen.UnauthorizedJSONResponse{Body: apitest.Error(apigen.ErrorCodeUnauthorized, "no caller", nil), Headers: apigen.UnauthorizedResponseHeaders{WWWAuthenticate: "Bearer"}}}, nil
		},
	}
	inner := ts.stub.Handler(prefix + apitest.BasePath)
	ts.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if ts.down.Load() {
			// The connection is closed with no answer, as a server that
			// went away leaves it.
			if hj, ok := w.(http.Hijacker); ok {
				if conn, _, err := hj.Hijack(); err == nil {
					_ = conn.Close()
					return
				}
			}
			panic(http.ErrAbortHandler)
		}
		ts.mu.Lock()
		ts.seen = append(ts.seen, r.Header.Get("Authorization"))
		ts.mu.Unlock()
		if o := ts.override.Load(); o != nil {
			(*o)(w, r)
			return
		}
		if !strings.HasSuffix(r.URL.Path, "/auth/config") {
			switch ts.auth.Load().(apigen.AuthType) {
			case apigen.AuthTypeOIDC:
				id, ok := ts.authenticate(r)
				if !ok {
					apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "the token is missing, expired or not from the server's identity provider", nil)
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), identityKey{}, id))
			case apigen.AuthTypeDummy:
				user, groups, ok := apitest.DummyCaller(r)
				if !ok {
					apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "the token has no user claim", nil)
					return
				}
				r = r.WithContext(context.WithValue(r.Context(), identityKey{}, authtest.Identity{Username: user, Groups: groups}))
			}
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(ts.srv.Close)
	return ts
}

// URL is the server's base URL, as a user types it.
func (ts *testServer) URL() string { return ts.srv.URL }

// host is the server's host:port.
func (ts *testServer) host() string { return strings.TrimPrefix(ts.srv.URL, "http://") }

// idpHost is the identity provider's host:port.
func (ts *testServer) idpHost() string { return strings.TrimPrefix(ts.idp.URL, "http://") }

func (ts *testServer) authenticate(r *http.Request) (authtest.Identity, bool) {
	token, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
	if !ok || token == "" {
		return authtest.Identity{}, false
	}
	if _, revoked := ts.revoked.Load(token); revoked {
		return authtest.Identity{}, false
	}
	idToken, err := ts.verifier.Verify(r.Context(), token)
	if err != nil {
		return authtest.Identity{}, false
	}
	var claims struct {
		Username string `json:"preferred_username"`
		Email    string `json:"email"`
	}
	if err := idToken.Claims(&claims); err != nil {
		return authtest.Identity{}, false
	}
	return authtest.Identity{Subject: idToken.Subject, Username: claims.Username, Email: claims.Email}, true
}

// revoke makes the server refuse token from now on.
func (ts *testServer) revoke(token string) { ts.revoked.Store(token, true) }

// answer makes the server answer every request with h, until it is called
// with nil.
func (ts *testServer) answer(h http.HandlerFunc) {
	if h == nil {
		ts.override.Store(nil)
		return
	}
	ts.override.Store(&h)
}

// lastAuthorization is the Authorization header of the last request.
func (ts *testServer) lastAuthorization() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	if len(ts.seen) == 0 {
		return ""
	}
	return ts.seen[len(ts.seen)-1]
}

// signIn connects h's service to ts by a device sign-in that alice
// approves.
func (h *harness) signIn(ts *testServer) *Connection {
	h.t.Helper()
	ctx := ctxT(h.t)
	signIn, err := h.svc.StartSignIn(ctx, ts.URL())
	if err != nil {
		h.t.Fatalf("StartSignIn: %v", err)
	}
	if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
		h.t.Fatal(err)
	}
	conn, err := h.svc.WaitSignIn(ctx, signIn.ID)
	if err != nil {
		h.t.Fatalf("WaitSignIn: %v", err)
	}
	return conn
}

// closedURL is the URL of a server that is not there.
func closedURL(t *testing.T) string {
	t.Helper()
	srv := httptest.NewServer(http.NotFoundHandler())
	srv.Close()
	return srv.URL
}

// mustErr fails the test unless err matches want.
func mustErr(t *testing.T, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Fatalf("got error %v, want %v", err, want)
	}
}

func timePtrEqual(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == b
	}
	return a.Equal(*b)
}

func describe(conn *Connection) string {
	if conn == nil {
		return "<nil>"
	}
	return fmt.Sprintf("%+v", *conn)
}
