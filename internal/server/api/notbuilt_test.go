package api

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"strings"
	"testing"
)

// TestNotBuiltIsNotShadowed fails when an operation is both a method of
// notBuilt and of *handlers: the method on *handlers wins, and the one in
// notbuilt.go is dead and must be deleted, so that notbuilt.go stays the
// list of what is not built.
func TestNotBuiltIsNotShadowed(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	methods := map[string]map[string]bool{"handlers": {}, "notBuilt": {}}
	fset := token.NewFileSet()
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || fn.Recv == nil || len(fn.Recv.List) != 1 {
				continue
			}
			recv := fn.Recv.List[0].Type
			if star, ok := recv.(*ast.StarExpr); ok {
				recv = star.X
			}
			if id, ok := recv.(*ast.Ident); ok && methods[id.Name] != nil {
				methods[id.Name][fn.Name.Name] = true
			}
		}
	}
	if len(methods["notBuilt"]) != len(NotBuiltOperations()) {
		t.Fatalf("read %d methods of notBuilt from the source, reflection has %d", len(methods["notBuilt"]), len(NotBuiltOperations()))
	}
	for name := range methods["notBuilt"] {
		if methods["handlers"][name] {
			t.Errorf("%s is built on *handlers and still in notbuilt.go: delete it there", name)
		}
	}
}
