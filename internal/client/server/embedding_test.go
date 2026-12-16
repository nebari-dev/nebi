package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// The embedding of https://github.com/nebari-dev/nebi/issues/746 in the
// tests: nebi-web under a JupyterHub user's path, framed by the hub.
const (
	testBase    = "/user/alice@example.com/nebi"
	testHub     = "https://hub.example.com"
	testHubHost = "hub.example.com"
	testLocal   = "http://localhost:8888"
)

// testEmbedding is given in forms a browser never sends, which NewGuard
// makes canonical, and with a duplicate.
var testEmbedding = Embedding{
	BasePath:       testBase,
	AllowedOrigins: []string{"HTTPS://Hub.Example.com:443", testLocal, testHub},
}

func newEmbeddedGuard(t *testing.T) (*Guard, *Session) {
	t.Helper()
	s := NewSession()
	g, err := NewGuard(s, testAddr, testEmbedding)
	if err != nil {
		t.Fatal(err)
	}
	return g, s
}

// listener is the handler a listener serves (Guard.Handler), with the
// client API and a stand-in for the client UI that names the path it got.
func listener(t *testing.T, g *Guard, opts Options) http.Handler {
	t.Helper()
	opts.AllowedOrigins = g.AllowedOrigins()
	ui := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { _, _ = w.Write([]byte("ui " + r.URL.Path)) })
	return g.Handler(newHandler(t, opts), g.SignIn(ui))
}

// embeddingCase is one guard, off or on, with the path its API is at.
type embeddingCase struct {
	name string
	g    *Guard
	s    *Session
	h    http.Handler
	api  string // the API's prefix: api.Prefix, under the base path when on
	on   bool
}

func embeddingCases(t *testing.T) []embeddingCase {
	t.Helper()
	opts := testOptions(t)
	opts.Window = &fakeWindow{}
	off, offSession := newTestGuard(t)
	on, onSession := newEmbeddedGuard(t)
	return []embeddingCase{
		{name: "embedding off", g: off, s: offSession, h: listener(t, off, opts), api: api.Prefix},
		{name: "embedding on", g: on, s: onSession, h: listener(t, on, opts), api: testBase + api.Prefix, on: true},
	}
}

func TestParseOrigin(t *testing.T) {
	for in, want := range map[string]string{
		"https://hub.example.com":      "https://hub.example.com",
		"HTTPS://Hub.Example.COM":      "https://hub.example.com",
		"https://hub.example.com:443":  "https://hub.example.com",
		"http://hub.example.com:80":    "http://hub.example.com",
		"http://hub.example.com:443":   "http://hub.example.com:443",
		"https://hub.example.com:8443": "https://hub.example.com:8443",
		"http://localhost:8888":        "http://localhost:8888",
		"http://127.0.0.1:9000":        "http://127.0.0.1:9000",
		"http://[::1]:9000":            "http://[::1]:9000",
		"http://[::1]:80":              "http://[::1]",
	} {
		got, err := ParseOrigin(in)
		if err != nil || got != want {
			t.Errorf("ParseOrigin(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for _, in := range []string{
		"", "hub.example.com", "//hub.example.com", "https://hub.example.com/", "https://hub.example.com/nebi",
		"https://hub.example.com?x=1", "https://hub.example.com?", "https://hub.example.com#x", "https://hub.example.com#",
		"https://alice@hub.example.com", "https://*.example.com", "*", "null", "ftp://hub.example.com",
		"javascript:alert(1)", "https:hub.example.com", "https://", "https://:443", "https://hub.example.com:",
		"https://hub.example.com:0", "https://hub.example.com:65536", "https://hub.example.com:08443",
		"https://hub.example.com:x", " https://hub.example.com", "https://hub.example.com ", "https://hub..example.com",
		"https://hub.example.com.", "https://.hub.example.com", "https://bücher.example", "https://hub_1.example.com",
		"https://hub.example.com,https://other.example", `https://hub.example.com\`, "http://[fe80::1%25en0]:80",
		"http://::1", "http://[::1",
	} {
		if got, err := ParseOrigin(in); err == nil {
			t.Errorf("ParseOrigin(%q) = %q, want an error", in, got)
		}
	}
}

func TestParseBasePath(t *testing.T) {
	for _, in := range []string{"", "/nebi", "/user/alice/nebi", "/user/alice@example.com/nebi", "/a-b_c.d~e/1"} {
		if got, err := ParseBasePath(in); err != nil || got != in {
			t.Errorf("ParseBasePath(%q) = %q, %v", in, got, err)
		}
	}
	for _, in := range []string{
		"/", "nebi", "nebi/", "/nebi/", "//nebi", "/user//nebi", "/user/../nebi", "/..", "/./nebi", "/nebi/.",
		"/nebi?x", "/nebi#x", "/ne bi", "/ne%20bi", `/nebi\x`, "/{id}", "/nebi;x", "/né", "/nebi/*", "/a:b",
	} {
		if got, err := ParseBasePath(in); err == nil {
			t.Errorf("ParseBasePath(%q) = %q, want an error", in, got)
		}
	}
}

func TestEmbeddingCheck(t *testing.T) {
	if err := (Embedding{}).Check(); err != nil {
		t.Fatalf("the zero Embedding: %v", err)
	}
	if err := testEmbedding.Check(); err != nil {
		t.Fatalf("testEmbedding: %v", err)
	}
	for name, e := range map[string]Embedding{
		"bad base path": {BasePath: "/nebi/"},
		"bad origin":    {AllowedOrigins: []string{testHub, "https://hub.example.com/"}},
		"empty origin":  {AllowedOrigins: []string{""}},
	} {
		if err := e.Check(); err == nil {
			t.Errorf("Check with a %s succeeded", name)
		}
		if _, err := NewGuard(NewSession(), testAddr, e); err == nil {
			t.Errorf("NewGuard with a %s succeeded", name)
		}
	}
}

func TestNewGuardEmbedding(t *testing.T) {
	g, s := newEmbeddedGuard(t)
	if g.BasePath() != testBase {
		t.Errorf("BasePath = %q", g.BasePath())
	}
	// Canonical, without duplicates, in the order given, without the
	// listener's own origin.
	if got := g.AllowedOrigins(); !slices.Equal(got, []string{testHub, testLocal}) {
		t.Errorf("AllowedOrigins = %v", got)
	}
	if want := "http://" + testAddr + testBase + "/?token=" + s.Token(); g.SignInURL() != want {
		t.Errorf("SignInURL = %q, want %q", g.SignInURL(), want)
	}
	// A caller cannot change the guard's list.
	g.AllowedOrigins()[0] = "https://evil.example"
	if g.AllowedOrigins()[0] != testHub {
		t.Error("AllowedOrigins returned the guard's own slice")
	}
	// The listener's own origin given as allowed is not listed again.
	own, err := NewGuard(s, testAddr, Embedding{AllowedOrigins: []string{"http://" + testAddr}})
	if err != nil || len(own.AllowedOrigins()) != 0 {
		t.Errorf("the own origin as allowed: %v, %v", own.AllowedOrigins(), err)
	}
}

// Host: the listener's address, and with embedding on the host of each
// allowed origin. Anything else, a DNS rebinding name included, is
// refused, on the API and on the UI.
func TestHostRule(t *testing.T) {
	for _, c := range embeddingCases(t) {
		t.Run(c.name, func(t *testing.T) {
			ok := []string{testAddr}
			refused := []string{"evil.example", "evil.example:8460", "localhost:8460", "127.0.0.1", "127.0.0.1:9999",
				"[::1]:8460", "hub.example.com.evil.example", "hub.example.com:8443", "localhost:9999", ""}
			if c.on {
				ok = append(ok, testHubHost, "HUB.Example.com", "localhost:8888")
			} else {
				refused = append(refused, testHubHost, "localhost:8888")
			}
			uiPath := strings.TrimSuffix(c.api, api.Prefix) + "/projects"
			for _, host := range ok {
				onThisHost := func(r *http.Request) { r.Host = host }
				if rec := do(c.h, http.MethodGet, c.api+"/version", onThisHost); rec.Code != http.StatusOK {
					t.Errorf("GET /version with Host %q = %d %s, want 200", host, rec.Code, rec.Body)
				}
				if rec := do(c.h, http.MethodGet, c.api+"/capabilities", onThisHost, bearer(c.s.Token())); rec.Code != http.StatusOK {
					t.Errorf("GET /capabilities with Host %q = %d %s, want 200", host, rec.Code, rec.Body)
				}
				if rec := do(c.h, http.MethodGet, uiPath, onThisHost); rec.Code != http.StatusOK {
					t.Errorf("GET the UI with Host %q = %d %s, want 200", host, rec.Code, rec.Body)
				}
			}
			for _, host := range refused {
				onThisHost := func(r *http.Request) { r.Host = host }
				for _, path := range []string{c.api + "/version", c.api + "/capabilities", uiPath, "/"} {
					rec := do(c.h, http.MethodGet, path, onThisHost, bearer(c.s.Token()))
					if rec.Code != http.StatusForbidden || decodeError(t, rec).Code != api.CodeForbiddenHost {
						t.Errorf("GET %s with Host %q = %d %s, want 403 %s", path, host, rec.Code, rec.Body, api.CodeForbiddenHost)
					}
				}
			}
		})
	}
}

// Origin: whatever the credential, a request that carries an Origin must
// carry the listener's own or an allowed one, for a read and for a write.
// Without one, a bearer request passes (the CLI) and a cookie request
// passes only for a read.
func TestOriginRule(t *testing.T) {
	for _, c := range embeddingCases(t) {
		t.Run(c.name, func(t *testing.T) {
			own := "http://" + testAddr
			origins := map[string]bool{ // origin: allowed
				own:                                    true,
				testHub:                                c.on,
				testLocal:                              c.on,
				"http://127.0.0.1:9999":                false,
				"http://localhost:8460":                false,
				"https://" + testAddr:                  false,
				"https://evil.example":                 false,
				"https://hub.example.com.evil.example": false,
				"https://hub.example.com:443":          false, // a browser never sends the default port
				"null":                                 false,
				"":                                     false, // present but empty
			}
			creds := map[string]func(*http.Request){
				"bearer": bearer(c.s.Token()),
				"cookie": cookie(c.g.cookie, c.s.Token()),
			}
			routes := map[string]string{http.MethodGet: c.api + "/capabilities", http.MethodPost: c.api + "/desktop/show-window"}
			for credName, cred := range creds {
				for method, path := range routes {
					for origin, allowed := range origins {
						rec := do(c.h, method, path, onHost, cred, header("Origin", origin))
						if allowed && rec.Code >= 400 {
							t.Errorf("%s %s with the %s and Origin %q = %d %s, want it let through", method, path, credName, origin, rec.Code, rec.Body)
						}
						if !allowed && (rec.Code != http.StatusForbidden || decodeError(t, rec).Code != api.CodeForbiddenOrigin) {
							t.Errorf("%s %s with the %s and Origin %q = %d %s, want 403 %s", method, path, credName, origin, rec.Code, rec.Body, api.CodeForbiddenOrigin)
						}
					}
					// Two Origin headers, even if one is allowed.
					rec := do(c.h, method, path, onHost, cred, func(r *http.Request) {
						r.Header.Add("Origin", own)
						r.Header.Add("Origin", "https://evil.example")
					})
					if rec.Code != http.StatusForbidden {
						t.Errorf("%s %s with the %s and two Origins = %d, want 403", method, path, credName, rec.Code)
					}
					// No Origin.
					rec = do(c.h, method, path, onHost, cred)
					wantRefused := credName == "cookie" && method == http.MethodPost
					if wantRefused != (rec.Code == http.StatusForbidden) || (!wantRefused && rec.Code >= 400) {
						t.Errorf("%s %s with the %s and no Origin = %d %s, refused %t wanted", method, path, credName, rec.Code, rec.Body, wantRefused)
					}
				}
			}
			// Without a valid token, the answer is 401 whatever the Origin.
			if rec := do(c.h, http.MethodGet, c.api+"/capabilities", onHost, bearer("wrong"), header("Origin", "https://evil.example")); rec.Code != http.StatusUnauthorized {
				t.Errorf("a wrong token with a foreign Origin = %d, want 401", rec.Code)
			}
		})
	}
}

// Sec-Fetch-Site: when present, same-origin or none, for a read and a
// write, whatever the credential.
func TestSecFetchSiteRule(t *testing.T) {
	for _, c := range embeddingCases(t) {
		t.Run(c.name, func(t *testing.T) {
			origin := "http://" + testAddr
			if c.on {
				origin = testHub
			}
			creds := map[string]func(*http.Request){
				"bearer": bearer(c.s.Token()),
				"cookie": cookie(c.g.cookie, c.s.Token()),
			}
			for credName, cred := range creds {
				for site, allowed := range map[string]bool{
					"same-origin": true,
					"none":        true,
					"same-site":   false,
					"cross-site":  false,
					"Same-Origin": false,
					"bogus":       false,
					"":            false, // present but empty
				} {
					for _, rt := range [][2]string{{http.MethodGet, c.api + "/capabilities"}, {http.MethodPost, c.api + "/desktop/show-window"}} {
						rec := do(c.h, rt[0], rt[1], onHost, cred, header("Origin", origin), header("Sec-Fetch-Site", site))
						if allowed && rec.Code >= 400 {
							t.Errorf("%s %s with the %s and Sec-Fetch-Site %q = %d %s, want it let through", rt[0], rt[1], credName, site, rec.Code, rec.Body)
						}
						if !allowed && (rec.Code != http.StatusForbidden || decodeError(t, rec).Code != api.CodeForbiddenOrigin) {
							t.Errorf("%s %s with the %s and Sec-Fetch-Site %q = %d %s, want 403", rt[0], rt[1], credName, site, rec.Code, rec.Body)
						}
					}
				}
				// Two values, even if one passes.
				rec := do(c.h, http.MethodGet, c.api+"/capabilities", onHost, cred, func(r *http.Request) {
					r.Header.Add("Sec-Fetch-Site", "same-origin")
					r.Header.Add("Sec-Fetch-Site", "cross-site")
				})
				if rec.Code != http.StatusForbidden {
					t.Errorf("GET with the %s and two Sec-Fetch-Site values = %d, want 403", credName, rec.Code)
				}
			}
		})
	}
}

// Under a base path the UI and the API are served there and nothing is
// served outside it, the sign-in URL included.
func TestBasePath(t *testing.T) {
	opts := testOptions(t)
	g, s := newEmbeddedGuard(t)
	h := listener(t, g, opts)
	tok := bearer(s.Token())

	// The API, under the base path.
	rec := do(h, http.MethodGet, testBase+"/api/v1/capabilities", onHost, tok)
	caps := decodeResponse[api.CapabilitiesResponse](t, rec, http.StatusOK)
	if !slices.Equal(caps.AllowedOrigins, []string{testHub, testLocal}) {
		t.Errorf("capabilities allowed_origins = %v", caps.AllowedOrigins)
	}
	if rec := do(h, http.MethodGet, testBase+"/api/v1/version", onHost); rec.Code != http.StatusOK {
		t.Errorf("GET /version under the base path = %d", rec.Code)
	}
	// The API's own 404 for a path under /api that has no route.
	for _, p := range []string{testBase + "/api", testBase + "/api/v2/x"} {
		if rec := do(h, http.MethodGet, p, onHost, tok); rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeNotFound {
			t.Errorf("GET %s = %d %s, want the API's 404", p, rec.Code, rec.Body)
		}
	}

	// The UI, with the base path on the request, for every route.
	for _, p := range []string{testBase, testBase + "/", testBase + "/projects/1", testBase + "/assets/x.js", testBase + "/apis"} {
		if rec := do(h, http.MethodGet, p, onHost); rec.Code != http.StatusOK || rec.Body.String() != "ui "+p {
			t.Errorf("GET %s = %d %q, want the UI", p, rec.Code, rec.Body)
		}
	}

	// Nothing outside it, and no path that is not clean, which net/http
	// would redirect to its clean form, outside the base path.
	for _, p := range []string{
		"/", "/api/v1/version", "/api/v1/capabilities", "/projects/1", "/?token=" + s.Token(),
		"/user/alice@example.com", "/user/alice@example.com/nebix", "/user/alice@example.com/nebix/api/v1/version",
		testBase + "/../x", testBase + "/..", testBase + "//x", testBase + "/./projects", testBase + "/api/v1/../../../api/v1/version",
		testBase + "/api/v1//capabilities", "/USER/alice@example.com/nebi/",
	} {
		rec := do(h, http.MethodGet, p, onHost, tok)
		if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeNotFound {
			t.Errorf("GET %s = %d %s, want 404", p, rec.Code, rec.Body)
		}
		if rec.Header().Get("Location") != "" || len(rec.Result().Cookies()) != 0 {
			t.Errorf("GET %s answered with Location %q or cookies %v", p, rec.Header().Get("Location"), rec.Result().Cookies())
		}
	}

	// The sign-in URL is under the base path, its redirect stays there,
	// and the cookie is scoped to it.
	for target, want := range map[string]string{
		testBase + "/?token=" + s.Token():           testBase + "/",
		testBase + "?token=" + s.Token():            testBase,
		testBase + "/projects/1?token=" + s.Token(): testBase + "/projects/1",
	} {
		rec := do(h, http.MethodGet, target, onHost)
		if rec.Code != http.StatusSeeOther || rec.Header().Get("Location") != want {
			t.Fatalf("GET %s = %d to %q, want 303 to %q", target, rec.Code, rec.Header().Get("Location"), want)
		}
		cookies := rec.Result().Cookies()
		if len(cookies) != 1 || cookies[0].Path != testBase || cookies[0].Name != g.cookie || !cookies[0].HttpOnly ||
			cookies[0].SameSite != http.SameSiteStrictMode {
			t.Fatalf("sign-in cookies = %+v, want one for %s", cookies, testBase)
		}
	}
	// The redirect of a path outside the base path, which the handler
	// never passes on, goes to the base path's root.
	if got := g.signInRedirect(httptest.NewRequest(http.MethodGet, "/elsewhere", nil).URL); got != testBase+"/" {
		t.Errorf("signInRedirect outside the base path = %q", got)
	}

	// Without embedding the cookie is for "/" and the API is at the root.
	off, offSession := newTestGuard(t)
	ho := listener(t, off, opts)
	rec = do(ho, http.MethodGet, "/?token="+offSession.Token(), onHost)
	if cookies := rec.Result().Cookies(); rec.Code != http.StatusSeeOther || len(cookies) != 1 || cookies[0].Path != "/" {
		t.Fatalf("sign-in without embedding = %d, cookies %+v", rec.Code, cookies)
	}
	caps = decodeResponse[api.CapabilitiesResponse](t, do(ho, http.MethodGet, "/api/v1/capabilities", onHost, bearer(offSession.Token())), http.StatusOK)
	if caps.AllowedOrigins == nil || len(caps.AllowedOrigins) != 0 {
		t.Errorf("capabilities without embedding: allowed_origins = %#v, want []", caps.AllowedOrigins)
	}
	if rec := do(ho, http.MethodGet, "/projects/1", onHost); rec.Body.String() != "ui /projects/1" {
		t.Errorf("GET /projects/1 without embedding = %d %q", rec.Code, rec.Body)
	}
}

// No response carries the session token, except the sign-in flow (the
// URL nebi-web prints, and the cookie its redirect sets), and none allows
// another origin to read it.
func TestNoTokenInResponses(t *testing.T) {
	for _, c := range embeddingCases(t) {
		t.Run(c.name, func(t *testing.T) {
			base := strings.TrimSuffix(c.api, api.Prefix)
			fromHub := []func(*http.Request){onHost, bearer(c.s.Token()), header("Origin", testHub), header("Sec-Fetch-Site", "same-origin")}
			evil := []func(*http.Request){onHost, bearer(c.s.Token()), header("Origin", "https://evil.example"), header("Sec-Fetch-Site", "cross-site")}
			var recs []*httptest.ResponseRecorder
			for _, edits := range [][]func(*http.Request){fromHub, evil, {onHost}, {onHost, bearer("wrong")}} {
				for _, rt := range [][2]string{
					{http.MethodGet, c.api + "/version"}, {http.MethodGet, c.api + "/capabilities"},
					{http.MethodGet, c.api + "/projects"}, {http.MethodPost, c.api + "/desktop/show-window"},
					{http.MethodGet, c.api + "/no-such-route"}, {http.MethodGet, base + "/"}, {http.MethodGet, base + "/projects/1"},
					{http.MethodOptions, c.api + "/capabilities"}, {http.MethodGet, "/elsewhere"},
				} {
					recs = append(recs, do(c.h, rt[0], rt[1], edits...))
				}
			}
			for _, rec := range recs {
				if strings.Contains(rec.Body.String(), c.s.Token()) {
					t.Errorf("a %d response body carries the token: %s", rec.Code, rec.Body)
				}
				for k, vs := range rec.Header() {
					if strings.HasPrefix(strings.ToLower(k), "access-control-") {
						t.Errorf("a %d response carries %s", rec.Code, k)
					}
					for _, v := range vs {
						if strings.Contains(v, c.s.Token()) {
							t.Errorf("a %d response header %s carries the token", rec.Code, k)
						}
					}
				}
			}
			// The capabilities body is what the framed UI reads: no token.
			var caps map[string]any
			rec := do(c.h, http.MethodGet, c.api+"/capabilities", fromHub...)
			if c.on {
				if err := json.Unmarshal(rec.Body.Bytes(), &caps); err != nil || len(caps) != 4 {
					t.Errorf("capabilities = %s, want folder_picker, save_file, allowed_origins and platform only", rec.Body)
				}
			}
		})
	}
}
