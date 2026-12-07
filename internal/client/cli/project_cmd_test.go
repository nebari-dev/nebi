package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// setupCLI points the commands at a data directory and a projects
// directory of the test's own, and replaces pixi with fakePixi (see
// wait_test.go), so the tests need no pixi binary. It returns the data
// directory.
func setupCLI(t *testing.T) string {
	t.Helper()

	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)
	t.Setenv(boot.EnvProjectsDir, t.TempDir())
	// boot.FindPixi returns the variable as it is, so no pixi is looked up.
	t.Setenv(boot.EnvPixiPath, "fake-pixi")

	orig := newPixiRunner
	newPixiRunner = func(context.Context, string) (local.PixiRunner, error) { return fakePixi{}, nil }
	t.Cleanup(func() { newPixiRunner = orig })

	return dataDir
}

// runCLI runs the nebi command with args, as Execute does. It returns what
// the command wrote to stdout, what cobra printed (the error and, for a
// usage error, the usage text) and the command's error.
func runCLI(t *testing.T, args ...string) (stdout, printed string, err error) {
	t.Helper()

	// The commands write their data to os.Stdout.
	r, w, pipeErr := os.Pipe()
	if pipeErr != nil {
		t.Fatal(pipeErr)
	}

	origStdout := os.Stdout
	os.Stdout = w
	captured := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		captured <- string(data)
	}()

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(t.Context())

	os.Stdout = origStdout
	w.Close()
	stdout = <-captured
	r.Close()

	return stdout, out.String(), err
}

// TestProjectCommandsInProcess runs the commands the way a user would,
// with no other owner: each takes the owner lock, calls the SDK in this
// process, waits for its job and releases the lock, so the next one can
// take it.
func TestProjectCommandsInProcess(t *testing.T) {
	dataDir := setupCLI(t)

	if _, printed, err := runCLI(t, "project", "create", "demo",
		"--platform", "linux-64", "--channel", "conda-forge", "--package", "numpy>=1.26", "--tag", "v1"); err != nil {
		t.Fatalf("create: %v\n%s", err, printed)
	}

	// The create job has finished: version 1 is recorded.
	stdout, printed, err := runCLI(t, "project", "show", "demo", "--json")
	if err != nil {
		t.Fatalf("show --json: %v\n%s", err, printed)
	}

	var shown struct {
		Name          string `json:"name"`
		Path          string `json:"path"`
		State         string `json:"state"`
		LatestVersion *int   `json:"latest_version"`
		VersionCount  int    `json:"version_count"`
	}
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatalf("show --json wrote %q: %v", stdout, err)
	}

	if shown.Name != "demo" || shown.State != string(local.StateNotInstalled) ||
		shown.LatestVersion == nil || *shown.LatestVersion != 1 || shown.VersionCount != 1 {
		t.Errorf("show --json = %+v, want demo, not_installed, with version 1", shown)
	}

	if _, err := os.Stat(filepath.Join(shown.Path, artifact.LockFile)); err != nil {
		t.Errorf("the create job left no pixi.lock: %v", err)
	}

	if _, printed, err := runCLI(t, "project", "rename", "demo", "demo2"); err != nil {
		t.Fatalf("rename: %v\n%s", err, printed)
	}

	stdout, printed, err = runCLI(t, "project", "list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v\n%s", err, printed)
	}

	var listed []struct {
		Name string `json:"name"`
	}
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatalf("list --json wrote %q: %v", stdout, err)
	}

	if len(listed) != 1 || listed[0].Name != "demo2" {
		t.Errorf("list --json = %+v, want the one project demo2", listed)
	}

	stdout, printed, err = runCLI(t, "project", "list")
	if err != nil {
		t.Fatalf("list: %v\n%s", err, printed)
	}

	if !strings.HasPrefix(stdout, "NAME") || !strings.Contains(stdout, "demo2") {
		t.Errorf("list wrote %q, want a table with demo2", stdout)
	}

	// Every command released the lock.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatalf("the owner lock is still held after the commands: %v", err)
	}

	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}
}

// TestProjectCommandsLockHeld: while another process owns the database, a
// command must not run the SDK in this process. Until the routed path and
// waiting are written it fails, and changes nothing.
func TestProjectCommandsLockHeld(t *testing.T) {
	dataDir := setupCLI(t)

	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { owner.Release() })

	for _, args := range [][]string{
		{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"},
		{"project", "list"},
		{"project", "show", "demo"},
		{"project", "rename", "demo", "demo2"},
	} {
		_, printed, err := runCLI(t, args...)
		if err == nil {
			t.Fatalf("%v: want an error while the lock is held", args)
		}

		if strings.Contains(printed, "Usage:") {
			t.Errorf("%v: a held lock is not a usage error, but cobra printed:\n%s", args, printed)
		}
	}

	if _, err := os.Stat(filepath.Join(dataDir, boot.DatabaseFile)); !os.IsNotExist(err) {
		t.Errorf("a command opened the database without the lock: %v", err)
	}
}
