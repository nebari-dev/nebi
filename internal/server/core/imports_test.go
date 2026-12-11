package core_test

import (
	osexec "os/exec"
	"slices"
	"strings"
	"testing"
)

const module = "github.com/nebari-dev/nebi"

// oldCompositionRoot is exempt from the boundary below: until part 4 of
// https://github.com/nebari-dev/nebi/issues/737 replaces it, the package
// internal/server is the old server's start-up code, which imports the old
// packages. Part 4 removes this exemption.
const oldCompositionRoot = module + "/internal/server"

// forbiddenForServer are the packages nothing under internal/server may
// import, directly or not: the client, and the old server's packages.
var forbiddenForServer = []string{
	module + "/internal/client",
	module + "/internal/api",
	module + "/internal/service",
	module + "/internal/models",
	module + "/internal/auth",
	module + "/internal/rbac",
	module + "/internal/db",
	module + "/internal/audit",
	module + "/internal/store",
	module + "/internal/cliclient",
}

// testIdentityProvider is the in-process identity provider of tests. A
// test-helper package under internal/server (see isTestHelper) may import
// it, to start the server with a real sign-in; it is test code, and no
// other package may import such a helper without importing authtest
// itself, which this test refuses.
const testIdentityProvider = module + "/internal/auth/authtest"

// testHelpers are the names of the test-helper packages.
var testHelpers = []string{"servertest", "apitest", "coretest", "authtest"}

// isTestHelper says whether pkg is a test-helper package, or a package
// inside one: one of its path elements is in testHelpers. A whole element
// must match, so a production package such as internal/server/latest is
// not one.
func isTestHelper(pkg string) bool {
	for _, elem := range strings.Split(pkg, "/") {
		if slices.Contains(testHelpers, elem) {
			return true
		}
	}
	return false
}

func TestIsTestHelper(t *testing.T) {
	cases := map[string]bool{
		module + "/internal/server/servertest":          true,
		module + "/internal/server/api/apitest":         true,
		module + "/internal/server/core/coretest":       true,
		module + "/internal/server/servertest/fixtures": true,
		module + "/internal/auth/authtest":              true,
		module + "/internal/server/latest":              false,
		module + "/internal/server/api/attest":          false,
		module + "/internal/server/contest/x":           false,
		module + "/internal/server/servertests":         false,
		module + "/internal/server/api":                 false,
		module + "/internal/server/core":                false,
		"test":                                          false,
	}
	for pkg, want := range cases {
		if got := isTestHelper(pkg); got != want {
			t.Errorf("isTestHelper(%q) = %v, want %v", pkg, got, want)
		}
	}
}

func matches(dep, pkg string) bool {
	return dep == pkg || strings.HasPrefix(dep, pkg+"/")
}

// TestImports checks the package boundary of
// https://github.com/nebari-dev/nebi/issues/737 (acceptance criterion
// "Imports") for every package under internal/server, so a package added
// later is checked without being listed:
//
//   - nothing imports internal/client or an old server package, except
//     that a test-helper package may import the test identity provider;
//   - internal/server/core does not import net/http;
//   - internal/server/api/apigen, which is generated, imports nothing else
//     from nebi.
func TestImports(t *testing.T) {
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	out, err := osexec.Command(goBin, "list", "-f", "{{.ImportPath}}{{range .Deps}} {{.}}{{end}}", module+"/internal/server/...").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	deps := map[string][]string{}
	for line := range strings.Lines(string(out)) {
		if f := strings.Fields(line); len(f) > 0 {
			deps[f[0]] = f[1:]
		}
	}
	if _, ok := deps[module+"/internal/server/core"]; !ok {
		t.Fatalf("go list did not list internal/server/core:\n%s", out)
	}

	for pkg, pkgDeps := range deps {
		if pkg == oldCompositionRoot {
			continue
		}
		for _, dep := range pkgDeps {
			if dep == testIdentityProvider && isTestHelper(pkg) {
				continue
			}
			for _, f := range forbiddenForServer {
				if matches(dep, f) {
					t.Errorf("%s must not import %s", pkg, dep)
				}
			}
		}
	}

	for _, dep := range deps[module+"/internal/server/core"] {
		if matches(dep, "net/http") {
			t.Errorf("internal/server/core must not import %s", dep)
		}
	}

	// apigen is added by another part and may not exist yet.
	apigen := module + "/internal/server/api/apigen"
	if apigenDeps, ok := deps[apigen]; ok {
		for _, dep := range apigenDeps {
			if matches(dep, module) {
				t.Errorf("internal/server/api/apigen must not import %s", dep)
			}
		}
	} else {
		t.Logf("%s does not exist yet", apigen)
	}

	// The exemption is still needed. When this fails, internal/server no
	// longer imports an old package: remove oldCompositionRoot.
	exempt := false
	for _, dep := range deps[oldCompositionRoot] {
		for _, f := range forbiddenForServer {
			exempt = exempt || matches(dep, f)
		}
	}
	if !exempt {
		t.Errorf("%s imports no forbidden package any more: remove its exemption", oldCompositionRoot)
	}
}
