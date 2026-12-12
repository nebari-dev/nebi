package server

import (
	"go/parser"
	"go/token"
	osexec "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

// TestImports checks the package boundary of
// https://github.com/nebari-dev/nebi/issues/734: sdk/server does not use the
// old client's packages, nor sdk/registry (the two SDKs share the secret
// store through internal/client/secrets), and takes nothing from
// internal/server outside its tests. Its calls to a server go through the
// client generated into serverapi; only tests use the stand-in server in
// internal/server/api/apitest.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-deps", "github.com/nebari-dev/nebi/internal/client/sdk/server").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		"github.com/nebari-dev/nebi/internal/store",
		"github.com/nebari-dev/nebi/internal/models",
		"github.com/nebari-dev/nebi/internal/cliclient",
		"github.com/nebari-dev/nebi/internal/client/sdk/registry",
		"github.com/nebari-dev/nebi/internal/server",
	}
	for _, dep := range strings.Fields(string(out)) {
		for _, f := range forbidden {
			if dep == f || strings.HasPrefix(dep, f+"/") {
				t.Errorf("sdk/server must not import %s", dep)
			}
		}
	}

	// go list -deps leaves test files out; check the package's own files
	// directly too, so a file with a build tag is not missed.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			for _, bad := range forbidden {
				if path == bad || strings.HasPrefix(path, bad+"/") {
					t.Errorf("%s imports %s", file, path)
				}
			}
		}
	}
}
