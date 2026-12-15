package artifact

import (
	"os/exec"
	"strings"
	"testing"
)

// TestNoNebiPackageDatabaseOrNetwork keeps the package usable by both the
// client and the team server, which compute the same version hash and
// parse the same manifests: it must import no other nebi package (nothing
// under internal/client or internal/server in particular), and must reach
// no database and no network.
func TestNoNebiPackageDatabaseOrNetwork(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs the go tool")
	}
	out, err := exec.Command(gobin, "list", "-deps", ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	const self = "github.com/nebari-dev/nebi/internal/artifact"
	forbidden := []string{"github.com/nebari-dev/nebi/", "database/sql", "net", "gorm.io/"}
	if bad := forbiddenDeps(strings.Fields(string(out)), self, forbidden); len(bad) > 0 {
		t.Errorf("internal/artifact depends on %s", strings.Join(bad, ", "))
	}
	// The rule itself: a dependency on the client or the server is caught.
	for _, dep := range []string{"github.com/nebari-dev/nebi/internal/client/sdk", "github.com/nebari-dev/nebi/internal/server/core", "net/http"} {
		if len(forbiddenDeps([]string{self, dep}, self, forbidden)) != 1 {
			t.Errorf("%s is not caught", dep)
		}
	}
}

// forbiddenDeps returns the dependencies, other than self, that are one of
// forbidden or under one of them.
func forbiddenDeps(deps []string, self string, forbidden []string) []string {
	var bad []string
	for _, dep := range deps {
		if dep == self {
			continue
		}
		for _, f := range forbidden {
			if dep == strings.TrimSuffix(f, "/") || strings.HasPrefix(dep, strings.TrimSuffix(f, "/")+"/") {
				bad = append(bad, dep)
				break
			}
		}
	}
	return bad
}

// TestOpensNoFile keeps the package pure
// (https://github.com/nebari-dev/nebi/issues/741): it works on the content
// it is given and opens no file. The packages that open files (os, io/fs,
// path/filepath, embed) may not be imported by its own code; the standard
// library reaches os through fmt, so the dependency list cannot say this.
func TestOpensNoFile(t *testing.T) {
	gobin, err := exec.LookPath("go")
	if err != nil {
		t.Skip("needs the go tool")
	}
	out, err := exec.Command(gobin, "list", "-f", `{{join .Imports "\n"}}`, ".").Output()
	if err != nil {
		t.Fatalf("go list: %v", err)
	}
	imports := strings.Fields(string(out))
	if len(imports) == 0 {
		t.Fatal("go list named no import")
	}
	for _, imp := range imports {
		switch imp {
		case "os", "io/fs", "io/ioutil", "path/filepath", "embed", "os/exec", "syscall":
			t.Errorf("internal/artifact imports %s", imp)
		}
	}
}
