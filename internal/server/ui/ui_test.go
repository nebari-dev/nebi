package ui

import (
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"
	"testing/fstest"
)

var assets = fstest.MapFS{
	"index.html":           {Data: []byte(`<html><head><script>theme()</script></head><body><script type="module" src="/assets/index-abc.js"></script></body></html>`)},
	"assets/index-abc.js":  {Data: []byte(`console.log(1)`)},
	"assets/index-abc.css": {Data: []byte(`@font-face{src:url(/assets/font.woff2)}`)},
	"favicon.ico":          {Data: []byte(`icon`)},
}

func newHandler(t *testing.T, opts Options) http.Handler {
	t.Helper()
	if opts.Assets == nil {
		opts.Assets = assets
	}
	h, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(h http.Handler, method, target string) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(method, target, nil))
	return rec
}

// csp parses a Content-Security-Policy into its directives.
func csp(t *testing.T, header string) map[string]string {
	t.Helper()
	directives := map[string]string{}
	for d := range strings.SplitSeq(header, ";") {
		name, value, _ := strings.Cut(strings.TrimSpace(d), " ")
		if _, dup := directives[name]; dup {
			t.Errorf("directive %s twice in %q", name, header)
		}
		directives[name] = value
	}
	return directives
}

var nonceAttr = regexp.MustCompile(`nonce="([^"]+)"`)

func TestHeadersOfThePage(t *testing.T) {
	h := newHandler(t, Options{ConnectOrigins: []string{"https://idp.example.com"}})
	var seen []string
	for _, target := range []string{"/", "/projects", "/projects/deep/link?x=1", "/login", "/auth/callback?code=c&state=s"} {
		rec := do(h, http.MethodGet, target)
		if rec.Code != http.StatusOK || !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
			t.Fatalf("GET %s = %d %q", target, rec.Code, rec.Header().Get("Content-Type"))
		}
		hdr := rec.Header()
		for name, want := range map[string]string{
			"Cache-Control":              "no-store",
			"X-Frame-Options":            "DENY",
			"X-Content-Type-Options":     "nosniff",
			"Referrer-Policy":            "no-referrer",
			"Cross-Origin-Opener-Policy": "same-origin",
		} {
			if got := hdr.Get(name); got != want {
				t.Errorf("GET %s: %s = %q, want %q", target, name, got, want)
			}
		}
		if hdr.Get("Permissions-Policy") == "" {
			t.Errorf("GET %s has no Permissions-Policy", target)
		}
		for k := range hdr {
			if strings.HasPrefix(strings.ToLower(k), "access-control-") {
				t.Errorf("GET %s sends %s", target, k)
			}
		}
		d := csp(t, hdr.Get("Content-Security-Policy"))
		for name, want := range map[string]string{
			"default-src":     "'self'",
			"frame-ancestors": "'none'",
			"base-uri":        "'none'",
			"object-src":      "'none'",
			"style-src-attr":  "'none'",
			"connect-src":     "'self' https://idp.example.com",
			"form-action":     "'self'",
		} {
			if d[name] != want {
				t.Errorf("GET %s: CSP %s = %q, want %q", target, name, d[name], want)
			}
		}
		scriptNonce := strings.TrimSuffix(strings.TrimPrefix(d["script-src"], "'self' 'nonce-"), "'")
		styleNonce := strings.TrimSuffix(strings.TrimPrefix(d["style-src"], "'self' 'nonce-"), "'")
		if len(scriptNonce) < 22 || len(styleNonce) < 22 || scriptNonce == styleNonce {
			t.Fatalf("GET %s: nonces %q and %q", target, scriptNonce, styleNonce)
		}
		if d["style-src-elem"] != "'self' 'nonce-"+styleNonce+"'" {
			t.Errorf("GET %s: style-src-elem = %q", target, d["style-src-elem"])
		}
		// Every script of the page carries the response's script nonce,
		// and the style nonce is handed to the app.
		body := rec.Body.String()
		matches := nonceAttr.FindAllStringSubmatch(body, -1)
		if len(matches) != 2 {
			t.Fatalf("GET %s: %d nonce attributes in %s", target, len(matches), body)
		}
		for _, m := range matches {
			if m[1] != scriptNonce {
				t.Errorf("GET %s: script nonce %q, header has %q", target, m[1], scriptNonce)
			}
		}
		if !strings.Contains(body, `<meta name="csp-style-nonce" content="`+styleNonce+`" />`) {
			t.Errorf("GET %s: no style nonce in %s", target, body)
		}
		seen = append(seen, scriptNonce, styleNonce)
	}
	// A nonce is never used twice.
	unique := map[string]bool{}
	for _, n := range seen {
		if unique[n] {
			t.Errorf("nonce %q used twice", n)
		}
		unique[n] = true
	}
}

func TestCaching(t *testing.T) {
	h := newHandler(t, Options{})
	for _, tc := range []struct {
		target string
		status int
		cache  string
	}{
		{"/assets/index-abc.js", 200, "public, max-age=31536000, immutable"},
		{"/assets/index-abc.css", 200, "public, max-age=31536000, immutable"},
		{"/assets/index-gone.js", 404, "no-store"},
		{"/favicon.ico", 200, "no-store"},
		{"/projects", 200, "no-store"},
	} {
		rec := do(h, http.MethodGet, tc.target)
		if rec.Code != tc.status || rec.Header().Get("Cache-Control") != tc.cache {
			t.Errorf("GET %s = %d %q, want %d %q", tc.target, rec.Code, rec.Header().Get("Cache-Control"), tc.status, tc.cache)
		}
		if rec.Header().Get("Content-Security-Policy") == "" {
			t.Errorf("GET %s has no Content-Security-Policy", tc.target)
		}
	}
}

func TestBasePath(t *testing.T) {
	h := newHandler(t, Options{BasePath: "/nebi"})
	rec := do(h, http.MethodGet, "/nebi/projects")
	body := rec.Body.String()
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /nebi/projects = %d", rec.Code)
	}
	for _, want := range []string{`window.__NEBI_BASE_PATH__="/nebi";`, `src="/nebi/assets/index-abc.js"`} {
		if !strings.Contains(body, want) {
			t.Errorf("page under a base path has no %q: %s", want, body)
		}
	}
	if rec := do(h, http.MethodGet, "/nebi/assets/index-abc.css"); !strings.Contains(rec.Body.String(), "url(/nebi/assets/font.woff2)") {
		t.Errorf("CSS under a base path: %s", rec.Body)
	}
	if rec := do(h, http.MethodGet, "/nebi"); rec.Code != http.StatusOK {
		t.Errorf("GET /nebi = %d", rec.Code)
	}
	// Without a base path, nothing is injected but the nonces.
	rec = do(newHandler(t, Options{}), http.MethodGet, "/projects")
	if strings.Contains(rec.Body.String(), "__NEBI_BASE_PATH__") {
		t.Errorf("page without a base path names one: %s", rec.Body)
	}
}

func TestDummyServerConnectsToItselfOnly(t *testing.T) {
	rec := do(newHandler(t, Options{}), http.MethodGet, "/")
	if got := csp(t, rec.Header().Get("Content-Security-Policy"))["connect-src"]; got != "'self'" {
		t.Errorf("connect-src = %q, want 'self'", got)
	}
}

// TestLateConnectOrigins checks the origins known only once the server
// runs, such as the identity provider's token endpoint's: each response
// asks for them, an origin is added once, and anything that is not an
// origin is left out, so they cannot widen the policy in any other way.
func TestLateConnectOrigins(t *testing.T) {
	var late []string
	h := newHandler(t, Options{
		ConnectOrigins:     []string{"https://idp.example.com"},
		LateConnectOrigins: func() []string { return late },
	})
	connectSrc := func() string {
		t.Helper()
		return csp(t, do(h, http.MethodGet, "/").Header().Get("Content-Security-Policy"))["connect-src"]
	}
	if got := connectSrc(); got != "'self' https://idp.example.com" {
		t.Errorf("before the late origins are known: connect-src = %q", got)
	}
	late = []string{"https://tokens.example.net"}
	if got := connectSrc(); got != "'self' https://idp.example.com https://tokens.example.net" {
		t.Errorf("with a token endpoint on another origin: connect-src = %q", got)
	}
	late = []string{
		"https://idp.example.com",
		"https://tokens.example.net",
		"https://tokens.example.net",
		"*",
		"https:",
		"'unsafe-inline'",
		"https://other.example.org/token",
		"https://other.example.org; script-src *",
		"HTTPS://Upper.Example.org",
		"",
	}
	if got := connectSrc(); got != "'self' https://idp.example.com https://tokens.example.net" {
		t.Errorf("with values that are not new origins: connect-src = %q", got)
	}
	// A dummy server's page, with late origins and no others.
	h = newHandler(t, Options{LateConnectOrigins: func() []string { return []string{"https://tokens.example.net"} }})
	if got := csp(t, do(h, http.MethodGet, "/").Header().Get("Content-Security-Policy"))["connect-src"]; got != "'self' https://tokens.example.net" {
		t.Errorf("late origins only: connect-src = %q", got)
	}
}

func TestMethods(t *testing.T) {
	h := newHandler(t, Options{})
	// net/http drops the body of a HEAD response; a recorder keeps it.
	if rec := do(h, http.MethodHead, "/projects"); rec.Code != http.StatusOK || rec.Header().Get("Content-Security-Policy") == "" {
		t.Errorf("HEAD = %d %v", rec.Code, rec.Header())
	}
	for _, m := range []string{http.MethodPost, http.MethodPut, http.MethodDelete} {
		rec := do(h, m, "/projects")
		if rec.Code != http.StatusMethodNotAllowed || rec.Header().Get("Allow") != "GET, HEAD" {
			t.Errorf("%s = %d, Allow %q", m, rec.Code, rec.Header().Get("Allow"))
		}
	}
}

func TestNewRefuses(t *testing.T) {
	for name, opts := range map[string]Options{
		"no assets":             {},
		"a base path not clean": {Assets: assets, BasePath: "nebi/"},
		"a URL with a path":     {Assets: assets, ConnectOrigins: []string{"https://idp.example.com/realms/nebi"}},
		"a source list":         {Assets: assets, ConnectOrigins: []string{"https://idp.example.com; script-src *"}},
		"a wildcard":            {Assets: assets, ConnectOrigins: []string{"*"}},
	} {
		if _, err := New(opts); err == nil {
			t.Errorf("New with %s: no error", name)
		}
	}
}

func TestOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://idp.example.com/realms/nebi":  "https://idp.example.com",
		"HTTPS://IdP.Example.com:8443/x?y=1#z": "https://idp.example.com:8443",
		"http://localhost:8080":                "http://localhost:8080",
	} {
		if got, err := Origin(in); err != nil || got != want {
			t.Errorf("Origin(%q) = %q, %v, want %q", in, got, err, want)
		}
	}
	for _, in := range []string{"", "idp.example.com", "ftp://idp.example.com", "https://user@idp.example.com", "https:opaque", "javascript:alert(1)"} {
		if got, err := Origin(in); err == nil {
			t.Errorf("Origin(%q) = %q, want an error", in, got)
		}
	}
}
