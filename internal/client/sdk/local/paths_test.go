package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
)

func TestDefaultProjectPath(t *testing.T) {
	t.Run("option wins", func(t *testing.T) {
		h := newHarness(t)
		got, err := h.svc.DefaultProjectPath("demo")
		if err != nil {
			t.Fatal(err)
		}
		if want := h.resolved(filepath.Join(h.projectsDir, "demo")); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	})
	t.Run("~/nebi-projects by default", func(t *testing.T) {
		home := t.TempDir()
		t.Setenv("HOME", home)
		t.Setenv("USERPROFILE", home)
		// The SDK reads no environment variable; entrypoints pass
		// NEBI_PROJECTS_DIR as Options.ProjectsDir.
		t.Setenv("NEBI_PROJECTS_DIR", filepath.Join(t.TempDir(), "ignored"))
		h := newHarness(t, func(o *Options) { o.ProjectsDir = "" })
		got, err := h.svc.DefaultProjectPath("demo")
		if err != nil {
			t.Fatal(err)
		}
		if want := h.resolved(filepath.Join(home, "nebi-projects", "demo")); got != want {
			t.Fatalf("got %s, want %s", got, want)
		}
	})
	t.Run("invalid name", func(t *testing.T) {
		h := newHarness(t)
		for _, n := range []string{"../escape", "Demo", ""} {
			if _, err := h.svc.DefaultProjectPath(n); !errors.Is(err, ErrInvalidName) {
				t.Errorf("%q: want ErrInvalidName, got %v", n, err)
			}
		}
	})
}

func TestResolveSymlinksOfPathThatDoesNotExistYet(t *testing.T) {
	base := t.TempDir()
	real := filepath.Join(base, "real")
	if err := os.Mkdir(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(base, "link")
	if err := os.Symlink(real, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	got, err := resolveSymlinks(filepath.Join(link, "new", "child"))
	if err != nil {
		t.Fatal(err)
	}
	realResolved, _ := filepath.EvalSymlinks(real)
	if want := filepath.Join(realResolved, "new", "child"); got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestNormalizePathExpandsHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	got, err := normalizePath("~/work/demo")
	if err != nil {
		t.Fatal(err)
	}
	want, _ := resolveSymlinks(filepath.Join(home, "work", "demo"))
	if got != want {
		t.Fatalf("got %s, want %s", got, want)
	}
}

func TestIsWithin(t *testing.T) {
	dir := filepath.FromSlash("/data/projects")
	cases := map[string]bool{
		"/data/projects/demo":       true,
		"/data/projects/a/b":        true,
		"/data/projects":            false,
		"/data/projects-other/demo": false,
		"/data":                     false,
		"/elsewhere/demo":           false,
	}
	for p, want := range cases {
		if got := isWithin(dir, filepath.FromSlash(p)); got != want {
			t.Errorf("isWithin(%s, %s) = %v, want %v", dir, p, got, want)
		}
	}
}

// caseInsensitive reports whether the filesystem holding dir ignores case
// in names, as macOS and Windows do by default.
func caseInsensitive(t *testing.T, dir string) bool {
	t.Helper()
	probe := filepath.Join(dir, "case-probe")
	if err := os.Mkdir(probe, 0o755); err != nil {
		t.Fatal(err)
	}
	defer os.Remove(probe)
	_, err := os.Stat(filepath.Join(dir, "CASE-PROBE"))
	return err == nil
}

func TestSameDirAndInside(t *testing.T) {
	base := mustResolve(t, t.TempDir())
	outer := filepath.Join(base, "outer")
	if err := os.MkdirAll(filepath.Join(outer, "inner"), 0o755); err != nil {
		t.Fatal(err)
	}
	if !mustSameDir(t, outer, outer) || mustSameDir(t, outer, filepath.Join(outer, "inner")) {
		t.Fatal("sameDir by path")
	}
	if !mustInside(t, outer, filepath.Join(outer, "inner")) || mustInside(t, outer, outer) || mustInside(t, filepath.Join(outer, "inner"), outer) {
		t.Fatal("inside by path")
	}
	if !mustInside(t, outer, filepath.Join(outer, "missing", "deeper")) {
		t.Fatal("a path that does not exist yet is inside its existing ancestor")
	}
	if mustSameDir(t, outer, filepath.Join(base, "missing")) || mustInside(t, filepath.Join(base, "missing"), filepath.Join(outer, "inner")) {
		t.Fatal("a directory that does not exist is neither the same as nor contains another")
	}

	// A path through a regular file does not exist either: stat fails with
	// "not a directory" (ENOTDIR on Unix), not "no such file", as for a
	// project whose parent directory was replaced by a file.
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	throughFile := filepath.Join(file, "project")
	if mustSameDir(t, outer, throughFile) || mustSameDir(t, throughFile, outer) ||
		mustInside(t, throughFile, filepath.Join(outer, "inner")) || mustInside(t, outer, throughFile) {
		t.Fatal("a path through a regular file is neither the same as, inside nor contains another")
	}

	link := filepath.Join(base, "link")
	if err := os.Symlink(outer, link); err == nil {
		if !mustSameDir(t, outer, link) || !mustInside(t, outer, filepath.Join(link, "inner")) {
			t.Fatal("a symlink to a directory is the same directory")
		}
	}

	if caseInsensitive(t, base) {
		upper := filepath.Join(base, "OUTER")
		if !mustSameDir(t, outer, upper) || !mustInside(t, outer, filepath.Join(upper, "inner")) || !mustInside(t, upper, filepath.Join(outer, "inner")) {
			t.Fatal("paths that differ only in case are the same directory here")
		}
	} else if mustSameDir(t, outer, filepath.Join(base, "OUTER")) {
		t.Fatal("paths that differ in case are different directories here")
	}
}

// TestSameDirAndInsideFailClosed checks that a path that cannot be checked,
// here because the directory holding it cannot be read, is an error and
// not reported as unrelated: callers use these checks, and isOrParentOf,
// to guard another project's files.
func TestSameDirAndInsideFailClosed(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot read")
	}
	base := mustResolve(t, t.TempDir())
	outer := filepath.Join(base, "outer")
	locked := filepath.Join(base, "locked")
	for _, d := range []string{outer, filepath.Join(locked, "inner")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	unreadable := filepath.Join(locked, "inner")

	if _, err := inside(outer, unreadable); err == nil {
		t.Error("inside must return an error for a path it cannot resolve")
	}
	if _, err := sameDir(outer, unreadable); err == nil {
		t.Error("sameDir must return an error for a path it cannot stat")
	}
	if _, err := inside(unreadable, filepath.Join(outer, "x")); err == nil {
		t.Error("inside must return an error for a directory it cannot stat")
	}
	if _, err := isOrParentOf(outer, unreadable); err == nil {
		t.Error("isOrParentOf must return an error for a path it cannot stat")
	}
	if _, err := isOrParentOf(unreadable, outer); err == nil {
		t.Error("isOrParentOf must return an error for a directory it cannot stat")
	}

	// A path that cannot be resolved is still inside a directory that
	// matches one of its ancestors on disk; only a check that finds no
	// match returns the error.
	alias := filepath.Join(t.TempDir(), "alias")
	if os.Symlink(base, alias) == nil {
		if !mustInside(t, base, filepath.Join(alias, "locked", "inner")) {
			t.Error("an ancestor that matches must win over a path that cannot be resolved")
		}
		if hit, err := isOrParentOf(base, filepath.Join(alias, "locked", "inner")); err != nil || !hit {
			t.Errorf("isOrParentOf: an ancestor that matches must win, got %v, %v", hit, err)
		}
	}
}

func mustSameDir(t *testing.T, a, b string) bool {
	t.Helper()
	same, err := sameDir(a, b)
	if err != nil {
		t.Fatalf("sameDir(%s, %s): %v", a, b, err)
	}
	return same
}

func mustInside(t *testing.T, dir, p string) bool {
	t.Helper()
	in, err := inside(dir, p)
	if err != nil {
		t.Fatalf("inside(%s, %s): %v", dir, p, err)
	}
	return in
}

func mustResolve(t *testing.T, p string) string {
	t.Helper()
	r, err := resolveSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// TestDataDirectoryIsProtected covers issue 703: a project directory that
// is or contains the nebi data directory is refused on create, on import
// and on delete with files, so a delete can never remove the client
// database. A data directory is guarded through a symlink too.
func TestDataDirectoryIsProtected(t *testing.T) {
	h := newHarness(t)
	db := filepath.Join(h.dataDir, "nebi-client.db")
	if err := os.MkdirAll(h.dataDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(db, []byte("database"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirs := map[string]string{
		"the data directory":          h.dataDir,
		"the data directory's parent": filepath.Dir(h.dataDir),
	}
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(filepath.Dir(h.dataDir), link); err == nil {
		dirs["a symlink to the data directory's parent"] = link
	}

	refused := func(err error) bool {
		return errors.Is(err, ErrProtectedPath) && strings.Contains(err.Error(), "the nebi data directory")
	}
	for name, dir := range dirs {
		t.Run(name, func(t *testing.T) {
			req := specRequest("refused")
			req.Path = dir
			if _, _, err := h.svc.CreateProject(context.Background(), req); !refused(err) {
				t.Errorf("create: want ErrProtectedPath for the data directory, got %v", err)
			}
			if exists(filepath.Join(dir, artifact.ManifestFile)) {
				t.Error("a refused create must not write pixi.toml")
			}

			f := &fetchCounter{spec: importedSpec()}
			ireq := importRequest("refused", f)
			ireq.Path = dir
			if _, job, err := h.svc.ImportProject(context.Background(), ireq); !refused(err) || job != nil {
				t.Errorf("import: want ErrProtectedPath for the data directory and no job, got %v, job %v", err, job)
			}
			if f.calls.Load() != 0 {
				t.Error("a refused import must not fetch")
			}

			// A row for such a directory (written by an older client or
			// inserted directly) must not be deleted with its files.
			p := &Project{Name: "stored", Path: h.resolved(dir)}
			h.insertRow(p)
			_, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
			if !refused(err) {
				t.Fatalf("delete with files: want ErrProtectedPath for the data directory, got %v", err)
			}
			if readFile(t, db) != "database" || h.pendingCount() != 0 {
				t.Fatal("a refused delete must leave the data directory in place")
			}
			if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
				t.Fatalf("delete without files after a refusal: %v", err)
			}
			if readFile(t, db) != "database" {
				t.Fatal("delete without files must keep the data directory")
			}
		})
	}
	if h.projectCount() != 0 {
		t.Fatal("a refused create or import must not insert a row")
	}
}

// TestNewNeedsAnAbsoluteDataDir covers the DataDir option: it is required
// and must be absolute, so no entrypoint can leave the data directory
// unguarded.
func TestNewNeedsAnAbsoluteDataDir(t *testing.T) {
	for _, dir := range []string{"", "relative/nebi"} {
		h := newHarness(t)
		_, err := New(Options{DB: h.db, Jobs: h.runner, Pixi: h.pixi, ProjectsDir: h.projectsDir, DataDir: dir})
		if err == nil || !strings.Contains(err.Error(), "DataDir") {
			t.Errorf("DataDir %q: want an error about DataDir, got %v", dir, err)
		}
	}
}
