package frontend

import (
	"io/fs"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"
)

var testAssets = fstest.MapFS{
	"index.html": {Data: []byte(`<html><head><script>theme()</script></head><body>` +
		`<script type="module" src="/assets/app.js"></script><link href="/assets/app.css"></body></html>`)},
	"assets/app.js":  {Data: []byte(`console.log("app")`)},
	"assets/app.css": {Data: []byte(`@font-face{src:url(/assets/font.woff2)}`)},
	"favicon.ico":    {Data: []byte("icon")},
	"assets/fonts":   {Mode: fs.ModeDir | 0o755},
}

func serve(h http.Handler, method, target string, script, style string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	if script != "" || style != "" {
		req = req.WithContext(WithNonces(req.Context(), script, style))
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

// notFoundBody is the 404 outside the base path /nebi, in the APIs' error
// format.
const notFoundBody = `{"error":{"code":"not_found","message":"this server only serves paths under /nebi","details":{}}}` + "\n"

func TestHandlerUnderABasePath(t *testing.T) {
	h := Handler(testAssets, Options{BasePath: "/nebi"})
	for _, tc := range []struct {
		target      string
		status      int
		contentType string
		cache       string
		contains    []string
		excludes    []string
	}{
		{"/nebi/projects/123", 200, "text/html", CacheNoStore, []string{
			`src="/nebi/assets/app.js"`, `href="/nebi/assets/app.css"`,
			`<script nonce="s1">theme()</script>`, `<script nonce="s1" type="module"`,
			`<script nonce="s1">window.__NEBI_BASE_PATH__="/nebi";</script>`,
			`<meta name="csp-style-nonce" content="t1" />`,
		}, nil},
		{"/nebi", 200, "text/html", CacheNoStore, []string{`window.__NEBI_BASE_PATH__="/nebi"`}, nil},
		{"/nebi/index.html", 200, "text/html", CacheNoStore, []string{`window.__NEBI_BASE_PATH__="/nebi"`}, nil},
		{"/nebi/assets/app.js", 200, "application/javascript", CacheImmutable, []string{`console.log("app")`}, nil},
		{"/nebi/assets/app.css", 200, "text/css", CacheImmutable, []string{`url(/nebi/assets/font.woff2)`}, nil},
		{"/nebi/favicon.ico", 200, "image/x-icon", CacheNoStore, []string{"icon"}, nil},
		// A missing hashed asset is never a route: no index.html, and
		// nothing a cache keeps.
		{"/nebi/assets/missing.js", 404, "text/plain", CacheNoStore, nil, []string{"<html>"}},
		// A directory is not a file.
		{"/nebi/assets/fonts", 404, "text/plain", CacheNoStore, nil, nil},
		// Paths an fs.FS refuses fall back to the app.
		{"/nebi/../etc/passwd", 200, "text/html", CacheNoStore, []string{"<html>"}, nil},
		{"/nebi/a/../../index.html", 200, "text/html", CacheNoStore, nil, nil},
		{"/outside", 404, "application/json", CacheNoStore, []string{notFoundBody}, nil},
		// A path that only starts with the same letters is outside.
		{"/nebix/projects", 404, "application/json", CacheNoStore, []string{notFoundBody}, nil},
	} {
		t.Run(tc.target, func(t *testing.T) {
			rec := serve(h, http.MethodGet, tc.target, "s1", "t1")
			if rec.Code != tc.status {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.status, rec.Body)
			}
			if got := rec.Header().Get("Content-Type"); !strings.HasPrefix(got, tc.contentType) {
				t.Errorf("Content-Type = %q, want %q", got, tc.contentType)
			}
			if got := rec.Header().Get("Cache-Control"); got != tc.cache {
				t.Errorf("Cache-Control = %q, want %q", got, tc.cache)
			}
			for _, want := range tc.contains {
				if !strings.Contains(rec.Body.String(), want) {
					t.Errorf("body does not contain %q: %s", want, rec.Body)
				}
			}
			for _, unwanted := range tc.excludes {
				if strings.Contains(rec.Body.String(), unwanted) {
					t.Errorf("body contains %q: %s", unwanted, rec.Body)
				}
			}
		})
	}
}

func TestHandlerWithoutABasePath(t *testing.T) {
	h := Handler(testAssets, Options{})
	rec := serve(h, http.MethodGet, "/projects", "s1", "")
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, `src="/assets/app.js"`) {
		t.Fatalf("GET /projects = %d %s", rec.Code, body)
	}
	if strings.Contains(body, "__NEBI_BASE_PATH__") || strings.Contains(body, "csp-style-nonce") {
		t.Errorf("index.html without a base path or style nonce has an injection: %s", body)
	}
	if strings.Count(body, `nonce="s1"`) != 2 {
		t.Errorf("each of the two scripts should have the nonce: %s", body)
	}
	// Without nonces in the context, index.html is served as built.
	rec = serve(h, http.MethodGet, "/", "", "")
	if rec.Body.String() != string(testAssets["index.html"].Data) {
		t.Errorf("index.html without nonces changed: %s", rec.Body)
	}
	// HEAD has the headers and no body.
	rec = serve(h, http.MethodHead, "/assets/app.js", "", "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != CacheImmutable {
		t.Errorf("HEAD of an asset = %d %v", rec.Code, rec.Header())
	}
}

func TestHandlerNotFound(t *testing.T) {
	called := false
	h := Handler(testAssets, Options{BasePath: "/nebi", NotFound: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusTeapot)
	})})
	if rec := serve(h, http.MethodGet, "/other", "", ""); rec.Code != http.StatusTeapot || !called {
		t.Errorf("outside the base path = %d, NotFound called %v", rec.Code, called)
	}
}
