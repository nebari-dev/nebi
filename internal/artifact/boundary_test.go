package artifact

import (
	"os/exec"
	"strings"
	"testing"
)

// TestNoClientDatabaseOrNetwork keeps the package usable by the team
// server, which computes the same version hash: it must not import
// anything under internal/client, and must reach no database and no
// network.
func TestNoClientDatabaseOrNetwork(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs the go tool")
	}
	out, err := exec.Command(gobin, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	forbidden := []string{"github.com/nebari-dev/nebi/internal/client", "database/sql", "net", "gorm.io/"}
	for _, dep := range strings.Fields(string(out)) {
		for _, f := range forbidden {
			if dep == f || strings.HasPrefix(dep, strings.TrimSuffix(f, "/")+"/") {
				t.Errorf("internal/artifact depends on %s", dep)
			}
		}
	}
}
