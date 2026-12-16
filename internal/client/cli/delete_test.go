package cli

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// createDemo creates a project called name with the flags-built manifest
// and extra create arguments, and returns its record as show --json
// prints it.
func createDemo(t *testing.T, name string, extra ...string) api.ProjectDetail {
	t.Helper()

	args := append([]string{"project", "create", name, "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"}, extra...)
	if _, printed, err := runCLI(t, args...); err != nil {
		t.Fatalf("create %s: %v\n%s", name, err, printed)
	}

	return showProject(t, name)
}

func showProject(t *testing.T, name string) api.ProjectDetail {
	t.Helper()

	stdout, printed, err := runCLI(t, "project", "show", name, "--json")
	if err != nil {
		t.Fatalf("show %s: %v\n%s", name, err, printed)
	}

	var p api.ProjectDetail
	if err := json.Unmarshal([]byte(stdout), &p); err != nil {
		t.Fatalf("show --json wrote %q: %v", stdout, err)
	}

	return p
}

// wantNoProject fails unless show reports that no project is called name.
func wantNoProject(t *testing.T, name string) {
	t.Helper()

	if _, _, err := runCLI(t, "project", "show", name); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("show %s after delete: error %v, want ErrNotFound", name, err)
	}
}

// answerAsTerminal makes the delete prompt read its answer from the
// command's stdin, as from a terminal.
func answerAsTerminal(t *testing.T) {
	t.Helper()

	orig := stdinIsTerminal
	stdinIsTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { stdinIsTerminal = orig })
}

// TestProjectDeleteKeepsFiles: without --delete-files the records go, the
// directory stays, and the command says where.
func TestProjectDeleteKeepsFiles(t *testing.T) {
	setupCLI(t)
	p := createDemo(t, "demo")

	_, stderr, printed, err := runCLIFull(t, t.Context(), strings.NewReader(""), "project", "delete", "demo")
	if err != nil {
		t.Fatalf("delete: %v\n%s", err, printed)
	}

	if want := "Its files were left in " + p.Path; !strings.Contains(stderr, want) {
		t.Errorf("stderr %q, want %q", stderr, want)
	}

	if _, err := os.Stat(filepath.Join(p.Path, "pixi.toml")); err != nil {
		t.Errorf("the files must stay: %v", err)
	}

	wantNoProject(t, "demo")
}

// TestProjectDeleteFilesForce: --delete-files --force removes the whole
// directory without asking, for a directory nebi created and for an
// existing one given with --path, files nebi did not write included.
func TestProjectDeleteFilesForce(t *testing.T) {
	setupCLI(t)

	existing := filepath.Join(t.TempDir(), "existing")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}

	for name, extra := range map[string][]string{
		"created":  nil,
		"existing": {"--path", existing},
	} {
		t.Run(name, func(t *testing.T) {
			p := createDemo(t, name, extra...)

			notes := filepath.Join(p.Path, "notes.txt")
			if err := os.WriteFile(notes, []byte("mine"), 0o644); err != nil {
				t.Fatal(err)
			}

			// stdin is not a terminal: --force must not need one.
			_, stderr, printed, err := runCLIFull(t, t.Context(), strings.NewReader(""), "project", "rm", name, "--delete-files", "--force")
			if err != nil {
				t.Fatalf("delete: %v\n%s", err, printed)
			}

			for _, want := range []string{"removes the directory " + p.Path + " and everything in it", "and removed " + p.Path} {
				if !strings.Contains(stderr, want) {
					t.Errorf("stderr %q, want %q", stderr, want)
				}
			}

			if strings.Contains(stderr, "[y/N]") {
				t.Errorf("--force must not ask, stderr %q", stderr)
			}

			if _, err := os.Stat(p.Path); !os.IsNotExist(err) {
				t.Errorf("%s must be removed: %v", p.Path, err)
			}

			wantNoProject(t, name)
		})
	}
}

// TestProjectDeleteFilesConfirm: without --force, --delete-files warns and
// asks; only "y" deletes. Without a terminal it refuses.
func TestProjectDeleteFilesConfirm(t *testing.T) {
	setupCLI(t)
	p := createDemo(t, "demo")

	// No terminal: refused, nothing changed.
	_, _, printed, err := runCLIFull(t, t.Context(), strings.NewReader("y\n"), "project", "delete", "demo", "--delete-files")
	if err == nil || !strings.Contains(err.Error(), "not a terminal") || !strings.Contains(err.Error(), "--force") {
		t.Fatalf("delete without a terminal: error %v, want a refusal that names --force\n%s", err, printed)
	}

	answerAsTerminal(t)

	for _, answer := range []string{"\n", "n\n", "yes\n", ""} {
		_, stderr, printed, err := runCLIFull(t, t.Context(), strings.NewReader(answer), "project", "delete", "demo", "--delete-files")
		if err != nil {
			t.Fatalf("answer %q: %v\n%s", answer, err, printed)
		}

		for _, want := range []string{"removes the directory " + p.Path, "[y/N]", "Aborted."} {
			if !strings.Contains(stderr, want) {
				t.Errorf("answer %q: stderr %q, want %q", answer, stderr, want)
			}
		}
	}

	if got := showProject(t, "demo"); got.ID != p.ID {
		t.Fatalf("after refusals the project is %+v, want it unchanged", got)
	}

	if _, err := os.Stat(p.Path); err != nil {
		t.Fatalf("after refusals the files must stay: %v", err)
	}

	_, stderr, printed, err := runCLIFull(t, t.Context(), strings.NewReader("y\n"), "project", "delete", "demo", "--delete-files")
	if err != nil {
		t.Fatalf("delete with y: %v\n%s", err, printed)
	}

	if !strings.Contains(stderr, "and removed "+p.Path) {
		t.Errorf("stderr %q, want the removal", stderr)
	}

	if _, err := os.Stat(p.Path); !os.IsNotExist(err) {
		t.Errorf("%s must be removed: %v", p.Path, err)
	}
}

// TestProjectDeleteProtectedPath: a project whose directory is protected is
// not deleted with --delete-files, and the error says how to delete it
// without its files.
func TestProjectDeleteProtectedPath(t *testing.T) {
	dataDir := setupCLI(t)
	p := createDemo(t, "demo")

	// Create refuses a protected directory, so point the record at the
	// projects directory by hand.
	projectsDir := os.Getenv(setup.EnvProjectsDir)

	db, err := setup.OpenDatabase(filepath.Join(dataDir, setup.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}

	if err := db.Model(&local.Project{}).Where("id = ?", p.ID).Update("path", projectsDir).Error; err != nil {
		t.Fatal(err)
	}

	if sqlDB, err := db.DB(); err == nil {
		sqlDB.Close()
	}

	_, _, printed, err := runCLIFull(t, t.Context(), strings.NewReader(""), "project", "delete", "demo", "--delete-files", "--force")
	if !errors.Is(err, local.ErrProtectedPath) {
		t.Fatalf("delete: error %v, want ErrProtectedPath\n%s", err, printed)
	}

	for _, want := range []string{projectsDir, "without --delete-files still deletes the project and leaves its files in place"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q, want %q", err, want)
		}
	}

	if _, err := os.Stat(projectsDir); err != nil {
		t.Fatalf("the projects directory must stay: %v", err)
	}

	if got := showProject(t, "demo"); got.ID != p.ID {
		t.Errorf("the project must stay, got %+v", got)
	}

	if _, _, err := runCLI(t, "project", "delete", "demo"); err != nil {
		t.Fatalf("delete without --delete-files: %v", err)
	}

	wantNoProject(t, "demo")
}

// TestProjectDeleteNotFound: a name no project has is ErrNotFound, before
// any prompt.
func TestProjectDeleteNotFound(t *testing.T) {
	setupCLI(t)
	answerAsTerminal(t)

	_, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader("y\n"), "project", "delete", "nosuch", "--delete-files")
	if !errors.Is(err, local.ErrNotFound) {
		t.Errorf("error %v, want ErrNotFound", err)
	}

	if strings.Contains(stderr, "[y/N]") {
		t.Errorf("a missing project must not be confirmed, stderr %q", stderr)
	}
}
