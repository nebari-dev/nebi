package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// installStep is one step of runInstallScript: prepare, when set, changes
// files first, and args, when set, returns the command to run.
type installStep struct {
	prepare func()
	args    func() []string
}

func cmdArgs(args ...string) func() []string { return func() []string { return args } }

// appendToFile appends text to the file at path.
func appendToFile(t *testing.T, path, text string) {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, append(data, text...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// runInstallScript runs project install and uninstall, with each version
// form and each refusal, against the test's data directory, whose pixi is a
// gatedPixi on gateDir. It returns what each command printed and returned,
// normalized, and its error.
func runInstallScript(t *testing.T, gateDir string, normalize func(string) string) ([]commandResult, []error) {
	t.Helper()

	projectsDir := os.Getenv(setup.EnvProjectsDir)
	demoDir := filepath.Join(projectsDir, "demo")

	// The SDK stores project paths with symbolic links resolved, such as
	// /private/var for /var on macOS.
	resolved := realPath(projectsDir)
	normalizeAll := func(s string) string { return normalize(strings.ReplaceAll(s, resolved, projectsDir)) }

	var first string
	versionArgs := func(ref func() string) func() []string {
		return func() []string { return []string{"project", "install", "demo", "--version", ref()} }
	}

	touch := func(name string) func() {
		return func() {
			if err := os.WriteFile(filepath.Join(gateDir, name), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	script := []installStep{
		{args: cmdArgs("project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first")},
		{prepare: func() { first = *showProject(t, "demo").LatestVersionID }, args: cmdArgs("project", "install", "demo")},
		{args: cmdArgs("project", "install", "demo", "--version", "first")},
		{args: versionArgs(func() string { return first })},
		{args: versionArgs(func() string { return first[:8] })},
		{args: cmdArgs("project", "install", "demo", "--version", "latest")},
		{args: cmdArgs("project", "install", "demo", "--version", "nosuch")},
		{args: cmdArgs("project", "install", "demo", "--version", "abc")},
		{args: cmdArgs("project", "install", "demo", "--version", "")},
		{prepare: func() { appendToFile(t, filepath.Join(demoDir, artifact.ManifestFile), "# an edit\n") }, args: cmdArgs("project", "install", "demo")},
		{args: cmdArgs("project", "install", "demo", "--force")},
		{args: cmdArgs("project", "uninstall", "demo")},
		{args: cmdArgs("project", "uninstall", "demo")},
		{prepare: touch("demo.fail-install"), args: cmdArgs("project", "install", "demo")},
		{prepare: func() { release(t, gateDir, "demo.fail-install") }, args: cmdArgs("project", "uninstall", "demo")},
		{prepare: touch("broken.fail-lock"), args: cmdArgs("project", "create", "broken", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge")},
		{args: cmdArgs("project", "install", "broken")},
		{args: cmdArgs("project", "uninstall", "broken")},
		{prepare: func() {
			if err := os.RemoveAll(demoDir); err != nil {
				t.Fatal(err)
			}
		}, args: cmdArgs("project", "install", "demo")},
		{args: cmdArgs("project", "install", "nosuch")},
		{args: cmdArgs("project", "uninstall", "nosuch")},
	}

	results := make([]commandResult, len(script))
	errs := make([]error, len(script))

	for i, step := range script {
		if step.prepare != nil {
			step.prepare()
		}

		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), step.args()...)

		r := commandResult{stdout: normalizeAll(stdout), stderr: normalizeAll(stderr), exit: exitCode(err)}
		if err != nil {
			r.err = normalizeAll(err.Error())
		}

		results[i], errs[i] = r, err
	}

	return results, errs
}

// useGatedPixi makes the commands in this process run a gatedPixi on a
// gate directory of the test's own, which it returns.
func useGatedPixi(t *testing.T) string {
	t.Helper()

	gateDir := t.TempDir()
	orig := newPixiRunner
	newPixiRunner = func(context.Context, string) (local.PixiRunner, error) { return gatedPixi{dir: gateDir}, nil }
	t.Cleanup(func() { newPixiRunner = orig })

	return gateDir
}

// TestInstallCommandsRouted: project install and uninstall print the same
// output and return the same errors and exit codes in this process, where
// each command takes the owner lock and calls the SDK, and while an app
// owns the database, where they go through its client API in a second
// process. Every version form works, and every refusal and failed job is
// reported with a clear message.
func TestInstallCommandsRouted(t *testing.T) {
	// In this process.
	dataDir := setupCLI(t)
	gateDir := useGatedPixi(t)
	inProcess, inProcessErrs := runInstallScript(t, gateDir, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)))

	// Every command released the lock.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatalf("the owner lock is still held after the commands: %v", err)
	}

	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}

	// Through a second process that owns another data directory.
	dataDir = setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	gateDir, _ = startGatedOwnerHelper(t, dataDir)
	routed, routedErrs := runInstallScript(t, gateDir, normalizer(dataDir, projectsDir))

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	wantErr := map[int]struct {
		is   error
		text string
	}{
		6:  {local.ErrNotFound, `project install failed: not found: no tag or version "nosuch" in project demo`},
		7:  {local.ErrInvalidRequest, `"abc" is too short`},
		8:  {local.ErrInvalidRequest, "name a version by tag or ID"},
		9:  {local.ErrWorkingCopyModified, "working copy has changes that are in no version: pixi.toml in <projects>/demo; run 'nebi project install demo --force' to overwrite them, or 'nebi project version create demo' to record them as a version first"},
		12: {local.ErrNotInstalled, "project uninstall failed: project is not installed"},
		13: {nil, "project install failed: the install job failed: pixi install: pixi install failed"},
		15: {nil, "the create job failed"},
		16: {local.ErrNoVersions, "project install failed: project has no versions"},
		17: {local.ErrNotInstalled, "project is not installed"},
		18: {local.ErrWorkingCopyMissing, "working copy is missing: project directory <projects>/demo is gone"},
		19: {local.ErrNotFound, `project "nosuch" not found`},
		20: {local.ErrNotFound, `project "nosuch" not found`},
	}

	for i, r := range routed {
		want, ok := wantErr[i]
		if ok != (r.err != "") || !strings.Contains(r.err, want.text) {
			t.Errorf("command %d: error %q, want %q", i, r.err, want.text)
		}

		if want.is != nil {
			for path, errs := range map[string][]error{"in process": inProcessErrs, "routed": routedErrs} {
				if !errors.Is(errs[i], want.is) {
					t.Errorf("command %d %s: error %v does not match %v", i, path, errs[i], want.is)
				}
			}
		}
	}

	for _, i := range []int{1, 2, 3, 4, 5, 10} {
		wantContains(t, "install", routed[i].stderr, `Installed version <version> of project "demo"`)
	}

	wantContains(t, "install --version", routed[2].stderr, `Installing version <version> of project "demo" in <projects>/demo`)
	wantContains(t, "install without --version", routed[1].stderr, `Installing project "demo" in <projects>/demo`)
	wantContains(t, "uninstall", routed[11].stderr, `Uninstalled project "demo"; its pixi.toml and pixi.lock stay in <projects>/demo`)
	// A failed job prints its log, then its error.
	wantContains(t, "failed install", routed[13].stderr, "install demo: failing\n")
	wantContains(t, "uninstall after a failed install", routed[14].stderr, `Uninstalled project "demo"`)

	// The routed commands never opened this process's database.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// TestInstallVersionForms: --version installs the version a full ID, a
// unique prefix, a tag or latest names, and not another one.
func TestInstallVersionForms(t *testing.T) {
	dataDir := setupCLI(t)
	p := createDemo(t, "demo", "--tag", "first")
	first := *p.LatestVersionID

	// A second version, recorded through the SDK while no command runs.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	s, err := newService(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}

	appendToFile(t, filepath.Join(p.Path, artifact.ManifestFile), "# second\n")
	res, err := s.sdk.CreateResolvedVersion(t.Context(), uuid.MustParse(p.ID), "second", []string{"second"})
	if err != nil {
		t.Fatal(err)
	}

	second := res.Version.ID
	if err := s.close(); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		ref, want string
	}{
		{"first", first},
		{second, second},
		{first[:8], first},
		{"latest", second},
		{first, first},
		{"second", second},
	} {
		mustRun(t, "project", "install", "demo", "--version", tt.ref)

		if got := showProject(t, "demo").InstalledVersionID; got == nil || *got != tt.want {
			t.Errorf("--version %s installed %v, want %s", tt.ref, got, tt.want)
		}
	}

	// Without --version, the version installed last is installed again.
	mustRun(t, "project", "uninstall", "demo")
	mustRun(t, "project", "install", "demo")

	if got := showProject(t, "demo").InstalledVersionID; got == nil || *got != second {
		t.Errorf("install without --version installed %v, want the last installed %s", got, second)
	}
}

// TestInstallRefusesBusyProjectRouted: while a job for the project runs in
// the app, install and uninstall are refused, and the message names the
// job to follow or cancel.
func TestInstallRefusesBusyProjectRouted(t *testing.T) {
	dataDir := setupCLI(t)
	gateDir, c := startGatedOwnerHelper(t, dataDir)
	t.Cleanup(func() { release(t, gateDir, "demo") })

	p := createDemo(t, "demo")
	hold(t, gateDir, "demo")

	job, err := c.InstallProject(t.Context(), uuid.MustParse(p.ID), api.InstallRequest{})
	if err != nil {
		t.Fatal(err)
	}

	waitJobStatus(t, c, job.ID, jobs.StatusRunning)

	for _, args := range [][]string{{"project", "install", "demo"}, {"project", "uninstall", "demo"}} {
		_, _, err := runCLI(t, args...)
		if !errors.Is(err, local.ErrProjectBusy) {
			t.Fatalf("%v: error %v, want ErrProjectBusy", args, err)
		}

		if want := "follow the job with 'nebi job logs --follow " + job.ID + "', or cancel it with 'nebi job cancel " + job.ID + "'"; !strings.Contains(err.Error(), want) {
			t.Errorf("%v: error %q, want %q", args, err, want)
		}
	}
}

// TestInstallFailedJobRouted: an install whose files are edited while its
// job is pending fails when the job starts, changes nothing, and the
// command prints the job's error, which is the only place that says why,
// and exits non-zero.
func TestInstallFailedJobRouted(t *testing.T) {
	dataDir := setupCLI(t)
	gateDir, c := startGatedOwnerHelper(t, dataDir)

	p := createDemo(t, "demo")
	mustRun(t, "project", "install", "demo")

	// Two held creates take both of the runner's slots, so the install
	// waits.
	createHeld(t, c, gateDir, "held1", jobs.StatusRunning)
	createHeld(t, c, gateDir, "held2", jobs.StatusRunning)
	t.Cleanup(func() {
		release(t, gateDir, "held1")
		release(t, gateDir, "held2")
	})

	type result struct {
		stderr string
		err    error
	}

	done := make(chan result, 1)
	go func() {
		_, stderr, _, err := runCLIFull(t, context.Background(), strings.NewReader(""), "project", "install", "demo")
		done <- result{stderr, err}
	}()

	var pending api.Job
	for deadline := time.Now().Add(timeout); pending.ID == ""; time.Sleep(10 * time.Millisecond) {
		list, err := c.ListJobs(t.Context(), jobs.ListFilter{Types: []jobs.Type{jobs.TypeInstall}, Statuses: []jobs.Status{jobs.StatusPending}})
		if err != nil {
			t.Fatal(err)
		}

		if len(list) > 0 {
			pending = list[0]
		} else if time.Now().After(deadline) {
			t.Fatal("the install job did not get pending")
		}
	}

	appendToFile(t, filepath.Join(p.Path, artifact.ManifestFile), "# edited while the install waits\n")
	release(t, gateDir, "held1")

	r := <-done
	if r.err == nil {
		t.Fatal("the install of edited files succeeded")
	}

	want := "project install failed: the install job failed: working copy has changes that are in no version: pixi.toml in " + p.Path
	if !strings.HasPrefix(r.err.Error(), want) {
		t.Errorf("error %q, want %q", r.err, want)
	}

	wantContains(t, "install", r.stderr, `Installing project "demo"`)

	if j := waitJobStatus(t, c, pending.ID, jobs.StatusFailed); !strings.Contains(j.Error, "pixi.toml in "+p.Path) {
		t.Errorf("job %+v, want the error that names pixi.toml", j)
	}

	// Nothing changed: the version installed before is still installed.
	if got := showProject(t, "demo"); got.InstalledVersionID == nil || *got.InstalledVersionID != *p.LatestVersionID {
		t.Errorf("project after the refused install %+v, want version %s still installed", got, *p.LatestVersionID)
	}
}

// TestCodeErrorsCoverInstallCodes: every install and uninstall error code
// the server can return matches its SDK error on the routed path.
func TestCodeErrorsCoverInstallCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeNoVersions: local.ErrNoVersions, api.CodeWorkingCopyModified: local.ErrWorkingCopyModified,
		api.CodeWorkingCopyMissing: local.ErrWorkingCopyMissing, api.CodeNotInstalled: local.ErrNotInstalled,
		api.CodeProjectBusy: local.ErrProjectBusy, api.CodeNotFound: local.ErrNotFound,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}
}
