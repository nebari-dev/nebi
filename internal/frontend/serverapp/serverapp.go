// Package serverapp embeds the built server UI app (frontend/apps/server),
// which nebi-server serves through internal/server/ui. Only nebi-server
// imports it, so the client binaries do not carry the server app
// (https://github.com/nebari-dev/nebi/issues/742, assumption 27).
//
// `npm run build:embed` in frontend/ copies the build into dist/ here, and
// `make prepare-frontend-embed` writes an empty index.html there when only
// the Go code has to compile.
package serverapp

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets returns the server app's built files: index.html at the root and
// the hashed bundles under assets/.
func Assets() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
