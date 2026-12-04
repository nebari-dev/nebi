package registry

import (
	"go/parser"
	"go/token"
	osexec "os/exec"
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
			if dep == f || strings.HasPrefix(dep, f+".") {
				t.Errorf("%s must not import %s", what, dep)
			}
		}
	}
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

	imports := map[string]bool{}
	fset := token.NewFileSet()
	// The implementations and the files they use, not the whole package:
	// the service (#717) keeps its database model in this package. A new
	// implementation, such as an S3 one, adds its files here.
	for _, file := range []string{"registry.go", "reference.go", "oci.go", "oci_assets.go", "memory.go"} {
		f, err := parser.ParseFile(fset, file, nil, parser.ImportsOnly)
		if err != nil {
			t.Fatalf("parsing %s: %v", file, err)
		}
		for _, imp := range f.Imports {
			path, _ := strconv.Unquote(imp.Path.Value)
			imports[path] = true
		}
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
