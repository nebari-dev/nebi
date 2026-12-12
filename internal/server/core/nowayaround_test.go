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

// serviceMethodsWithoutCaller are the exported methods of Service that
// take no Caller, each with the reason it needs none. Every other exported
// method of Service must take one. An entry is a decision: add one only
// for a method that cannot read or change a project.
var serviceMethodsWithoutCaller = map[string]string{
	"SignIn":       "it makes the Caller, from the claims of a verified token",
	"LoadCaller":   "it makes the Caller, from the ID of a user whose token SignIn has applied",
	"Anonymous":    "it makes the Caller of a server with authentication disabled",
	"Ping":         "it reads no row: it says whether the database answers, for GET /health",
	"AuthDisabled": "it reads no row: it returns the option the service was made with",
}

// TestNoWayAround checks acceptance criterion "No way around" of
// https://github.com/nebari-dev/nebi/issues/737: every exported method of
// Service takes a Caller, except those in serviceMethodsWithoutCaller, so
// no method reads or changes a project without the role check, whatever
// its parameters are called. Every other exported function or method of
// core that takes a project ID also takes a Caller. It reads the package's
// source, so a function a later part adds is checked without being listed
// here.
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
	missing, stale := funcsWithoutCaller(files, serviceMethodsWithoutCaller)
	for _, v := range missing {
		t.Errorf("%s takes no Caller: it must take the caller and check its role first, or be listed in serviceMethodsWithoutCaller with the reason it needs none", v)
	}
	for _, v := range stale {
		t.Errorf("serviceMethodsWithoutCaller lists %s, which is not an exported method of Service without a Caller: remove it", v)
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
type Other struct{}
type hidden struct{}

func (s *Service) Good(ctx context.Context, caller Caller, projectID uuid.UUID) error
func (s *Service) GoodPointer(c *Caller, p Project) error
func (s Service) ByValue(ctx context.Context, c Caller) error
func (s *Service) Allowed(ctx context.Context, userID uuid.UUID) error
func (s *Service) AllowedWithCaller(ctx context.Context, c Caller) error
func (s *Service) NoProject(ctx context.Context, userID uuid.UUID) error
func (s *Service) Delete(ctx context.Context, id uuid.UUID) error
func (s *Service) Rename(ctx context.Context, name string) error
func (s Service) Close() error
func (s *Service) unexported(projectID uuid.UUID) error
func (h hidden) Exported(projectID uuid.UUID) error
func (s *Service) ByID(ctx context.Context, projectID uuid.UUID) error
func (s *Service) ByStruct(req PushRequest) error
func (o Other) ByNestedStruct(w *Wrapper) error
func (o *Other) ByProject(p *Project) error
func (o Other) ByName(ctx context.Context, project string) error
func (o Other) NoProject(id uuid.UUID) error
func Delete(id uuid.UUID, project Project) error
func Open(dsn string) error
`
	f, err := parser.ParseFile(token.NewFileSet(), "src.go", src, 0)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]string{"Allowed": "a reason", "AllowedWithCaller": "a reason", "Gone": "a reason"}
	missing, stale := funcsWithoutCaller([]*ast.File{f}, allowed)
	want := []string{
		"Delete", "Other.ByName", "Other.ByNestedStruct", "Other.ByProject",
		"Service.ByID", "Service.ByStruct", "Service.Close", "Service.Delete", "Service.NoProject", "Service.Rename",
	}
	if !slices.Equal(missing, want) {
		t.Errorf("found %v, want %v", missing, want)
	}
	if want := []string{"AllowedWithCaller", "Gone"}; !slices.Equal(stale, want) {
		t.Errorf("stale %v, want %v", stale, want)
	}
}

// funcsWithoutCaller returns, sorted, what takes no Caller and must:
//
//   - every exported method of Service whose name is not in allowed;
//   - every other exported function, and exported method of an exported
//     type, that takes a project ID. A parameter takes a project ID when
//     its name contains "project" and its type is an ID (uuid.UUID, a
//     string, or a pointer or slice of one), or when its type is Project
//     or a struct of the package with a field that does, at any depth.
//
// It also returns, sorted, the names in allowed that are not an exported
// method of Service without a Caller.
func funcsWithoutCaller(files []*ast.File, allowed map[string]string) (missing, stale []string) {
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

	withoutCaller := map[string]bool{} // exported methods of Service
	for _, f := range files {
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || !fn.Name.IsExported() {
				continue
			}
			name, recvType := fn.Name.Name, ""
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
				recvType = id.Name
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
			switch {
			case takesCaller:
			case recvType == "Service":
				withoutCaller[name] = true
				if _, ok := allowed[name]; !ok {
					missing = append(missing, "Service."+name)
				}
			case takesProject && recvType != "":
				missing = append(missing, recvType+"."+name)
			case takesProject:
				missing = append(missing, name)
			}
		}
	}
	for name := range allowed {
		if !withoutCaller[name] {
			stale = append(stale, name)
		}
	}
	slices.Sort(missing)
	slices.Sort(stale)
	return missing, stale
}
