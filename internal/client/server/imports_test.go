package server

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestImports checks the package boundary from #680: the client API server
// is built by the composition roots and must not depend on them, on the
// CLI or on Wails.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-deps", "github.com/nebari-dev/nebi/internal/client/server").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		"github.com/nebari-dev/nebi/internal/client/web",
		"github.com/nebari-dev/nebi/internal/client/desktop",
		"github.com/nebari-dev/nebi/internal/client/cli",
		"github.com/nebari-dev/nebi/internal/client/boot",
		"github.com/nebari-dev/nebi/internal/client/ui",
		"github.com/nebari-dev/nebi/cmd",
		"github.com/wailsapp/",
		// The server SDK reaches a nebi server through its generated
		// client: nothing links the team server, its stand-in, or the
		// old client's packages
		// (https://github.com/nebari-dev/nebi/issues/734).
		"github.com/nebari-dev/nebi/internal/server",
		"github.com/nebari-dev/nebi/internal/api",
		"github.com/nebari-dev/nebi/internal/store",
		"github.com/nebari-dev/nebi/internal/cliclient",
		"github.com/nebari-dev/nebi/internal/models",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, f := range forbidden {
			if dep == strings.TrimSuffix(f, "/") || strings.HasPrefix(dep, strings.TrimSuffix(f, "/")+"/") {
				t.Errorf("internal/client/server must not import %s", dep)
			}
		}
	}
}
