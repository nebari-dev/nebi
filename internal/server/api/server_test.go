package api_test

import (
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

func TestNewRefuses(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		enabled, _ := d.Service(t, core.Options{})
		disabled, _ := d.Service(t, core.Options{AuthDisabled: true})
		oidc := api.AuthOptions{IssuerURL: "https://idp.example.com", ClientID: "nebi"}
		tests := map[string]api.Options{
			"no core":                    {Auth: oidc},
			"oidc without an issuer":     {Core: enabled, Auth: api.AuthOptions{ClientID: "nebi"}},
			"oidc without a client ID":   {Core: enabled, Auth: api.AuthOptions{IssuerURL: "https://idp.example.com"}},
			"oidc over a core with none": {Core: disabled, Auth: oidc},
			"none over a core with oidc": {Core: enabled, Auth: api.AuthOptions{Type: api.AuthNone}},
			"an unknown type":            {Core: enabled, Auth: api.AuthOptions{Type: "basic", IssuerURL: "x", ClientID: "y"}},
			"a base path with a query":   {Core: enabled, Auth: oidc, BasePath: "/nebi?x=1"},
			"a base path with a pattern": {Core: enabled, Auth: oidc, BasePath: "/{x}"},
			"a negative body limit":      {Core: enabled, Auth: oidc, BodyLimit: -1},
		}
		for name, opts := range tests {
			opts.Logger = slog.New(slog.DiscardHandler)
			if _, err := api.New(opts); err == nil {
				t.Errorf("%s: New succeeded", name)
			}
		}
		// The type defaults to oidc.
		if _, err := api.New(api.Options{Core: enabled, Auth: oidc, Logger: slog.New(slog.DiscardHandler)}); err != nil {
			t.Errorf("oidc by default: %v", err)
		}
	})
}

// TestBasePaths checks that New takes a base path a request can reach
// and refuses any other with an error, never a panic of http.ServeMux.
func TestBasePaths(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, _ := d.Service(t, core.Options{})
		// newServer calls New, turning a panic into a test failure.
		newServer := func(basePath string) (srv *api.Server, err error) {
			defer func() {
				if v := recover(); v != nil {
					t.Errorf("New with base path %q panicked: %v", basePath, v)
					err = fmt.Errorf("panic: %v", v)
				}
			}()
			return api.New(api.Options{
				Core:     svc,
				Auth:     api.AuthOptions{IssuerURL: "https://idp.example.com", ClientID: "nebi"},
				BasePath: basePath,
				Logger:   slog.New(slog.DiscardHandler),
			})
		}
		get := func(srv *api.Server, path string) int {
			rec := httptest.NewRecorder()
			srv.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
			return rec.Code
		}

		// Each of these is served under the path it maps to.
		for basePath, served := range map[string]string{
			"":              "",
			"/":             "",
			"nebi":          "/nebi",
			"/nebi/":        "/nebi",
			" /nebi ":       "/nebi",
			"/team/nebi":    "/team/nebi",
			"/a.b/c-d/e_f~": "/a.b/c-d/e_f~",
			"/...":          "/...",
			"//nebi//":      "/nebi",
		} {
			srv, err := newServer(basePath)
			if err != nil {
				t.Errorf("base path %q: %v", basePath, err)
				continue
			}
			if code := get(srv, served+"/api/v1/auth/config"); code != http.StatusOK {
				t.Errorf("base path %q: GET %s/api/v1/auth/config: %d", basePath, served, code)
			}
		}

		for _, basePath := range []string{
			"/a/../b", "/a/./b", "/..", "/.", "../a", "/a//b",
			"/{x}", "/a{", "/a}", "/{$}", "/a b", "/a\tb", "/nebi?x=1", "/a#b",
			"/a%2Fb", "/a%zz", "/a$b", "/a:b", "/a@b", "/a;b", "/a\\b", "/caf\u00e9",
		} {
			if _, err := newServer(basePath); err == nil {
				t.Errorf("base path %q: New succeeded", basePath)
			}
		}

		// No character makes New panic, alone or inside a segment: it
		// either serves the base path or refuses it.
		for c := rune(0); c < 0x80; c++ {
			for _, basePath := range []string{"/" + string(c), "/a" + string(c) + "b", "/a/" + string(c) + "/b"} {
				srv, err := newServer(basePath)
				if err != nil {
					continue
				}
				served := strings.Trim(strings.TrimSpace(basePath), "/")
				if served != "" {
					served = "/" + served
				}
				if code := get(srv, served+"/api/v1/auth/config"); code != http.StatusOK {
					t.Errorf("base path %q is taken and not served: %d", basePath, code)
				}
			}
		}
	})
}

func TestUnknownPathAndWrongMethod(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{BasePath: "/team/nebi/"})
		if !strings.HasSuffix(srv.BaseURL, "/team/nebi/api/v1") {
			t.Fatalf("BaseURL = %q", srv.BaseURL)
		}
		// Not routes, with and without a token: a 404, never a 401.
		token := srv.Token("alice")
		for _, url := range []string{
			srv.URL + "/",
			srv.URL + "/api/v1/auth/config", // outside the base path
			srv.URL + "/team/nebi",
			srv.BaseURL,
			srv.BaseURL + "/",
			srv.BaseURL + "/nope",
			srv.BaseURL + "/auth/config/more",
			srv.BaseURL + "/projects/x/y",
		} {
			for _, tok := range []string{"", token} {
				r := send(t, srv, newRequest(t, http.MethodGet, url, tok, nil))
				wantError(t, "GET "+url, r, http.StatusNotFound, apigen.ErrorCodeNotFound)
			}
		}
		// Routes that do not take the method: a 405 with Allow, before any
		// authentication.
		for _, tt := range []struct{ method, path, allow string }{
			{http.MethodPost, "/auth/config", "GET, HEAD"},
			{http.MethodDelete, "/auth/me", "GET, HEAD"},
			{http.MethodPut, "/projects/0b6e5d8a-0f5c-4c55-8d0e-3c6f7e2a9b10", "DELETE, GET, HEAD"},
			{http.MethodPatch, "/admin/audit-log", "GET, HEAD"},
		} {
			r := call(t, srv, tt.method, tt.path, "")
			wantError(t, tt.method+" "+tt.path, r, http.StatusMethodNotAllowed, apigen.ErrorCodeMethodNotAllowed)
			if got := r.header.Get("Allow"); got != tt.allow {
				t.Errorf("%s %s: Allow = %q, want %q", tt.method, tt.path, got, tt.allow)
			}
		}
		// The routes are under the base path.
		if r := call(t, srv, http.MethodGet, "/auth/config", ""); r.status == http.StatusNotFound {
			t.Errorf("GET /auth/config under the base path: %d", r.status)
		}
	})
}

// TestNotBuiltOperationsAnswer501 walks the spec: exactly the operations
// notBuilt lists answer 501 not_implemented, after authenticating like any
// other route, and every other operation answers something else.
func TestNotBuiltOperationsAnswer501(t *testing.T) {
	notBuilt := api.NotBuiltOperations()
	t.Logf("not built: %v", notBuilt)
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
		token := srv.Token("root", "admins")
		seen := map[string]bool{}
		for _, op := range specOps(t) {
			seen[goName(op.id)] = true
			path := concretePath(op.path)
			if len(op.query) > 0 {
				path += "?" + strings.Join(op.query, "&")
			}
			// An operation that takes a body gets one that decodes, so the
			// request reaches the handler.
			do := func(token string) result {
				if !op.body {
					return call(t, srv, op.method, path, token)
				}
				req := newRequest(t, op.method, srv.BaseURL+path, token, strings.NewReader("{}"))
				req.Header.Set("Content-Type", "application/json")
				return send(t, srv, req)
			}
			r := do(token)
			if slices.Contains(notBuilt, goName(op.id)) {
				wantError(t, op.id, r, http.StatusNotImplemented, apigen.ErrorCodeNotImplemented)
			} else if r.status == http.StatusNotImplemented {
				t.Errorf("%s is built and answers 501", op.id)
			}
			anon := do("")
			switch {
			case op.public && anon.status == http.StatusUnauthorized:
				t.Errorf("%s is public and answers 401 without a token", op.id)
			case !op.public:
				wantError(t, op.id+" without a token", anon, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
			}
		}
		for _, name := range notBuilt {
			if !seen[name] {
				t.Errorf("notBuilt has %s, which is not an operation of the spec", name)
			}
		}
	})
}

// TestPublicOperations checks acceptance criterion "Public routes": on an
// oidc server, only health, version, openapi.yaml and auth/config answer
// without a token.
func TestPublicOperations(t *testing.T) {
	var public []string
	for _, op := range specOps(t) {
		if op.public {
			public = append(public, op.id)
		}
	}
	slices.Sort(public)
	want := []string{"getAuthConfig", "getHealth", "getOpenAPISpec", "getServerVersion"}
	if !slices.Equal(public, want) {
		t.Errorf("public operations = %v, want %v", public, want)
	}
}

// TestEveryErrorHasTheShape walks the routes and sends each the requests
// that are refused: no token, a bad token, a method it does not take, a
// path below it, and bad paging parameters. Every response with a status
// of 400 or more must have the error shape and a code from the spec.
func TestEveryErrorHasTheShape(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{BodyLimit: 64})
		user := srv.Token("bob")
		var errorsSeen int
		check := func(what string, r result) {
			if r.status >= http.StatusBadRequest {
				errorsSeen++
				errorOf(t, what, r)
			}
		}
		for _, op := range specOps(t) {
			path := concretePath(op.path)
			for _, tok := range []string{"", "not-a-token", user} {
				check(op.id+" token "+tok, call(t, srv, op.method, path, tok))
			}
			check(op.id+" PATCH", call(t, srv, http.MethodPatch, path, user))
			check(op.id+" below", call(t, srv, op.method, path+"/below", user))
			if op.paged {
				for _, q := range []string{"limit=abc", "limit=0", "limit=501", "limit=-1", "cursor=nope", "limit=1&limit=2"} {
					check(op.id+" "+q, call(t, srv, op.method, path+"?"+q, user))
				}
			}
			big := newRequest(t, op.method, srv.BaseURL+path, user, strings.NewReader(strings.Repeat("x", 65)))
			check(op.id+" big body", send(t, srv, big))
		}
		check("root", send(t, srv, newRequest(t, http.MethodGet, srv.URL+"/", "", nil)))
		if errorsSeen < 20 {
			t.Errorf("only %d error responses were checked", errorsSeen)
		}
	})
}

func TestBodyLimit(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{BodyLimit: 1024})
		// The limit comes before authentication and routing, and each
		// refusal has its request log line.
		for _, path := range []string{"/auth/me", "/auth/config", "/nope"} {
			req := newRequest(t, http.MethodPost, srv.BaseURL+path, "", strings.NewReader(strings.Repeat("x", 1025)))
			wantError(t, "POST "+path, send(t, srv, req), http.StatusRequestEntityTooLarge, apigen.ErrorCodeBodyTooLarge)
			var logged int
			for l := range strings.Lines(srv.Logs()) {
				var m map[string]any
				if err := json.Unmarshal([]byte(l), &m); err != nil {
					t.Fatal(err)
				}
				if m["msg"] == "request" && m["method"] == "POST" && m["path"] == "/api/v1"+path &&
					m["status"] == float64(http.StatusRequestEntityTooLarge) {
					logged++
				}
			}
			if logged != 1 {
				t.Errorf("POST %s: %d request log lines with status 413, want 1:\n%s", path, logged, srv.Logs())
			}
		}
		// A body within the limit is no refusal of its own.
		req := newRequest(t, http.MethodGet, srv.BaseURL+"/auth/config", "", strings.NewReader(strings.Repeat("x", 1024)))
		if r := send(t, srv, req); r.status == http.StatusRequestEntityTooLarge {
			t.Errorf("a body at the limit: %d", r.status)
		}
	})
}

// TestRequestLogLine checks the log line of a request through the whole
// server: the method, the path, the status, the duration and the user ID,
// and no token, query string or body.
func TestRequestLogLine(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		token := srv.Token("carol")
		req := newRequest(t, http.MethodGet, srv.BaseURL+"/admin/audit-log?limit=abc&cursor=query-secret", token,
			strings.NewReader("body-secret"))
		r := send(t, srv, req)
		var user core.User
		if err := srv.DB.Take(&user, "username = ?", "carol").Error; err != nil {
			t.Fatal(err)
		}
		var line map[string]any
		for l := range strings.Lines(srv.Logs()) {
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatal(err)
			}
			if m["msg"] == "request" && m["path"] == "/api/v1/admin/audit-log" {
				line = m
			}
		}
		if line == nil {
			t.Fatalf("no request line: %s", srv.Logs())
		}
		for key, want := range map[string]any{"method": "GET", "status": float64(r.status), "user_id": user.ID.String()} {
			if line[key] != want {
				t.Errorf("%s = %v, want %v", key, line[key], want)
			}
		}
		if _, ok := line["duration"]; !ok {
			t.Error("no duration")
		}
		for _, secret := range []string{token, "query-secret", "limit=abc", "body-secret"} {
			if strings.Contains(srv.Logs(), secret) {
				t.Errorf("the log holds %q", secret)
			}
		}
	})
}
