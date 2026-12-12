package secrets

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestImports keeps the package a leaf below the client SDKs: sdk/registry
// and sdk/server both import it, so it imports neither of them, nor
// anything above them, nor the database.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-deps", "github.com/nebari-dev/nebi/internal/client/secrets").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		"github.com/nebari-dev/nebi/internal/client/sdk",
		"github.com/nebari-dev/nebi/internal/client/api",
		"github.com/nebari-dev/nebi/internal/client/server",
		"github.com/nebari-dev/nebi/internal/client/boot",
		"github.com/nebari-dev/nebi/internal/client/cli",
		"github.com/nebari-dev/nebi/internal/client/setup",
		"github.com/nebari-dev/nebi/internal/client/jobs",
		"github.com/nebari-dev/nebi/internal/store",
		"github.com/nebari-dev/nebi/internal/db",
		"github.com/nebari-dev/nebi/internal/models",
		"gorm.io",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, f := range forbidden {
			if dep == f || strings.HasPrefix(dep, f+"/") {
				t.Errorf("internal/client/secrets must not import %s", dep)
			}
		}
	}
}
