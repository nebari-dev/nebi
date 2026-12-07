package setup

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestImports keeps the package a leaf: the CLI uses it in place of
// internal/client/boot so that it does not depend on the client API's
// server, the UI, the embedded web apps or the composition roots. An import
// of any of them here would bring them back into the CLI.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-deps", "github.com/nebari-dev/nebi/internal/client/setup").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		"github.com/nebari-dev/nebi/internal/client/server",
		"github.com/nebari-dev/nebi/internal/client/boot",
		"github.com/nebari-dev/nebi/internal/client/cli",
		"github.com/nebari-dev/nebi/internal/client/web",
		"github.com/nebari-dev/nebi/internal/client/desktop",
		"github.com/nebari-dev/nebi/internal/client/ui",
		"github.com/nebari-dev/nebi/internal/frontend",
		"github.com/wailsapp/",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, f := range forbidden {
			if dep == strings.TrimSuffix(f, "/") || strings.HasPrefix(dep, strings.TrimSuffix(f, "/")+"/") {
				t.Errorf("internal/client/setup must not import %s", dep)
			}
		}
	}
}
