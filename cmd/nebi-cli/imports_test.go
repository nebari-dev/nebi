package main

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"
)

const (
	modulePath = "github.com/nebari-dev/nebi"
	cliPackage = modulePath + "/internal/client/cli"
)

// goList runs go list with args and returns its output, one entry a line.
func goList(t *testing.T, args ...string) []string {
	t.Helper()

	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}

	out, err := osexec.Command(goBin, append([]string{"list"}, args...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list %s: %v\n%s", strings.Join(args, " "), err, out)
	}

	return strings.Fields(string(out))
}

// TestImports keeps the entry point thin
// (https://github.com/nebari-dev/nebi/issues/743, assumption 17): of
// nebi's packages it imports internal/client/cli and nothing else, so
// every command, flag and message is in that package.
func TestImports(t *testing.T) {
	imports := goList(t, "-f", `{{join .Imports "\n"}}`, ".")

	found := false
	for _, imp := range imports {
		switch {
		case imp == cliPackage:
			found = true
		case imp == modulePath || strings.HasPrefix(imp, modulePath+"/"):
			t.Errorf("cmd/nebi-cli imports %s: it may import %s and nothing else from nebi", imp, cliPackage)
		}
	}

	if !found {
		t.Errorf("cmd/nebi-cli does not import %s", cliPackage)
	}
}

// TestNoOldCLISettings checks that nothing linked into nebi names the old
// CLI's environment variables or its database
// (https://github.com/nebari-dev/nebi/issues/743, assumptions 10 and 11):
// NEBI_AUTH_TOKEN and NEBI_REMOTE_URL are not read, and nebi.db is never
// opened. TestOldDataUntouched checks the database at run time.
func TestNoOldCLISettings(t *testing.T) {
	forbidden := []string{"NEBI_AUTH_TOKEN", "NEBI_REMOTE_URL", `"nebi.db"`}

	// One line per package of nebi that the binary links: its import
	// path, its directory, then its Go files.
	lines := goList(t, "-deps", "-f",
		`{{if and (not .Standard) (eq .Module.Path "`+modulePath+`")}}{{.ImportPath}}|{{.Dir}}|{{join .GoFiles "|"}}{{end}}`, ".")
	scannedCLI := false
	for _, line := range lines {
		parts := strings.Split(line, "|")
		dir := parts[1]
		scannedCLI = scannedCLI || parts[0] == cliPackage

		for _, name := range parts[2:] {
			path := filepath.Join(dir, name)

			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}

			for _, f := range forbidden {
				if strings.Contains(string(data), f) {
					t.Errorf("%s names %s, which nebi no longer uses", path, f)
				}
			}
		}
	}

	if !scannedCLI {
		t.Fatalf("go list did not list internal/client/cli among the packages nebi links:\n%s", strings.Join(lines, "\n"))
	}
}
