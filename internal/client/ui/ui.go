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

	"github.com/gin-gonic/gin"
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
	p := policy{}
	if opts.Guard != nil {
		p.basePath = opts.Guard.BasePath()
		p.frameAncestors = opts.Guard.AllowedOrigins()
	}
	if gin.Mode() == gin.DebugMode {
		gin.SetMode(gin.ReleaseMode)
	}
	engine := gin.New()
	engine.Use(gin.Recovery(), p.headers)
	static := frontend.Handler(opts.Assets, frontend.Options{BasePath: p.basePath, Logger: logger})
	engine.NoRoute(func(c *gin.Context) {
		// The client API and its docs are not the UI's: a path under them
		// that reaches the UI is a 404, not the app.
		rel := strings.TrimPrefix(c.Request.URL.Path, p.basePath)
		if strings.HasPrefix(rel, "/api") || strings.HasPrefix(rel, "/docs") {
			c.JSON(http.StatusNotFound, gin.H{"error": "Not found"})
			return
		}
		static.ServeHTTP(c.Writer, c.Request)
	})

	var h http.Handler = engine
	if opts.Guard != nil {
		h = opts.Guard.SignIn(h)
	}
	return h, nil
}

// policy is the header policy of one UI handler.
type policy struct {
	// basePath is the path the UI is served under, or "" for none.
	basePath string
	// frameAncestors are the origins allowed to frame the UI. Empty means
	// none may.
	frameAncestors []string
}

// headers sets the loopback header and caching policy. The UI is served
// to one user, sends no referrer, and talks to its own origin only. It is
// never framed, unless nebi-web is embedded behind a host's proxy: then
// pages of the allowed origins may frame it, and no other. Vite's hashed
// assets never change and are cached for a year; index.html, which the
// SPA fallback serves for every route, is never cached, so a new build is
// picked up on the next load.
func (p policy) headers(c *gin.Context) {
	scriptNonce, styleNonce := nonce(), nonce()
	c.Request = c.Request.WithContext(frontend.WithNonces(c.Request.Context(), scriptNonce, styleNonce))

	h := c.Writer.Header()
	h.Set("Content-Security-Policy", p.contentSecurityPolicy(scriptNonce, styleNonce))
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	if len(p.frameAncestors) == 0 {
		h.Set("X-Frame-Options", "DENY")
	} else {
		// Browsers that know frame-ancestors ignore it; it names no
		// origin, so the CSP is what lets the allowed origins in.
		h.Set("X-Frame-Options", "SAMEORIGIN")
	}
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	h.Set("Permissions-Policy", "accelerometer=(), camera=(), geolocation=(), gyroscope=(), magnetometer=(), microphone=(), payment=(), usb=()")
	if strings.HasPrefix(c.Request.URL.Path, p.basePath+"/assets/") {
		h.Set("Cache-Control", "public, max-age=31536000, immutable")
	} else {
		h.Set("Cache-Control", "no-store")
	}
	c.Next()
}

func (p policy) contentSecurityPolicy(scriptNonce, styleNonce string) string {
	frameAncestors := "'none'"
	if len(p.frameAncestors) > 0 {
		frameAncestors = strings.Join(p.frameAncestors, " ")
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
