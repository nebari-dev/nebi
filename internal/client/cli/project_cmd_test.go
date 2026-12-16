package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// setupCLI points the commands at a data directory and a projects
// directory of the test's own, and replaces pixi with fakePixi (see
// wait_test.go), so the tests need no pixi binary. It returns the data
// directory.
func setupCLI(t *testing.T) string {
	t.Helper()

	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)
	t.Setenv(setup.EnvProjectsDir, t.TempDir())
	// setup.FindPixi returns the variable as it is, so no pixi is looked up.
	t.Setenv(setup.EnvPixiPath, "fake-pixi")
	// Registry passwords go to the mock keyring (see TestMain), whatever
	// the environment the tests run in sets.
	t.Setenv(setup.EnvSecretsKey, "")

	orig := newPixiRunner
	newPixiRunner = func(context.Context, string) (local.PixiRunner, error) { return fakePixi{}, nil }
	t.Cleanup(func() { newPixiRunner = orig })

	// No test opens a browser. A test that follows a sign-in sets its own.
	origBrowser := openBrowser
	openBrowser = func(string) error { return errNoBrowser }
	t.Cleanup(func() { openBrowser = origBrowser })

	return dataDir
}

// runCLI runs the nebi command with args, as Execute does. It returns what
// the command wrote to stdout, what cobra printed (the error and, for a
// usage error, the usage text) and the command's error.
func runCLI(t *testing.T, args ...string) (stdout, printed string, err error) {
	t.Helper()

	stdout, _, printed, err = runCLIFull(t, t.Context(), strings.NewReader(""), args...)

	return stdout, printed, err
}

// runCLIFull is runCLI with the command's context and stdin, and it also
// returns what the command wrote to stderr.
func runCLIFull(t *testing.T, ctx context.Context, stdin io.Reader, args ...string) (stdout, stderr, printed string, err error) {
	t.Helper()

	// The commands write their data to os.Stdout and their messages to
	// os.Stderr.
	restoreStdout, outCaptured := captureFile(t, &os.Stdout)
	restoreStderr, errCaptured := captureFile(t, &os.Stderr)

	var out bytes.Buffer
	cmd := newRootCmd()
	cmd.SetOut(&out)
	cmd.SetErr(&out)
	cmd.SetIn(stdin)
	cmd.SetArgs(args)
	err = cmd.ExecuteContext(ctx)

	restoreStdout()
	restoreStderr()

	return <-outCaptured, <-errCaptured, out.String(), err
}

// captureFile points *f at a pipe. restore puts *f back and closes the
// pipe's writer; captured then receives what was written.
func captureFile(t *testing.T, f **os.File) (restore func(), captured <-chan string) {
	t.Helper()

	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}

	orig := *f
	*f = w
	ch := make(chan string, 1)
	go func() {
		data, _ := io.ReadAll(r)
		r.Close()
		ch <- string(data)
	}()

	return func() {
		*f = orig
		w.Close()
	}, ch
}

// TestProjectCommandsInProcess runs the commands the way a user would,
// with no other owner: each takes the owner lock, calls the SDK in this
// process, waits for its job and releases the lock, so the next one can
// take it.
func TestProjectCommandsInProcess(t *testing.T) {
	dataDir := setupCLI(t)

	if _, printed, err := runCLI(t, "project", "create", "demo", "-d", "First version",
		"--platform", "linux-64", "--channel", "conda-forge", "--package", "numpy>=1.26", "--tag", "v1"); err != nil {
		t.Fatalf("create: %v\n%s", err, printed)
	}

	// The create job has finished: the first version is recorded.
	stdout, printed, err := runCLI(t, "project", "show", "demo", "--json")
	if err != nil {
		t.Fatalf("show --json: %v\n%s", err, printed)
	}

	var shown struct {
		Name            string  `json:"name"`
		Path            string  `json:"path"`
		State           string  `json:"state"`
		LatestVersionID *string `json:"latest_version_id"`
		VersionCount    int     `json:"version_count"`
	}
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatalf("show --json wrote %q: %v", stdout, err)
	}

	if shown.Name != "demo" || shown.State != string(local.StateNotInstalled) ||
		shown.LatestVersionID == nil || !versionIDPattern.MatchString(*shown.LatestVersionID) || shown.VersionCount != 1 {
		t.Errorf("show --json = %+v, want demo, not_installed, with one version and its whole ID", shown)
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

	var listed api.ProjectList
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatalf("list --json wrote %q: %v", stdout, err)
	}

	if len(listed.Projects) != 1 || listed.Projects[0].Name != "demo2" {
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

// project list names the installed version, and the latest version when
// Install latest is offered, in its table and its --json.
func TestProjectListShowsInstalledAndLatestVersions(t *testing.T) {
	setupCLI(t)

	mustRun(t, "project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--install")

	stdout, _ := mustRun(t, "project", "show", "demo", "--json")

	var shown api.ProjectDetail
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}

	// The fake pixi installs nothing: the environment is made here.
	if err := os.MkdirAll(filepath.Join(shown.Path, ".pixi", "envs"), 0o755); err != nil {
		t.Fatal(err)
	}

	mustRun(t, "project", "version", "create", "demo", "--from", "latest", "-m", "Added seaborn")

	stdout, _ = mustRun(t, "project", "list", "--json")

	var listed api.ProjectList
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil {
		t.Fatal(err)
	}

	p := listed.Projects[0]
	if !p.OfferInstallLatest || p.InstalledVersion == nil || p.LatestVersion == nil || p.LatestVersion.Description != "Added seaborn" {
		t.Fatalf("list --json = %+v, want Install latest offered for “Added seaborn”", p)
	}

	stdout, _ = mustRun(t, "project", "list")

	installed := "(" + local.ShortID(p.InstalledVersion.ID) + ")"
	latest := "“Added seaborn” (" + local.ShortID(p.LatestVersion.ID) + ")"

	if !strings.Contains(stdout, "INSTALLED_VERSION") || !strings.Contains(stdout, "INSTALL_LATEST") ||
		!strings.Contains(stdout, installed) || !strings.Contains(stdout, latest) {
		t.Fatalf("list wrote %q, want the installed version %s and the latest %s", stdout, installed, latest)
	}

	// Installing the latest takes the offer away: the row names it as
	// installed and offers nothing.
	mustRun(t, "project", "install", "demo", "--version", "latest")

	stdout, _ = mustRun(t, "project", "list")
	if strings.Contains(stdout, installed) || strings.Count(stdout, latest) != 1 {
		t.Fatalf("list wrote %q, want %s installed and nothing offered", stdout, latest)
	}
}

// TestProjectCommandsWaitWhileLockHeld: while another CLI command owns
// the database, a command waits for it, names its PID, and never runs the
// SDK in this process. Here the owner never lets go, so each command waits
// until its context ends, and changes nothing.
func TestProjectCommandsWaitWhileLockHeld(t *testing.T) {
	dataDir := setupCLI(t)

	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	t.Cleanup(func() { owner.Release() })

	if err := owner.Publish(jobs.OwnerInfo{Kind: jobs.OwnerCLI, NebiVersion: "test", ClientAPIVersion: api.ClientAPIVersion}); err != nil {
		t.Fatal(err)
	}

	for _, args := range [][]string{
		{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
		{"project", "list"},
		{"project", "show", "demo"},
		{"project", "rename", "demo", "demo2"},
		{"project", "delete", "demo"},
		{"project", "delete", "demo", "--delete-files"},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 3*ownerPollInterval)
		_, stderr, printed, err := runCLIFull(t, ctx, strings.NewReader(""), args...)
		cancel()

		if !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("%v: error %v, want it to wait until its context ends", args, err)
		}

		if want := fmt.Sprintf("Waiting for another nebi command (PID %d)", os.Getpid()); strings.Count(stderr, want) != 1 {
			t.Errorf("%v: stderr %q, want %q once", args, stderr, want)
		}

		if strings.Contains(printed, "Usage:") {
			t.Errorf("%v: a held lock is not a usage error, but cobra printed:\n%s", args, printed)
		}
	}

	if _, err := os.Stat(filepath.Join(dataDir, setup.DatabaseFile)); !os.IsNotExist(err) {
		t.Errorf("a command opened the database without the lock: %v", err)
	}
}

// TestProjectCommandWaitsThenRuns: a command that waits for another CLI
// command runs in this process once that command releases the lock.
func TestProjectCommandWaitsThenRuns(t *testing.T) {
	dataDir := setupCLI(t)

	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	if err := owner.Publish(jobs.OwnerInfo{Kind: jobs.OwnerCLI, NebiVersion: "test", ClientAPIVersion: api.ClientAPIVersion}); err != nil {
		t.Fatal(err)
	}

	status := newSyncBuffer()
	type opened struct {
		s   handle
		err error
	}
	done := make(chan opened, 1)
	go func() {
		s, err := openHandle(t.Context(), status)
		done <- opened{s, err}
	}()

	status.waitFor(t, fmt.Sprintf("(PID %d)", os.Getpid()))

	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}

	select {
	case o := <-done:
		if o.err != nil {
			t.Fatal(o.err)
		}

		if _, ok := o.s.(*service); !ok {
			t.Errorf("projects %T, want the in-process service", o.s)
		}

		if err := o.s.close(); err != nil {
			t.Fatal(err)
		}
	case <-time.After(timeout):
		t.Fatal("the command did not take the lock after it was released")
	}
}

// TestProjectErrorsNameTheCommandOnce: an error names the command that
// failed and then the cause, with no second prefix in between.
func TestProjectErrorsNameTheCommandOnce(t *testing.T) {
	setupCLI(t)

	for _, name := range []string{"demo", "other"} {
		if _, printed, err := runCLI(t, "project", "create", name, "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"); err != nil {
			t.Fatalf("create %s: %v\n%s", name, err, printed)
		}
	}

	testcases := []struct {
		args    []string
		want    string
		wantErr error
	}{
		{
			args:    []string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			want:    `project create failed: project name is already taken: "demo"`,
			wantErr: local.ErrNameTaken,
		},
		{
			args:    []string{"project", "create", "noplatform", "-d", "First version", "--channel", "conda-forge"},
			want:    "project create failed: at least one platform is required",
			wantErr: local.ErrNoPlatform,
		},
		{
			args:    []string{"project", "show", "missing"},
			want:    `project show failed: project "missing" not found`,
			wantErr: local.ErrNotFound,
		},
		{
			args:    []string{"project", "rename", "missing", "new"},
			want:    `project rename failed: project "missing" not found`,
			wantErr: local.ErrNotFound,
		},
		{
			args:    []string{"project", "rename", "demo", "other"},
			want:    `project rename failed: project name is already taken: "other"`,
			wantErr: local.ErrNameTaken,
		},
	}

	for _, tc := range testcases {
		t.Run(strings.Join(tc.args, " "), func(t *testing.T) {
			_, printed, err := runCLI(t, tc.args...)
			if err == nil {
				t.Fatal("want an error")
			}

			if err.Error() != tc.want {
				t.Errorf("error %q, want %q", err, tc.want)
			}

			if !errors.Is(err, tc.wantErr) {
				t.Errorf("error %q does not match %v", err, tc.wantErr)
			}

			if strings.Contains(printed, "Usage:") {
				t.Errorf("not a usage error, but cobra printed:\n%s", printed)
			}
		})
	}
}

// TestProjectCreateUsageErrors: a wrong combination of flags prints the
// usage text; a manifest file that cannot be read does not, because the
// flags were right.
func TestProjectCreateUsageErrors(t *testing.T) {
	dataDir := setupCLI(t)

	manifest := filepath.Join(t.TempDir(), "pixi.toml")
	if err := os.WriteFile(manifest, []byte("[workspace]\nname = \"x\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	empty := filepath.Join(t.TempDir(), "empty.toml")
	if err := os.WriteFile(empty, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	testcases := []struct {
		name      string
		args      []string
		wantUsage bool
		wantErrIs error
	}{
		{name: "no description", args: []string{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"}, wantUsage: true, wantErrIs: errProjectDescriptionRequired},
		{name: "blank description", args: []string{"project", "create", "demo", "-d", " \t", "--platform", "linux-64", "--channel", "conda-forge"}, wantUsage: true, wantErrIs: errProjectDescriptionRequired},
		{name: "no manifest input", args: []string{"project", "create", "demo", "-d", "First version"}, wantUsage: true},
		{name: "from-file with platform", args: []string{"project", "create", "demo", "-d", "First version", "--from-file", manifest, "--platform", "linux-64"}, wantUsage: true},
		{name: "bad package", args: []string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--package", "numpy>="}, wantUsage: true, wantErrIs: artifact.ErrInvalid},
		{name: "missing manifest file", args: []string{"project", "create", "demo", "-d", "First version", "--from-file", filepath.Join(t.TempDir(), "missing.toml")}, wantErrIs: fs.ErrNotExist},
		{name: "manifest file is a directory", args: []string{"project", "create", "demo", "-d", "First version", "--from-file", t.TempDir()}},
		{name: "manifest file is empty", args: []string{"project", "create", "demo", "-d", "First version", "--from-file", empty}, wantErrIs: errEmptyManifest},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			_, printed, err := runCLI(t, tc.args...)
			if err == nil {
				t.Fatal("want an error")
			}

			if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
				t.Errorf("error %q does not match %v", err, tc.wantErrIs)
			}

			if got := strings.Contains(printed, "Usage:"); got != tc.wantUsage {
				t.Errorf("usage printed = %v, want %v; cobra printed:\n%s", got, tc.wantUsage, printed)
			}
		})
	}

	// None of these got as far as taking the lock and opening the database.
	if _, err := os.Stat(filepath.Join(dataDir, setup.DatabaseFile)); !os.IsNotExist(err) {
		t.Errorf("a create with bad input opened the database: %v", err)
	}
}

// failingPixi is fakePixi with a lock or an install that fails.
type failingPixi struct {
	fakePixi
	lockErr    error
	installErr error
}

func (f failingPixi) Lock(ctx context.Context, dir string, out io.Writer) error {
	if f.lockErr != nil {
		return f.lockErr
	}

	return f.fakePixi.Lock(ctx, dir, out)
}

func (f failingPixi) Install(ctx context.Context, dir string, out io.Writer) error {
	if f.installErr != nil {
		return f.installErr
	}

	return f.fakePixi.Install(ctx, dir, out)
}

// TestProjectCreateJobFails: when the create job fails, the error gives
// the job's reason, and what it says about the project is true. A job that
// failed in the lock left a project with no versions, which can only be
// removed. One that failed in the install recorded a version first, so the
// project is usable and the error must not say to remove it.
func TestProjectCreateJobFails(t *testing.T) {
	testcases := []struct {
		name        string
		pixi        failingPixi
		wantInError []string
		notInError  string
		wantState   local.State
		wantCount   int
	}{
		{
			name:        "lock",
			pixi:        failingPixi{lockErr: errors.New("no candidates for nosuchpkg")},
			wantInError: []string{"project create failed: ", "no candidates for nosuchpkg", "remove it with 'nebi project delete demo'"},
			wantState:   local.StateLockFailed,
		},
		{
			name:        "install",
			pixi:        failingPixi{installErr: errors.New("disk is full")},
			wantInError: []string{"project create failed: ", "disk is full", "is created with version ", "not installed"},
			notInError:  "nebi project delete",
			wantState:   local.StateInstallFailed,
			wantCount:   1,
		},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			setupCLI(t)
			newPixiRunner = func(context.Context, string) (local.PixiRunner, error) { return tc.pixi, nil }

			_, printed, err := runCLI(t, "project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--install")
			if err == nil {
				t.Fatal("want an error")
			}

			for _, want := range tc.wantInError {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q, want it to contain %q", err, want)
				}
			}

			if tc.notInError != "" && strings.Contains(err.Error(), tc.notInError) {
				t.Errorf("error %q, want it without %q", err, tc.notInError)
			}

			if strings.Contains(printed, "Usage:") {
				t.Errorf("not a usage error, but cobra printed:\n%s", printed)
			}

			stdout, printed, err := runCLI(t, "project", "show", "demo", "--json")
			if err != nil {
				t.Fatalf("show --json: %v\n%s", err, printed)
			}

			var shown struct {
				State        local.State `json:"state"`
				VersionCount int         `json:"version_count"`
			}
			if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
				t.Fatalf("show --json wrote %q: %v", stdout, err)
			}

			if shown.State != tc.wantState || shown.VersionCount != tc.wantCount {
				t.Errorf("project is %s with %d versions, want %s with %d", shown.State, shown.VersionCount, tc.wantState, tc.wantCount)
			}
		})
	}
}

// TestProjectCreatePackageCommaIsNotAList: --package takes one package per
// flag. A value with a comma is passed on as one package, which the SDK
// refuses as a package name, and nothing is created.
func TestProjectCreatePackageCommaIsNotAList(t *testing.T) {
	setupCLI(t)

	_, printed, err := runCLI(t, "project", "create", "demo", "-d", "First version",
		"--platform", "linux-64", "--channel", "conda-forge", "--package", "numpy,scipy")
	if err == nil {
		t.Fatal("want an error: numpy,scipy is not a package name")
	}

	if !errors.Is(err, local.ErrInvalidManifest) || !strings.Contains(err.Error(), `invalid package name "numpy,scipy"`) {
		t.Errorf("error %q, want ErrInvalidManifest naming the package \"numpy,scipy\"", err)
	}

	if strings.Contains(printed, "Usage:") {
		t.Errorf("not a usage error, but cobra printed:\n%s", printed)
	}

	stdout, printed, err := runCLI(t, "project", "list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v\n%s", err, printed)
	}

	// No project is an empty list in the envelope, as GET /projects
	// answers it: never null, never a bare array.
	var empty map[string]json.RawMessage
	if err := json.Unmarshal([]byte(stdout), &empty); err != nil {
		t.Fatalf("list --json wrote %q: %v", stdout, err)
	}

	if len(empty) != 1 || strings.TrimSpace(string(empty["projects"])) != "[]" {
		t.Errorf("list --json wrote %q, want {\"projects\": []}", stdout)
	}
}

// TestProjectCreateRelativePath: a relative --path is the directory under
// the working directory of the command.
func TestProjectCreateRelativePath(t *testing.T) {
	setupCLI(t)
	t.Chdir(t.TempDir())

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	// The SDK stores the path with symlinks resolved.
	if cwd, err = filepath.EvalSymlinks(cwd); err != nil {
		t.Fatal(err)
	}

	if _, printed, err := runCLI(t, "project", "create", "demo", "-d", "First version",
		"--platform", "linux-64", "--channel", "conda-forge", "--path", filepath.Join("work", "demo")); err != nil {
		t.Fatalf("create: %v\n%s", err, printed)
	}

	stdout, printed, err := runCLI(t, "project", "show", "demo", "--json")
	if err != nil {
		t.Fatalf("show --json: %v\n%s", err, printed)
	}

	var shown struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatalf("show --json wrote %q: %v", stdout, err)
	}

	if want := filepath.Join(cwd, "work", "demo"); shown.Path != want {
		t.Errorf("project path %s, want %s", shown.Path, want)
	}

	if _, err := os.Stat(filepath.Join(cwd, "work", "demo", artifact.ManifestFile)); err != nil {
		t.Errorf("no pixi.toml under the working directory: %v", err)
	}
}

// jsonKeys returns the keys of the JSON object in data, with their raw
// values.
func jsonKeys(t *testing.T, data []byte) map[string]json.RawMessage {
	t.Helper()

	var m map[string]json.RawMessage
	if err := json.Unmarshal(data, &m); err != nil {
		t.Fatalf("%q is not a JSON object: %v", data, err)
	}

	return m
}

// wantAPIKeys checks that got, an object a command printed, has exactly the
// keys the client API sends for apiType, so --json is the same whichever
// process ran the command. The client API sends an ID that is not set as
// null and never leaves its key out; nullKeys are the ones not set here.
func wantAPIKeys(t *testing.T, got []byte, apiType any, nullKeys ...string) {
	t.Helper()

	encoded, err := json.Marshal(apiType)
	if err != nil {
		t.Fatal(err)
	}

	want, have := jsonKeys(t, encoded), jsonKeys(t, got)
	for key := range want {
		if _, ok := have[key]; !ok {
			t.Errorf("--json has no %q key; the client API sends it", key)
		}
	}

	for key := range have {
		if _, ok := want[key]; !ok {
			t.Errorf("--json has a %q key the client API does not send", key)
		}
	}

	for _, key := range nullKeys {
		if _, ok := want[key]; !ok {
			t.Fatalf("%q is not a key of %T; fix the test", key, apiType)
		}

		if value, ok := have[key]; ok && string(value) != "null" {
			t.Errorf("--json has %q: %s, want null", key, value)
		}
	}
}

// TestProjectJSONIsTheClientAPIs: list --json and show --json print what
// GET /projects and GET /projects/{name} answer, null fields included.
func TestProjectJSONIsTheClientAPIs(t *testing.T) {
	setupCLI(t)

	if _, printed, err := runCLI(t, "project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"); err != nil {
		t.Fatalf("create: %v\n%s", err, printed)
	}

	// The project has no job the runner keeps and nothing installed.
	stdout, printed, err := runCLI(t, "project", "show", "demo", "--json")
	if err != nil {
		t.Fatalf("show --json: %v\n%s", err, printed)
	}

	wantAPIKeys(t, []byte(stdout), api.ProjectDetail{}, "job_id", "installed_version_id", "last_installed_version_id")

	var detail api.ProjectDetail

	dec := json.NewDecoder(strings.NewReader(stdout))
	dec.DisallowUnknownFields()

	if err := dec.Decode(&detail); err != nil {
		t.Fatalf("show --json is not an api.ProjectDetail: %v\n%s", err, stdout)
	}

	if detail.Name != "demo" || detail.State != string(local.StateNotInstalled) || detail.VersionCount != 1 ||
		detail.LatestVersionID == nil || !versionIDPattern.MatchString(*detail.LatestVersionID) || detail.ServerLinks == nil {
		t.Errorf("show --json = %+v, want demo, not_installed, one version with its whole ID, remotes []", detail)
	}

	stdout, printed, err = runCLI(t, "project", "list", "--json")
	if err != nil {
		t.Fatalf("list --json: %v\n%s", err, printed)
	}

	// The list is the body of GET /projects: the same envelope with the
	// same keys, holding the same summaries.
	wantAPIKeys(t, []byte(stdout), api.ProjectList{})

	var listed struct {
		Projects []json.RawMessage `json:"projects"`
	}
	if err := json.Unmarshal([]byte(stdout), &listed); err != nil || len(listed.Projects) != 1 {
		t.Fatalf("list --json wrote %q (%v), want an api.ProjectList of one project", stdout, err)
	}

	wantAPIKeys(t, listed.Projects[0], api.ProjectSummary{}, "job_id")
}
