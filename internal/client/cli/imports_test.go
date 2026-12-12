package cli

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestImports checks the package boundary stated in the package doc: the
// CLI reaches an owner through the client API's contract, so it must not
// link the API's server, the composition roots, the UI or Wails. The tests
// of this package import the server, so a build alone would not catch a
// non-test file that does.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-deps", "github.com/nebari-dev/nebi/internal/client/cli").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		"github.com/nebari-dev/nebi/internal/client/server",
		"github.com/nebari-dev/nebi/internal/client/boot",
		"github.com/nebari-dev/nebi/internal/client/web",
		"github.com/nebari-dev/nebi/internal/client/desktop",
		"github.com/nebari-dev/nebi/internal/client/ui",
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
				t.Errorf("internal/client/cli must not import %s", dep)
			}
		}
	}
}
