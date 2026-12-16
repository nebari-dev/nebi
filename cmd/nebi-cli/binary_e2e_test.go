//go:build e2e

package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"syscall"
	"testing"
	"testing/fstest"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/nebari-dev/nebi/internal/client/cli"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/pixi"
)

// These tests run the nebi binary as a user does
// (https://github.com/nebari-dev/nebi/issues/743, assumption 16), with
// fakepixi (internal/client/sdk/exec/fakepixi) in place of pixi. The commands themselves
// are tested in internal/client/cli.

const (
	testVersion = "v1.2.3-test"
	testCommit  = "abc1234"
	// secretsKey keeps the tests off the OS keyring.
	secretsKey = "binary-test-secrets-key-0123456789abcdef"
)

var (
	nebiBin string
	pixiBin string
)

func TestMain(m *testing.M) {
	os.Exit(runTests(m))
}

func runTests(m *testing.M) int {
	dir, err := os.MkdirTemp("", "nebi-binary-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)

	exe := ""
	if runtime.GOOS == "windows" {
		exe = ".exe"
	}

	nebiBin = filepath.Join(dir, "nebi"+exe)
	pixiBin = filepath.Join(dir, "pixi"+exe)

	builds := [][]string{
		{"build", "-ldflags", fmt.Sprintf("-X %s.Version=%s -X %s.Commit=%s", cliPackage, testVersion, cliPackage, testCommit), "-o", nebiBin, "."},
		{"build", "-ldflags", "-X main.version=" + pixi.MinimumVersion, "-o", pixiBin, "github.com/nebari-dev/nebi/internal/client/sdk/exec/fakepixi"},
	}
	for _, args := range builds {
		if out, err := osexec.Command("go", args...).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "go %s: %v\n%s", strings.Join(args, " "), err, out)
			return 1
		}
	}

	return m.Run()
}

// setupEnv points nebi at an empty data directory and projects directory
// of the test's own, and at fakepixi. The binary inherits the test's
// environment. It returns the data directory.
func setupEnv(t *testing.T) string {
	t.Helper()

	dataDir := filepath.Join(t.TempDir(), "data")
	t.Setenv("NEBI_DATA_DIR", dataDir)
	t.Setenv(setup.EnvProjectsDir, filepath.Join(t.TempDir(), "projects"))
	t.Setenv(setup.EnvPixiPath, pixiBin)
	t.Setenv(setup.EnvSecretsKey, secretsKey)

	return dataDir
}

// syncBuffer is a bytes.Buffer a test may read while the process writes.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()

	return b.buf.String()
}

type result struct {
	stdout, stderr string
	code           int
}

// start starts nebi with args.
func start(t *testing.T, args ...string) (*osexec.Cmd, *syncBuffer, *syncBuffer) {
	t.Helper()

	var stdout, stderr syncBuffer
	cmd := osexec.Command(nebiBin, args...)
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	if err := cmd.Start(); err != nil {
		t.Fatalf("starting nebi %s: %v", strings.Join(args, " "), err)
	}

	return cmd, &stdout, &stderr
}

// finish waits for cmd and returns what it printed and its exit code.
func finish(t *testing.T, cmd *osexec.Cmd, stdout, stderr *syncBuffer) result {
	t.Helper()

	err := cmd.Wait()

	var exitErr *osexec.ExitError
	if err != nil && !errors.As(err, &exitErr) {
		t.Fatalf("running %s: %v", strings.Join(cmd.Args, " "), err)
	}

	return result{stdout: stdout.String(), stderr: stderr.String(), code: cmd.ProcessState.ExitCode()}
}

// nebi runs nebi with args and returns what it printed and its exit code.
func nebi(t *testing.T, args ...string) result {
	t.Helper()

	cmd, stdout, stderr := start(t, args...)

	return finish(t, cmd, stdout, stderr)
}

// mustNebi runs nebi with args and fails the test unless it exits with 0.
func mustNebi(t *testing.T, args ...string) result {
	t.Helper()

	res := nebi(t, args...)
	if res.code != 0 {
		t.Fatalf("nebi %s: exit %d\nstdout:\n%s\nstderr:\n%s", strings.Join(args, " "), res.code, res.stdout, res.stderr)
	}

	return res
}

// TestVersion: nebi version and nebi --version print the version and
// commit the build set, and open nothing in the data directory.
func TestVersion(t *testing.T) {
	dataDir := setupEnv(t)

	want := fmt.Sprintf("nebi version %s (commit %s)\n", testVersion, testCommit)
	for _, args := range [][]string{{"version"}, {"--version"}} {
		res := mustNebi(t, args...)
		if res.stdout != want {
			t.Errorf("nebi %s printed %q, want %q", args[0], res.stdout, want)
		}
	}

	if _, err := os.Stat(dataDir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("nebi version touched the data directory: %v", err)
	}
}

// TestCreateAndList creates a project in an empty data directory and
// lists it.
func TestCreateAndList(t *testing.T) {
	setupEnv(t)

	mustNebi(t, "project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--package", "python")

	res := mustNebi(t, "project", "list")
	if !strings.Contains(res.stdout, "demo") {
		t.Errorf("nebi project list does not list demo:\n%s", res.stdout)
	}
}

// TestCompletion: nebi completion is cobra's own, for command and flag
// names (assumption 22).
func TestCompletion(t *testing.T) {
	setupEnv(t)

	for _, shell := range []string{"bash", "zsh", "fish", "powershell"} {
		res := mustNebi(t, "completion", shell)
		if !strings.Contains(res.stdout, "nebi") {
			t.Errorf("nebi completion %s printed no script:\n%s", shell, res.stdout)
		}
	}
}

// TestExitCodes: a command that fails with an *ExitError exits with its
// code, and with 1 on any other error.
func TestExitCodes(t *testing.T) {
	setupEnv(t)

	if res := nebi(t, "no-such-command"); res.code != 1 {
		t.Errorf("unknown command: exit %d, want 1\n%s", res.code, res.stderr)
	}

	if res := nebi(t, "project", "show", "missing"); res.code != 1 {
		t.Errorf("project show of a missing project: exit %d, want 1\n%s", res.code, res.stderr)
	}

	if runtime.GOOS == "windows" {
		t.Log("no SIGINT on Windows: the detach is not tested")
		return
	}

	// Ctrl-C detaches from a job that runs in the nebi app: Execute
	// returns an *ExitError with cli.ExitDetached, and the job keeps
	// running.
	release := filepath.Join(t.TempDir(), "release-lock")
	t.Setenv("FAKEPIXI_WAIT_FOR", release)

	app := startApp(t)
	c := appClient(t, app)

	cmd, stdout, stderr := start(t, "project", "create", "slow", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge")

	jobID := waitForJob(t, c, "slow", stderr)

	if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
		t.Fatal(err)
	}

	res := finish(t, cmd, stdout, stderr)
	if res.code != cli.ExitDetached {
		t.Fatalf("Ctrl-C on a create routed to the app: exit %d, want %d\nstderr:\n%s", res.code, cli.ExitDetached, res.stderr)
	}

	if job := getJob(t, c, jobID); job.Status != string(jobs.StatusRunning) {
		t.Errorf("after the detach the job is %s, want it still running", job.Status)
	}

	if err := os.WriteFile(release, nil, 0o600); err != nil {
		t.Fatal(err)
	}

	if job := followJob(t, c, jobID); job.Status != string(jobs.StatusCompleted) {
		t.Errorf("the create job ended %s, want completed", job.Status)
	}
}

// TestOldDataUntouched: with the old CLI's nebi.db in the data directory,
// no command reads or changes it (assumption 10), and NEBI_AUTH_TOKEN and
// NEBI_REMOTE_URL connect nothing (assumption 11).
func TestOldDataUntouched(t *testing.T) {
	dataDir := setupEnv(t)
	t.Setenv("NEBI_AUTH_TOKEN", "old-cli-token")
	t.Setenv("NEBI_REMOTE_URL", "http://127.0.0.1:9")

	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		t.Fatal(err)
	}

	oldDB := filepath.Join(dataDir, "nebi.db")
	content := []byte("SQLite format 3\x00 the old CLI's database\n")
	if err := os.WriteFile(oldDB, content, 0o600); err != nil {
		t.Fatal(err)
	}

	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(oldDB, old, old); err != nil {
		t.Fatal(err)
	}

	// Where the OS has file modes, nothing can open the file: a command
	// that tried would fail.
	if runtime.GOOS != "windows" {
		if err := os.Chmod(oldDB, 0); err != nil {
			t.Fatal(err)
		}
	}

	before, err := os.Stat(oldDB)
	if err != nil {
		t.Fatal(err)
	}

	commands := [][]string{
		{"version"},
		{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
		{"project", "list"},
		{"project", "show", "demo"},
		{"project", "version", "list", "demo"},
		{"status", "demo"},
		{"registry", "list"},
		{"job", "list"},
		{"server", "status"},
	}
	for _, args := range commands {
		res := mustNebi(t, args...)
		if strings.Contains(res.stdout+res.stderr, "127.0.0.1:9") {
			t.Errorf("nebi %s used NEBI_REMOTE_URL:\n%s%s", strings.Join(args, " "), res.stdout, res.stderr)
		}
	}

	if res := mustNebi(t, "server", "status"); !strings.Contains(res.stdout+res.stderr, "Not connected to a server") {
		t.Errorf("nebi server status with NEBI_AUTH_TOKEN and NEBI_REMOTE_URL set:\n%s%s", res.stdout, res.stderr)
	}

	after, err := os.Stat(oldDB)
	if err != nil {
		t.Fatalf("nebi.db after the commands: %v", err)
	}

	if after.Mode() != before.Mode() || !after.ModTime().Equal(before.ModTime()) || after.Size() != before.Size() {
		t.Errorf("nebi.db changed: mode %v, time %v, size %d; was %v, %v, %d",
			after.Mode(), after.ModTime(), after.Size(), before.Mode(), before.ModTime(), before.Size())
	}

	if err := os.Chmod(oldDB, 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := os.ReadFile(oldDB)
	if err != nil {
		t.Fatal(err)
	}

	if !bytes.Equal(got, content) {
		t.Errorf("nebi.db changed: %q, was %q", got, content)
	}

	// Nothing named like the old CLI's files was written next to it.
	entries, err := os.ReadDir(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	for _, e := range entries {
		if strings.HasPrefix(e.Name(), "nebi.db") && e.Name() != "nebi.db" {
			t.Errorf("the data directory has %s", e.Name())
		}
	}
}

// TestSameProjects: a project created through the nebi app's client API is
// listed by nebi project list, while the app runs (the command goes
// through the app's client API) and after it stopped (the command opens
// the database itself).
func TestSameProjects(t *testing.T) {
	setupEnv(t)

	app := startApp(t)
	c := appClient(t, app)

	created, err := c.CreateProject(t.Context(), api.CreateProjectRequest{
		Name:        "from-app",
		Description: "First version",
		Spec:        &api.ProjectSpec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
	})
	if err != nil {
		t.Fatalf("creating a project in the app: %v", err)
	}

	jobID, err := uuid.Parse(created.Job.ID)
	if err != nil {
		t.Fatal(err)
	}

	if job := followJob(t, c, jobID); job.Status != string(jobs.StatusCompleted) {
		t.Fatalf("the app's create job ended %s", job.Status)
	}

	res := mustNebi(t, "project", "list")
	if !strings.Contains(res.stdout, "from-app") {
		t.Errorf("with the app running, nebi project list does not list from-app:\n%s", res.stdout)
	}

	if strings.Contains(res.stderr, "Waiting for") {
		t.Errorf("with the app running, nebi project list waited for it instead of using its client API:\n%s", res.stderr)
	}

	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	if err := app.Shutdown(ctx); err != nil {
		t.Fatalf("stopping the app: %v", err)
	}

	res = mustNebi(t, "project", "list")
	if !strings.Contains(res.stdout, "from-app") {
		t.Errorf("with the app stopped, nebi project list does not list from-app:\n%s", res.stdout)
	}
}

// startApp starts the nebi app in this process on the test's data
// directory, as nebi-web does, with fakepixi.
func startApp(t *testing.T) *boot.Instance {
	t.Helper()

	dataDir, err := setup.DataDir()
	if err != nil {
		t.Fatal(err)
	}

	app, err := boot.Start(context.Background(), boot.Options{
		Kind:        jobs.OwnerWeb,
		DataDir:     dataDir,
		ProjectsDir: setup.ProjectsDir(),
		PixiPath:    pixiBin,
		Version:     server.VersionInfo{NebiVersion: testVersion},
		Assets: fstest.MapFS{
			"index.html": {Data: []byte("<!doctype html><html><head><title>Nebi</title></head><body></body></html>")},
		},
		Logger: slog.New(slog.NewTextHandler(io.Discard, nil)),
		Status: io.Discard,
	})
	if err != nil {
		t.Fatalf("starting the app: %v", err)
	}

	t.Cleanup(func() { _ = app.Shutdown(context.Background()) })

	return app
}

// appClient is a client of app's client API, with the session token the
// app published in owner.json.
func appClient(t *testing.T, app *boot.Instance) *cli.Client {
	t.Helper()

	dataDir, err := setup.DataDir()
	if err != nil {
		t.Fatal(err)
	}

	info, err := jobs.ReadOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	return cli.NewClient("http://"+app.Addr(), info.Token, nil)
}

// waitForJob waits until the app runs the create job of project name and
// the command has printed that it creates it, and returns the job's ID.
func waitForJob(t *testing.T, c *cli.Client, name string, stderr *syncBuffer) uuid.UUID {
	t.Helper()

	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		projects, err := c.ListProjects(t.Context())
		if err != nil {
			t.Fatal(err)
		}

		for _, p := range projects {
			if p.Name != name || p.JobID == nil || !strings.Contains(stderr.String(), "Creating project") {
				continue
			}

			id := uuid.MustParse(*p.JobID)
			if getJob(t, c, id).Status == string(jobs.StatusRunning) {
				return id
			}
		}

		time.Sleep(50 * time.Millisecond)
	}

	t.Fatalf("the app did not start the create job of %s\nstderr:\n%s", name, stderr.String())

	return uuid.Nil
}

// getJob returns the job's state now.
func getJob(t *testing.T, c *cli.Client, id uuid.UUID) api.Job {
	t.Helper()

	job, err := c.GetJob(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}

	return job
}

// followJob follows the job to its end and returns it.
func followJob(t *testing.T, c *cli.Client, id uuid.UUID) api.Job {
	t.Helper()

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()

	job, err := c.FollowJobLogs(ctx, id, 0, func(jobs.LogChunk) error { return nil })
	if err != nil {
		t.Fatalf("following job %s: %v", id, err)
	}

	return job
}
