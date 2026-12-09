package registry

import (
	"go/parser"
	"go/token"
	osexec "os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// goListDeps returns the packages pkgs depend on, themselves included.
func goListDeps(t *testing.T, pkgs ...string) []string {
	t.Helper()
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, append([]string{"list", "-deps"}, pkgs...)...).CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	return strings.Fields(string(out))
}

func checkForbidden(t *testing.T, what string, deps, forbidden []string) {
	t.Helper()
	for _, dep := range deps {
		for _, f := range forbidden {
			if dep == f || strings.HasPrefix(dep, f+"/") {
				t.Errorf("%s must not import %s", what, dep)
			}
		}
	}
}

// serviceFiles are the files of this package that are not part of an
// implementation, and may reach the database, sdk/local and the job runner:
// the service (#717, #718, #719) keeps its database models in this package. Its secret stores do not use the
// database, but name registries by uuid.UUID, a package that depends on
// database/sql/driver.
var serviceFiles = map[string]bool{
	"browse.go":               true,
	"errors.go":               true,
	"import.go":               true,
	"publication.go":          true,
	"publish.go":              true,
	"record.go":               true,
	"secrets.go":              true,
	"secrets_file.go":         true,
	"secrets_lazy.go":         true,
	"secrets_lock_unix.go":    true,
	"secrets_lock_windows.go": true,
	"service.go":              true,
	"unpublish.go":            true,
}

// TestImports checks the package boundary from #724: sdk/registry does not
// use the old stack's packages, and neither implementation reaches the
// database, sdk/local or the job runner. An implementation holds no policy
// and no state.
func TestImports(t *testing.T) {
	checkForbidden(t, "sdk/registry", goListDeps(t, "github.com/nebari-dev/nebi/internal/client/sdk/registry"), []string{
		"github.com/nebari-dev/nebi/internal/oci",
		"github.com/nebari-dev/nebi/internal/store",
		"github.com/nebari-dev/nebi/internal/models",
	})

	// Every file but the tests and serviceFiles, so a new implementation,
	// such as an S3 one, is checked without being listed.
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for file := range serviceFiles {
		if !slices.Contains(files, file) {
			t.Errorf("serviceFiles names %s, which is not in the package", file)
		}
	}
	imports := map[string]bool{}
	fset := token.NewFileSet()
	checked := 0
	for _, file := range files {
		if strings.HasSuffix(file, "_test.go") || serviceFiles[file] {
			continue
		}
		checked++
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			imports[path] = true
		}
	}
	if checked == 0 {
		t.Fatal("no implementation files found")
	}
	var paths []string
	for path := range imports {
		paths = append(paths, path)
	}
	checkForbidden(t, "an implementation", goListDeps(t, paths...), []string{
		"database/sql",
		"gorm.io",
		"github.com/glebarez",
		"modernc.org/sqlite",
		"github.com/nebari-dev/nebi/internal/db",
		"github.com/nebari-dev/nebi/internal/client/sdk/local",
		"github.com/nebari-dev/nebi/internal/client/jobs",
	})
}
