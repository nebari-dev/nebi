package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// importManifest is a pixi.toml as a bundle would hold it. Its
// [workspace].name is not the local project name the tests use.
const importManifest = "[workspace]\nname = \"upstream-name\"\ndescription = \"from elsewhere\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\npython = \"3.12.*\"\n"

// importedSpec is what a fetch returns: the manifest and the one lock the
// fake pixi accepts for it.
func importedSpec() EnvironmentSpecification {
	return EnvironmentSpecification{Manifest: importManifest, Lock: fakeLockFor(importManifest)}
}

// fetchCounter is a Fetch that returns spec, or err, and counts its calls.
type fetchCounter struct {
	calls atomic.Int32
	spec  EnvironmentSpecification
	err   error
}

func (f *fetchCounter) fetch(_ context.Context, log io.Writer) (EnvironmentSpecification, error) {
	f.calls.Add(1)
	fmt.Fprintln(log, "fetching the bundle")
	return f.spec, f.err
}

func importRequest(name string, f *fetchCounter) ImportRequest {
	return ImportRequest{Name: name, JobType: jobs.TypeRegistryImport, Origin: OriginRegistry, Fetch: f.fetch}
}

// mustImport imports and waits for the job.
func (h *harness) mustImport(req ImportRequest) (*Project, jobs.Job) {
	h.t.Helper()
	p, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		h.t.Fatalf("ImportProject(%q): %v", req.Name, err)
	}
	return p, h.wait(job)
}

// assertImportGone checks that an import left no project row, no import
// record and no version behind.
func (h *harness) assertImportGone(id uuid.UUID) {
	h.t.Helper()
	for _, model := range []any{&Project{}, &pendingImport{}, &ProjectVersion{}} {
		var n int64
		col := "project_id"
		if _, ok := model.(*Project); ok {
			col = "id"
		}
		if err := h.db.Model(model).Where(col+" = ?", id).Count(&n).Error; err != nil {
			h.t.Fatal(err)
		}
		if n != 0 {
			h.t.Errorf("%T: %d rows left for project %s", model, n, id)
		}
	}
	if _, err := h.svc.GetProject(context.Background(), id); !errors.Is(err, ErrNotFound) {
		h.t.Errorf("GetProject after a failed import: %v, want ErrNotFound", err)
	}
}

func TestImportProject(t *testing.T) {
	h := newHarness(t)
	f := &fetchCounter{spec: importedSpec()}
	var recordedIn *ProjectVersion
	req := importRequest("my-env", f)
	req.Recorded = func(tx *gorm.DB, v *ProjectVersion, log io.Writer) error {
		recordedIn = v
		fmt.Fprintln(log, "source recorded")
		// A write here is committed with the version.
		return tx.Model(&Project{}).Where("id = ?", v.ProjectID).Update("name", "renamed-in-tx").Error
	}
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusCompleted || job.Type != jobs.TypeRegistryImport {
		t.Fatalf("job = %+v", job)
	}
	wantDir := filepath.Join(h.resolved(h.projectsDir), "my-env")
	if p.Path != wantDir {
		t.Errorf("path = %s, want %s", p.Path, wantDir)
	}

	versions := h.versions.versionsOf(t, p.ID)
	if len(versions) != 1 {
		t.Fatalf("want one version, got %d", len(versions))
	}
	v := versions[0]
	if v.Manifest != importManifest || v.Lock != fakeLockFor(importManifest) {
		t.Error("the version does not hold the fetched files byte for byte")
	}
	if v.Origin != OriginRegistry || v.BaseVersionID != nil || v.Author != "tester" {
		t.Errorf("version = origin %s, base %v, author %s", v.Origin, v.BaseVersionID, v.Author)
	}
	if job.VersionID == nil || *job.VersionID != v.ID {
		t.Errorf("job version = %v, want %s", job.VersionID, v.ID)
	}
	if recordedIn == nil || recordedIn.ID != v.ID {
		t.Errorf("Recorded got %+v", recordedIn)
	}
	// The files on disk are the fetched ones, and [workspace].name is not
	// rewritten to the local name.
	if got := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)); got != importManifest {
		t.Errorf("pixi.toml on disk = %q", got)
	}
	if got := readFile(t, filepath.Join(p.Path, artifact.LockFile)); got != fakeLockFor(importManifest) {
		t.Errorf("pixi.lock on disk = %q", got)
	}

	d := h.detail(p.ID)
	if d.Name != "renamed-in-tx" {
		t.Errorf("the write Recorded made was not committed: name %q", d.Name)
	}
	if d.State != StateNotInstalled || d.LatestVersionID == nil || *d.LatestVersionID != v.ID {
		t.Errorf("detail = %+v", d.ProjectSummary)
	}
	var row Project
	if err := h.db.First(&row, "id = ?", p.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != v.ID || row.InstalledVersionID != nil {
		t.Errorf("row = %+v", row)
	}
	var records int64
	h.db.Model(&pendingImport{}).Count(&records)
	if records != 0 {
		t.Errorf("%d import records left after a successful import", records)
	}
	logs, _ := h.runner.Logs(job.ID)
	for _, want := range []string{"fetching the bundle", "pixi lock --check", "source recorded"} {
		if !strings.Contains(string(logs), want) {
			t.Errorf("job log lacks %q:\n%s", want, logs)
		}
	}
	if _, install := h.pixi.calls(); len(install) != 0 {
		t.Errorf("installed without Install: %q", install)
	}
	if job.Install {
		t.Error("the job says it installs, without Install")
	}
}

func TestImportProjectWithInstall(t *testing.T) {
	h := newHarness(t)
	req := importRequest("my-env", &fetchCounter{spec: importedSpec()})
	req.Install = true
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusCompleted || job.Stage != StageInstall || !job.Install {
		t.Fatalf("job = %+v", job)
	}
	d := h.detail(p.ID)
	if d.State != StateInstalled || d.InstalledVersionID == nil || *d.InstalledVersionID != *job.VersionID {
		t.Errorf("detail = %+v", d.ProjectSummary)
	}
}

// An install that fails after the version is recorded keeps the project,
// in install_failed, as a create with install does.
func TestImportInstallFailureKeepsProject(t *testing.T) {
	h := newHarness(t)
	h.pixi.installErr = errors.New("solver exploded")
	req := importRequest("my-env", &fetchCounter{spec: importedSpec()})
	req.Install = true
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusFailed || job.Stage != StageInstall {
		t.Fatalf("job = %+v", job)
	}
	d := h.detail(p.ID)
	if d.State != StateInstallFailed || d.JobID == nil || *d.JobID != job.ID || d.VersionCount != 1 {
		t.Errorf("detail = %+v", d)
	}
	if !exists(filepath.Join(p.Path, artifact.ManifestFile)) {
		t.Error("the project's files were removed")
	}
}

// A project being imported reports creating, linked to the import job.
func TestImportingProjectIsCreating(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	started := make(chan struct{})
	req := importRequest("my-env", nil)
	req.Fetch = func(ctx context.Context, _ io.Writer) (EnvironmentSpecification, error) {
		close(started)
		<-release
		return importedSpec(), nil
	}
	p, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	d := h.detail(p.ID)
	if d.State != StateCreating || d.JobID == nil || *d.JobID != job.ID {
		t.Errorf("during the import: %+v", d.ProjectSummary)
	}
	close(release)
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v", done)
	}
	if d := h.detail(p.ID); d.State != StateNotInstalled {
		t.Errorf("after the import: %s", d.State)
	}
}

func TestDeriveStateImport(t *testing.T) {
	started := time.Now()
	job := func(status jobs.Status, stage string) jobs.Job {
		return jobs.Job{ID: uuid.New(), Type: jobs.TypeRegistryImport, Status: status, Stage: stage, StartedAt: &started}
	}
	pending := jobs.Job{ID: uuid.New(), Type: jobs.TypeRegistryImport, Status: jobs.StatusPending}
	running := job(jobs.StatusRunning, StageFetch)
	failedInstall := job(jobs.StatusFailed, StageInstall)
	ok := job(jobs.StatusCompleted, StageCheck)
	failed := job(jobs.StatusFailed, StageCheck)
	for _, c := range []struct {
		name     string
		versions int
		// unfinished: the project still has its pendingImport record.
		unfinished bool
		jobs       []jobs.Job
		want       State
		wantJob    *jobs.Job
	}{
		{"pending", 0, true, []jobs.Job{pending}, StateCreating, &pending},
		{"running", 0, true, []jobs.Job{running}, StateCreating, &running},
		{"running, with versions recorded", 2, true, []jobs.Job{running}, StateCreating, &running},
		{"install failed", 1, false, []jobs.Job{failedInstall}, StateInstallFailed, &failedInstall},
		{"imported", 1, false, []jobs.Job{ok}, StateNotInstalled, nil},
		{"failed and not undone", 2, true, []jobs.Job{failed}, StateLockFailed, &failed},
		{"not undone, after a restart", 2, true, nil, StateLockFailed, nil},
	} {
		got, gotJob := deriveState(c.versions, c.unfinished, c.jobs, false, false, false)
		if got != c.want || (c.wantJob == nil) != (gotJob == nil) || (gotJob != nil && *gotJob != c.wantJob.ID) {
			t.Errorf("%s: got %s %v, want %s", c.name, got, gotJob, c.want)
		}
	}
}

func TestImportPaths(t *testing.T) {
	h := newHarness(t)
	base := h.resolved(t.TempDir())

	t.Run("an existing empty directory", func(t *testing.T) {
		dir := filepath.Join(base, "existing")
		if err := os.Mkdir(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		req := importRequest("existing", &fetchCounter{spec: importedSpec()})
		req.Path = dir
		p, job := h.mustImport(req)
		if job.Status != jobs.StatusCompleted || p.Path != dir {
			t.Fatalf("job %+v, path %s", job, p.Path)
		}
	})
	t.Run("a new nested directory", func(t *testing.T) {
		dir := filepath.Join(base, "a", "b", "c")
		req := importRequest("nested", &fetchCounter{spec: importedSpec()})
		req.Path = dir
		p, job := h.mustImport(req)
		if job.Status != jobs.StatusCompleted || p.Path != dir || !exists(filepath.Join(dir, artifact.LockFile)) {
			t.Fatalf("job %+v, path %s", job, p.Path)
		}
	})
}

// The name and the path are checked before anything is fetched, with the
// rules of create.
func TestImportChecksNameAndPathFirst(t *testing.T) {
	h := newHarness(t)
	taken, _ := h.mustCreate(CreateProjectRequest{Description: "First version", Name: "taken", Manifest: importManifest})
	base := h.resolved(t.TempDir())
	withManifest := filepath.Join(base, "with-manifest")
	withLock := filepath.Join(base, "with-lock")
	for dir, file := range map[string]string{withManifest: artifact.ManifestFile, withLock: artifact.LockFile} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, file), []byte("mine"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	home := h.resolved(t.TempDir())
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	for _, c := range []struct {
		name, project, path string
		want                error
	}{
		{"invalid name", "Not Valid", "", ErrInvalidName},
		{"taken name", "taken", "", ErrNameTaken},
		{"taken path", "other", taken.Path, ErrPathTaken},
		{"inside a project", "other", filepath.Join(taken.Path, "sub"), ErrPathTaken},
		{"pixi.toml there", "other", withManifest, ErrPathNotEmpty},
		{"pixi.lock there", "other", withLock, ErrPathNotEmpty},
		{"home directory", "other", home, ErrProtectedPath},
		{"projects directory", "other", h.projectsDir, ErrProtectedPath},
	} {
		f := &fetchCounter{spec: importedSpec()}
		req := importRequest(c.project, f)
		req.Path = c.path
		_, job, err := h.svc.ImportProject(context.Background(), req)
		if !errors.Is(err, c.want) || job != nil {
			t.Errorf("%s: got %v, job %v; want %v", c.name, err, job, c.want)
		}
		if f.calls.Load() != 0 {
			t.Errorf("%s: fetched before the checks", c.name)
		}
	}
	if n := h.projectCount(); n != 1 {
		t.Errorf("%d projects, want only the taken one", n)
	}
	if got := readFile(t, filepath.Join(withLock, artifact.LockFile)); got != "mine" {
		t.Errorf("the user's pixi.lock was changed: %q", got)
	}
}

func TestImportRequestValidation(t *testing.T) {
	h := newHarness(t)
	f := &fetchCounter{spec: importedSpec()}
	for name, req := range map[string]ImportRequest{
		"not an import job": {Name: "a", JobType: jobs.TypeCreate, Origin: OriginRegistry, Fetch: f.fetch},
		"no job type":       {Name: "a", Origin: OriginRegistry, Fetch: f.fetch},
		"no fetch":          {Name: "a", JobType: jobs.TypeRegistryImport, Origin: OriginRegistry},
	} {
		if _, _, err := h.svc.ImportProject(context.Background(), req); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: got %v, want ErrInvalidRequest", name, err)
		}
	}
	if h.projectCount() != 0 {
		t.Error("a refused import created a project")
	}
}

// Every failure before the version is recorded removes the project, and
// the directory when the import created it.
func TestImportFailureLeavesNothing(t *testing.T) {
	errFetch := errors.New("registry said no")
	staleLock := EnvironmentSpecification{Manifest: importManifest, Lock: "version: 6\n# some other lock\n"}
	for _, c := range []struct {
		name     string
		spec     EnvironmentSpecification
		fetchErr error
		setup    func(h *harness)
		recorded error
		panics   bool
		want     string
	}{
		{name: "fetch fails", fetchErr: errFetch, want: errFetch.Error()},
		{name: "stale lock", spec: staleLock, want: ErrLockStale.Error()},
		{name: "no lock", spec: EnvironmentSpecification{Manifest: importManifest}, want: ErrLockStale.Error()},
		{name: "manifest does not parse", spec: EnvironmentSpecification{Manifest: "not toml [", Lock: "x"}, want: ErrInvalidManifest.Error()},
		{name: "lock check cannot run", spec: importedSpec(), setup: func(h *harness) { h.pixi.checkErr = errors.New("pixi is broken") }, want: "pixi is broken"},
		{name: "version cannot be recorded", spec: importedSpec(), setup: func(h *harness) { h.versions.setRecordErr(errors.New("disk full")) }, want: "disk full"},
		{name: "Recorded fails", spec: importedSpec(), recorded: errors.New("source record failed"), want: "source record failed"},
		// A panic is a failure too: the runner recovers it, and the import
		// is undone before the job ends, not at the next start.
		{name: "Recorded panics", spec: importedSpec(), panics: true, want: "job panicked: boom"},
	} {
		for _, existing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, existing directory %v", c.name, existing), func(t *testing.T) {
				h := newHarness(t)
				if c.setup != nil {
					c.setup(h)
				}
				base := h.resolved(t.TempDir())
				dir := filepath.Join(base, "new", "env")
				if existing {
					dir = filepath.Join(base, "env")
					if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(dir, "data", "keep.csv"), []byte("mine"), 0o644); err != nil {
						t.Fatal(err)
					}
				}
				req := importRequest("my-env", &fetchCounter{spec: c.spec, err: c.fetchErr})
				req.Path = dir
				if c.recorded != nil {
					req.Recorded = func(*gorm.DB, *ProjectVersion, io.Writer) error { return c.recorded }
				}
				if c.panics {
					req.Recorded = func(*gorm.DB, *ProjectVersion, io.Writer) error { panic("boom") }
				}
				p, job := h.mustImport(req)
				if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, c.want) {
					t.Fatalf("job = %s %q, want failed with %q", job.Status, job.Error, c.want)
				}
				h.assertImportGone(p.ID)
				if existing {
					if got := readFile(t, filepath.Join(dir, "data", "keep.csv")); got != "mine" {
						t.Errorf("the user's file = %q", got)
					}
					for _, f := range []string{artifact.ManifestFile, artifact.LockFile} {
						if exists(filepath.Join(dir, f)) {
							t.Errorf("%s was left in the user's directory", f)
						}
					}
				} else if exists(filepath.Join(base, "new")) {
					t.Error("the directories the import created were left behind")
				}
				// The name and path are free again.
				f := &fetchCounter{spec: importedSpec()}
				h.pixi.checkErr = nil
				h.versions.setRecordErr(nil)
				retry := importRequest("my-env", f)
				retry.Path = dir
				if _, job := h.mustImport(retry); job.Status != jobs.StatusCompleted {
					t.Errorf("retry: %+v", job)
				}
			})
		}
	}
}

// A file put in the directory after the checks is not written over, and is
// not removed when the import is undone.
func TestImportDoesNotOverwriteAFileThatAppeared(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.resolved(t.TempDir()), "env")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	req := importRequest("my-env", nil)
	req.Path = dir
	req.Fetch = func(context.Context, io.Writer) (EnvironmentSpecification, error) {
		return importedSpec(), os.WriteFile(filepath.Join(dir, artifact.LockFile), []byte("the user's"), 0o644)
	}
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, ErrPathNotEmpty.Error()) {
		t.Fatalf("job = %+v", job)
	}
	h.assertImportGone(p.ID)
	if got := readFile(t, filepath.Join(dir, artifact.LockFile)); got != "the user's" {
		t.Errorf("pixi.lock = %q", got)
	}
	if exists(filepath.Join(dir, artifact.ManifestFile)) {
		t.Error("the pixi.toml the import wrote was left")
	}
}

func TestCancelRunningImportLeavesNothing(t *testing.T) {
	h := newHarness(t)
	started := make(chan struct{})
	req := importRequest("my-env", nil)
	req.Fetch = func(ctx context.Context, _ io.Writer) (EnvironmentSpecification, error) {
		close(started)
		<-ctx.Done()
		return EnvironmentSpecification{}, ctx.Err()
	}
	p, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := h.runner.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	if done := h.wait(job); done.Status != jobs.StatusCancelled {
		t.Fatalf("job = %+v", done)
	}
	h.assertImportGone(p.ID)
	if exists(p.Path) {
		t.Error("the project directory was left behind")
	}
}

// A job cancelled while pending never runs; the service undoes the import
// once it has ended.
func TestCancelPendingImportLeavesNothing(t *testing.T) {
	h := newHarnessWithRunner(t, jobs.Options{MaxRunning: 1})
	h.pixi.lockGate = make(chan struct{})
	h.pixi.lockStarted = make(chan struct{}, 1)
	_, createJob, err := h.svc.CreateProject(context.Background(), specRequest("busy"))
	if err != nil {
		t.Fatal(err)
	}
	<-h.pixi.lockStarted

	f := &fetchCounter{spec: importedSpec()}
	p, job, err := h.svc.ImportProject(context.Background(), importRequest("my-env", f))
	if err != nil {
		t.Fatal(err)
	}
	if job.Status != jobs.StatusPending {
		t.Fatalf("the import job is %s, want pending", job.Status)
	}
	if err := h.runner.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for exists(p.Path) || h.projectCount() != 1 {
		if time.Now().After(deadline) {
			t.Fatal("the cancelled import was not undone")
		}
		time.Sleep(10 * time.Millisecond)
	}
	h.assertImportGone(p.ID)
	if f.calls.Load() != 0 {
		t.Error("the cancelled job fetched")
	}
	close(h.pixi.lockGate)
	h.wait(createJob)
}

func TestImportSubmitFailureLeavesNothing(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Jobs = failingSubmitter{o.Jobs.(*jobs.Memory)} })
	dir := filepath.Join(h.resolved(t.TempDir()), "new", "env")
	req := importRequest("my-env", &fetchCounter{spec: importedSpec()})
	req.Path = dir
	if _, _, err := h.svc.ImportProject(context.Background(), req); err == nil {
		t.Fatal("ImportProject returned no error")
	}
	var n int64
	h.db.Model(&pendingImport{}).Count(&n)
	if h.projectCount() != 0 || n != 0 || exists(filepath.Dir(dir)) {
		t.Errorf("left %d projects, %d records, directory %v", h.projectCount(), n, exists(filepath.Dir(dir)))
	}
}

// RecoverImports undoes an import a crash interrupted, and leaves one whose
// job is still running alone.
func TestRecoverImports(t *testing.T) {
	h := newHarness(t)
	base := h.resolved(t.TempDir())

	// A crash after the files were written into a directory the import
	// created.
	created := filepath.Join(base, "created", "env")
	crashed := &Project{Name: "crashed", Path: created}
	h.insertRow(crashed)
	if err := os.MkdirAll(created, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeVersionFiles(created, importManifest, fakeLockFor(importManifest)); err != nil {
		t.Fatal(err)
	}
	h.insertImportRecord(pendingImport{ProjectID: crashed.ID, Path: created, CreatedRoot: filepath.Join(base, "created")})

	// A crash in a directory the user had: only the files the import wrote
	// go, and only while they hold what it wrote.
	existing := filepath.Join(base, "existing")
	if err := os.MkdirAll(existing, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeVersionFiles(existing, "edited by the user", fakeLockFor(importManifest)); err != nil {
		t.Fatal(err)
	}
	inExisting := &Project{Name: "in-existing", Path: existing}
	h.insertRow(inExisting)
	h.insertImportRecord(pendingImport{ProjectID: inExisting.ID, Path: existing, ManifestDigest: digest(importManifest), LockDigest: digest(fakeLockFor(importManifest))})

	// An import that is still running.
	release := make(chan struct{})
	started := make(chan struct{})
	req := importRequest("running", nil)
	req.Fetch = func(context.Context, io.Writer) (EnvironmentSpecification, error) {
		close(started)
		<-release
		return importedSpec(), nil
	}
	running, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	<-started

	if err := h.svc.RecoverImports(context.Background()); err != nil {
		t.Fatalf("RecoverImports: %v", err)
	}
	h.assertImportGone(crashed.ID)
	h.assertImportGone(inExisting.ID)
	if exists(filepath.Join(base, "created")) {
		t.Error("the directory the crashed import created is still there")
	}
	if got := readFile(t, filepath.Join(existing, artifact.ManifestFile)); got != "edited by the user" {
		t.Errorf("the user's pixi.toml = %q", got)
	}
	if exists(filepath.Join(existing, artifact.LockFile)) {
		t.Error("the pixi.lock the import wrote is still there")
	}
	close(release)
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("the running import ended %+v", done)
	}
	if d := h.detail(running.ID); d.VersionCount != 1 {
		t.Errorf("running import: %+v", d)
	}
}

func (h *harness) insertImportRecord(r pendingImport) {
	h.t.Helper()
	if err := h.db.Create(&r).Error; err != nil {
		h.t.Fatal(err)
	}
}

// Two imports cannot take one name: the row is reserved before the job
// starts.
func TestImportReservesTheName(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	req := importRequest("my-env", nil)
	req.Fetch = func(context.Context, io.Writer) (EnvironmentSpecification, error) {
		<-release
		return importedSpec(), nil
	}
	_, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	other := importRequest("my-env", &fetchCounter{spec: importedSpec()})
	other.Path = filepath.Join(t.TempDir(), "elsewhere")
	if _, _, err := h.svc.ImportProject(context.Background(), other); !errors.Is(err, ErrNameTaken) {
		t.Errorf("second import: %v, want ErrNameTaken", err)
	}
	if _, _, err := h.svc.CreateProject(context.Background(), specRequest("my-env")); !errors.Is(err, ErrNameTaken) {
		t.Errorf("create: %v, want ErrNameTaken", err)
	}
	close(release)
	h.wait(job)
}

// The importing project cannot be deleted while its job runs.
func TestDeleteDuringImportIsBusy(t *testing.T) {
	h := newHarness(t)
	release := make(chan struct{})
	started := make(chan struct{})
	req := importRequest("my-env", nil)
	req.Fetch = func(context.Context, io.Writer) (EnvironmentSpecification, error) {
		close(started)
		<-release
		return importedSpec(), nil
	}
	p, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true}); !errors.Is(err, ErrProjectBusy) {
		t.Errorf("DeleteProject: %v, want ErrProjectBusy", err)
	}
	close(release)
	h.wait(job)
}

// Deleting a project whose import could not be undone drops the import's
// record, so a later start does not remove the path: another project may
// hold it by then.
func TestDeleteProjectDropsItsImportRecord(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.resolved(t.TempDir()), "env")
	p := &Project{Name: "half-undone", Path: dir}
	h.insertRow(p)
	h.insertImportRecord(pendingImport{ProjectID: p.ID, Path: dir, CreatedRoot: dir})

	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	h.assertImportGone(p.ID)
}

// A record whose project is gone is dropped without touching its path.
func TestRecoverImportsLeavesThePathOfAProjectThatIsGone(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(h.resolved(t.TempDir()), "env")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := writeVersionFiles(dir, importManifest, fakeLockFor(importManifest)); err != nil {
		t.Fatal(err)
	}
	gone := uuid.New()
	h.insertImportRecord(pendingImport{ProjectID: gone, Path: dir, CreatedRoot: dir})

	if err := h.svc.RecoverImports(context.Background()); err != nil {
		t.Fatalf("RecoverImports: %v", err)
	}
	if !exists(filepath.Join(dir, artifact.ManifestFile)) {
		t.Error("the files at the path of a project that is gone were removed")
	}
	h.assertImportGone(gone)
}
