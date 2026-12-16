// Package clientapp embeds the built client app (frontend/apps/client),
// which nebi-web and the desktop app serve. Only the client binaries import
// it, so nebi-server does not carry the client app
// (https://github.com/nebari-dev/nebi/issues/742, assumption 27).
//
// `npm run build:embed` in frontend/ copies the build into dist/ here, and
// `make prepare-frontend-embed` writes an empty index.html there when only
// the Go code has to compile.
package clientapp

import (
	"embed"
	"io/fs"
)

//go:embed all:dist
var dist embed.FS

// Assets returns the client app's built files: index.html at the root and
// the hashed bundles under assets/.
func Assets() (fs.FS, error) {
	return fs.Sub(dist, "dist")
}
