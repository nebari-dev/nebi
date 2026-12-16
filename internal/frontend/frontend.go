// Package frontend serves a built single-page app with net/http: its files,
// index.html for every other path under the base path (the SPA fallback),
// and the base path and the CSP nonces injected into index.html. It holds
// the static-serving logic both UIs share: internal/client/ui serves the
// client app with it and internal/server/ui the server UI app. The apps are
// embedded by its subpackages clientapp and serverapp, one each, so that a
// binary carries only the app it serves.
//
// It sets Cache-Control on what it serves, and no other header: each UI's
// handler owns its header policy, and puts the nonces of its content
// security policy in the request's context with WithNonces.
package frontend

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"log/slog"
	"net/http"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// Cache-Control values. Vite's hashed bundles under assets/ never change
// and are cached for a year. Everything else, index.html above all, is
// never cached, so a new build is picked up on the next load.
const (
	CacheImmutable = "public, max-age=31536000, immutable"
	CacheNoStore   = "no-store"
)

// Options configure a Handler.
type Options struct {
	// BasePath is the prefix the app is served under: "" for none, or one
	// leading "/" and no trailing one, as the composition roots clean it.
	BasePath string
	// NotFound answers a request outside the base path. Nil means a 404
	// with code not_found in the APIs' error format (see NotFound).
	NotFound http.Handler
	// Logger receives errors reading the assets. Nil means slog.Default().
	Logger *slog.Logger
}

type noncesKey struct{}

type nonces struct{ script, style string }

// WithNonces returns ctx with the nonces of the response's content
// security policy. The handler adds the script nonce to every script
// element of index.html, and to the one it injects, and puts the style
// nonce in a <meta name="csp-style-nonce"> element for the app to give to
// the style elements it adds.
func WithNonces(ctx context.Context, script, style string) context.Context {
	return context.WithValue(ctx, noncesKey{}, nonces{script: script, style: style})
}

func noncesFrom(ctx context.Context) nonces {
	n, _ := ctx.Value(noncesKey{}).(nonces)
	return n
}

// Handler serves the app in assets under opts.BasePath. A path under the
// base path that is a file of assets gets the file; a missing file under
// assets/ is a 404, as it is never a route of the app; any other path gets
// index.html, for the app's router to resolve.
func Handler(assets fs.FS, opts Options) http.Handler {
	h := &handler{assets: assets, basePath: opts.BasePath, notFound: opts.NotFound, logger: opts.Logger}
	if h.notFound == nil {
		h.notFound = http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			NotFound(w, "this server only serves paths under "+h.basePath)
		})
	}
	if h.logger == nil {
		h.logger = slog.Default()
	}
	return h
}

type handler struct {
	assets   fs.FS
	basePath string
	notFound http.Handler
	logger   *slog.Logger
}

// NotFound writes a 404 with code not_found and message in the error
// format of the client API and the server API,
// {"error":{"code":"not_found","message":...,"details":{}}}, which is
// never cached. Both APIs name the code not_found.
func NotFound(w http.ResponseWriter, message string) {
	type errorBody struct {
		Code    string         `json:"code"`
		Message string         `json:"message"`
		Details map[string]any `json:"details"`
	}
	body, _ := json.Marshal(struct {
		Error errorBody `json:"error"`
	}{errorBody{Code: "not_found", Message: message, Details: map[string]any{}}})
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", CacheNoStore)
	w.WriteHeader(http.StatusNotFound)
	_, _ = w.Write(append(body, '\n'))
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	rel, ok := h.relative(r.URL.Path)
	if !ok {
		h.notFound.ServeHTTP(w, r)
		return
	}
	name := strings.TrimPrefix(rel, "/")
	if name == "" {
		name = "index.html"
	}
	isAsset := strings.HasPrefix(name, "assets/")
	if !h.isFile(name) {
		if isAsset {
			w.Header().Set("Cache-Control", CacheNoStore)
			http.Error(w, "404 page not found", http.StatusNotFound)
			return
		}
		name = "index.html"
	}
	content, err := fs.ReadFile(h.assets, name)
	if err != nil {
		h.logger.Error("reading the UI's assets", "file", name, "error", err)
		w.Header().Set("Cache-Control", CacheNoStore)
		http.Error(w, "Error loading the UI", http.StatusInternalServerError)
		return
	}
	switch {
	case name == "index.html":
		content = h.page(content, noncesFrom(r.Context()))
	case strings.HasSuffix(name, ".css") && h.basePath != "":
		// Absolute url(/...) references in the bundled CSS, such as
		// self-hosted fonts, would resolve against the domain root and miss
		// the base path.
		content = []byte(strings.ReplaceAll(string(content), `url(/`, `url(`+h.basePath+`/`))
	}
	hdr := w.Header()
	hdr.Set("Content-Type", contentType(name))
	hdr.Set("Content-Length", strconv.Itoa(len(content)))
	if isAsset {
		hdr.Set("Cache-Control", CacheImmutable)
	} else {
		hdr.Set("Cache-Control", CacheNoStore)
	}
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(content)
}

// relative returns the path below the base path, which starts with "/" or
// is empty, and false for a path outside the base path. A path that only
// starts with the same letters, such as /nebix for /nebi, is outside.
func (h *handler) relative(p string) (string, bool) {
	if h.basePath == "" {
		return p, true
	}
	if p != h.basePath && !strings.HasPrefix(p, h.basePath+"/") {
		return "", false
	}
	return strings.TrimPrefix(p, h.basePath), true
}

func (h *handler) isFile(name string) bool {
	if !fs.ValidPath(name) {
		return false
	}
	info, err := fs.Stat(h.assets, name)
	if err != nil {
		if !errors.Is(err, fs.ErrNotExist) {
			h.logger.Warn("reading the UI's assets", "file", name, "error", err)
		}
		return false
	}
	return !info.IsDir()
}

// scriptTag matches the start of a script element.
var scriptTag = regexp.MustCompile(`<script(\s|>)`)

// page returns index.html with the response's nonces and, under a base
// path, the base path for the app (window.__NEBI_BASE_PATH__) and its
// absolute asset URLs moved under the base path. index.html is the app's
// own build, so every script in it is the app's and gets the nonce.
func (h *handler) page(content []byte, n nonces) []byte {
	html := string(content)
	nonceAttr := ""
	if n.script != "" {
		nonceAttr = ` nonce="` + n.script + `"`
		html = scriptTag.ReplaceAllString(html, `<script`+nonceAttr+`$1`)
	}
	var head []string
	if n.style != "" {
		head = append(head, `<meta name="csp-style-nonce" content="`+n.style+`" />`)
	}
	if h.basePath != "" {
		// json.Marshal escapes <, > and &, so the value cannot end the
		// script element.
		value, _ := json.Marshal(h.basePath)
		head = append(head, `<script`+nonceAttr+`>window.__NEBI_BASE_PATH__=`+string(value)+`;</script>`)
		html = strings.ReplaceAll(html, `href="/`, `href="`+h.basePath+`/`)
		html = strings.ReplaceAll(html, `src="/`, `src="`+h.basePath+`/`)
	}
	if len(head) > 0 {
		html = strings.Replace(html, "<head>", "<head>\n    "+strings.Join(head, "\n    "), 1)
	}
	return []byte(html)
}

var contentTypes = map[string]string{
	".html":        "text/html; charset=utf-8",
	".js":          "application/javascript",
	".mjs":         "application/javascript",
	".css":         "text/css; charset=utf-8",
	".json":        "application/json",
	".webmanifest": "application/manifest+json",
	".map":         "application/json",
	".svg":         "image/svg+xml",
	".png":         "image/png",
	".jpg":         "image/jpeg",
	".jpeg":        "image/jpeg",
	".ico":         "image/x-icon",
	".woff2":       "font/woff2",
	".woff":        "font/woff",
	".ttf":         "font/ttf",
	".txt":         "text/plain; charset=utf-8",
}

func contentType(name string) string {
	if t, ok := contentTypes[strings.ToLower(path.Ext(name))]; ok {
		return t
	}
	return "application/octet-stream"
}
