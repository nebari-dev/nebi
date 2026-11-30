package api

import (
	osexec "os/exec"
	"strings"
	"testing"
)

// TestImportsOnlyStandardLibrary keeps the contract free of the server: a
// client of the API, such as the CLI, reads its types without importing
// the SDK, the job runner or the router.
func TestImportsOnlyStandardLibrary(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	const self = "github.com/nebari-dev/nebi/internal/client/api"
	out, err := osexec.Command(goBin, "list", "-deps", "-f", "{{if not .Standard}}{{.ImportPath}}{{end}}", self).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	for _, dep := range strings.Fields(string(out)) {
		if dep != self {
			t.Errorf("internal/client/api must import only the standard library, but imports %s", dep)
		}
	}
}
