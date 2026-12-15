// Package ui serves the server UI app (frontend/apps/server, embedded by
// internal/frontend/serverapp) for nebi-server, with the static-file and
// SPA fallback handler of internal/frontend, and holds its caching and
// header policy (https://github.com/nebari-dev/nebi/issues/742,
// assumptions 26, 28 and 32).
//
// The page is served on the API's origin, so it needs no CORS header. It
// signs in at the identity provider itself and keeps its tokens in memory
// (assumption 41), so the content security policy is what keeps a script
// injected into the page from reaching them: scripts and styles need the
// response's nonce, the page talks to its own origin and the identity
// provider's (its issuer's, and its token endpoint's once the server has
// read the provider's discovery document) and no other, and nothing may
// frame it.
//
// It holds no rule and calls nothing in internal/server/core: what the
// signed-in user may do is the API's to decide.
package ui

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/nebari-dev/nebi/internal/frontend"
)

// Options configure the handler.
type Options struct {
	// Assets is the built server UI app, serverapp.Assets() in
	// nebi-server. Required.
	Assets fs.FS
	// BasePath is server.base_path as the API cleans it: "" or one leading
	// "/" and no trailing one. The app is served under it.
	BasePath string
	// ConnectOrigins are the origins, besides its own, that the page may
	// send requests to from the start: the identity provider's issuer's,
	// for its discovery document. Each is an origin as Origin returns it.
	// Empty, with LateConnectOrigins nil, means the page talks to its own
	// origin only, as on a dummy server.
	ConnectOrigins []string
	// LateConnectOrigins, when set, returns more origins the page may
	// send requests to, which are known only once the server is running:
	// the origin of the identity provider's token endpoint, once the
	// server has read the provider's discovery document. It is called for
	// each response, so a page loaded before it returns them does not get
	// them. A value that is not an origin as Origin returns it is left
	// out, as is one that ConnectOrigins already has.
	LateConnectOrigins func() []string
	// Logger receives errors reading the assets. Nil means slog.Default().
	Logger *slog.Logger
}

// New returns the handler that serves the server UI. It answers GET and
// HEAD only. The composition root sends it every request under the base
// path that is not under the API's prefix.
func New(opts Options) (http.Handler, error) {
	if opts.Assets == nil {
		return nil, errors.New("ui: Options.Assets is required")
	}
	if opts.BasePath != "" && (!strings.HasPrefix(opts.BasePath, "/") || strings.HasSuffix(opts.BasePath, "/")) {
		return nil, fmt.Errorf("ui: the base path %q is not cleaned", opts.BasePath)
	}
	for _, o := range opts.ConnectOrigins {
		if got, err := Origin(o); err != nil || got != o {
			return nil, fmt.Errorf("ui: %q is not an origin", o)
		}
	}
	return &handler{
		static:             frontend.Handler(opts.Assets, frontend.Options{BasePath: opts.BasePath, Logger: opts.Logger}),
		connectOrigins:     opts.ConnectOrigins,
		lateConnectOrigins: opts.LateConnectOrigins,
	}, nil
}

// Origin returns the origin of an http or https URL, such as the identity
// provider's issuer: its scheme and host, with the port when it has one,
// in lower case. It is what a content security policy names to allow the
// page to fetch from that URL.
func Origin(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", err
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", fmt.Errorf("%q is not an http or https URL", rawURL)
	}
	if u.Host == "" || u.User != nil || u.Opaque != "" {
		return "", fmt.Errorf("%q has no plain host", rawURL)
	}
	// A host never has a character that would end a directive or a
	// source list, as url.Parse refuses them, but check: the value goes
	// into a header that guards the page.
	host := strings.ToLower(u.Host)
	if strings.ContainsAny(host, " ;,'\"") {
		return "", fmt.Errorf("%q has no plain host", rawURL)
	}
	return scheme + "://" + host, nil
}

type handler struct {
	static             http.Handler
	connectOrigins     []string
	lateConnectOrigins func() []string
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	hdr := w.Header()
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		hdr.Set("Allow", "GET, HEAD")
		hdr.Set("Cache-Control", frontend.CacheNoStore)
		http.Error(w, "405 method not allowed", http.StatusMethodNotAllowed)
		return
	}
	scriptNonce, styleNonce := nonce(), nonce()
	hdr.Set("Content-Security-Policy", h.contentSecurityPolicy(scriptNonce, styleNonce))
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("X-Content-Type-Options", "nosniff")
	// Browsers that know frame-ancestors ignore it.
	hdr.Set("X-Frame-Options", "DENY")
	hdr.Set("Cross-Origin-Opener-Policy", "same-origin")
	hdr.Set("Permissions-Policy", "accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=()")
	// The static handler sets Cache-Control: immutable for the hashed
	// bundles, no-store for the page and everything else.
	h.static.ServeHTTP(w, r.WithContext(frontend.WithNonces(r.Context(), scriptNonce, styleNonce)))
}

// contentSecurityPolicy is the policy of one response. Only the page's own
// scripts and styles, which carry the response's nonce or come from its
// origin, run; style attributes do not apply; the page sends requests to
// its own origin and the identity provider's issuer and token endpoint;
// forms post to its own
// origin; and nothing frames it.
func (h *handler) contentSecurityPolicy(scriptNonce, styleNonce string) string {
	connect := "connect-src 'self'"
	if origins := h.connectSources(); len(origins) > 0 {
		connect += " " + strings.Join(origins, " ")
	}
	return strings.Join([]string{
		"default-src 'self'",
		"base-uri 'none'",
		"object-src 'none'",
		"frame-ancestors 'none'",
		"script-src 'self' 'nonce-" + scriptNonce + "'",
		"style-src 'self' 'nonce-" + styleNonce + "'",
		"style-src-elem 'self' 'nonce-" + styleNonce + "'",
		"style-src-attr 'none'",
		"img-src 'self' data: blob:",
		"font-src 'self' data:",
		connect,
		"manifest-src 'self'",
		"form-action 'self'",
	}, "; ")
}

// connectSources are the origins of connect-src besides 'self':
// ConnectOrigins, then each of LateConnectOrigins that is an origin and
// not already there.
func (h *handler) connectSources() []string {
	if h.lateConnectOrigins == nil {
		return h.connectOrigins
	}
	late := h.lateConnectOrigins()
	if len(late) == 0 {
		return h.connectOrigins
	}
	origins := slices.Clone(h.connectOrigins)
	for _, o := range late {
		if got, err := Origin(o); err == nil && got == o && !slices.Contains(origins, o) {
			origins = append(origins, o)
		}
	}
	return origins
}

// nonce returns 128 random bits, base64 encoded, for one response.
func nonce() string {
	var b [16]byte
	// crypto/rand.Read never returns an error: it ends the program
	// instead.
	_, _ = rand.Read(b[:])
	return base64.RawStdEncoding.EncodeToString(b[:])
}
