package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/server"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

const clientID = "nebi"

// instance is a server Run runs in the test.
type instance struct {
	// URL is the root of the server, without the base path.
	URL  string
	logs *syncBuffer
	stop context.CancelFunc
	done chan error
}

// options of a server a test starts.
type options struct {
	// yaml is added to the configuration file, after the database section.
	yaml string
	// env are the NEBI_ variables Run sees. No other variable is seen.
	env             map[string]string
	shutdownTimeout time.Duration
	// idpDown: start does not wait for the server to reach its identity
	// provider, only for it to answer.
	idpDown bool
}

// testUI is the server UI app the tests serve, in place of the embedded
// build, which is an empty file when the frontend was not built.
var testUI = fstest.MapFS{
	"index.html":        {Data: []byte(`<html><head></head><body><script type="module" src="/assets/index-t.js"></script></body></html>`)},
	"assets/index-t.js": {Data: []byte(`console.log("ui")`)},
}

// configFile writes a configuration file for d with extra after its
// database section, and returns its path.
func configFile(t *testing.T, d coretest.Database, extra string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	content := fmt.Sprintf("database:\n  driver: %s\n  dsn: %q\n", d.Options.Driver, d.Options.DSN) + extra
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func lookupIn(env map[string]string) func(string) (string, bool) {
	return func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
}

// start runs a server on d on a loopback port and waits until it answers
// under base and has reached its identity provider, or fails the test. It
// is stopped when the test ends.
func start(t *testing.T, d coretest.Database, base string, o options) *instance {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	in := &instance{URL: "http://" + ln.Addr().String(), logs: &syncBuffer{}, stop: cancel, done: make(chan error, 1)}
	cfg := server.Config{
		Version:         "v1.2.3",
		Commit:          "abc1234",
		ConfigFile:      configFile(t, d, o.yaml),
		LookupEnv:       lookupIn(o.env),
		Listener:        ln,
		LogOutput:       in.logs,
		ShutdownTimeout: o.shutdownTimeout,
		UIAssets:        testUI,
	}
	go func() { in.done <- server.Run(ctx, cfg) }()
	t.Cleanup(func() {
		cancel()
		select {
		case <-in.done:
		case <-time.After(time.Minute):
			t.Errorf("the server did not stop")
		}
	})

	// The server answers health at once, and an authenticated route once
	// it has reached its identity provider: until then that is a 503.
	deadline := time.Now().Add(15 * time.Second)
	for {
		health, err := tryDo(http.MethodGet, in.URL+base+"/api/v1/health", "", nil)
		if err == nil && health.status == http.StatusOK {
			if o.idpDown {
				return in
			}
			me, err := tryDo(http.MethodGet, in.URL+base+"/api/v1/auth/me", "", nil)
			if err == nil && me.status != http.StatusServiceUnavailable {
				return in
			}
		}
		select {
		case err := <-in.done:
			in.done <- err
			t.Fatalf("Run returned before the server answered: %v\nlogs:\n%s", err, in.logs)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("the server did not answer within 15s\nlogs:\n%s", in.logs)
		}
	}
}

// waitStopped returns what Run returned, within limit.
func (in *instance) waitStopped(t *testing.T, limit time.Duration) error {
	t.Helper()
	select {
	case err := <-in.done:
		in.done <- err // for the cleanup
		return err
	case <-time.After(limit):
		t.Fatalf("Run did not return within %s\nlogs:\n%s", limit, in.logs)
		return nil
	}
}

type response struct {
	status int
	header http.Header
	body   []byte
}

func do(t *testing.T, method, url, token string, body io.Reader) response {
	t.Helper()
	r, err := tryDo(method, url, token, body)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// tryDo sends a request and reads the response. Unlike do, it may run on
// a goroutine of its own.
func tryDo(method, url, token string, body io.Reader) (response, error) {
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		return response{}, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return response{}, fmt.Errorf("%s %s: %w", method, url, err)
	}
	defer func() { _ = resp.Body.Close() }()
	b, err := io.ReadAll(resp.Body)
	if err != nil {
		return response{}, fmt.Errorf("%s %s: reading the body: %w", method, url, err)
	}
	return response{status: resp.StatusCode, header: resp.Header, body: b}, nil
}

func (r response) json(t *testing.T) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal(r.body, &m); err != nil {
		t.Fatalf("not JSON: %v: %s", err, r.body)
	}
	return m
}

// errorCode is the code of an error body.
func (r response) errorCode(t *testing.T) string {
	t.Helper()
	e, ok := r.json(t)["error"].(map[string]any)
	if !ok {
		t.Fatalf("not an error body: %s", r.body)
	}
	code, _ := e["code"].(string)
	return code
}

func newIdP(t *testing.T) *authtest.Server {
	t.Helper()
	idp, err := authtest.NewServer(clientID)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(idp.Close)
	return idp
}

func oidcYAML(idp *authtest.Server) string {
	return fmt.Sprintf("auth:\n  type: oidc\n  oidc_issuer_url: %s\n  oidc_client_id: %s\n  oidc_admin_groups: admins\n", idp.URL, clientID)
}

func identity(username string, groups ...string) authtest.Identity {
	return authtest.Identity{Subject: "sub-" + username, Username: username, Email: username + "@example.com", EmailVerified: true, Groups: groups}
}

func TestRunServesTheAPI(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		idp := newIdP(t)
		in := start(t, d, "", options{yaml: oidcYAML(idp)})
		api := in.URL + "/api/v1"

		if r := do(t, http.MethodGet, api+"/health", "", nil); r.status != http.StatusOK || r.json(t)["status"] != "ok" {
			t.Errorf("health: %d %s", r.status, r.body)
		}
		v := do(t, http.MethodGet, api+"/version", "", nil)
		if v.status != http.StatusOK {
			t.Fatalf("version: %d %s", v.status, v.body)
		}
		vj := v.json(t)
		if vj["version"] != "v1.2.3" || vj["commit"] != "abc1234" || vj["api_version"] != "1.1" {
			t.Errorf("version: %s", v.body)
		}
		for _, gone := range []string{"mode", "features", "logout_url"} {
			if _, ok := vj[gone]; ok {
				t.Errorf("version still has %q: %s", gone, v.body)
			}
		}
		ac := do(t, http.MethodGet, api+"/auth/config", "", nil)
		if acj := ac.json(t); ac.status != http.StatusOK || acj["type"] != "oidc" || acj["issuer_url"] != idp.URL || acj["client_id"] != clientID {
			t.Errorf("auth/config: %d %s", ac.status, ac.body)
		}
		if r := do(t, http.MethodGet, api+"/openapi.yaml", "", nil); r.status != http.StatusOK || !bytes.Contains(r.body, []byte("openapi:")) {
			t.Errorf("openapi.yaml: %d", r.status)
		}

		// A token of the identity provider signs in; a group in
		// auth.oidc_admin_groups makes an admin.
		me := do(t, http.MethodGet, api+"/auth/me", idp.Token(identity("alice", "admins")), nil)
		if mej := me.json(t); me.status != http.StatusOK || mej["username"] != "alice" || mej["admin"] != true || mej["email"] != "alice@example.com" {
			t.Errorf("auth/me as alice: %d %s", me.status, me.body)
		}
		if mej := do(t, http.MethodGet, api+"/auth/me", idp.Token(identity("bob", "staff")), nil).json(t); mej["admin"] != false {
			t.Errorf("bob is not in an admin group and is an admin: %v", mej)
		}
		// No token, or a token for another audience, is a 401.
		r := do(t, http.MethodGet, api+"/auth/me", "", nil)
		if r.status != http.StatusUnauthorized || r.errorCode(t) != "unauthorized" || !strings.HasPrefix(r.header.Get("WWW-Authenticate"), "Bearer") {
			t.Errorf("auth/me without a token: %d %v %s", r.status, r.header, r.body)
		}
		if r := do(t, http.MethodGet, api+"/auth/me", "not-a-token", nil); r.status != http.StatusUnauthorized {
			t.Errorf("auth/me with a bad token: %d %s", r.status, r.body)
		}
		if r := do(t, http.MethodGet, api+"/admin/audit-log", idp.Token(identity("bob", "staff")), nil); r.status != http.StatusForbidden {
			t.Errorf("audit log as a user who is not an admin: %d %s", r.status, r.body)
		}

		// Under /api/v1, a path that is not a route is a JSON 404.
		for _, path := range []string{"/api/v1", "/api/v1/", "/api/v1/nothing", "/api/v1/projects/x/y/z"} {
			r := do(t, http.MethodGet, in.URL+path, "", nil)
			if r.status != http.StatusNotFound || r.errorCode(t) != "not_found" {
				t.Errorf("GET %s: %d %s", path, r.status, r.body)
			}
		}
		// Any other path gets the server UI: the app for a route of its
		// own, with its headers, and its hashed bundles. The page may talk
		// to the identity provider's origin and no other.
		issuer, err := url.Parse(idp.URL)
		if err != nil {
			t.Fatal(err)
		}
		idpOrigin := issuer.Scheme + "://" + issuer.Host
		for _, path := range []string{"/", "/projects", "/projects/deep/link", "/login", "/auth/callback", "/index.html", "/docs/index.html", "/api/v2/health", "/api"} {
			r := do(t, http.MethodGet, in.URL+path, "", nil)
			if r.status != http.StatusOK || !strings.HasPrefix(r.header.Get("Content-Type"), "text/html") || !bytes.Contains(r.body, []byte("index-t.js")) {
				t.Errorf("GET %s: %d %q %s", path, r.status, r.header.Get("Content-Type"), r.body)
				continue
			}
			policy := r.header.Get("Content-Security-Policy")
			if !strings.Contains(policy, "connect-src 'self' "+idpOrigin+";") || !strings.Contains(policy, "frame-ancestors 'none'") {
				t.Errorf("GET %s: Content-Security-Policy %q", path, policy)
			}
			if r.header.Get("Cache-Control") != "no-store" || r.header.Get("X-Frame-Options") != "DENY" {
				t.Errorf("GET %s: headers %v", path, r.header)
			}
		}
		if r := do(t, http.MethodGet, in.URL+"/assets/index-t.js", "", nil); r.status != http.StatusOK || r.header.Get("Cache-Control") != "public, max-age=31536000, immutable" {
			t.Errorf("GET a hashed bundle: %d %v", r.status, r.header)
		}
		// The API's responses have none of the page's headers, and the UI
		// takes no write.
		if r := do(t, http.MethodGet, api+"/health", "", nil); r.header.Get("Content-Security-Policy") != "" {
			t.Errorf("health has the UI's headers: %v", r.header)
		}
		if r := do(t, http.MethodPost, in.URL+"/projects", "", nil); r.status != http.StatusMethodNotAllowed {
			t.Errorf("POST /projects: %d %s", r.status, r.body)
		}
		// No CORS header for anyone.
		req, _ := http.NewRequest(http.MethodGet, api+"/health", nil)
		req.Header.Set("Origin", "https://evil.example.com")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		if got := resp.Header.Get("Access-Control-Allow-Origin"); got != "" {
			t.Errorf("Access-Control-Allow-Origin is %q", got)
		}

		in.stop()
		if err := in.waitStopped(t, 10*time.Second); err != nil {
			t.Errorf("Run after a stop: %v", err)
		}
	})
}

func TestRunBasePath(t *testing.T) {
	d := sqliteDatabase(t)
	in := start(t, d, "/nebi", options{yaml: "server:\n  base_path: /nebi/\nauth:\n  type: dummy\n"})
	if r := do(t, http.MethodGet, in.URL+"/nebi/api/v1/version", "", nil); r.status != http.StatusOK {
		t.Errorf("version under the base path: %d %s", r.status, r.body)
	}
	// Outside the base path nothing is served, in the API's error format.
	for _, path := range []string{"/api/v1/health", "/", "/projects", "/nebix/projects", "/other/api/v1/health"} {
		if r := do(t, http.MethodGet, in.URL+path, "", nil); r.status != http.StatusNotFound || r.errorCode(t) != "not_found" {
			t.Errorf("GET %s: %d %s", path, r.status, r.body)
		}
	}
	if r := do(t, http.MethodGet, in.URL+"/nebi/api/v1/nothing", "", nil); r.status != http.StatusNotFound || r.errorCode(t) != "not_found" {
		t.Errorf("GET an unknown API path under the base path: %d %s", r.status, r.body)
	}
	// Under it, the UI, which knows the base path, and on a dummy server
	// talks to its own origin only.
	for _, path := range []string{"/nebi", "/nebi/", "/nebi/projects", "/nebi/login"} {
		r := do(t, http.MethodGet, in.URL+path, "", nil)
		if r.status != http.StatusOK || !bytes.Contains(r.body, []byte(`window.__NEBI_BASE_PATH__="/nebi"`)) || !bytes.Contains(r.body, []byte(`src="/nebi/assets/index-t.js"`)) {
			t.Errorf("GET %s: %d %s", path, r.status, r.body)
		}
		if policy := r.header.Get("Content-Security-Policy"); !strings.Contains(policy, "connect-src 'self';") {
			t.Errorf("GET %s: Content-Security-Policy %q", path, policy)
		}
	}
	if r := do(t, http.MethodGet, in.URL+"/nebi/assets/index-t.js", "", nil); r.status != http.StatusOK {
		t.Errorf("GET a bundle under the base path: %d", r.status)
	}
}

// TestRunServerUIReachesTheTokenEndpoint starts an oidc server whose
// identity provider has its token endpoint on another origin than its
// issuer, as Google does, and cannot be reached at first. The server
// starts and serves its UI all the same, with a policy that lets the page
// reach the issuer only; once the server has read the provider's discovery
// document, the policy also names the token endpoint's origin, and no
// other endpoint's (https://github.com/nebari-dev/nebi/issues/742,
// assumptions 32 and 41).
func TestRunServerUIReachesTheTokenEndpoint(t *testing.T) {
	t.Parallel()
	var up atomic.Bool
	provider := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !up.Load() {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		if r.URL.Path != "/.well-known/openid-configuration" {
			http.NotFound(w, r)
			return
		}
		self := "http://" + r.Host
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]any{
			"issuer":                                self,
			"authorization_endpoint":                "https://login.example.net/authorize",
			"token_endpoint":                        "https://tokens.example.net/oauth2/token",
			"userinfo_endpoint":                     "https://userinfo.example.org/me",
			"revocation_endpoint":                   "https://revoke.example.org/revoke",
			"end_session_endpoint":                  "https://logout.example.org/logout",
			"jwks_uri":                              "https://keys.example.org/certs",
			"response_types_supported":              []string{"code"},
			"subject_types_supported":               []string{"public"},
			"id_token_signing_alg_values_supported": []string{"RS256"},
		})
	}))
	t.Cleanup(provider.Close)
	issuer, err := url.Parse(provider.URL)
	if err != nil {
		t.Fatal(err)
	}
	issuerOrigin := issuer.Scheme + "://" + issuer.Host

	in := start(t, sqliteDatabase(t), "", options{
		yaml:    fmt.Sprintf("auth:\n  type: oidc\n  oidc_issuer_url: %s\n  oidc_client_id: %s\n", provider.URL, clientID),
		idpDown: true,
	})
	connectSrc := func(path string) string {
		t.Helper()
		r := do(t, http.MethodGet, in.URL+path, "", nil)
		if r.status != http.StatusOK || !bytes.Contains(r.body, []byte("index-t.js")) {
			t.Fatalf("GET %s: %d %s", path, r.status, r.body)
		}
		for d := range strings.SplitSeq(r.header.Get("Content-Security-Policy"), ";") {
			if v, ok := strings.CutPrefix(strings.TrimSpace(d), "connect-src "); ok {
				return v
			}
		}
		t.Fatalf("GET %s: no connect-src in %q", path, r.header.Get("Content-Security-Policy"))
		return ""
	}

	// The provider cannot be reached: the UI is served, and the page may
	// reach the issuer, for the discovery document, and nothing else.
	if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/me", "", nil); r.status != http.StatusServiceUnavailable {
		t.Fatalf("auth/me before the provider is reached: %d %s", r.status, r.body)
	}
	for _, path := range []string{"/", "/login"} {
		if got := connectSrc(path); got != "'self' "+issuerOrigin {
			t.Errorf("GET %s while the provider is down: connect-src %q", path, got)
		}
	}

	up.Store(true)
	want := "'self' " + issuerOrigin + " https://tokens.example.net"
	deadline := time.Now().Add(20 * time.Second)
	for connectSrc("/") != want {
		if time.Now().After(deadline) {
			t.Fatalf("connect-src is %q after the provider came back, want %q\nlogs:\n%s", connectSrc("/"), want, in.logs)
		}
		time.Sleep(20 * time.Millisecond)
	}
	for _, path := range []string{"/login", "/auth/callback", "/projects"} {
		if got := connectSrc(path); got != want {
			t.Errorf("GET %s: connect-src %q, want %q", path, got, want)
		}
	}
	if strings.Contains(in.logs.String(), "token_endpoint is not an http or https URL") {
		t.Errorf("a warning about the token endpoint:\n%s", in.logs)
	}
}

func TestRunBodyLimit(t *testing.T) {
	d := sqliteDatabase(t)
	in := start(t, d, "", options{yaml: "auth:\n  type: dummy\nlimits:\n  request_body_bytes: 1024\n"})
	r := do(t, http.MethodGet, in.URL+"/api/v1/health", "", strings.NewReader(strings.Repeat("x", 1025)))
	if r.status != http.StatusRequestEntityTooLarge || r.errorCode(t) != "body_too_large" {
		t.Errorf("a body over limits.request_body_bytes: %d %s", r.status, r.body)
	}
	if r := do(t, http.MethodGet, in.URL+"/api/v1/health", "", strings.NewReader(strings.Repeat("x", 1024))); r.status != http.StatusOK {
		t.Errorf("a body at limits.request_body_bytes: %d %s", r.status, r.body)
	}
}

// TestRunDummy checks acceptance criterion Config of
// https://github.com/nebari-dev/nebi/issues/744: auth.type dummy starts
// the server with a warning, a request carries a JWT whose user claim is
// the caller, and an admin is a member of a group of
// auth.oidc_admin_groups, whose default is admin.
func TestRunDummy(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		// Only the database and auth.type are set: everything else has
		// its default.
		in := start(t, d, "", options{env: map[string]string{"NEBI_AUTH_TYPE": "dummy"}})
		if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/me", "", nil); r.status != http.StatusUnauthorized || r.errorCode(t) != "unauthorized" {
			t.Errorf("auth/me without a token: %d %s", r.status, r.body)
		}
		alice := servertest.DummyToken("alice")
		me := do(t, http.MethodGet, in.URL+"/api/v1/auth/me", alice, nil)
		if mej := me.json(t); me.status != http.StatusOK || mej["username"] != "alice" || mej["admin"] != false {
			t.Errorf("auth/me of alice: %d %s", me.status, me.body)
		}
		if r := do(t, http.MethodGet, in.URL+"/api/v1/admin/audit-log", alice, nil); r.status != http.StatusForbidden {
			t.Errorf("audit log of alice, in no admin group: %d %s", r.status, r.body)
		}
		bob := servertest.DummyToken("bob", "admin")
		if r := do(t, http.MethodGet, in.URL+"/api/v1/admin/audit-log", bob, nil); r.status != http.StatusOK {
			t.Errorf("audit log of bob, in the admin group: %d %s", r.status, r.body)
		}
		if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/config", "", nil); r.status != http.StatusOK || strings.TrimSpace(string(r.body)) != `{"type":"dummy"}` {
			t.Errorf("auth/config: %d %s", r.status, r.body)
		}
		if !strings.Contains(in.logs.String(), "auth.type is dummy") {
			t.Errorf("no warning that the server believes any token; logs:\n%s", in.logs)
		}
	})
	// The warning is the only sign of a dummy server, so no log.level
	// hides it (assumption 13).
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		for _, o := range []options{
			{yaml: "auth:\n  type: dummy\nlog:\n  level: error\n"},
			{yaml: "auth:\n  type: dummy\nlog:\n  level: error\n  format: json\n"},
			{env: map[string]string{"NEBI_AUTH_TYPE": "dummy", "NEBI_LOG_LEVEL": "error"}},
		} {
			in := start(t, d, "", o)
			if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/config", "", nil); strings.TrimSpace(string(r.body)) != `{"type":"dummy"}` {
				t.Errorf("auth/config with %+v: %d %s", o, r.status, r.body)
			}
			logs := in.logs.String()
			if !strings.Contains(logs, "auth.type is dummy: tokens are not verified") {
				t.Errorf("no warning that the server believes any token at log.level error, %+v; logs:\n%s", o, logs)
			}
			// Nothing else gets through at that level.
			if strings.Contains(logs, "starting nebi-server") {
				t.Errorf("log.level error, %+v, lets an info line through; logs:\n%s", o, logs)
			}
		}
	})
}

// TestRunReadsNoRetiredKey starts a server whose configuration file still
// sets the keys of the old server, which the reworked server does not read
// (Breaking changes of https://github.com/nebari-dev/nebi/issues/737).
func TestRunReadsNoRetiredKey(t *testing.T) {
	d := sqliteDatabase(t)
	retired := `
server:
  mode: production
  allowed_origins: "https://hub.example.com"
auth:
  type: dummy
worker:
  max_parallel_jobs: 0
storage:
  projects_dir: /does/not/exist
pixi_path: /does/not/exist/pixi
package_manager:
  pixi_path: /does/not/exist/pixi
encryption_key: short
registries:
  seed_default: true
  entries:
    - name: dup
    - name: dup
      default: true
    - url: ""
      default: true
limits:
  manifest_bytes: -1
  lock_bytes: -1
  active_jobs_per_user: -1
  job_timeout_seconds: -1
  job_cpu_seconds: -1
`
	in := start(t, d, "", options{yaml: retired, env: map[string]string{
		"NEBI_WORKER_MAX_PARALLEL_JOBS": "0",
		"NEBI_ENCRYPTION_KEY":           "x",
		"NEBI_SERVER_MODE":              "test",
		"NEBI_LIMITS_JOB_LOG_BYTES":     "-1",
	}})
	if r := do(t, http.MethodGet, in.URL+"/api/v1/health", "", nil); r.status != http.StatusOK {
		t.Errorf("health: %d %s", r.status, r.body)
	}
}

func TestRunEnvironmentAndFlagsOverrideTheFile(t *testing.T) {
	d := sqliteDatabase(t)
	// The file asks for OIDC with no issuer, which does not start, and
	// for a port the flag overrides.
	path := configFile(t, d, "server:\n  host: 192.0.2.1\n  port: 1\nauth:\n  type: oidc\n")
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	logs := &syncBuffer{}
	done := make(chan error, 1)
	go func() {
		done <- server.Run(ctx, server.Config{
			Host:       "127.0.0.1",
			Port:       port,
			ConfigFile: path,
			LookupEnv:  lookupIn(map[string]string{"NEBI_AUTH_TYPE": "dummy"}),
			LogOutput:  logs,
		})
	}()
	url := fmt.Sprintf("http://127.0.0.1:%d/api/v1/health", port)
	deadline := time.Now().Add(15 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			break
		}
		select {
		case err := <-done:
			t.Fatalf("Run: %v\nlogs:\n%s", err, logs)
		case <-time.After(20 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("no answer on --host and --port\nlogs:\n%s", logs)
		}
	}
	cancel()
	if err := <-done; err != nil {
		t.Errorf("Run: %v", err)
	}
}

func TestRunRefusesTheOldServersDatabase(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		for _, table := range []string{"jobs", "casbin_rule"} {
			t.Run(table, func(t *testing.T) {
				if d.Options.Driver == core.DriverPostgres {
					// Each driver run has one database: drop what the
					// previous subtest made.
					db := d.Open(t)
					for _, tb := range []string{"jobs", "casbin_rule", "projects"} {
						if err := db.Exec("DROP TABLE IF EXISTS " + tb).Error; err != nil {
							t.Fatal(err)
						}
					}
				} else {
					d.Options.DSN = filepath.Join(t.TempDir(), "old.db")
				}
				db := d.Open(t)
				// The old server's projects table, with a NOT NULL column
				// the reworked server does not write, and its own table.
				for _, stmt := range []string{
					"CREATE TABLE projects (id text PRIMARY KEY, name text NOT NULL, status text NOT NULL)",
					"CREATE TABLE " + table + " (id text PRIMARY KEY)",
				} {
					if err := db.Exec(stmt).Error; err != nil {
						t.Fatal(err)
					}
				}
				before := tables(t, db)

				err := refuse(t, server.Config{
					ConfigFile: configFile(t, d, "auth:\n  type: dummy\n"),
					LookupEnv:  lookupIn(nil),
					Listener:   mustListen(t),
					LogOutput:  io.Discard,
				})
				if !errors.Is(err, core.ErrOldServerDatabase) || !strings.Contains(err.Error(), "use a new, empty database") {
					t.Fatalf("Run on the old server's database: %v", err)
				}
				if after := tables(t, db); strings.Join(after, ",") != strings.Join(before, ",") {
					t.Errorf("Run changed the tables from %v to %v", before, after)
				}
				var cols int64
				if err := db.Raw(columnCountQuery(d), "projects").Scan(&cols).Error; err != nil || cols != 3 {
					t.Errorf("the old projects table has %d columns (%v), want 3", cols, err)
				}
			})
		}
	})
}

func columnCountQuery(d coretest.Database) string {
	if d.Options.Driver == core.DriverPostgres {
		return "SELECT count(*) FROM information_schema.columns WHERE table_schema = current_schema() AND table_name = ?"
	}
	return "SELECT count(*) FROM pragma_table_info(?)"
}

func tables(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	names, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(names)
	return names
}

// dbLock is a lock a request waits on until it is released: on SQLite
// the write lock, which makes every write wait, on Postgres a lock on a
// table, which makes every read and write of it wait.
type dbLock struct {
	tx   *gorm.DB
	once sync.Once
}

func lockDatabase(t *testing.T, d coretest.Database, pgTable string) *dbLock {
	t.Helper()
	db := d.Open(t)
	// On SQLite, Begin is BEGIN IMMEDIATE (core.Open), which takes the
	// write lock.
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	if d.Options.Driver == core.DriverPostgres {
		if err := tx.Exec("LOCK TABLE " + pgTable + " IN ACCESS EXCLUSIVE MODE").Error; err != nil {
			t.Fatal(err)
		}
	}
	l := &dbLock{tx: tx}
	t.Cleanup(l.release)
	return l
}

func (l *dbLock) release() { l.once.Do(func() { l.tx.Rollback() }) }

// waitForWaiter returns once a request waits on the lock: on Postgres when
// the database says so, on SQLite, which cannot tell, after a while.
func waitForWaiter(t *testing.T, d coretest.Database) {
	t.Helper()
	if d.Options.Driver != core.DriverPostgres {
		time.Sleep(500 * time.Millisecond)
		return
	}
	db := d.Open(t)
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		var n int64
		if err := db.Raw("SELECT count(*) FROM pg_stat_activity WHERE datname = current_database() AND wait_event_type = 'Lock'").Scan(&n).Error; err != nil {
			t.Fatal(err)
		}
		if n > 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no request waits on the lock")
}

// firstPush is the body of POST /projects for a new project.
func firstPush(t *testing.T, name string) []byte {
	t.Helper()
	v := coretest.NewVersion(nil, coretest.Manifest(name, 0), coretest.Lock(0), "author", coretest.VersionTime(0))
	b, err := json.Marshal(map[string]any{
		"name": name,
		"version": map[string]any{
			"id":           v.ID,
			"content_hash": v.ContentHash,
			"author":       v.Author,
			"created_at":   v.CreatedAt,
			"manifest":     v.Manifest,
			"lock":         v.Lock,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// pushInBackground sends a first push, as the token's user or with no
// token, and returns where its response arrives. Its database work runs on
// the request's context, so on Postgres it stops waiting when that context
// is cancelled.
func pushInBackground(in *instance, token string, body []byte) <-chan response {
	answered := make(chan response, 1)
	go func() {
		r, err := tryDo(http.MethodPost, in.URL+"/api/v1/projects", token, bytes.NewReader(body))
		if err != nil {
			r = response{body: []byte(err.Error())}
		}
		answered <- r
	}()
	return answered
}

// TestRunLetsARunningRequestFinish stops a server while a request waits
// on the database: the request is not cancelled and is answered, and then
// Run returns nil. A new connection is refused once the server stops.
func TestRunLetsARunningRequestFinish(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		in := start(t, d, "", options{yaml: "auth:\n  type: dummy\n"})
		// The user is made before the lock, so the push waits on it.
		token := servertest.DummyToken("carol")
		if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/me", token, nil); r.status != http.StatusOK {
			t.Fatalf("auth/me: %d %s", r.status, r.body)
		}
		lock := lockDatabase(t, d, "projects")
		answered := pushInBackground(in, token, firstPush(t, "carol"))
		waitForWaiter(t, d)

		in.stop()
		// The listener closes at once, while the request still runs.
		deadline := time.Now().Add(5 * time.Second)
		for {
			resp, err := http.Get(in.URL + "/api/v1/health")
			if err != nil {
				break
			}
			_ = resp.Body.Close()
			if time.Now().After(deadline) {
				t.Fatal("the server still takes new requests after it was stopped")
			}
			time.Sleep(10 * time.Millisecond)
		}
		// A request whose context the stop cancelled would be answered now.
		select {
		case err := <-in.done:
			t.Fatalf("Run returned while a request was running: %v", err)
		case r := <-answered:
			t.Fatalf("the request was answered while the database was locked: %d %s", r.status, r.body)
		case <-time.After(300 * time.Millisecond):
		}

		lock.release()
		r := <-answered
		if r.status != http.StatusCreated || r.json(t)["name"] != "carol" {
			t.Errorf("the running request: %d %s", r.status, r.body)
		}
		if err := in.waitStopped(t, 10*time.Second); err != nil {
			t.Errorf("Run: %v\nlogs:\n%s", err, in.logs)
		}
	})
}

// TestRunStopsWithinTheTimeLimit stops a server while a request hangs:
// Run returns an error once the time limit passes, without waiting for it,
// and the request's context is cancelled, so on Postgres it stops waiting
// on the database while the lock is still held.
func TestRunStopsWithinTheTimeLimit(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		const limit = 300 * time.Millisecond
		idp := newIdP(t)
		in := start(t, d, "", options{yaml: oidcYAML(idp), shutdownTimeout: limit})
		// dave signs in, so his next request only looks him up, on its
		// own context. On Postgres that lookup waits on the lock on the
		// users table before the body is read: an http.Server cancels a
		// request's context when it closes the connection only once the
		// body has been read, so Run has to cancel this one itself.
		token := idp.Token(identity("dave"))
		if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/me", token, nil); r.status != http.StatusOK {
			t.Fatalf("auth/me: %d %s", r.status, r.body)
		}
		lock := lockDatabase(t, d, "users")
		answered := pushInBackground(in, token, firstPush(t, "dave"))
		waitForWaiter(t, d)

		stopped := time.Now()
		in.stop()
		err := in.waitStopped(t, limit+5*time.Second)
		if err == nil || !strings.Contains(err.Error(), "requests were still running") {
			t.Errorf("Run with a request past the time limit: %v", err)
		}
		if took := time.Since(stopped); took < limit {
			t.Errorf("Run returned after %s, before the time limit of %s", took, limit)
		}
		// The handler returns, and logs the request, once its context is
		// cancelled. Uncancelled it would wait for the lock. SQLite's
		// driver does not stop a wait for a lock when the context is
		// cancelled (it waits up to its busy timeout of 10 seconds), so
		// only Postgres can show it.
		if d.Options.Driver == core.DriverPostgres {
			deadline := time.Now().Add(3 * time.Second)
			for !strings.Contains(in.logs.String(), "path=/api/v1/projects") {
				if time.Now().After(deadline) {
					t.Fatalf("the request still runs after the time limit\nlogs:\n%s", in.logs)
				}
				time.Sleep(10 * time.Millisecond)
			}
		}
		lock.release()
		<-answered
	})
}

// The read header timeout and the time a request has to be answered
// after the read timeout are shortened, so the tests can see them pass.
const (
	testReadHeaderTimeout = 2 * time.Second
	testWriteTimeoutGrace = 2 * time.Second
)

func TestMain(m *testing.M) {
	server.ShortenHTTPTimeouts(testReadHeaderTimeout, testWriteTimeoutGrace)
	os.Exit(m.Run())
}

// rawRequest writes raw to a new connection to the server and returns how
// long it took the server to answer or close the connection. It fails the
// test when that takes 10 seconds.
func rawRequest(t *testing.T, in *instance, raw string) time.Duration {
	t.Helper()
	conn, err := net.Dial("tcp", strings.TrimPrefix(in.URL, "http://"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = conn.Close() }()
	sent := time.Now()
	if _, err := io.WriteString(conn, raw); err != nil {
		t.Fatal(err)
	}
	_ = conn.SetReadDeadline(sent.Add(10 * time.Second))
	_, err = conn.Read(make([]byte, 1))
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		t.Fatalf("the server neither answered nor closed the connection within 10s")
	}
	return time.Since(sent)
}

// TestRunReadHeaderTimeout sends a request whose headers never end: the
// server closes the connection once the read header timeout passes, well
// before the read timeout of 30 seconds.
func TestRunReadHeaderTimeout(t *testing.T) {
	t.Parallel()
	in := start(t, sqliteDatabase(t), "", options{yaml: "auth:\n  type: dummy\n"})
	took := rawRequest(t, in, "GET /api/v1/health HTTP/1.1\r\nHost: nebi\r\n")
	if took < testReadHeaderTimeout {
		t.Errorf("the server closed the connection after %s, before the read header timeout of %s", took, testReadHeaderTimeout)
	}
}

// TestRunReadTimeout sends a body that never ends: the server stops
// reading it once server.read_timeout_seconds passes.
func TestRunReadTimeout(t *testing.T) {
	t.Parallel()
	in := start(t, sqliteDatabase(t), "", options{yaml: "auth:\n  type: dummy\nserver:\n  read_timeout_seconds: 1\n"})
	took := rawRequest(t, in, "POST /api/v1/projects HTTP/1.1\r\nHost: nebi\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{")
	if took < time.Second {
		t.Errorf("the server answered after %s, before the read timeout of 1s", took)
	}
}

// TestRunWriteTimeout holds a request past the read timeout and the time
// a request then has to be answered: its answer is not sent, and the
// connection is closed.
func TestRunWriteTimeout(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		in := start(t, d, "", options{yaml: "auth:\n  type: dummy\nserver:\n  read_timeout_seconds: 1\n"})
		// The user is made before the lock, so the push waits on it.
		token := servertest.DummyToken("frank")
		if r := do(t, http.MethodGet, in.URL+"/api/v1/auth/me", token, nil); r.status != http.StatusOK {
			t.Fatalf("auth/me: %d %s", r.status, r.body)
		}
		lock := lockDatabase(t, d, "projects")
		sent := time.Now()
		answered := pushInBackground(in, token, firstPush(t, "frank"))
		waitForWaiter(t, d)
		time.Sleep(time.Until(sent.Add(time.Second + testWriteTimeoutGrace + time.Second)))
		lock.release()
		if r := <-answered; r.status != 0 {
			t.Errorf("the request was answered after its write timeout: %d %s", r.status, r.body)
		}
	})
}

// TestRunFetchesSigningKeysWhileStopping stops a server while a request
// waits for the identity provider's signing keys: the fetch is not
// cancelled by the signal, and the request is answered.
func TestRunFetchesSigningKeysWhileStopping(t *testing.T) {
	t.Parallel()
	idp := newIdP(t)
	var doc map[string]any
	if err := json.Unmarshal(do(t, http.MethodGet, idp.URL+"/.well-known/openid-configuration", "", nil).body, &doc); err != nil {
		t.Fatal(err)
	}
	keysURL, _ := doc["jwks_uri"].(string)

	// The server discovers the provider through a proxy that holds the
	// first fetch of the keys until gate is closed.
	requested := make(chan struct{}, 1)
	gate := make(chan struct{})
	var openGate sync.Once
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			proxied := maps.Clone(doc)
			proxied["jwks_uri"] = "http://" + r.Host + "/keys"
			_ = json.NewEncoder(w).Encode(proxied)
		case "/keys":
			select {
			case requested <- struct{}{}:
			default:
			}
			select {
			case <-gate:
			case <-r.Context().Done():
				return
			}
			resp, err := http.Get(keysURL)
			if err != nil {
				http.Error(w, err.Error(), http.StatusBadGateway)
				return
			}
			defer func() { _ = resp.Body.Close() }()
			w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
			_, _ = io.Copy(w, resp.Body)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(proxy.Close)
	t.Cleanup(func() { openGate.Do(func() { close(gate) }) })

	in := start(t, sqliteDatabase(t), "", options{yaml: oidcYAML(idp) + "  oidc_discovery_url: " + proxy.URL + "\n"})
	answered := make(chan response, 1)
	go func() {
		r, err := tryDo(http.MethodGet, in.URL+"/api/v1/auth/me", idp.Token(identity("erin")), nil)
		if err != nil {
			r = response{body: []byte(err.Error())}
		}
		answered <- r
	}()
	select {
	case <-requested:
	case <-time.After(10 * time.Second):
		t.Fatal("the server did not fetch the signing keys")
	}

	in.stop()
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(in.logs.String(), "stopping: no new requests") {
		if time.Now().After(deadline) {
			t.Fatalf("the server did not start stopping\nlogs:\n%s", in.logs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // for a fetch cancelled by the signal to fail
	openGate.Do(func() { close(gate) })

	if r := <-answered; r.status != http.StatusOK || r.json(t)["username"] != "erin" {
		t.Errorf("the request waiting for the keys: %d %s", r.status, r.body)
	}
	if err := in.waitStopped(t, 10*time.Second); err != nil {
		t.Errorf("Run: %v", err)
	}
}

func TestRunRefusesAnInvalidConfiguration(t *testing.T) {
	cases := []struct {
		name string
		yaml string
		env  map[string]string
		want string
	}{
		{"unknown auth type", "auth:\n  type: basic\n", nil, `auth.type (NEBI_AUTH_TYPE) is "basic"`},
		{"auth type none, which dummy replaced", "auth:\n  type: none\n", nil, `auth.type (NEBI_AUTH_TYPE) is "none": it must be "oidc" or "dummy"`},
		{"auth type none from the environment", "", map[string]string{"NEBI_AUTH_TYPE": "none"}, `auth.type (NEBI_AUTH_TYPE) is "none": it must be "oidc" or "dummy"`},
		{"oidc without an issuer", "auth:\n  type: oidc\n  oidc_client_id: nebi\n", nil, "auth.oidc_issuer_url (NEBI_AUTH_OIDC_ISSUER_URL) must be set"},
		{"oidc by default without an issuer", "", nil, "auth.oidc_issuer_url (NEBI_AUTH_OIDC_ISSUER_URL) must be set"},
		{"oidc without a client ID", "auth:\n  oidc_issuer_url: https://idp.example.com\n", nil, "auth.oidc_client_id (NEBI_AUTH_OIDC_CLIENT_ID) must be set"},
		{"an issuer that is not a URL", "auth:\n  oidc_issuer_url: idp.example.com\n  oidc_client_id: nebi\n", nil, "auth.oidc_issuer_url (NEBI_AUTH_OIDC_ISSUER_URL) is \"idp.example.com\": it must be an http or https URL"},
		{"a discovery URL that is not a URL", "auth:\n  oidc_issuer_url: https://idp.example.com\n  oidc_client_id: nebi\n  oidc_discovery_url: ftp://idp\n", nil, "auth.oidc_discovery_url"},
		{"port zero", "auth:\n  type: dummy\nserver:\n  port: 0\n", nil, "server.port (NEBI_SERVER_PORT) is 0"},
		{"port too high", "auth:\n  type: dummy\n", map[string]string{"NEBI_SERVER_PORT": "70000"}, "server.port (NEBI_SERVER_PORT) is 70000"},
		{"port not a number", "auth:\n  type: dummy\n", map[string]string{"NEBI_SERVER_PORT": "http"}, "server.port"},
		{"negative read timeout", "auth:\n  type: dummy\nserver:\n  read_timeout_seconds: -1\n", nil, "server.read_timeout_seconds"},
		{"base path that is not a path", "auth:\n  type: dummy\nserver:\n  base_path: /a b\n", nil, `server.base_path (NEBI_SERVER_BASE_PATH) is not valid: the base path "/a b" is not a plain path`},
		{"unknown database driver", "auth:\n  type: dummy\n", map[string]string{"NEBI_DATABASE_DRIVER": "mysql"}, `database.driver (NEBI_DATABASE_DRIVER) is "mysql"`},
		{"negative pool size", "auth:\n  type: dummy\n", map[string]string{"NEBI_DATABASE_MAX_OPEN_CONNS": "-1"}, "database.max_open_conns"},
		{"SQLite DSN with a query", "auth:\n  type: dummy\n", map[string]string{"NEBI_DATABASE_DSN": "nebi.db?_pragma=foreign_keys(1)"}, "no query string"},
		{"unknown log level", "auth:\n  type: dummy\nlog:\n  level: loud\n", nil, `log.level (NEBI_LOG_LEVEL) is "loud"`},
		{"unknown log format", "auth:\n  type: dummy\nlog:\n  format: xml\n", nil, `log.format (NEBI_LOG_FORMAT) is "xml"`},
		{"body limit zero", "auth:\n  type: dummy\nlimits:\n  request_body_bytes: 0\n", nil, "limits.request_body_bytes (NEBI_LIMITS_REQUEST_BODY_BYTES) is 0"},
		{"configuration file that is not YAML", "auth: [type: dummy\n", nil, "reading the configuration file"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			d := sqliteDatabase(t)
			path := configFile(t, d, c.yaml)
			ln := mustListen(t)
			err := refuse(t, server.Config{
				ConfigFile: path,
				LookupEnv:  lookupIn(c.env),
				Listener:   ln,
				LogOutput:  io.Discard,
			})
			if !strings.Contains(err.Error(), c.want) {
				t.Errorf("Run: %v; want an error with %q", err, c.want)
			}
			// Nothing is created before a refusal that needs no database.
			assertNoDatabase(t, d)
			// The listener given to Run is closed.
			if _, err := net.Dial("tcp", ln.Addr().String()); err == nil {
				t.Error("the listener is still open")
			}
		})
	}

	t.Run("missing configuration file", func(t *testing.T) {
		t.Parallel()
		err := refuse(t, server.Config{
			ConfigFile: filepath.Join(t.TempDir(), "missing.yaml"),
			LookupEnv:  lookupIn(nil),
			LogOutput:  io.Discard,
		})
		if !strings.Contains(err.Error(), "missing.yaml") {
			t.Errorf("Run: %v", err)
		}
	})

	t.Run("port in use", func(t *testing.T) {
		t.Parallel()
		ln := mustListen(t)
		d := sqliteDatabase(t)
		err := refuse(t, server.Config{
			Host:       "127.0.0.1",
			Port:       ln.Addr().(*net.TCPAddr).Port,
			ConfigFile: configFile(t, d, "auth:\n  type: dummy\n"),
			LookupEnv:  lookupIn(nil),
			LogOutput:  io.Discard,
		})
		if !strings.Contains(err.Error(), "listening on 127.0.0.1:") {
			t.Errorf("Run: %v", err)
		}
		assertNoDatabase(t, d)
	})

	t.Run("SQLite database in a missing directory", func(t *testing.T) {
		t.Parallel()
		dir := filepath.Join(t.TempDir(), "missing")
		d := coretest.Database{Options: core.DatabaseOptions{
			Driver: core.DriverSQLite,
			DSN:    filepath.Join(dir, "nebi.db"),
		}}
		err := refuse(t, server.Config{
			ConfigFile: configFile(t, d, "auth:\n  type: dummy\n"),
			LookupEnv:  lookupIn(nil),
			Listener:   mustListen(t),
			LogOutput:  io.Discard,
		})
		want := fmt.Sprintf("database.dsn (NEBI_DATABASE_DSN) is %q: the directory %q does not exist", d.Options.DSN, dir)
		if !strings.Contains(err.Error(), want) {
			t.Errorf("Run: %v; want an error with %q", err, want)
		}
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Run created the directory: %v", err)
		}
	})

	t.Run("unreachable database", func(t *testing.T) {
		t.Parallel()
		ln := mustListen(t)
		addr := ln.Addr().String()
		_ = ln.Close()
		d := coretest.Database{Options: core.DatabaseOptions{
			Driver: core.DriverPostgres,
			DSN:    "postgres://nebi:nebi@" + addr + "/nebi?sslmode=disable&connect_timeout=5",
		}}
		err := refuse(t, server.Config{
			ConfigFile: configFile(t, d, "auth:\n  type: dummy\n"),
			LookupEnv:  lookupIn(nil),
			Listener:   mustListen(t),
			LogOutput:  io.Discard,
		})
		if !strings.Contains(err.Error(), "opening the database (database.driver postgres)") {
			t.Errorf("Run: %v", err)
		}
	})
}

// assertNoDatabase fails the test when the SQLite database of d exists.
func assertNoDatabase(t *testing.T, d coretest.Database) {
	t.Helper()
	if _, err := os.Stat(d.Options.DSN); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Run created the database %s before it refused to start (%v)", d.Options.DSN, err)
	}
}

// refuse runs a server that must refuse to start, and returns its error.
// It fails the test when Run returns no error, or has not returned within
// 30 seconds: Run is then serving, and is stopped.
func refuse(t *testing.T, cfg server.Config) error {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	err := server.Run(ctx, cfg)
	if ctx.Err() != nil {
		t.Fatalf("Run did not refuse to start within 30s (it returned %v)", err)
	}
	if err == nil {
		t.Fatal("Run returned no error")
	}
	return err
}

func sqliteDatabase(t *testing.T) coretest.Database {
	return coretest.Database{Options: core.DatabaseOptions{
		Driver: core.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "nebi-server.db"),
	}}
}

func mustListen(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return ln
}

// syncBuffer is a buffer safe for concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
