package server

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"fmt"
	"net"
	"net/http"
	"net/netip"
	"net/url"
	"path"
	"slices"
	"strconv"
	"strings"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// tokenBytes is how many random bytes a session token has.
const tokenBytes = 32

// cookiePrefix starts the name of the session cookie. Cookies are scoped to
// a host, not a port, so the name ends with the port: two owners on one
// machine, each with its own data directory, must not overwrite each
// other's cookie.
const cookiePrefix = "nebi_session_"

// Session is the session token of an owner process. It is a process fence,
// not an identity: it keeps other local users and web pages off the API,
// which listens on loopback. The owner generates it when it starts and
// publishes it only in owner.json and, for nebi-web, in the sign-in URL it
// prints. It is never read from a flag and never logged.
type Session struct {
	token string
}

// NewSession generates a session token of 32 random bytes.
func NewSession() *Session {
	b := make([]byte, tokenBytes)
	// crypto/rand.Read never returns an error: it ends the program
	// instead.
	_, _ = rand.Read(b)
	return &Session{token: base64.RawURLEncoding.EncodeToString(b)}
}

// Token returns the token, to publish in owner.json or the sign-in URL.
func (s *Session) Token() string { return s.token }

// Valid reports whether candidate is the token. The comparison takes the
// same time wherever the two differ.
func (s *Session) Valid(candidate string) bool {
	return subtle.ConstantTimeCompare([]byte(candidate), []byte(s.token)) == 1
}

// String hides the token from fmt.
func (s *Session) String() string { return "server.Session{token: REDACTED}" }

// Embedding puts nebi-web behind the authenticated reverse proxy of a
// host, such as jupyter-server-proxy in JupyterLab, so that pages of the
// host can frame the client UI
// (https://github.com/nebari-dev/nebi/issues/746). The zero value turns it
// off. The desktop app is never framed and never has one.
type Embedding struct {
	// BasePath is the path nebi-web serves the client UI and the client
	// API under, such as "/user/alice/nebi"; nothing outside it is served.
	// It must pass ParseBasePath. Empty means none.
	BasePath string
	// AllowedOrigins are the public origins the host's proxy serves
	// nebi-web under, such as "https://hub.example.com". Each must pass
	// ParseOrigin. A page of an allowed origin can frame the client UI and
	// call the client API through the proxy, with everything the user can
	// do in nebi: allowing an origin trusts every page of it.
	AllowedOrigins []string
}

// Check reports the first setting of e that ParseBasePath or ParseOrigin
// refuses.
func (e Embedding) Check() error {
	if _, err := ParseBasePath(e.BasePath); err != nil {
		return err
	}
	for _, o := range e.AllowedOrigins {
		if _, err := ParseOrigin(o); err != nil {
			return err
		}
	}
	return nil
}

// ParseBasePath checks a base path given to nebi-web: "/" followed by
// plain segments, with no trailing "/"; see jobs.CheckBasePath, which
// owner.json is checked with. An empty one means none.
func ParseBasePath(p string) (string, error) {
	if err := jobs.CheckBasePath(p); err != nil {
		return "", err
	}
	return p, nil
}

// ParseOrigin checks an allowed origin given to nebi-web and returns it as
// a browser sends it in the Origin header: an http or https scheme, "://",
// a host name or IP address and an optional port, and nothing else (no
// path, not even "/", no user, query or fragment, no wildcard). The scheme
// and the host are lowercased and a default port (80 for http, 443 for
// https) is dropped, as browsers do.
func ParseOrigin(s string) (string, error) {
	bad := func(why string) (string, error) {
		return "", fmt.Errorf("allowed origin %q %s; an origin is scheme://host or scheme://host:port, such as https://hub.example.com", s, why)
	}
	if s == "" || strings.ContainsAny(s, "?#\\ \t\r\n") {
		return bad("is empty or holds a character an origin cannot have")
	}
	u, err := url.Parse(s)
	if err != nil {
		return bad("is not a URL")
	}
	scheme := strings.ToLower(u.Scheme)
	switch {
	case scheme != "http" && scheme != "https":
		return bad("does not start with http:// or https://")
	case u.Opaque != "" || u.User != nil || u.Host == "":
		return bad("has no host, or has a user name")
	case u.Path != "" || u.RawPath != "":
		return bad("has a path")
	case strings.HasSuffix(u.Host, ":"):
		return bad("has an empty port")
	}
	host, port := u.Hostname(), u.Port()
	if ip, err := netip.ParseAddr(host); err == nil {
		if ip.Zone() != "" {
			return bad("has an IPv6 zone")
		}
		if ip.Is6() && !strings.HasPrefix(u.Host, "[") {
			return bad("has an IPv6 address without brackets")
		}
	} else if host == "" || strings.IndexFunc(host, notHostChar) >= 0 ||
		strings.HasPrefix(host, ".") || strings.HasSuffix(host, ".") || strings.Contains(host, "..") {
		return bad("has a host that is not a host name or IP address")
	}
	if port != "" {
		n, err := strconv.ParseUint(port, 10, 16)
		if err != nil || n == 0 || strconv.FormatUint(n, 10) != port {
			return bad("has a port that is not a port number")
		}
		if (scheme == "http" && n == 80) || (scheme == "https" && n == 443) {
			port = ""
		}
	}
	host = strings.ToLower(host)
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	if port != "" {
		host += ":" + port
	}
	return scheme + "://" + host, nil
}

// notHostChar says whether r may not be in a host name of an allowed
// origin. Browsers send a host name in its ASCII form.
func notHostChar(r rune) bool {
	switch {
	case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z', '0' <= r && r <= '9', r == '-', r == '.':
		return false
	}
	return true
}

// originHost is the host, with its port when it has one, of an origin as
// ParseOrigin returns it: what a browser sends as Host to it.
func originHost(origin string) string {
	_, host, _ := strings.Cut(origin, "://")
	return host
}

// Guard protects the client API and the client UI on the loopback listener
// at Addr. The desktop app's own window reaches both in-process, without a
// listener, and needs no guard.
type Guard struct {
	session *Session
	addr    string
	// origin is the listener's own origin, "http://" + addr.
	origin string
	cookie string
	// basePath is Embedding.BasePath; empty for none.
	basePath string
	// allowed are the configured allowed origins, as ParseOrigin returns
	// them, in the order given, without duplicates.
	allowed []string
	// origins holds the listener's own origin and every allowed one: the
	// values of Origin a request may carry.
	origins map[string]bool
	// hosts holds the listener's address and the host of every allowed
	// origin, lowercased: the values of Host a request may carry.
	hosts map[string]bool
}

// NewGuard returns the guard for a listener bound to addr, the
// "127.0.0.1:port" that net.Listener.Addr reports, with embedding as
// configured. The zero Embedding turns it off.
func NewGuard(session *Session, addr string, embed Embedding) (*Guard, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, fmt.Errorf("guard address %q: %w", addr, err)
	}
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		return nil, fmt.Errorf("guard address %q is not a loopback IP address", addr)
	}
	basePath, err := ParseBasePath(embed.BasePath)
	if err != nil {
		return nil, err
	}
	g := &Guard{
		session:  session,
		addr:     addr,
		origin:   "http://" + addr,
		cookie:   cookiePrefix + port,
		basePath: basePath,
		origins:  map[string]bool{},
		hosts:    map[string]bool{strings.ToLower(addr): true},
	}
	g.origins[g.origin] = true
	for _, o := range embed.AllowedOrigins {
		origin, err := ParseOrigin(o)
		if err != nil {
			return nil, err
		}
		if g.origins[origin] {
			continue
		}
		g.origins[origin] = true
		g.allowed = append(g.allowed, origin)
		g.hosts[originHost(origin)] = true
	}
	return g, nil
}

// BasePath is the path the guard serves under, or "" for none.
func (g *Guard) BasePath() string { return g.basePath }

// AllowedOrigins are the configured allowed origins, as ParseOrigin
// returns them, without the listener's own origin. Empty when embedding
// is off.
func (g *Guard) AllowedOrigins() []string { return slices.Clone(g.allowed) }

// SignInURL is the one-time sign-in URL nebi-web prints, as Jupyter does:
// opening it in a browser swaps the token for the session cookie
// (see SignIn). It is under the base path.
func (g *Guard) SignInURL() string {
	return g.origin + g.basePath + "/?token=" + g.session.token
}

// Handler is what the listener serves: the client API under /api/, behind
// RequireToken, and the client UI everywhere else, both under the base
// path when there is one, all behind RequireHost. Under a base path every
// other path is a 404, and so is a path that is not clean (one with an
// empty, "." or ".." segment), which net/http would otherwise redirect to
// its clean form, possibly outside the base path. uiHandler gets the
// request with the base path still on it, apiHandler without it.
func (g *Guard) Handler(apiHandler, uiHandler http.Handler) http.Handler {
	apiHandler = g.RequireToken(apiHandler)
	if g.basePath == "" {
		mux := http.NewServeMux()
		mux.Handle("/api/", apiHandler)
		mux.Handle("/", uiHandler)
		return g.RequireHost(mux)
	}
	apiHandler = http.StripPrefix(g.basePath, apiHandler)
	return g.RequireHost(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		if !g.underBasePath(p) {
			writeJSON(w, http.StatusNotFound, api.ErrorResponse{Error: api.ErrorBody{Code: api.CodeNotFound,
				Message: "this server only serves paths under " + g.basePath, Details: map[string]any{}}})
			return
		}
		if rest := p[len(g.basePath):]; rest == "/api" || strings.HasPrefix(rest, "/api/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		uiHandler.ServeHTTP(w, r)
	}))
}

// underBasePath reports whether p is the base path, or a clean path under
// it.
func (g *Guard) underBasePath(p string) bool {
	if p != g.basePath && !strings.HasPrefix(p, g.basePath+"/") {
		return false
	}
	clean := path.Clean(p)
	if strings.HasSuffix(p, "/") {
		clean += "/"
	}
	return clean == p
}

// RequireHost refuses a request whose Host header is neither the address
// the listener is bound to nor the host of an allowed origin. A web page
// that rebinds its own DNS name to 127.0.0.1 sends its own name as Host,
// so this blocks DNS rebinding.
func (g *Guard) RequireHost(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !g.hosts[strings.ToLower(r.Host)] {
			hosts := []string{g.addr}
			for _, o := range g.allowed {
				hosts = append(hosts, originHost(o))
			}
			writeJSON(w, http.StatusForbidden, api.ErrorResponse{Error: api.ErrorBody{Code: api.CodeForbiddenHost,
				Message: "this server only answers requests for " + strings.Join(hosts, ", "), Details: map[string]any{}}})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// RequireToken lets a request through to the API only with the session
// token, either as "Authorization: Bearer <token>" or as the session
// cookie, and only from a page it allows. GET /api/v1/version is the one
// route that needs neither.
//
// The bearer header proves only that a request came from something that
// read owner.json: the CLI, or the reverse proxy of a host that embeds
// nebi-web, which adds it to every request it forwards, from any page. So,
// whatever the credential:
//
//   - Origin, when present, must be the listener's own origin or an
//     allowed one. The CLI sends none.
//   - Sec-Fetch-Site, when present, must be same-origin or none, for reads
//     too. Behind the proxy the browser computes it against the host's
//     origin, so the framed UI and the host's pages pass, and a page of
//     another site does not.
//
// A browser sends the cookie with requests from other pages on the same
// site, such as another port on 127.0.0.1, even with SameSite=Strict. So a
// request authenticated by the cookie that changes state must also carry
// an allowed Origin, which covers browsers that do not send
// Sec-Fetch-Site.
//
// No Access-Control-Allow-Origin header is ever sent: the client UI is
// served from the same origin, and other origins must not read responses.
func (g *Guard) RequireToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if isOpenRoute(r) {
			next.ServeHTTP(w, r)
			return
		}
		byCookie := false
		if auth := r.Header.Get("Authorization"); auth != "" {
			scheme, token, ok := strings.Cut(auth, " ")
			if !ok || !strings.EqualFold(scheme, "Bearer") || !g.session.Valid(strings.TrimSpace(token)) {
				g.unauthorized(w)
				return
			}
		} else {
			c, err := r.Cookie(g.cookie)
			if err != nil || !g.session.Valid(c.Value) {
				g.unauthorized(w)
				return
			}
			byCookie = true
		}
		if !g.fromAllowedPage(r, byCookie) {
			writeJSON(w, http.StatusForbidden, api.ErrorResponse{Error: api.ErrorBody{Code: api.CodeForbiddenOrigin,
				Message: "a request from a browser must come from " + strings.Join(append([]string{g.origin}, g.allowed...), " or "),
				Details: map[string]any{}}})
			return
		}
		next.ServeHTTP(w, r)
	})
}

// fromAllowedPage reports whether an authenticated request comes from the
// client UI, a page of an allowed origin, a URL the user opened, or no
// browser at all; see RequireToken. byCookie says whether the session
// cookie authenticated it.
func (g *Guard) fromAllowedPage(r *http.Request, byCookie bool) bool {
	switch site := r.Header.Values("Sec-Fetch-Site"); {
	case len(site) == 0:
		// The CLI, or a browser that does not send it: only the Origin
		// check below.
	case len(site) > 1:
		return false
	case site[0] != "same-origin" && site[0] != "none":
		// same-site or cross-site: another page, a GET too.
		return false
	}
	if origin := r.Header.Values("Origin"); len(origin) > 0 {
		return len(origin) == 1 && g.origins[origin[0]]
	}
	return !byCookie || !changesState(r.Method)
}

// SignIn handles the sign-in URL on the client UI: a GET or HEAD whose
// query holds the token. With the right token it sets the session cookie,
// HttpOnly and SameSite=Strict, for the base path, and redirects to the
// same path without the token, so the token leaves the address bar and the
// history. With a wrong one it answers 401. Other requests go to next.
func (g *Guard) SignIn(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if (r.Method != http.MethodGet && r.Method != http.MethodHead) || !q.Has("token") {
			next.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Referrer-Policy", "no-referrer")
		if !g.session.Valid(q.Get("token")) {
			w.Header().Set("Content-Type", "text/plain; charset=utf-8")
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = fmt.Fprintln(w, "This sign-in link is not valid. nebi prints a new link each time it starts; open the latest one.")
			return
		}
		http.SetCookie(w, &http.Cookie{
			Name:     g.cookie,
			Value:    g.session.token,
			Path:     g.cookiePath(),
			HttpOnly: true,
			SameSite: http.SameSiteStrictMode,
		})
		q.Del("token")
		target := g.signInRedirect(r.URL)
		if enc := q.Encode(); enc != "" {
			target += "?" + enc
		}
		http.Redirect(w, r, target, http.StatusSeeOther)
	})
}

// cookiePath is the Path of the session cookie: the base path, or "/".
func (g *Guard) cookiePath() string {
	if g.basePath == "" {
		return "/"
	}
	return g.basePath
}

// signInRedirect is the path the sign-in URL redirects to: the request's own
// path, as it was escaped, so that /a%3Fb stays one path segment. A path
// that a browser could read as another host, such as //evil.example or
// /\evil.example, or a path outside the base path, is replaced by the
// root of the base path.
func (g *Guard) signInRedirect(u *url.URL) string {
	target := u.EscapedPath()
	if !strings.HasPrefix(target, "/") || strings.HasPrefix(target, "//") || strings.HasPrefix(u.Path, "//") ||
		strings.Contains(target, `\`) || strings.Contains(u.Path, `\`) ||
		(g.basePath != "" && target != g.basePath && !strings.HasPrefix(target, g.basePath+"/")) {
		return g.basePath + "/"
	}
	return target
}

func (g *Guard) unauthorized(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="nebi"`)
	writeJSON(w, http.StatusUnauthorized, api.ErrorResponse{Error: api.ErrorBody{Code: api.CodeUnauthorized,
		Message: "a valid session token is required", Details: map[string]any{}}})
}

// isOpenRoute reports whether r is GET /api/v1/version, the one route that
// needs no token.
func isOpenRoute(r *http.Request) bool {
	return (r.Method == http.MethodGet || r.Method == http.MethodHead) && r.URL.Path == api.Prefix+"/version"
}

func changesState(method string) bool {
	switch method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return false
	}
	return true
}
