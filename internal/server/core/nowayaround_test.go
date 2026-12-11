package core_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// TestNoWayAround checks acceptance criterion "No way around" of
// https://github.com/nebari-dev/nebi/issues/737: every exported function
// or method of core that takes a project ID also takes a Caller, so no
// function reads or changes a project without the role check. It reads
// the package's source, so a function a later part adds is checked
// without being listed here.
func TestNoWayAround(t *testing.T) {
	paths, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	var files []*ast.File
	for _, p := range paths {
		if strings.HasSuffix(p, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, p, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, f)
	}
	if len(files) == 0 {
		t.Fatal("no source files")
	}
	for _, v := range projectFuncsWithoutCaller(files) {
		t.Errorf("%s takes a project ID and no Caller: it must take the caller and check its role first", v)
	}
}

// TestNoWayAroundCatches checks that the check finds what it is for.
func TestNoWayAroundCatches(t *testing.T) {
	const src = `package core

type Caller struct{}
type Project struct{ ID string }
type PushRequest struct{ ProjectID uuid.UUID; Files []string }
type Wrapper struct{ Req PushRequest }
type Service struct{}
type hidden struct{}

func (s *Service) Good(ctx context.Context, caller Caller, projectID uuid.UUID) error
func (s *Service) GoodPointer(c *Caller, p Project) error
func (s *Service) NoProject(ctx context.Context, userID uuid.UUID) error
func (s *Service) unexported(projectID uuid.UUID) error
func (h hidden) Exported(projectID uuid.UUID) error
func (s *Service) ByID(ctx context.Context, projectID uuid.UUID) error
func (s *Service) ByIDs(projectIDs []uuid.UUID) error
func (s *Service) ByName(ctx context.Context, project string) error
func (s *Service) ByStruct(req PushRequest) error
func (s *Service) ByNestedStruct(w *Wrapper) error
func (s *Service) ByProject(p *Project) error
func (s *Service) Grouped(a, projectID uuid.UUID) error
func Delete(id uuid.UUID, project Project) error
`
	f, err := parser.ParseFile(token.NewFileSet(), "src.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	got := projectFuncsWithoutCaller([]*ast.File{f})
	want := []string{"Delete", "Service.ByID", "Service.ByIDs", "Service.ByName", "Service.ByNestedStruct", "Service.ByProject", "Service.ByStruct", "Service.Grouped"}
	if !slices.Equal(got, want) {
		t.Errorf("found %v, want %v", got, want)
	}
}

// projectFuncsWithoutCaller returns, sorted, the exported functions and
// the exported methods of exported types that take a project ID and no
// Caller. A parameter takes a project ID when its name contains "project"
// and its type is an ID (uuid.UUID, a string, or a pointer or slice of
// one), or when its type is Project or a struct of the package with a
// field that does, at any depth.
func projectFuncsWithoutCaller(files []*ast.File) []string {
	structs := map[string]*ast.StructType{}
	for _, f := range files {
		ast.Inspect(f, func(n ast.Node) bool {
			if ts, ok := n.(*ast.TypeSpec); ok {
				if st, ok := ts.Type.(*ast.StructType); ok {
					structs[ts.Name.Name] = st
				}
			}
			return true
		})
	}

	var carries func(name string, typ ast.Expr, seen map[string]bool) bool
	carries = func(name string, typ ast.Expr, seen map[string]bool) bool {
		base := typ
		for {
			switch b := base.(type) {
			case *ast.StarExpr:
				base = b.X
				continue
			case *ast.ArrayType:
				base = b.Elt
				continue
			}
			break
		}
		switch b := base.(type) {
		case *ast.SelectorExpr:
			if id, ok := b.X.(*ast.Ident); ok && id.Name == "uuid" && b.Sel.Name == "UUID" {
				return strings.Contains(strings.ToLower(name), "project")
			}
		case *ast.Ident:
			if b.Name == "string" {
				return strings.Contains(strings.ToLower(name), "project")
			}
			if b.Name == "Project" {
				return true
			}
			st, ok := structs[b.Name]
			if !ok || seen[b.Name] {
				return false
			}
			seen[b.Name] = true
			for _, field := range st.Fields.List {
				for _, n := range field.Names {
					if carries(n.Name, field.Type, seen) {
						return true
					}
				}
				if len(field.Names) == 0 && carries("", field.Type, seen) {
					return true
				}
			}
		}
		return false
	}
	isCaller := func(typ ast.Expr) bool {
		if s, ok := typ.(*ast.StarExpr); ok {
			typ = s.X
		}
		id, ok := typ.(*ast.Ident)
		return ok && id.Name == "Caller"
	}

	var out []string
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() {
				continue
			}
			name := fn.Name.Name
			if fn.Recv != nil {
				recv := fn.Recv.List[0].Type
				if s, ok := recv.(*ast.StarExpr); ok {
					recv = s.X
				}
				if ix, ok := recv.(*ast.IndexExpr); ok {
					recv = ix.X
				}
				id, ok := recv.(*ast.Ident)
				if !ok || !id.IsExported() {
					continue
				}
				name = id.Name + "." + name
			}
			takesProject, takesCaller := false, false
			for _, field := range fn.Type.Params.List {
				if isCaller(field.Type) {
					takesCaller = true
				}
				names := field.Names
				if len(names) == 0 {
					names = []*ast.Ident{{Name: ""}}
				}
				for _, n := range names {
					if carries(n.Name, field.Type, map[string]bool{}) {
						takesProject = true
					}
				}
			}
			if takesProject && !takesCaller {
				out = append(out, name)
			}
		}
	}
	slices.Sort(out)
	return out
}
