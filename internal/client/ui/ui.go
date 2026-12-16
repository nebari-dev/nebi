// Package ui serves the client UI app (clientapp.Assets()) for the
// process that owns the client database, with the static-file and SPA
// fallback handler of internal/frontend, and holds the caching and header
// policy for serving it on loopback.
package ui

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/nebari-dev/nebi/internal/frontend"
)

// Options configures the UI handler.
type Options struct {
	// Assets is the built client app, usually clientapp.Assets().
	// Required.
	Assets fs.FS
	// Guard, when set, makes the handler accept the sign-in URL: it swaps
	// the token in the URL for the session cookie (server.Guard.SignIn). It
	// also brings the guard's embedding: the UI is served under its base
	// path, and its allowed origins may frame it. The desktop app's
	// in-process handler has no listener and no guard, so it is never
	// framed.
	Guard *server.Guard
	// Logger receives errors reading the assets. Nil means slog.Default().
	Logger *slog.Logger
}

// New returns the handler that serves the client UI. Requests under /api
// (under the base path, when there is one) are not its business: it
// answers them with 404.
func New(opts Options) (http.Handler, error) {
	if opts.Assets == nil {
		return nil, errors.New("ui: Options.Assets is required")
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.Default()
	}
	h := &handler{logger: logger}
	if opts.Guard != nil {
		h.basePath = opts.Guard.BasePath()
		h.frameAncestors = opts.Guard.AllowedOrigins()
	}
	h.static = frontend.Handler(opts.Assets, frontend.Options{BasePath: h.basePath, Logger: logger})

	var handler http.Handler = h
	if opts.Guard != nil {
		handler = opts.Guard.SignIn(handler)
	}
	return handler, nil
}

// handler serves the UI with the header policy of one UI handler.
type handler struct {
	// basePath is the path the UI is served under, or "" for none.
	basePath string
	// frameAncestors are the origins allowed to frame the UI. Empty means
	// none may.
	frameAncestors []string
	static         http.Handler
	logger         *slog.Logger
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	defer h.recover(w, r)
	r = h.headers(w, r)
	// The client API and its docs are not the UI's: a path under them
	// that reaches the UI is a 404, not the app.
	rel := strings.TrimPrefix(r.URL.Path, h.basePath)
	if strings.HasPrefix(rel, "/api") || strings.HasPrefix(rel, "/docs") {
		frontend.NotFound(w, "no route "+r.URL.Path)
		return
	}
	h.static.ServeHTTP(w, r)
}

// recover turns a panic in the handler into a 500, logged, so that one
// request cannot take the process down. http.ErrAbortHandler, which aborts
// the response on purpose, is passed on to net/http.
func (h *handler) recover(w http.ResponseWriter, r *http.Request) {
	v := recover()
	if v == nil {
		return
	}
	if v == http.ErrAbortHandler {
		panic(v)
	}
	h.logger.Error("serving the UI panicked", "path", r.URL.Path, "panic", v)
	w.WriteHeader(http.StatusInternalServerError)
}

// headers sets the loopback header and caching policy, and returns r with
// the nonces of its content security policy. The UI is served to one
// user, sends no referrer, and talks to its own origin only. It is never
// framed, unless nebi-web is embedded behind a host's proxy: then pages of
// the allowed origins may frame it, and no other. Vite's hashed assets
// never change and are cached for a year; index.html, which the SPA
// fallback serves for every route, is never cached, so a new build is
// picked up on the next load.
func (h *handler) headers(w http.ResponseWriter, r *http.Request) *http.Request {
	scriptNonce, styleNonce := nonce(), nonce()
	hdr := w.Header()
	hdr.Set("Content-Security-Policy", h.contentSecurityPolicy(scriptNonce, styleNonce))
	hdr.Set("Referrer-Policy", "no-referrer")
	hdr.Set("X-Content-Type-Options", "nosniff")
	if len(h.frameAncestors) == 0 {
		hdr.Set("X-Frame-Options", "DENY")
	} else {
		// Browsers that know frame-ancestors ignore it; it names no
		// origin, so the CSP is what lets the allowed origins in.
		hdr.Set("X-Frame-Options", "SAMEORIGIN")
	}
	hdr.Set("Cross-Origin-Opener-Policy", "same-origin")
	hdr.Set("Permissions-Policy", "accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=()")
	if strings.HasPrefix(r.URL.Path, h.basePath+"/assets/") {
		hdr.Set("Cache-Control", frontend.CacheImmutable)
	} else {
		hdr.Set("Cache-Control", frontend.CacheNoStore)
	}
	return r.WithContext(frontend.WithNonces(r.Context(), scriptNonce, styleNonce))
}

func (h *handler) contentSecurityPolicy(scriptNonce, styleNonce string) string {
	frameAncestors := "'none'"
	if len(h.frameAncestors) > 0 {
		frameAncestors = strings.Join(h.frameAncestors, " ")
	}
	return strings.Join([]string{
		"default-src 'self'",
		"base-uri 'none'",
		"object-src 'none'",
		"frame-ancestors " + frameAncestors,
		"script-src 'self' 'nonce-" + scriptNonce + "'",
		"style-src 'self' 'nonce-" + styleNonce + "'",
		"style-src-elem 'self' 'nonce-" + styleNonce + "'",
		"style-src-attr 'none'",
		"img-src 'self' data: blob:",
		"font-src 'self' data:",
		"connect-src 'self'",
		"manifest-src 'self'",
		"form-action 'self'",
	}, "; ")
}

func nonce() string {
	var b [16]byte
	// crypto/rand.Read never returns an error: it ends the program
	// instead.
	_, _ = rand.Read(b[:])
	return base64.RawStdEncoding.EncodeToString(b[:])
}
