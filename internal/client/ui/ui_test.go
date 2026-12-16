package ui

import (
	"io/fs"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nebari-dev/nebi/internal/client/server"
)

var testAssets = fstest.MapFS{
	"index.html":          {Data: []byte("<!doctype html><html><head><title>Nebi</title></head><body></body></html>")},
	"assets/index-abc.js": {Data: []byte("console.log(1)")},
	"favicon.svg":         {Data: []byte("<svg/>")},
}

func get(t *testing.T, h http.Handler, target string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, target, nil))
	return rec
}

func TestServesAppWithLoopbackPolicy(t *testing.T) {
	h, err := New(Options{Assets: testAssets})
	if err != nil {
		t.Fatal(err)
	}

	for _, target := range []string{"/", "/projects/123"} { // SPA fallback
		rec := get(t, h, target)
		if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "<title>Nebi</title>") {
			t.Fatalf("GET %s = %d %q, want index.html", target, rec.Code, rec.Body)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("GET %s Cache-Control = %q, want no-store", target, got)
		}
		csp := rec.Header().Get("Content-Security-Policy")
		for _, d := range []string{"default-src 'self'", "frame-ancestors 'none'", "connect-src 'self'", "script-src 'self' 'nonce-"} {
			if !strings.Contains(csp, d) {
				t.Errorf("GET %s CSP %q lacks %q", target, csp, d)
			}
		}
		// The style nonce reaches the page for the UI's runtime styles.
		if !strings.Contains(rec.Body.String(), `<meta name="csp-style-nonce"`) {
			t.Errorf("GET %s did not inject the style nonce: %s", target, rec.Body)
		}
		for k, v := range map[string]string{
			"Referrer-Policy":        "no-referrer",
			"X-Content-Type-Options": "nosniff",
			"X-Frame-Options":        "DENY",
		} {
			if rec.Header().Get(k) != v {
				t.Errorf("GET %s %s = %q, want %q", target, k, rec.Header().Get(k), v)
			}
		}
		for k := range rec.Header() {
			if strings.HasPrefix(strings.ToLower(k), "access-control-") {
				t.Errorf("GET %s sends %s", target, k)
			}
		}
	}

	rec := get(t, h, "/assets/index-abc.js")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "public, max-age=31536000, immutable" {
		t.Fatalf("hashed asset = %d, Cache-Control %q", rec.Code, rec.Header().Get("Cache-Control"))
	}
	if ct := rec.Header().Get("Content-Type"); !strings.HasPrefix(ct, "application/javascript") {
		t.Errorf("hashed asset Content-Type = %q", ct)
	}

	// /api is the client API's, never the UI's: a 404 in its error format.
	rec = get(t, h, "/api/v1/whatever")
	if want := `{"error":{"code":"not_found","message":"no route /api/v1/whatever","details":{}}}` + "\n"; rec.Code != http.StatusNotFound || rec.Body.String() != want {
		t.Errorf("GET /api/v1/whatever from the UI = %d %q, want 404 %q", rec.Code, rec.Body, want)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/json; charset=utf-8" {
		t.Errorf("GET /api/v1/whatever Content-Type = %q", ct)
	}
}

// panicFS panics on every read, as a bug in serving would.
type panicFS struct{}

func (panicFS) Open(string) (fs.File, error) { panic("reading the assets") }

// A panic while serving is a 500 for that request, not the end of the
// process.
func TestRecoversFromPanic(t *testing.T) {
	h, err := New(Options{Assets: panicFS{}, Logger: slog.New(slog.DiscardHandler)})
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(t, h, "/"); rec.Code != http.StatusInternalServerError {
		t.Fatalf("GET / with assets that panic = %d, want 500", rec.Code)
	}
}

// With a guard, the UI handler swaps the sign-in URL's token for the
// session cookie.
func TestSignInThroughUI(t *testing.T) {
	session := server.NewSession()
	guard, err := server.NewGuard(session, "127.0.0.1:8460", server.Embedding{})
	if err != nil {
		t.Fatal(err)
	}
	h, err := New(Options{Assets: testAssets, Guard: guard})
	if err != nil {
		t.Fatal(err)
	}
	rec := get(t, h, "/?token="+session.Token())
	if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != "/" {
		t.Fatalf("sign-in URL = %d to %q", rec.Code, rec.Header().Get("Location"))
	}
	cookies := rec.Result().Cookies()
	if len(cookies) != 1 || cookies[0].Name != "nebi_session_8460" || !cookies[0].HttpOnly ||
		cookies[0].SameSite != http.SameSiteStrictMode {
		t.Fatalf("sign-in cookies = %+v", cookies)
	}
	if rec := get(t, h, "/"); rec.Code != http.StatusOK {
		t.Fatalf("GET / after sign-in = %d", rec.Code)
	}

	// Without a guard (the desktop window, in-process) a token in the URL
	// is ignored.
	plain, err := New(Options{Assets: testAssets})
	if err != nil {
		t.Fatal(err)
	}
	if rec := get(t, plain, "/?token="+session.Token()); rec.Code != http.StatusOK || len(rec.Result().Cookies()) != 0 {
		t.Fatalf("in-process UI with a token = %d, cookies %v", rec.Code, rec.Result().Cookies())
	}
}

// Framing follows the guard's allowed origins: none may frame the UI
// without embedding, and with it exactly the allowed origins may. The rest
// of the policy does not change.
func TestFramingHeaders(t *testing.T) {
	session := server.NewSession()
	off, err := server.NewGuard(session, "127.0.0.1:8460", server.Embedding{})
	if err != nil {
		t.Fatal(err)
	}
	on, err := server.NewGuard(session, "127.0.0.1:8460", server.Embedding{
		BasePath:       "/user/alice/nebi",
		AllowedOrigins: []string{"https://hub.example.com", "http://localhost:8888"},
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		guard          *server.Guard
		base           string
		frameAncestors string
		xFrameOptions  string
	}{
		{"desktop window", nil, "", "frame-ancestors 'none'", "DENY"},
		{"embedding off", off, "", "frame-ancestors 'none'", "DENY"},
		{"embedding on", on, "/user/alice/nebi", "frame-ancestors https://hub.example.com http://localhost:8888", "SAMEORIGIN"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h, err := New(Options{Assets: testAssets, Guard: tc.guard})
			if err != nil {
				t.Fatal(err)
			}
			for _, target := range []string{tc.base + "/", tc.base + "/projects/123", tc.base + "/assets/index-abc.js"} {
				rec := get(t, h, target)
				if rec.Code != http.StatusOK {
					t.Fatalf("GET %s = %d %s", target, rec.Code, rec.Body)
				}
				csp := rec.Header().Get("Content-Security-Policy")
				directives := strings.Split(csp, "; ")
				if !slices.Contains(directives, tc.frameAncestors) {
					t.Errorf("GET %s CSP %q, want %q", target, csp, tc.frameAncestors)
				}
				for _, d := range []string{"default-src 'self'", "connect-src 'self'", "base-uri 'none'", "form-action 'self'"} {
					if !slices.Contains(directives, d) {
						t.Errorf("GET %s CSP %q lacks %q", target, csp, d)
					}
				}
				if !strings.Contains(csp, "script-src 'self' 'nonce-") {
					t.Errorf("GET %s CSP %q has no script nonce", target, csp)
				}
				if got := rec.Header().Get("X-Frame-Options"); got != tc.xFrameOptions {
					t.Errorf("GET %s X-Frame-Options = %q, want %q", target, got, tc.xFrameOptions)
				}
				wantCache := "no-store"
				if strings.Contains(target, "/assets/") {
					wantCache = "public, max-age=31536000, immutable"
				}
				if got := rec.Header().Get("Cache-Control"); got != wantCache {
					t.Errorf("GET %s Cache-Control = %q, want %q", target, got, wantCache)
				}
				for k := range rec.Header() {
					if strings.HasPrefix(strings.ToLower(k), "access-control-") {
						t.Errorf("GET %s sends %s", target, k)
					}
				}
			}
		})
	}
}

// Under a base path the page gets the base path and its asset URLs point
// under it, deep links get the app, and nothing points outside the path.
func TestServesUnderBasePath(t *testing.T) {
	session := server.NewSession()
	guard, err := server.NewGuard(session, "127.0.0.1:8460", server.Embedding{BasePath: "/user/alice/nebi"})
	if err != nil {
		t.Fatal(err)
	}
	assets := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head><title>Nebi</title><link rel="icon" href="/favicon.svg"></head>` +
			`<body><script type="module" src="/assets/index-abc.js"></script></body></html>`)},
		"assets/index-abc.js": {Data: []byte("console.log(1)")},
		"favicon.svg":         {Data: []byte("<svg/>")},
	}
	h, err := New(Options{Assets: assets, Guard: guard})
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{"/user/alice/nebi", "/user/alice/nebi/", "/user/alice/nebi/projects/123/versions"} {
		rec := get(t, h, target)
		body := rec.Body.String()
		if rec.Code != http.StatusOK || !strings.Contains(body, "<title>Nebi</title>") {
			t.Fatalf("GET %s = %d %q, want index.html", target, rec.Code, body)
		}
		for _, want := range []string{`window.__NEBI_BASE_PATH__="/user/alice/nebi"`, `src="/user/alice/nebi/assets/index-abc.js"`,
			`href="/user/alice/nebi/favicon.svg"`} {
			if !strings.Contains(body, want) {
				t.Errorf("GET %s lacks %s: %s", target, want, body)
			}
		}
		// Every absolute URL in the page is under the base path.
		for _, attr := range []string{`src="/`, `href="/`} {
			for _, rest := range strings.Split(body, attr)[1:] {
				if !strings.HasPrefix(rest, "user/alice/nebi/") {
					t.Errorf("GET %s points outside the base path: %s%s", target, attr, rest)
				}
			}
		}
		if strings.Contains(body, session.Token()) {
			t.Errorf("GET %s carries the token", target)
		}
	}
	if rec := get(t, h, "/user/alice/nebi/assets/index-abc.js"); rec.Code != http.StatusOK || rec.Body.String() != "console.log(1)" {
		t.Errorf("asset under the base path = %d %q", rec.Code, rec.Body)
	}
	for _, target := range []string{"/", "/projects/123", "/user/alice/nebix", "/assets/index-abc.js", "/user/alice/nebi/api/v1/x"} {
		if rec := get(t, h, target); rec.Code != http.StatusNotFound {
			t.Errorf("GET %s = %d, want 404", target, rec.Code)
		}
	}
}

func TestNewRequiresAssets(t *testing.T) {
	if _, err := New(Options{}); err == nil {
		t.Fatal("New without assets succeeded")
	}
}
