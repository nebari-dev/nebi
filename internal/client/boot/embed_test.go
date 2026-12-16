package boot

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/server"
)

const embedBase = "/user/alice/nebi"

// startProxy starts the stand-in of a host's reverse proxy, such as
// jupyter-server-proxy, on its own origin: it forwards every request to
// the nebi-web at owner.json's address with the session token from
// owner.json added as a bearer header, and rewrites nothing else, Host and
// Origin included (https://github.com/nebari-dev/nebi/issues/746,
// assumptions 13, 17 and 23). The listener comes first, so its origin can
// be allowed before nebi-web starts; serve starts it once it has.
func startProxy(t *testing.T) (origin string, serve func(dataDir string)) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	return "http://" + ln.Addr().String(), func(dataDir string) {
		info, err := jobs.ReadOwner(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		target := &url.URL{Scheme: "http", Host: info.Address}
		proxy := &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(target)
			pr.Out.Host = pr.In.Host
			pr.Out.Header.Set("Authorization", "Bearer "+info.Token)
		}}
		srv := &http.Server{Handler: proxy}
		go func() { _ = srv.Serve(ln) }()
		t.Cleanup(func() { _ = srv.Close() })
	}
}

// nebi-web behind a host's proxy, on another origin that it allows: the
// UI loads framed by that origin, deep links get the app, a read and a
// write through the proxy pass, a write from another site through the
// same proxy is refused, nothing is served outside the base path, and no
// response carries the token.
func TestEmbeddedBehindProxy(t *testing.T) {
	proxyOrigin, serveProxy := startProxy(t)
	dir := t.TempDir()
	opts := testOptions(t, jobs.OwnerWeb, dir)
	opts.Embedding = server.Embedding{BasePath: embedBase, AllowedOrigins: []string{proxyOrigin}}
	inst := start(t, opts)
	serveProxy(dir)

	owner := readOwnerJSON(t, dir)
	token := owner["token"].(string)
	if owner["base_path"] != embedBase || owner["address"] != inst.Addr() {
		t.Fatalf("owner.json = address %v, base_path %v", owner["address"], owner["base_path"])
	}
	if want := "http://" + inst.Addr() + embedBase + "/?token=" + token; inst.SignInURL() != want {
		t.Fatalf("SignInURL = %q, want %q", inst.SignInURL(), want)
	}

	var responses []*http.Response
	var bodies []string
	send := func(method, path, body string, headers map[string]string) (*http.Response, string) {
		t.Helper()
		var r io.Reader
		if body != "" {
			r = strings.NewReader(body)
		}
		req, err := http.NewRequest(method, proxyOrigin+path, r)
		if err != nil {
			t.Fatal(err)
		}
		if body != "" {
			req.Header.Set("Content-Type", "application/json")
		}
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		client := &http.Client{CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
		resp, err := client.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		data, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		responses, bodies = append(responses, resp), append(bodies, string(data))
		return resp, string(data)
	}
	// What a browser sends for a page of the proxy's origin: a load the
	// user started, and the framed UI's fetches.
	navigate := map[string]string{"Sec-Fetch-Site": "none"}
	framedRead := map[string]string{"Sec-Fetch-Site": "same-origin"}
	framedWrite := map[string]string{"Sec-Fetch-Site": "same-origin", "Origin": proxyOrigin}

	// The UI loads, framed by the allowed origin and no other.
	for _, path := range []string{embedBase + "/", embedBase + "/projects/123/versions"} {
		resp, body := send(http.MethodGet, path, "", navigate)
		if resp.StatusCode != http.StatusOK || !strings.Contains(body, "<title>Nebi</title>") {
			t.Fatalf("GET %s through the proxy = %d %q", path, resp.StatusCode, body)
		}
		if !strings.Contains(body, `window.__NEBI_BASE_PATH__="`+embedBase+`"`) {
			t.Errorf("GET %s does not give the page the base path: %s", path, body)
		}
		csp := resp.Header.Get("Content-Security-Policy")
		if !slices.Contains(strings.Split(csp, "; "), "frame-ancestors "+proxyOrigin) || resp.Header.Get("X-Frame-Options") != "SAMEORIGIN" {
			t.Errorf("GET %s framing: CSP %q, X-Frame-Options %q", path, csp, resp.Header.Get("X-Frame-Options"))
		}
		if len(resp.Cookies()) != 0 {
			t.Errorf("GET %s set cookies %v", path, resp.Cookies())
		}
	}

	// A read.
	resp, body := send(http.MethodGet, embedBase+"/api/v1/capabilities", "", framedRead)
	var caps api.CapabilitiesResponse
	if resp.StatusCode != http.StatusOK || json.Unmarshal([]byte(body), &caps) != nil || !slices.Equal(caps.AllowedOrigins, []string{proxyOrigin}) {
		t.Fatalf("GET /capabilities through the proxy = %d %s", resp.StatusCode, body)
	}
	// A write.
	create := `{"name":"%s","description":"First version","spec":{"platforms":["linux-64"],"channels":["conda-forge"],"packages":[]}}`
	if resp, body := send(http.MethodPost, embedBase+"/api/v1/projects", strings.Replace(create, "%s", "framed", 1), framedWrite); resp.StatusCode >= 300 {
		t.Fatalf("POST /projects from the framed UI = %d %s", resp.StatusCode, body)
	}
	// A write from a page of another site, which the browser sends with the
	// host's cookies and the proxy with the bearer header, is refused, as
	// is one from another origin of the same site.
	for name, h := range map[string]map[string]string{
		"cross-site":            {"Sec-Fetch-Site": "cross-site", "Origin": "https://evil.example"},
		"no Sec-Fetch-Site":     {"Origin": "https://evil.example"},
		"same-site":             {"Sec-Fetch-Site": "same-site", "Origin": "http://127.0.0.1:1"},
		"cross-site, no Origin": {"Sec-Fetch-Site": "cross-site"},
	} {
		resp, body := send(http.MethodPost, embedBase+"/api/v1/projects", strings.Replace(create, "%s", "evil", 1), h)
		if resp.StatusCode != http.StatusForbidden || !strings.Contains(body, api.CodeForbiddenOrigin) {
			t.Errorf("POST /projects %s through the proxy = %d %s, want 403 %s", name, resp.StatusCode, body, api.CodeForbiddenOrigin)
		}
		resp, body = send(http.MethodGet, embedBase+"/api/v1/projects", "", h)
		if resp.StatusCode != http.StatusForbidden {
			t.Errorf("GET /projects %s through the proxy = %d %s, want 403", name, resp.StatusCode, body)
		}
	}
	_, body = send(http.MethodGet, embedBase+"/api/v1/projects", "", framedRead)
	if !strings.Contains(body, `"framed"`) || strings.Contains(body, `"evil"`) {
		t.Errorf("projects after the writes: %s", body)
	}

	// Nothing outside the base path, through the proxy or not.
	for _, path := range []string{"/", "/api/v1/version", "/api/v1/capabilities", "/projects/123"} {
		if resp, body := send(http.MethodGet, path, "", framedRead); resp.StatusCode != http.StatusNotFound {
			t.Errorf("GET %s through the proxy = %d %s, want 404", path, resp.StatusCode, body)
		}
	}

	// No response carries the token, in its body or a header, and none
	// allows another origin to read it.
	for i, resp := range responses {
		if strings.Contains(bodies[i], token) {
			t.Errorf("%s %s: the body carries the token", resp.Request.Method, resp.Request.URL.Path)
		}
		for k, vs := range resp.Header {
			if strings.HasPrefix(strings.ToLower(k), "access-control-") {
				t.Errorf("%s %s carries %s", resp.Request.Method, resp.Request.URL.Path, k)
			}
			for _, v := range vs {
				if strings.Contains(v, token) {
					t.Errorf("%s %s: header %s carries the token", resp.Request.Method, resp.Request.URL.Path, k)
				}
			}
		}
	}

	// A second nebi-web points at the running one under its base path.
	_, err := Start(context.Background(), testOptions(t, jobs.OwnerWeb, dir))
	var running *RunningError
	if !errors.As(err, &running) {
		t.Fatalf("second Start = %v, want a RunningError", err)
	}
	if running.SignInURL() != inst.SignInURL() || !strings.Contains(running.Error(), inst.Addr()+embedBase) {
		t.Errorf("RunningError: SignInURL %q, Error %q", running.SignInURL(), running.Error())
	}
}

// Without embedding nebi-web serves as before: at the root, framed by
// nobody, and owner.json has no base path.
func TestNotEmbeddedByDefault(t *testing.T) {
	dir := t.TempDir()
	inst := start(t, testOptions(t, jobs.OwnerWeb, dir))
	owner := readOwnerJSON(t, dir)
	if _, ok := owner["base_path"]; ok {
		t.Fatalf("owner.json names a base path: %v", owner)
	}
	resp, err := http.Get("http://" + inst.Addr() + "/projects/1")
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	csp := resp.Header.Get("Content-Security-Policy")
	if resp.StatusCode != http.StatusOK || !slices.Contains(strings.Split(csp, "; "), "frame-ancestors 'none'") ||
		resp.Header.Get("X-Frame-Options") != "DENY" {
		t.Fatalf("GET /projects/1 = %d, CSP %q, X-Frame-Options %q", resp.StatusCode, csp, resp.Header.Get("X-Frame-Options"))
	}
}

// The desktop app is never embedded, and a wrong setting stops the start
// before it touches the data directory.
func TestStartValidatesEmbedding(t *testing.T) {
	dir := t.TempDir()
	for name, tc := range map[string]struct {
		kind jobs.OwnerKind
		e    server.Embedding
	}{
		"desktop base path":      {jobs.OwnerDesktop, server.Embedding{BasePath: embedBase}},
		"desktop allowed origin": {jobs.OwnerDesktop, server.Embedding{AllowedOrigins: []string{"https://hub.example.com"}}},
		"bad base path":          {jobs.OwnerWeb, server.Embedding{BasePath: "/nebi/"}},
		"bad origin":             {jobs.OwnerWeb, server.Embedding{AllowedOrigins: []string{"https://hub.example.com/nebi"}}},
	} {
		opts := testOptions(t, tc.kind, dir)
		opts.Embedding = tc.e
		if inst, err := Start(context.Background(), opts); err == nil {
			_ = inst.Shutdown(context.Background())
			t.Errorf("Start with %s succeeded", name)
		}
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 0 {
		t.Fatalf("a refused start touched the data directory: %v, %v", entries, err)
	}
}
