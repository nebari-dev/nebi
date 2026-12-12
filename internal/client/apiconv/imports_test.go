package apiconv

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestImports keeps the package usable from the CLI: it must not depend on
// the server, the composition roots, the client UI or the embedded web
// apps, which a command that only prints a project has no use for.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-deps", "github.com/nebari-dev/nebi/internal/client/apiconv").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		"github.com/nebari-dev/nebi/internal/client/server",
		"github.com/nebari-dev/nebi/internal/client/cli",
		"github.com/nebari-dev/nebi/internal/client/web",
		"github.com/nebari-dev/nebi/internal/client/desktop",
		"github.com/nebari-dev/nebi/internal/client/boot",
		"github.com/nebari-dev/nebi/internal/client/ui",
		"github.com/nebari-dev/nebi/internal/frontend",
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
				t.Errorf("internal/client/apiconv must not import %s", dep)
			}
		}
	}
}
