package local

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// A path that cannot be a project directory is refused with ErrInvalidPath,
// and the refused create leaves no project and creates nothing.
func TestCreateInvalidPath(t *testing.T) {
	h := newHarness(t)
	base := h.resolved(t.TempDir())
	file := filepath.Join(base, "file")
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	refused := func(t *testing.T, path string) error {
		t.Helper()
		req := specRequest("refused")
		req.Path = path
		_, _, err := h.svc.CreateProject(context.Background(), req)
		if !errors.Is(err, ErrInvalidPath) {
			t.Fatalf("CreateProject at %s: %v, want ErrInvalidPath", path, err)
		}
		if n := h.projectCount(); n != 0 {
			t.Fatalf("a refused create left %d project rows", n)
		}
		return err
	}

	t.Run("an existing file", func(t *testing.T) {
		refused(t, file)
		if got := readFile(t, file); got != "x" {
			t.Fatalf("the file was changed to %q", got)
		}
	})
	t.Run("under an existing file", func(t *testing.T) {
		refused(t, filepath.Join(file, "sub"))
	})

	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Log("skipping the cases that need a directory the test cannot write to")
		return
	}
	readOnly := filepath.Join(base, "read-only")
	if err := os.Mkdir(readOnly, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(readOnly, 0o755) })

	t.Run("a directory that cannot be created", func(t *testing.T) {
		dir := filepath.Join(readOnly, "sub")
		// The cause stays in the chain for a caller that wants it.
		if err := refused(t, dir); !errors.Is(err, fs.ErrPermission) {
			t.Fatalf("error %v does not carry the permission error", err)
		}
		if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the directory was created: %v", err)
		}
	})
	t.Run("an existing directory that cannot be written to", func(t *testing.T) {
		refused(t, readOnly)
		if _, err := os.Stat(filepath.Join(readOnly, artifact.ManifestFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("a pixi.toml was written: %v", err)
		}
	})
}
