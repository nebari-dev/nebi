// The desktop app's Wails entry point. Wails tooling needs it at the root
// of the module; all it does is call internal/client/desktop.
package main

import (
	"os"

	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/nebari-dev/nebi/internal/client/desktop"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/nebari-dev/nebi/internal/frontend/clientapp"
)

// Version and Commit are set via ldflags at build time
var Version = "dev"
var Commit = ""

func main() {
	// Assets forwards fs.Sub's filesystem and error returns. With embed.FS
	// and the fixed valid path "dist", this call cannot currently fail; we
	// handle the error because it remains part of Assets' API.
	assets, err := clientapp.Assets()
	if err != nil {
		println("Error loading frontend:", err.Error())
		os.Exit(1)
	}
	dataDir, err := boot.DataDir()
	if err != nil {
		println("Error:", err.Error())
		os.Exit(1)
	}
	if err := desktop.Run(desktop.Options{
		DataDir:     dataDir,
		ProjectsDir: boot.ProjectsDir(),
		Version:     server.VersionInfo{NebiVersion: Version, Commit: Commit},
		Assets:      assets,
	}); err != nil {
		println("Error:", err.Error())
		os.Exit(1)
	}
}
