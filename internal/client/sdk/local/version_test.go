package local

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/contenthash"
	"gorm.io/gorm"
)

// newProject creates a project, waits for its create job and returns it
// with version 1.
func (h *harness) newProject(name string, install bool) (*Project, ProjectVersion) {
	h.t.Helper()
	req := specRequest(name)
	req.Install = install
	p, job := h.mustCreate(req)
	if job.Status != jobs.StatusCompleted {
		h.t.Fatalf("create job: %+v", job)
	}
	list := h.versions.versionsOf(h.t, p.ID)
	if len(list) != 1 {
		h.t.Fatalf("want version 1, got %d versions", len(list))
	}
	return p, list[0]
}

// createVersion calls CreateVersion and, when it started a job, waits for
// it and requires it to complete.
func (h *harness) createVersion(req CreateVersionRequest) (*CreateVersionResult, jobs.Job) {
	h.t.Helper()
	res, err := h.svc.CreateVersion(context.Background(), req)
	if err != nil {
		h.t.Fatalf("CreateVersion: %v", err)
	}
	if res.Job == nil {
		return res, jobs.Job{}
	}
	done := h.wait(res.Job)
	if done.Status != jobs.StatusCompleted {
		h.t.Fatalf("job %s: %+v", done.Type, done)
	}
	return res, done
}

func newerSpec() *artifact.Spec {
	return &artifact.Spec{
		Platforms: []string{"linux-64", "osx-arm64"},
		Channels:  []string{"conda-forge"},
		Packages: []artifact.Package{
			{Name: "numpy", Operator: ">=", Constraint: "2"},
			{Name: "pandas"},
		},
	}
}

func TestCreateVersionFromSpec(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("spec-edit", false)
	before := readFile(t, filepath.Join(p.Path, artifact.ManifestFile))

	res, done := h.createVersion(CreateVersionRequest{
		ProjectID:     p.ID,
		FromVersionID: v1.ID,
		Spec:          newerSpec(),
		Description:   "numpy 2",
		Tags:          []string{"stable"},
	})
	if res.Version != nil || res.Job == nil || res.Job.Type != jobs.TypeCreateVersion {
		t.Fatalf("a changed manifest must be solved in a create_version job, got %+v", res)
	}
	if done.VersionID == nil || done.Stage != StageLock {
		t.Fatalf("job = %+v; want a recorded version, stage lock", done)
	}

	list := h.versions.versionsOf(t, p.ID)
	if len(list) != 2 {
		t.Fatalf("want 2 versions, got %d", len(list))
	}
	v2 := list[1]
	if v2.ID != *done.VersionID || v2.Origin != OriginCreated || v2.BaseVersionID == nil || *v2.BaseVersionID != v1.ID {
		t.Fatalf("version 2 = %+v", v2)
	}
	if v2.Author != "tester" || v2.Description != "numpy 2" {
		t.Fatalf("author/description = %q/%q", v2.Author, v2.Description)
	}
	if !strings.Contains(v2.Manifest, `numpy = ">=2"`) || !strings.Contains(v2.Manifest, `pandas = "*"`) ||
		!strings.Contains(v2.Manifest, `name = "spec-edit"`) {
		t.Fatalf("the spec must be applied to the base's pixi.toml, keeping its name:\n%s", v2.Manifest)
	}
	if v2.Lock != fakeLockFor(v2.Manifest) || v2.ContentHash != contenthash.Hash(v2.Manifest, v2.Lock) {
		t.Fatal("version 2 must hold the solved lock and its content hash")
	}
	if tags := h.versions.tagsOf(t, p.ID); tags["stable"] != v2.ID {
		t.Fatalf("tags = %v; want stable on version 2", tags)
	}

	// The solve ran in the project directory, starting from the base's
	// lock, and the project's files were put back afterwards.
	h.pixi.mu.Lock()
	lockDir, lockInput := h.pixi.lockCalls[1], h.pixi.lockInputs[1]
	h.pixi.mu.Unlock()
	if lockDir != p.Path {
		t.Fatalf("the solve must run in the project directory %s, ran in %s", p.Path, lockDir)
	}
	if lockInput != v1.Lock {
		t.Fatalf("the solve must start from the base's pixi.lock, got %q", lockInput)
	}
	if got := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)); got != before {
		t.Fatal("the project's pixi.toml must not change until install")
	}
	if got := readFile(t, filepath.Join(p.Path, artifact.LockFile)); got != v1.Lock {
		t.Fatal("the project's pixi.lock must not change until install")
	}
	if d := h.detail(p.ID); d.LatestVersionID == nil || *d.LatestVersionID != v2.ID || d.InstalledVersionID != nil {
		t.Fatalf("project after create version: %+v", d.ProjectSummary)
	}
}

func TestCreateVersionSpecKeepsOtherTables(t *testing.T) {
	h := newHarness(t)
	raw := "[workspace]\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\npython = \"3.12.*\"\n\n" +
		"[pypi-dependencies]\nrequests = \">=2\"\n\n[tasks]\nstart = \"python app.py\"\n"
	p, job := h.mustCreate(CreateProjectRequest{Description: "First version", Name: "kept-tables", Manifest: raw})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("create: %+v", job)
	}
	v1 := h.versions.versionsOf(t, p.ID)[0]
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.versionsOf(t, p.ID)[1]
	for _, keep := range []string{"[pypi-dependencies]\nrequests = \">=2\"", "[tasks]\nstart = \"python app.py\""} {
		if !strings.Contains(v2.Manifest, keep) {
			t.Fatalf("tables the spec does not cover must be kept (%q):\n%s", keep, v2.Manifest)
		}
	}
	if strings.Contains(v2.Manifest, "python = ") {
		t.Fatalf("[dependencies] must be the spec's:\n%s", v2.Manifest)
	}
}

func TestCreateVersionFromManifest(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("raw-edit", false)
	raw := "# by hand\n[workspace]\nname = \"raw-edit\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\nscipy = \"*\"\n"
	_, done := h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: &raw})
	v2 := h.versions.versionsOf(t, p.ID)[1]
	if v2.ID != *done.VersionID || v2.Manifest != raw {
		t.Fatalf("the manifest must be recorded as given:\n%s", v2.Manifest)
	}
}

func TestCreateVersionUnchangedCopy(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("copy", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	lockCalls, _ := h.pixi.calls()
	locks := len(lockCalls)

	// A copy of the latest version is recorded as a new version, with its
	// tags, even though its content is the same.
	v2 := h.versions.versionsOf(t, p.ID)[1]
	res, _ := h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, Tags: []string{"again"}})
	if res.Version == nil || res.Version.ID != h.versions.nth(t, p.ID, 3).ID || res.Version.ContentHash != v2.ContentHash || res.Job != nil {
		t.Fatalf("copy of the latest: want version 3 with version 2's content, got %+v", res)
	}
	if tags := h.versions.tagsOf(t, p.ID); tags["again"] != res.Version.ID {
		t.Fatalf("tags = %v; want again on version 3", tags)
	}

	// A copy of an older version needs no confirmation, and is recorded on
	// the latest version.
	res, _ = h.createVersion(CreateVersionRequest{ProjectID: p.ID, FromVersionID: v1.ID, Description: "back to 1"})
	if res.Version == nil || res.Job != nil {
		t.Fatalf("copy of an older version: want a new version and no job, got %+v", res)
	}
	v4 := res.Version
	v3 := h.versions.nth(t, p.ID, 3)
	if v4.ID != h.versions.nth(t, p.ID, 4).ID || v4.Manifest != v1.Manifest || v4.Lock != v1.Lock || *v4.BaseVersionID != v3.ID {
		t.Fatalf("version 4 must be a copy of version 1 with its lock, on version 3: %+v", v4)
	}
	if v4.ContentHash != v1.ContentHash {
		t.Fatal("a copy has the same content hash as its base")
	}
	if lockCalls, _ = h.pixi.calls(); len(lockCalls) != locks {
		t.Fatal("an unchanged copy must not solve")
	}
	latest, err := h.svc.ResolveVersion(context.Background(), p.ID, LatestTag)
	if err != nil || latest.ID != v4.ID {
		t.Fatalf("latest must move to the copy: %v, %v", latest, err)
	}
}

func TestCreateVersionRecordsTheSameResultAgain(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("same-result", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.versionsOf(t, p.ID)[1]

	// The same spec from version 1 solves to version 2's content, and is
	// still recorded as a new version.
	_, done := h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, AllowOlderBase: true, Spec: newerSpec()})
	list := h.versions.versionsOf(t, p.ID)
	if len(list) != 3 || done.VersionID == nil || *done.VersionID != list[2].ID || list[2].ContentHash != v2.ContentHash {
		t.Fatalf("want a new version 3 with version 2's content, got job %+v and %d versions", done, len(list))
	}
}

func TestCreateVersionValidation(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("checked", false)
	_, otherV1 := h.newProject("other", false)
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: p.ID, Name: "taken", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		name string
		req  CreateVersionRequest
		want error
	}{
		{"unknown project", CreateVersionRequest{Description: "New version", ProjectID: uuid.New(), FromVersionID: v1.ID}, ErrNotFound},
		{"no base", CreateVersionRequest{Description: "New version", ProjectID: p.ID}, ErrInvalidRequest},
		{"base of another project", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: otherV1.ID}, ErrNotFound},
		{"spec and manifest", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Manifest: new("[workspace]\n")}, ErrInvalidManifest},
		{"spec without platform", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: &artifact.Spec{Channels: []string{"conda-forge"}}}, ErrNoPlatform},
		{"manifest without platform", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new("[workspace]\nchannels = []\n")}, ErrNoPlatform},
		{"unparsable manifest", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new("[workspace\n")}, ErrInvalidManifest},
		// A manifest that is set must hold a pixi.toml: an empty or blank
		// one is not the unchanged copy of no manifest.
		{"empty manifest", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new("")}, ErrInvalidManifest},
		{"blank manifest", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new(" \n\t")}, ErrInvalidManifest},
		{"reserved tag", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Tags: []string{"latest"}}, ErrInvalidTag},
		{"sha tag", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Tags: []string{"sha-abc"}}, ErrInvalidTag},
		{"bad tag", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Tags: []string{"a b"}}, ErrInvalidTag},
		{"tag on another version", CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Tags: []string{"taken"}}, ErrTagExists},
		// No server would store the version.
		{"description over the bound, copy", CreateVersionRequest{ProjectID: p.ID, FromVersionID: v1.ID,
			Description: strings.Repeat("é", artifact.MaxDescriptionLen+1)}, ErrInvalidRequest},
		{"description over the bound, solve", CreateVersionRequest{ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(),
			Description: strings.Repeat("é", artifact.MaxDescriptionLen+1)}, ErrInvalidRequest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if _, err := h.svc.CreateVersion(context.Background(), c.req); !errors.Is(err, c.want) {
				t.Fatalf("want %v, got %v", c.want, err)
			}
		})
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 1 {
		t.Fatalf("refused creates must record nothing, %d versions", n)
	}
	if list, _ := h.runner.ProjectJobs(context.Background(), p.ID); len(list) != 1 {
		t.Fatalf("refused creates must start no job: %+v", list)
	}
}

func TestCreateVersionLockFailure(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("unsolvable", true)
	h.pixi.mu.Lock()
	h.pixi.lockErr = errors.New("cannot solve numpy ==99")
	h.pixi.mu.Unlock()
	res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	if err != nil {
		t.Fatal(err)
	}
	done := h.wait(res.Job)
	if done.Status != jobs.StatusFailed || done.VersionID != nil || !strings.Contains(done.Error, "cannot solve") {
		t.Fatalf("want a failed job with no version, got %+v", done)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 1 {
		t.Fatalf("a failed solve must record nothing, %d versions", n)
	}
	if d := h.detail(p.ID); d.State != StateInstalled {
		t.Fatalf("a failed solve must leave the installed version alone, state %s", d.State)
	}
}

func TestCreateVersionAndInstall(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("upgrade", true)

	res, done := h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Install: true})
	if done.Stage != StageInstall || done.VersionID == nil {
		t.Fatalf("job = %+v; want it to record and then install", done)
	}
	v2 := h.versions.versionsOf(t, p.ID)[1]
	if got := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)); got != v2.Manifest {
		t.Fatal("install must write the new version's pixi.toml")
	}
	if got := readFile(t, filepath.Join(p.Path, artifact.LockFile)); got != v2.Lock {
		t.Fatal("install must write the new version's pixi.lock")
	}
	d := h.detail(p.ID)
	if d.State != StateInstalled || d.InstalledVersionID == nil || *d.InstalledVersionID != v2.ID {
		t.Fatalf("want version 2 installed, got %+v", d.ProjectSummary)
	}
	if st, _ := h.svc.WorkingCopyStatus(context.Background(), p.ID); st != WorkingCopyClean {
		t.Fatalf("working copy = %s, want clean", st)
	}
	if res.Version != nil {
		t.Fatal("a solved version is reported through the job")
	}

	// An unchanged copy with Install records at once and installs in a job.
	res, done = h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, AllowOlderBase: true, Install: true})
	if res.Version == nil || res.Version.ID != h.versions.nth(t, p.ID, 3).ID || res.Job == nil || res.Job.Type != jobs.TypeInstall {
		t.Fatalf("want version 3 and an install job, got %+v", res)
	}
	if res.Job.VersionID == nil || *res.Job.VersionID != res.Version.ID || done.VersionID == nil || *done.VersionID != res.Version.ID {
		t.Fatalf("the install job must name version 3 from its submission on: submitted %v, finished %v", res.Job.VersionID, done.VersionID)
	}
	if d := h.detail(p.ID); d.InstalledVersionID == nil || *d.InstalledVersionID != res.Version.ID {
		t.Fatalf("want version 3 installed, got %+v", d.ProjectSummary)
	}
}

// failingInstalls is a JobRunner whose Submit fails for install jobs.
type failingInstalls struct{ *jobs.Memory }

func (f failingInstalls) Submit(ctx context.Context, id uuid.UUID, typ jobs.Type, run jobs.Func, opts ...jobs.SubmitOption) (*jobs.Job, error) {
	if typ == jobs.TypeInstall {
		return nil, errors.New("queue unavailable")
	}
	return f.Memory.Submit(ctx, id, typ, run, opts...)
}

func TestCreateVersionCopyReportsAnInstallThatCouldNotStart(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Jobs = failingInstalls{o.Jobs.(*jobs.Memory)} })
	p, v1 := h.newProject("no-install-queue", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})

	// The copy is recorded before its install is submitted, so the result
	// reports it with no error, and says the install did not start.
	res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, AllowOlderBase: true, Install: true})
	if err != nil {
		t.Fatalf("the version was recorded, so CreateVersion must not fail: %v", err)
	}
	if res.Version == nil || res.Version.ID != h.versions.nth(t, p.ID, 3).ID || res.Job != nil || res.InstallError == nil || !strings.Contains(res.InstallError.Error(), "queue unavailable") {
		t.Fatalf("want version 3, no job and the install error, got %+v", res)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 3 {
		t.Fatalf("want version 3 recorded, %d versions", n)
	}
}

func TestCreateVersionInstallFailure(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("broken-install", true)
	h.pixi.mu.Lock()
	h.pixi.installErr = errors.New("download failed")
	h.pixi.mu.Unlock()
	res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Install: true})
	if err != nil {
		t.Fatal(err)
	}
	done := h.wait(res.Job)
	if done.Status != jobs.StatusFailed || done.Stage != StageInstall || done.VersionID == nil {
		t.Fatalf("want a job that recorded version 2 and failed installing it, got %+v", done)
	}
	d := h.detail(p.ID)
	if d.VersionCount != 2 || d.State != StateInstallFailed || d.JobID == nil || *d.JobID != done.ID || d.InstalledVersionID != nil {
		t.Fatalf("want install_failed linked to the job, got %+v", d)
	}
}

func TestCreateVersionInstallProtectsUnsavedEdits(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("edited", true)
	edited := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) + "\n# my edit\n"
	if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Install: true})
	if !errors.Is(err, ErrWorkingCopyModified) {
		t.Fatalf("want ErrWorkingCopyModified, got %v", err)
	}
	if got := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)); got != edited {
		t.Fatal("the edit must be kept")
	}
	// Without Install it is refused too: the solve writes the files in
	// the project directory.
	_, err = h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	if !errors.Is(err, ErrWorkingCopyModified) {
		t.Fatalf("without install: want ErrWorkingCopyModified, got %v", err)
	}
	if got := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)); got != edited {
		t.Fatal("the edit must be kept")
	}
}

func TestInstallReplacesOnlyRecordedOrMissingFiles(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name     string
		manifest func(v1 ProjectVersion) *string // nil: remove pixi.toml
		lock     func(v1 ProjectVersion) *string // nil: remove pixi.lock
		want     error
	}{
		{"both missing", nil, nil, ErrWorkingCopyMissing}, // nothing to solve in
		{"lock missing, pixi.toml recorded", func(v1 ProjectVersion) *string { return &v1.Manifest }, nil, nil},
		{"lock missing, pixi.toml edited", func(v1 ProjectVersion) *string { s := v1.Manifest + "# edit\n"; return &s }, nil, ErrWorkingCopyModified},
		{"pixi.toml missing, lock in no version", nil, func(ProjectVersion) *string { s := "version: 6\n# by hand\n"; return &s }, ErrWorkingCopyModified},
		{"pixi.toml missing, recorded lock", nil, func(v1 ProjectVersion) *string { return &v1.Lock }, ErrWorkingCopyModified},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			p, v1 := h.newProject("replace", true)
			set := func(name string, content *string) {
				path := filepath.Join(p.Path, name)
				if content == nil {
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
					return
				}
				if err := os.WriteFile(path, []byte(*content), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			var manifest, lock *string
			if c.manifest != nil {
				manifest = c.manifest(v1)
			}
			if c.lock != nil {
				lock = c.lock(v1)
			}
			set(artifact.ManifestFile, manifest)
			set(artifact.LockFile, lock)

			res, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Install: true})
			if c.want != nil {
				if !errors.Is(err, c.want) {
					t.Fatalf("want %v, got %v", c.want, err)
				}
				if lock != nil && readFile(t, filepath.Join(p.Path, artifact.LockFile)) != *lock {
					t.Fatal("a refused install must keep pixi.lock")
				}
				return
			}
			if err != nil {
				t.Fatalf("CreateVersion: %v", err)
			}
			if done := h.wait(res.Job); done.Status != jobs.StatusCompleted {
				t.Fatalf("job: %+v", done)
			}
			v2 := h.versions.versionsOf(t, p.ID)[1]
			if readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) != v2.Manifest {
				t.Fatal("install must write the new version's pixi.toml")
			}
		})
	}
}

const pathDepManifest = "[workspace]\nname = \"editable\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n" +
	"[dependencies]\npython = \"3.12.*\"\n\n[pypi-dependencies]\neditable = { path = \".\", editable = true }\n"

func TestCreateVersionWithPathDependencies(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("editable", true)
	origManifest := readFile(t, filepath.Join(p.Path, artifact.ManifestFile))

	_, done := h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new(pathDepManifest)})
	h.pixi.mu.Lock()
	lockDir, lockInput := h.pixi.lockCalls[1], h.pixi.lockInputs[1]
	h.pixi.mu.Unlock()
	if lockDir != p.Path {
		t.Fatalf("a manifest with path dependencies must be locked in the project directory, where they resolve, got %s", lockDir)
	}
	if lockInput != v1.Lock {
		t.Fatal("the solve must start from the base's lock")
	}
	v2 := h.versions.versionsOf(t, p.ID)[1]
	if v2.ID != *done.VersionID || v2.Manifest != pathDepManifest || v2.Lock != fakeLockFor(pathDepManifest) {
		t.Fatalf("version 2 = %+v", v2)
	}
	if readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) != origManifest ||
		readFile(t, filepath.Join(p.Path, artifact.LockFile)) != v1.Lock {
		t.Fatal("the project directory must be put back on the installed version after the solve")
	}
	if st, _ := h.svc.WorkingCopyStatus(context.Background(), p.ID); st != WorkingCopyClean {
		t.Fatalf("working copy = %s, want clean", st)
	}
}

func TestCreateVersionRestoresFilesOnFailure(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("editable-fail", true)
	h.pixi.mu.Lock()
	h.pixi.lockErr = errors.New("cannot solve")
	h.pixi.mu.Unlock()
	res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new(pathDepManifest)})
	if err != nil {
		t.Fatal(err)
	}
	if done := h.wait(res.Job); done.Status != jobs.StatusFailed {
		t.Fatalf("job: %+v", done)
	}
	if readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) != v1.Manifest ||
		readFile(t, filepath.Join(p.Path, artifact.LockFile)) != v1.Lock {
		t.Fatal("a failed solve must put the files back")
	}
}

func TestCreateVersionRefusesUnsavedEdits(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("editable-dirty", true)
	if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(pathDepManifest+"# wip\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new(pathDepManifest)})
	if !errors.Is(err, ErrWorkingCopyModified) {
		t.Fatalf("want ErrWorkingCopyModified, got %v", err)
	}
	if err := os.RemoveAll(p.Path); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new(pathDepManifest)})
	if !errors.Is(err, ErrWorkingCopyMissing) {
		t.Fatalf("want ErrWorkingCopyMissing, got %v", err)
	}
}

// Two creates from version 1, the second submitted while the first one's
// job runs, are recorded one on top of the other: each job records on the
// latest version when it records, which for the second is newer than the
// latest when it was submitted.
func TestConcurrentCreatesFromOneVersionAreRecordedOneOnTheOther(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("parallel", false)
	specs := []*artifact.Spec{newerSpec(), {
		Platforms: []string{"linux-64"},
		Channels:  []string{"conda-forge"},
		Packages:  []artifact.Package{{Name: "polars"}},
	}}
	// Hold the first solve while the second create is submitted, so both
	// are created from version 1 while it is the latest. The first job has
	// written its new pixi.toml into the project directory by then (see
	// beginInPlace); the second create must not take it for an unsaved
	// edit.
	gate, started := make(chan struct{}), make(chan struct{}, len(specs))
	h.pixi.mu.Lock()
	h.pixi.lockGate, h.pixi.lockStarted = gate, started
	h.pixi.mu.Unlock()
	results := make([]*CreateVersionResult, len(specs))
	errs := make([]error, len(specs))
	for i, spec := range specs {
		results[i], errs[i] = h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: spec})
		if i == 0 && errs[i] == nil {
			h.awaitLock(results[i].Job, started)
		}
	}
	close(gate)
	for i := range specs {
		if errs[i] != nil {
			t.Fatalf("create %d: %v", i, errs[i])
		}
		if done := h.wait(results[i].Job); done.Status != jobs.StatusCompleted {
			t.Fatalf("create %d: %+v", i, done)
		}
	}
	list := h.versions.versionsOf(t, p.ID)
	if len(list) != 3 {
		t.Fatalf("both creates must be recorded: %d versions", len(list))
	}
	first, second := h.wait(results[0].Job), h.wait(results[1].Job)
	if *first.VersionID != list[1].ID || *list[1].BaseVersionID != v1.ID {
		t.Fatalf("the first create must be version 2, on version 1")
	}
	if *second.VersionID != list[2].ID || *list[2].BaseVersionID != list[1].ID {
		t.Fatalf("the second create must be version 3, on version 2, the latest when it was recorded")
	}
}

func TestCreateVersionWithInstallWhileASolveRuns(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("solve-then-install", true)
	gate, started := make(chan struct{}), make(chan struct{}, 1)
	h.pixi.mu.Lock()
	h.pixi.lockGate, h.pixi.lockStarted = gate, started
	h.pixi.mu.Unlock()
	solve, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	if err != nil {
		t.Fatal(err)
	}
	h.awaitLock(solve.Job, started)

	// An unchanged copy of version 1, installed, while the solve holds its
	// pixi.toml in the project directory. The install job waits for the
	// solve and checks the directory once the files are back.
	copied, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Install: true})
	if err != nil {
		t.Fatalf("an install submitted while a solve runs must be accepted: %v", err)
	}
	if copied.Version == nil || copied.Version.ID != h.versions.nth(t, p.ID, 2).ID || copied.Job == nil {
		t.Fatalf("want version 2 recorded with an install job, got %+v", copied)
	}
	close(gate)
	if done := h.wait(solve.Job); done.Status != jobs.StatusCompleted {
		t.Fatalf("solve: %+v", done)
	}
	if done := h.wait(copied.Job); done.Status != jobs.StatusCompleted {
		t.Fatalf("install: %+v", done)
	}
	if d := h.detail(p.ID); d.InstalledVersionID == nil || *d.InstalledVersionID != copied.Version.ID {
		t.Fatalf("version 2 must be installed, got %+v", d.InstalledVersionID)
	}
}

func TestQueuedCreatesRefuseAnEditMadeWhileAJobRuns(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("edit-while-busy", true)
	gate, started := make(chan struct{}), make(chan struct{}, 1)
	h.pixi.mu.Lock()
	h.pixi.lockGate, h.pixi.lockStarted = gate, started
	h.pixi.mu.Unlock()
	running, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	if err != nil {
		t.Fatal(err)
	}
	h.awaitLock(running.Job, started)

	// A real edit lands in pixi.toml while the solve runs. With a job
	// active, CreateVersion leaves the directory checks to the queued jobs,
	// so each must refuse the edit when it starts and leave it on disk.
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)
	edit := v1.Manifest + "# wip\n"
	if err := os.WriteFile(manifestPath, []byte(edit), 0o644); err != nil {
		t.Fatal(err)
	}
	polars := &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}, Packages: []artifact.Package{{Name: "polars"}}}
	cases := []struct {
		name string
		req  CreateVersionRequest
	}{
		{"in-place", CreateVersionRequest{Description: "New version", Spec: polars}},
		{"in-place with install", CreateVersionRequest{Description: "New version", Spec: polars, Install: true}},
		{"copy with install", CreateVersionRequest{Description: "New version", Install: true}},
	}
	queued := make([]*jobs.Job, len(cases))
	for i, c := range cases {
		c.req.ProjectID, c.req.FromVersionID = p.ID, v1.ID
		res, err := h.svc.CreateVersion(context.Background(), c.req)
		if err != nil {
			t.Fatalf("%s: a create submitted while a job runs must be accepted: %v", c.name, err)
		}
		if res.Job == nil {
			t.Fatalf("%s: want a queued job, got %+v", c.name, res)
		}
		queued[i] = res.Job
	}
	close(gate)

	if done := h.wait(running.Job); done.Status != jobs.StatusFailed {
		t.Fatalf("the running solve must fail when pixi.toml is edited under it: %+v", done)
	}
	for i, c := range cases {
		done := h.wait(queued[i])
		if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrWorkingCopyModified.Error()) {
			t.Fatalf("%s: want the job to fail with ErrWorkingCopyModified, got %+v", c.name, done)
		}
	}
	if got := readFile(t, manifestPath); got != edit {
		t.Fatalf("the edit must be left on disk, got:\n%s", got)
	}
	if d := h.detail(p.ID); d.InstalledVersionID == nil || *d.InstalledVersionID != v1.ID {
		t.Fatalf("version 1 must stay installed, got %+v", d.InstalledVersionID)
	}
}

// awaitLock waits until job reaches pixi lock, with the fake's lockGate
// and lockStarted set. It fails at once with the job's state when the job
// ends before that, rather than waiting for the test timeout.
func (h *harness) awaitLock(job *jobs.Job, started <-chan struct{}) {
	h.t.Helper()
	if job == nil {
		h.t.Fatal("awaitLock: nil job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	ended := make(chan jobs.Job, 1)
	go func() {
		if j, err := h.runner.Wait(ctx, job.ID); err == nil {
			ended <- j
		}
	}()
	select {
	case <-started:
	case j := <-ended:
		h.t.Fatalf("job %s ended before pixi lock: %+v", job.ID, j)
	case <-ctx.Done():
		h.t.Fatalf("job %s did not reach pixi lock", job.ID)
	}
}

func TestConcurrentWritersAreRecordedOneOnTopOfTheOther(t *testing.T) {
	h := newHarness(t)
	p, _ := h.newProject("writers", false)

	const writers = 12
	var wg sync.WaitGroup
	errs := make(chan error, writers)
	for i := range writers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			manifest := fmt.Sprintf("[workspace]\nname = \"writers\"\nplatforms = [\"linux-64\"]\n# %d\n", i)
			errs <- h.svc.versionTx(context.Background(), func(tx *gorm.DB) error {
				_, err := h.svc.recordVersion(tx, recordVersionRequest{
					ProjectID: p.ID, EnvironmentSpecification: spec(manifest, fakeLockFor(manifest)), Origin: OriginPulled, Author: "remote",
				})
				return err
			})
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	// versionsOf fails the test unless the versions are one chain.
	list := h.versions.versionsOf(t, p.ID)
	if len(list) != writers+1 {
		t.Fatalf("want %d versions, got %d", writers+1, len(list))
	}

	// After a failed insert the next version is still recorded on the
	// latest and becomes the latest.
	h.versions.setRecordErr(errors.New("disk full"))
	err := h.svc.versionTx(context.Background(), func(tx *gorm.DB) error {
		_, err := h.svc.recordVersion(tx, recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec("[workspace]\n# x\n", "version: 6\n"), Origin: OriginPulled})
		return err
	})
	if err == nil {
		t.Fatal("want the insert error")
	}
	h.versions.setRecordErr(nil)
	err = h.svc.versionTx(context.Background(), func(tx *gorm.DB) error {
		v, err := h.svc.recordVersion(tx, recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec("[workspace]\n# y\n", "version: 6\n"), Origin: OriginPulled})
		if err != nil {
			return err
		}
		latest, err := latestVersion(tx, p.ID, "id")
		if err == nil && latest.ID != v.ID {
			return fmt.Errorf("latest = %s, want the version just recorded %s", ShortID(latest.ID), ShortID(v.ID))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRecordVersionChecks(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("checks", false)
	_, otherV1 := h.newProject("checks-other", false)
	recordV := func(req recordVersionRequest) (*ProjectVersion, error) {
		var v *ProjectVersion
		err := h.svc.versionTx(context.Background(), func(tx *gorm.DB) error {
			var err error
			v, err = h.svc.recordVersion(tx, req)
			return err
		})
		return v, err
	}
	record := func(req recordVersionRequest) error {
		_, err := recordV(req)
		return err
	}
	m, l := "[workspace]\n# checks\n", "version: 6\n# checks\n"
	if err := record(recordVersionRequest{ProjectID: uuid.New(), EnvironmentSpecification: spec(m, l), Origin: OriginPulled}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: %v", err)
	}
	if err := record(recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec(m, l), Origin: OriginPulled, Tags: []string{"LATEST"}}); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("reserved tag: %v", err)
	}
	if err := record(recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec(" ", l), Origin: OriginPulled}); !errors.Is(err, ErrInvalidManifest) {
		t.Fatalf("empty manifest: %v", err)
	}
	for _, lock := range []string{"", " \n"} {
		if err := record(recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec(m, lock), Origin: OriginPulled}); !errors.Is(err, ErrInvalidRequest) {
			t.Fatalf("empty lock %q: want ErrInvalidRequest, got %v", lock, err)
		}
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 1 {
		t.Fatalf("refused records must write nothing, %d versions", n)
	}
	if err := record(recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec(m, l), Origin: "rolled_back"}); err == nil {
		t.Fatal("unknown origin must be refused")
	}

	// A tag already on another version is refused by recordVersion itself,
	// not only by the callers' up-front checks.
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: p.ID, Name: "held", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	if err := record(recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: spec(m, l), Origin: OriginPulled, Tags: []string{"held"}}); !errors.Is(err, ErrTagExists) {
		t.Fatalf("tag on another version: want ErrTagExists, got %v", err)
	}

	// Content equal to the latest version is still a new version, recorded
	// on the latest.
	v, err := recordV(recordVersionRequest{ProjectID: p.ID, EnvironmentSpecification: v1.EnvironmentSpecification, Origin: OriginPulled, Author: "tester"})
	if err != nil || v.ID != h.versions.nth(t, p.ID, 2).ID || v.ContentHash != v1.ContentHash {
		t.Fatalf("want a new version 2 with version 1's hash, got %+v, %v", v, err)
	}
	if v.BaseVersionID == nil || *v.BaseVersionID != v1.ID {
		t.Fatalf("version 2 must be recorded on version 1, got base %v", deref(v.BaseVersionID))
	}

	// Each project's versions are a chain of their own, and the first
	// version of a project has no base.
	other, err := recordV(recordVersionRequest{ProjectID: otherV1.ProjectID, EnvironmentSpecification: spec(m, l), Origin: OriginPulled})
	if err != nil || other.BaseVersionID == nil || *other.BaseVersionID != otherV1.ID {
		t.Fatalf("a version of the other project must be recorded on its own latest %s, got %+v, %v", ShortID(otherV1.ID), other, err)
	}
	q := &Project{Name: "empty", Path: filepath.Join(t.TempDir(), "empty")}
	h.insertRow(q)
	first, err := recordV(recordVersionRequest{ProjectID: q.ID, EnvironmentSpecification: spec(m, l), Origin: OriginPulled})
	if err != nil || first.BaseVersionID != nil {
		t.Fatalf("the first version must have no base, got %+v, %v", first, err)
	}
}

func spec(manifest, lock string) EnvironmentSpecification {
	return EnvironmentSpecification{Manifest: manifest, Lock: lock}
}

// WorkingCopyVersionID follows the version whose files nebi last put in the
// project directory, through installs that fail and uninstalls. A resolved
// version is recorded on the latest version whatever WorkingCopyVersionID
// says, and moves WorkingCopyVersionID to itself.
func TestWorkingCopyVersionFollowsTheFilesOnDisk(t *testing.T) {
	// onDiskBeforeResolved returns WorkingCopyVersionID before a resolved
	// version is recorded, and checks that the resolved version is
	// recorded on the latest version and becomes the version on disk.
	onDiskBeforeResolved := func(t *testing.T, h *harness, p *Project) string {
		t.Helper()
		onDisk, err := projectIn(h.db, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		list := h.versions.versionsOf(t, p.ID)
		latest := list[len(list)-1]
		manifest := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) + "# edited\n"
		if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte(fakeLockFor(manifest)), 0o644); err != nil {
			t.Fatal(err)
		}
		res, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil)
		if err != nil {
			t.Fatalf("CreateResolvedVersion: %v", err)
		}
		if res.Version.BaseVersionID == nil || *res.Version.BaseVersionID != latest.ID {
			t.Fatalf("resolved version: base = %v, want the latest version %s", deref(res.Version.BaseVersionID), ShortID(latest.ID))
		}
		after, err := projectIn(h.db, p.ID)
		if err != nil {
			t.Fatal(err)
		}
		if after.WorkingCopyVersionID == nil || *after.WorkingCopyVersionID != res.Version.ID {
			t.Fatalf("WorkingCopyVersionID = %v, want the resolved version %s", deref(after.WorkingCopyVersionID), ShortID(res.Version.ID))
		}
		if onDisk.WorkingCopyVersionID == nil {
			return ""
		}
		return *onDisk.WorkingCopyVersionID
	}

	t.Run("after an uninstall", func(t *testing.T) {
		h := newHarness(t)
		p, v1 := h.newProject("uninstalled", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		if job := h.uninstall(p.ID); job.Status != jobs.StatusCompleted {
			t.Fatalf("uninstall: %+v", job)
		}
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v1.ID {
			t.Fatalf("on disk = %q, want the last installed version %s", ShortID(onDisk), ShortID(v1.ID))
		}
	})

	t.Run("after a failed install", func(t *testing.T) {
		h := newHarness(t)
		p, v1 := h.newProject("failed", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		third := newerSpec()
		third.Packages = append(third.Packages, artifact.Package{Name: "scipy"})
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, Spec: third})
		h.setPixi(func(f *fakePixi) { f.installErr = errors.New("download failed") })
		if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID}); job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		h.setPixi(func(f *fakePixi) { f.installErr = nil })
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v2.ID {
			t.Fatalf("on disk = %q, want the version that failed to install %s", ShortID(onDisk), ShortID(v2.ID))
		}
	})

	t.Run("after an install that could not write the files", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory the test cannot write")
		}
		h := newHarness(t)
		p, v1 := h.newProject("unwritable", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		if err := os.Chmod(p.Path, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p.Path, 0o755) })
		job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID})
		if err := os.Chmod(p.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		if job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		if readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) != v1.Manifest {
			t.Fatal("the failed write must leave version 1's pixi.toml in place")
		}
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v1.ID {
			t.Fatalf("on disk = %q, want version 1 %s, whose files are still on disk", ShortID(onDisk), ShortID(v1.ID))
		}
	})

	t.Run("after an install that could not write files already in place", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory the test cannot write")
		}
		h := newHarness(t)
		p, v1 := h.newProject("copied", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		// The user copies version 2's files in by hand before installing it.
		if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(v2.Manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte(v2.Lock), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(p.Path, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p.Path, 0o755) })
		job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID})
		if err := os.Chmod(p.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		if job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v2.ID {
			t.Fatalf("on disk = %q, want version 2 %s, whose files are on disk", ShortID(onDisk), ShortID(v2.ID))
		}
	})

	t.Run("after an install that could not write into an empty directory", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory the test cannot write")
		}
		h := newHarness(t)
		p, v1 := h.newProject("emptied", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		// The user removes both files, so the install has nothing to replace.
		for _, name := range []string{artifact.ManifestFile, artifact.LockFile} {
			if err := os.Remove(filepath.Join(p.Path, name)); err != nil {
				t.Fatal(err)
			}
		}
		if err := os.Chmod(p.Path, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(p.Path, 0o755) })
		job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID})
		if err := os.Chmod(p.Path, 0o755); err != nil {
			t.Fatal(err)
		}
		if job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		if _, err := os.Stat(filepath.Join(p.Path, artifact.ManifestFile)); !errors.Is(err, fs.ErrNotExist) {
			t.Fatalf("the failed write must leave the directory without a pixi.toml, got %v", err)
		}
		// The user writes the files again, starting from version 1's.
		if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(v1.Manifest), 0o644); err != nil {
			t.Fatal(err)
		}
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v1.ID {
			t.Fatalf("on disk = %q, want version 1 %s: nebi never wrote version 2's files", ShortID(onDisk), ShortID(v1.ID))
		}
	})

	t.Run("after an install that wrote only pixi.toml", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("needs a directory the test cannot write")
		}
		h := newHarness(t)
		p, v1 := h.newProject("half-written", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		// pixi.lock links into a directory the test cannot write, so the
		// install writes pixi.toml and then fails to write pixi.lock.
		lockDir := t.TempDir()
		lockPath := filepath.Join(p.Path, artifact.LockFile)
		if err := os.Rename(lockPath, filepath.Join(lockDir, artifact.LockFile)); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(lockDir, artifact.LockFile), lockPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lockDir, 0o555); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(lockDir, 0o755) })
		job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID})
		if err := os.Chmod(lockDir, 0o755); err != nil {
			t.Fatal(err)
		}
		if job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		if readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) != v2.Manifest {
			t.Fatal("the install must have written version 2's pixi.toml")
		}
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v2.ID {
			t.Fatalf("on disk = %q, want version 2 %s, whose pixi.toml is on disk", ShortID(onDisk), ShortID(v2.ID))
		}
	})

	t.Run("after a version created without install", func(t *testing.T) {
		h := newHarness(t)
		p, v1 := h.newProject("never-installed", false)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v1.ID {
			t.Fatalf("on disk = %q, want version 1 %s, whose files the solve put back", ShortID(onDisk), ShortID(v1.ID))
		}
	})

	t.Run("after a failed install and an uninstall", func(t *testing.T) {
		h := newHarness(t)
		p, v1 := h.newProject("failed-uninstalled", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		h.setPixi(func(f *fakePixi) { f.installErr = errors.New("download failed") })
		if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID}); job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		h.setPixi(func(f *fakePixi) { f.installErr = nil })
		if job := h.uninstall(p.ID); job.Status != jobs.StatusCompleted {
			t.Fatalf("uninstall: %+v", job)
		}
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v2.ID {
			t.Fatalf("on disk = %q, want the version that failed to install %s", ShortID(onDisk), ShortID(v2.ID))
		}
	})

	t.Run("after a failed install and a resolved version", func(t *testing.T) {
		h := newHarness(t)
		p, v1 := h.newProject("failed-resolved", true)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
		v2 := h.versions.versionsOf(t, p.ID)[1]
		h.setPixi(func(f *fakePixi) { f.installErr = errors.New("download failed") })
		if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID}); job.Status != jobs.StatusFailed {
			t.Fatalf("install: want failed, got %+v", job)
		}
		h.setPixi(func(f *fakePixi) { f.installErr = nil })
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v2.ID {
			t.Fatalf("first resolved: on disk = %q, want the version that failed to install %s", ShortID(onDisk), ShortID(v2.ID))
		}
		r3 := h.versions.versionsOf(t, p.ID)[2]
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != r3.ID {
			t.Fatalf("second resolved: on disk = %q, want the first resolved version %s", ShortID(onDisk), ShortID(r3.ID))
		}
	})

	t.Run("after a resolved version with one installed", func(t *testing.T) {
		h := newHarness(t)
		p, v1 := h.newProject("installed-chain", true)
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != v1.ID {
			t.Fatalf("first resolved: on disk = %q, want version 1 %s", ShortID(onDisk), ShortID(v1.ID))
		}
		r2 := h.versions.versionsOf(t, p.ID)[1]
		if onDisk := onDiskBeforeResolved(t, h, p); onDisk != r2.ID {
			t.Fatalf("second resolved: on disk = %q, want the first resolved version %s", ShortID(onDisk), ShortID(r2.ID))
		}
	})
}

func TestCreateResolvedVersion(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("hand-edited", true)
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)
	lockPath := filepath.Join(p.Path, artifact.LockFile)

	// The user edits pixi.toml by hand.
	edited := readFile(t, manifestPath) + "scipy = \"*\"\n"
	if err := os.WriteFile(manifestPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.svc.WorkingCopyStatus(context.Background(), p.ID); st != WorkingCopyModified {
		t.Fatalf("working copy = %s, want modified", st)
	}
	// Not locked yet: refused.
	if _, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil); !errors.Is(err, ErrLockStale) {
		t.Fatalf("stale lock: want ErrLockStale, got %v", err)
	}
	// The user runs pixi lock.
	if err := os.WriteFile(lockPath, []byte(fakeLockFor(edited)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "add scipy", []string{"wip"})
	if err != nil {
		t.Fatalf("CreateResolvedVersion: %v", err)
	}
	v := res.Version
	if res.Job != nil || v == nil || v.ID != h.versions.nth(t, p.ID, 2).ID || v.Origin != OriginResolved ||
		v.BaseVersionID == nil || *v.BaseVersionID != v1.ID || v.Description != "add scipy" {
		t.Fatalf("want resolved version 2 based on the installed version 1, got %+v", res)
	}
	if v.Manifest != edited || v.Lock != fakeLockFor(edited) {
		t.Fatal("the resolved version must hold the files on disk")
	}
	if tags := h.versions.tagsOf(t, p.ID); tags["wip"] != v.ID {
		t.Fatalf("tags = %v", tags)
	}
	d := h.detail(p.ID)
	if d.InstalledVersionID == nil || *d.InstalledVersionID != v1.ID {
		t.Fatal("a resolved version must not change InstalledVersionID")
	}
	// The directory now holds the new version: nothing in it is in no
	// version, although the installed version is still the first.
	if st, err := h.svc.WorkingCopyStatus(context.Background(), p.ID); err != nil || st != WorkingCopyClean {
		t.Fatalf("working copy after recording it = %s, %v; want clean", st, err)
	}

	// The same files again are recorded as a new version.
	res, err = h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil)
	if err != nil || res.Version.ID != h.versions.nth(t, p.ID, 3).ID || res.Version.ContentHash != v.ContentHash {
		t.Fatalf("want version 3 with version 2's content, got %+v, %v", res, err)
	}
}

func TestCreateResolvedVersionRefusals(t *testing.T) {
	h := newHarness(t)
	p, _ := h.newProject("refused", false)
	lockPath := filepath.Join(p.Path, artifact.LockFile)

	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil); !errors.Is(err, ErrLockStale) {
		t.Fatalf("no pixi.lock: want ErrLockStale, got %v", err)
	}
	// A missing lock is refused before pixi runs, so the result does not
	// depend on what pixi's check does without a lock file.
	h.pixi.mu.Lock()
	checks := len(h.pixi.checkCalls)
	h.pixi.mu.Unlock()
	if checks != 0 {
		t.Fatalf("no pixi.lock: CheckLock must not run, ran %d times", checks)
	}
	if err := os.Remove(filepath.Join(p.Path, artifact.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil); !errors.Is(err, ErrWorkingCopyMissing) {
		t.Fatalf("no pixi.toml: want ErrWorkingCopyMissing, got %v", err)
	}
	if _, err := h.svc.CreateResolvedVersion(context.Background(), uuid.New(), "Recorded by hand", nil); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: want ErrNotFound, got %v", err)
	}

	// A check that cannot run is an ordinary error, not ErrLockStale.
	q, _ := h.newProject("check-broken", false)
	h.pixi.mu.Lock()
	h.pixi.checkErr = errors.New("pixi not found")
	h.pixi.mu.Unlock()
	if _, err := h.svc.CreateResolvedVersion(context.Background(), q.ID, "Recorded by hand", nil); err == nil || errors.Is(err, ErrLockStale) {
		t.Fatalf("want a plain error, got %v", err)
	}
	// The runner's typed stale-lock error, wrapped, is ErrLockStale and
	// keeps the runner's message; one whose StaleLock is false is not.
	for _, c := range []struct {
		err   error
		stale bool
	}{
		{fmt.Errorf("pixi lock --check: %w", fakeStaleLock{"q"}), true},
		{notStale{}, false},
	} {
		h.pixi.mu.Lock()
		h.pixi.checkErr = c.err
		h.pixi.mu.Unlock()
		_, err := h.svc.CreateResolvedVersion(context.Background(), q.ID, "Recorded by hand", nil)
		if err == nil || errors.Is(err, ErrLockStale) != c.stale || !strings.Contains(err.Error(), c.err.Error()) {
			t.Fatalf("CheckLock error %v: want stale=%v with its message, got %v", c.err, c.stale, err)
		}
	}
	h.pixi.mu.Lock()
	h.pixi.checkErr = nil
	h.pixi.mu.Unlock()
	if _, err := h.svc.CreateResolvedVersion(context.Background(), q.ID, "Recorded by hand", []string{"sha-1"}); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("reserved tag: want ErrInvalidTag, got %v", err)
	}
}

// A resolved version recorded after an older version was installed is
// recorded on the latest version, with no confirmation, and the chain
// stays one line.
func TestResolvedVersionAfterAnOlderInstallIsRecordedOnTheLatest(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("older-installed", true)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Install: true})
	v2 := h.versions.nth(t, p.ID, 2)
	// Version 1 is installed again: the files on disk are an older version's.
	if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v1.ID}); job.Status != jobs.StatusCompleted {
		t.Fatalf("install version 1: %+v", job)
	}
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)
	edited := readFile(t, manifestPath) + "# changed\n"
	if err := os.WriteFile(manifestPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte(fakeLockFor(edited)), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Version.BaseVersionID == nil || *res.Version.BaseVersionID != v2.ID {
		t.Fatalf("resolved version: base = %v, want the latest version %s", deref(res.Version.BaseVersionID), ShortID(v2.ID))
	}
	list := h.versions.versionsOf(t, p.ID)
	if len(list) != 3 || list[2].ID != res.Version.ID {
		t.Fatalf("the resolved version must be version 3, the latest, of %d", len(list))
	}
	d := h.detail(p.ID)
	if d.LatestVersionID == nil || *d.LatestVersionID != res.Version.ID || d.InstalledVersionID == nil || *d.InstalledVersionID != v1.ID {
		t.Fatalf("project after the resolved version: %+v", d.ProjectSummary)
	}
}

func TestCreateResolvedVersionHoldsOffNewJobsUntilRecorded(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	// The working copy is version 1, installed; version 2 is the latest, so
	// CreateResolvedVersion records version 1's files as version 3.
	p, v1 := h.newProject("resolved-race", true)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.versionsOf(t, p.ID)[1]

	checkGate, checkStarted := make(chan struct{}), make(chan struct{}, 1)
	lockGate, lockStarted := make(chan struct{}), make(chan struct{}, 1)
	h.pixi.mu.Lock()
	h.pixi.checkGate, h.pixi.checkStarted = checkGate, checkStarted
	h.pixi.lockGate, h.pixi.lockStarted = lockGate, lockStarted
	h.pixi.mu.Unlock()

	type snapResult struct {
		res *CreateVersionResult
		err error
	}
	snapDone := make(chan snapResult, 1)
	go func() {
		res, err := h.svc.CreateResolvedVersion(ctx, p.ID, "Recorded by hand", nil)
		snapDone <- snapResult{res, err}
	}()
	<-checkStarted

	// A create whose solve rewrites the project directory, submitted while
	// CreateResolvedVersion checks the files.
	createDone := make(chan *CreateVersionResult, 1)
	go func() {
		res, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, AllowOlderBase: true, Manifest: new(pathDepManifest)})
		if err != nil {
			t.Errorf("CreateVersion: %v", err)
		}
		createDone <- res
	}()
	select {
	case <-lockStarted:
		t.Error("a job must not start rewriting the project directory while CreateResolvedVersion reads it")
	case <-time.After(200 * time.Millisecond):
	}
	close(checkGate)

	snap := <-snapDone
	if snap.err != nil {
		t.Fatalf("CreateResolvedVersion: %v", snap.err)
	}
	if v := snap.res.Version; v == nil || v.ID != h.versions.nth(t, p.ID, 3).ID || v.Manifest != v1.Manifest || v.Lock != v1.Lock {
		t.Fatalf("the working copy must be recorded as version 3, got %+v", snap.res)
	}
	close(lockGate)
	if res := <-createDone; res != nil {
		if done := h.wait(res.Job); done.Status != jobs.StatusCompleted {
			t.Fatalf("create job: %+v", done)
		}
	}
}

func TestCreateResolvedVersionRefusedWhileBusy(t *testing.T) {
	h := newHarness(t)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.pixi.lockGate, h.pixi.lockStarted = gate, started
	p, job, err := h.svc.CreateProject(context.Background(), specRequest("busy-resolved"))
	if err != nil {
		t.Fatal(err)
	}
	<-started
	_, err = h.svc.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", nil)
	var busy *BusyError
	if !errors.Is(err, ErrProjectBusy) || !errors.As(err, &busy) || busy.JobIDs[0] != job.ID {
		t.Fatalf("want a BusyError naming the create job, got %v", err)
	}
	close(gate)
	h.wait(job)
}

func TestReadVersions(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("reads", true)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Tags: []string{"beta", "alpha"}})
	v2 := h.versions.versionsOf(t, p.ID)[1]
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}

	list, err := h.svc.ListVersions(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 || list[0].ID != v2.ID || list[1].ID != v1.ID {
		t.Fatalf("want versions newest first, got %+v", list)
	}
	if got := strings.Join(list[0].Tags, ","); got != "latest,alpha,beta" {
		t.Fatalf("version 2 tags = %s", got)
	}
	if got := strings.Join(list[1].Tags, ","); got != "stable" {
		t.Fatalf("version 1 tags = %s", got)
	}
	if list[0].Installed || !list[1].Installed {
		t.Fatal("only version 1 is installed")
	}
	if list[0].BaseVersionID == nil || *list[0].BaseVersionID != v1.ID || list[1].BaseVersionID != nil {
		t.Fatal("version 2 is based on 1, version 1 has no base")
	}
	if list[0].Origin != OriginCreated || list[0].Author != "tester" {
		t.Fatalf("origin/author = %s/%s", list[0].Origin, list[0].Author)
	}
	// File contents are not part of the list.
	if list[0].Manifest != "" || list[0].Lock != "" {
		t.Fatal("the list must not load pixi.toml or pixi.lock")
	}
	raw, err := json.Marshal(list)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "fake lock") || strings.Contains(string(raw), "[workspace]") {
		t.Fatalf("the list response must not contain the files: %s", raw)
	}

	unknown := strings.Repeat("f", 64)
	one, err := h.svc.GetVersion(context.Background(), p.ID, v1.ID)
	if err != nil || one.ID != v1.ID || !one.Installed || strings.Join(one.Tags, ",") != "stable" {
		t.Fatalf("GetVersion(version 1) = %+v, %v", one, err)
	}
	two, err := h.svc.GetVersion(context.Background(), p.ID, v2.ID)
	if err != nil || two.BaseVersionID == nil || *two.BaseVersionID != v1.ID || two.Tags[0] != LatestTag {
		t.Fatalf("GetVersion(version 2) = %+v, %v", two, err)
	}
	if _, err := h.svc.GetVersion(context.Background(), p.ID, unknown); !errors.Is(err, ErrNotFound) {
		t.Fatalf("GetVersion(unknown): want ErrNotFound, got %v", err)
	}

	// Each version is complete on its own.
	for _, v := range []ProjectVersion{v1, v2} {
		manifest, err := h.svc.GetVersionFile(context.Background(), p.ID, v.ID, FileManifest)
		if err != nil || manifest != v.Manifest {
			t.Fatalf("pixi.toml of %s: %v", ShortID(v.ID), err)
		}
		lock, err := h.svc.GetVersionFile(context.Background(), p.ID, v.ID, FileLock)
		if err != nil || lock != v.Lock {
			t.Fatalf("pixi.lock of %s: %v", ShortID(v.ID), err)
		}
	}
	if _, err := h.svc.GetVersionFile(context.Background(), p.ID, v1.ID, "pixi.json"); err == nil {
		t.Fatal("unknown file must be refused")
	}
	if _, err := h.svc.GetVersionFile(context.Background(), p.ID, unknown, FileLock); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown version: want ErrNotFound, got %v", err)
	}
	if _, err := h.svc.ListVersions(context.Background(), uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: want ErrNotFound, got %v", err)
	}
}

func TestTags(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("tagged", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.versionsOf(t, p.ID)[1]
	ctx := context.Background()

	for _, bad := range []string{"latest", "Latest", "sha-123", "SHA-x", "", ".hidden", "-dash", "has space", "a/b", strings.Repeat("a", 129), v2.ID, strings.ToUpper(v2.ID)} {
		if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: bad, VersionID: v1.ID}); !errors.Is(err, ErrInvalidTag) || !errors.Is(err, artifact.ErrInvalidTagName) {
			t.Errorf("SetTag(%q): want ErrInvalidTag and artifact.ErrInvalidTagName, got %v", bad, err)
		}
	}
	for _, good := range []string{"v1.0", "_x", "RC-1", strings.Repeat("a", 128), "shadow"} {
		if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: good, VersionID: v1.ID}); err != nil {
			t.Errorf("SetTag(%q): %v", good, err)
		}
	}

	tag, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "prod", VersionID: v1.ID})
	if err != nil || tag.VersionID != v1.ID || tag.Name != "prod" {
		t.Fatalf("SetTag: %+v, %v", tag, err)
	}
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "prod", VersionID: v1.ID}); err != nil {
		t.Fatalf("setting a tag on its own version again must be a no-op: %v", err)
	}
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "prod", VersionID: v2.ID}); !errors.Is(err, ErrTagExists) {
		t.Fatalf("moving without Move: want ErrTagExists, got %v", err)
	}
	if tag, err = h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "prod", VersionID: v2.ID, Move: true}); err != nil || tag.VersionID != v2.ID {
		t.Fatalf("Move: %+v, %v", tag, err)
	}
	if v, err := h.svc.ResolveVersion(ctx, p.ID, "prod"); err != nil || v.ID != v2.ID || v.Manifest != v2.Manifest {
		t.Fatalf("ResolveVersion(prod) = %v, %v", v, err)
	}
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "x", VersionID: strings.Repeat("0", 64)}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown version: want ErrNotFound, got %v", err)
	}
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "x"}); !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("no version: want ErrInvalidRequest, got %v", err)
	}
	q, qv1 := h.newProject("tagged-other", false)
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "x", VersionID: qv1.ID}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("version of another project: want ErrNotFound, got %v", err)
	}
	// Tags are per project.
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: q.ID, Name: "prod", VersionID: qv1.ID}); err != nil {
		t.Fatalf("the same tag name in another project: %v", err)
	}

	// A delete that names the version the tag must be on refuses, and
	// keeps the tag, when it is on another version.
	for _, other := range []string{v1.ID, strings.Repeat("0", 64)} {
		err := h.svc.DeleteTag(ctx, DeleteTagRequest{ProjectID: p.ID, Name: "prod", VersionID: other})
		if !errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), `tag "prod" is not on version `+ShortID(other)+" of project tagged") {
			t.Fatalf("deleting a tag from a version it is not on: want ErrNotFound, got %v", err)
		}
	}
	if v, err := h.svc.ResolveVersion(ctx, p.ID, "prod"); err != nil || v.ID != v2.ID {
		t.Fatalf("a refused delete must keep the tag: %v, %v", v, err)
	}
	if err := h.svc.DeleteTag(ctx, DeleteTagRequest{ProjectID: p.ID, Name: "prod", VersionID: v2.ID}); err != nil {
		t.Fatalf("deleting a tag from its own version: %v", err)
	}
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "prod", VersionID: v2.ID}); err != nil {
		t.Fatal(err)
	}

	// Deleting a tag keeps its version.
	if err := h.svc.DeleteTag(ctx, DeleteTagRequest{ProjectID: p.ID, Name: "prod"}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ResolveVersion(ctx, p.ID, "prod"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted tag: want ErrNotFound, got %v", err)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 2 {
		t.Fatalf("deleting a tag must keep the version, %d versions", n)
	}
	if err := h.svc.DeleteTag(ctx, DeleteTagRequest{ProjectID: p.ID, Name: "prod"}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleting a missing tag: want ErrNotFound, got %v", err)
	}
	if err := h.svc.DeleteTag(ctx, DeleteTagRequest{ProjectID: p.ID, Name: "latest"}); !errors.Is(err, ErrInvalidTag) {
		t.Fatalf("deleting latest: want ErrInvalidTag, got %v", err)
	}
	if _, ok := h.versions.tagsOf(t, q.ID)["prod"]; !ok {
		t.Fatal("deleting a tag must not touch other projects")
	}
}

func TestLatestAlwaysResolvesToTheNewestVersion(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("latest", false)
	ctx := context.Background()
	check := func(n int) {
		t.Helper()
		want := h.versions.nth(t, p.ID, n).ID
		v, err := h.svc.ResolveVersion(ctx, p.ID, LatestTag)
		if err != nil || v.ID != want {
			t.Fatalf("latest = %v, %v; want version %d", v, err, n)
		}
		list, _ := h.svc.ListVersions(ctx, p.ID)
		for _, s := range list {
			hasLatest := len(s.Tags) > 0 && s.Tags[0] == LatestTag
			if hasLatest != (s.ID == want) {
				t.Fatalf("version %s tags %v; latest must be on version %d only", ShortID(s.ID), s.Tags, n)
			}
		}
	}
	check(1)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	check(2)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, AllowOlderBase: true})
	check(3)

	var n int64
	if err := h.db.Model(&ProjectTag{}).Where("name = ?", LatestTag).Count(&n).Error; err != nil || n != 0 {
		t.Fatalf("latest must never be stored, %d rows", n)
	}
	empty := newHarness(t)
	empty.pixi.lockErr = errors.New("no solve")
	ep, _ := empty.mustCreate(specRequest("empty"))
	if _, err := empty.svc.ResolveVersion(ctx, ep.ID, LatestTag); !errors.Is(err, ErrNotFound) {
		t.Fatalf("latest of a project without versions: want ErrNotFound, got %v", err)
	}
}

func TestWorkingCopyStatus(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	notInstalled, _ := h.newProject("wc-nobase", false)
	if st, err := h.svc.WorkingCopyStatus(ctx, notInstalled.ID); err != nil || st != WorkingCopyNoBase {
		t.Fatalf("not installed: %s, %v", st, err)
	}

	p, _ := h.newProject("wc", true)
	if st, _ := h.svc.WorkingCopyStatus(ctx, p.ID); st != WorkingCopyClean {
		t.Fatalf("after install: %s", st)
	}
	lockPath := filepath.Join(p.Path, artifact.LockFile)
	lock := readFile(t, lockPath)
	if err := os.WriteFile(lockPath, []byte(lock+"# edited\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.svc.WorkingCopyStatus(ctx, p.ID); st != WorkingCopyModified {
		t.Fatalf("edited lock: %s", st)
	}
	if err := os.Remove(lockPath); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.svc.WorkingCopyStatus(ctx, p.ID); st != WorkingCopyModified {
		t.Fatalf("missing lock: %s", st)
	}
	if err := os.Remove(filepath.Join(p.Path, artifact.ManifestFile)); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.svc.WorkingCopyStatus(ctx, p.ID); st != WorkingCopyMissing {
		t.Fatalf("missing pixi.toml: %s", st)
	}
	if err := os.RemoveAll(p.Path); err != nil {
		t.Fatal(err)
	}
	if st, _ := h.svc.WorkingCopyStatus(ctx, p.ID); st != WorkingCopyMissing {
		t.Fatalf("missing directory: %s", st)
	}
	// A project path that has become a regular file holds no pixi.toml
	// either.
	if err := os.WriteFile(p.Path, []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if st, err := h.svc.WorkingCopyStatus(ctx, p.ID); err != nil || st != WorkingCopyMissing {
		t.Fatalf("project path is a file: %s, %v", st, err)
	}
	if _, err := h.svc.CreateResolvedVersion(ctx, p.ID, "Recorded by hand", nil); !errors.Is(err, ErrWorkingCopyMissing) {
		t.Fatalf("recording a project path that is a file: want ErrWorkingCopyMissing, got %v", err)
	}
	if _, err := h.svc.WorkingCopyStatus(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown project: want ErrNotFound, got %v", err)
	}
}

// readWorkingCopy and checkProjectDir report a directory that a regular
// file stands in for, or that is below one, as missing, as they report one
// that does not exist.
func TestWorkingCopyUnderAFileIsMissing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{file, filepath.Join(file, "below")} {
		if _, err := readWorkingCopy(dir); !errors.Is(err, ErrWorkingCopyMissing) {
			t.Errorf("readWorkingCopy(%s): want ErrWorkingCopyMissing, got %v", dir, err)
		}
		if err := checkProjectDir(dir); !errors.Is(err, ErrWorkingCopyMissing) {
			t.Errorf("checkProjectDir(%s): want ErrWorkingCopyMissing, got %v", dir, err)
		}
	}
}

func TestDeleteProjectDeletesVersionsAndTags(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("with-tags", false)
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: p.ID, Name: "keep", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	var versions, tags int64
	h.db.Model(&ProjectVersion{}).Where("project_id = ?", p.ID).Count(&versions)
	h.db.Model(&ProjectTag{}).Where("project_id = ?", p.ID).Count(&tags)
	if versions != 0 || tags != 0 {
		t.Fatalf("versions and tags must go with the project: %d versions, %d tags", versions, tags)
	}
}

func TestMigrateNeverRebuildsTables(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("migrated", false)
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: p.ID, Name: "kept", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var stmts []string
	if err := h.db.Callback().Raw().Before("gorm:raw").Register("test:migrate_sql", func(tx *gorm.DB) {
		mu.Lock()
		stmts = append(stmts, tx.Statement.SQL.String())
		mu.Unlock()
	}); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(h.db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	mu.Lock()
	if len(stmts) != 0 {
		t.Fatalf("Migrate on an up-to-date database must change nothing, ran: %q", stmts)
	}
	mu.Unlock()

	// A missing column and index are added back without touching the rows.
	if err := h.db.Exec("DROP INDEX idx_client_project_versions_content_hash").Error; err != nil {
		t.Fatal(err)
	}
	if err := h.db.Exec("ALTER TABLE client_project_versions DROP COLUMN description").Error; err != nil {
		t.Fatal(err)
	}
	mu.Lock()
	stmts = nil
	mu.Unlock()
	if err := Migrate(h.db); err != nil {
		t.Fatalf("Migrate with a missing column: %v", err)
	}
	m := h.db.Migrator()
	if !m.HasColumn(&ProjectVersion{}, "description") || !m.HasIndex(&ProjectVersion{}, "idx_client_project_versions_content_hash") {
		t.Fatal("Migrate must add the missing column and index")
	}
	mu.Lock()
	for _, s := range stmts {
		if strings.Contains(s, "__temp") || strings.HasPrefix(strings.ToUpper(strings.TrimSpace(s)), "DROP") {
			t.Fatalf("Migrate must not rebuild a table: %q", s)
		}
	}
	mu.Unlock()
	if list := h.versions.versionsOf(t, p.ID); len(list) != 1 || list[0].Manifest != v1.Manifest {
		t.Fatal("rows must be kept")
	}
	if tags := h.versions.tagsOf(t, p.ID); tags["kept"] != v1.ID {
		t.Fatalf("tags must be kept: %v", tags)
	}
}

func TestVersionTablesHaveForeignKeys(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("fk", false)
	if err := h.db.Delete(&Project{}, "id = ?", p.ID).Error; err == nil {
		t.Fatal("a project with versions must not be deletable on its own")
	}
	bad := ProjectVersion{ID: strings.Repeat("1", 64), ProjectID: uuid.New(), EnvironmentSpecification: spec("x", ""), ContentHash: "h", Origin: OriginPulled, Author: "a"}
	if err := h.db.Create(&bad).Error; err == nil {
		t.Fatal("a version of an unknown project must be refused")
	}
	if err := h.db.Create(&ProjectTag{ProjectID: p.ID, Name: "dangling", VersionID: strings.Repeat("0", 64)}).Error; err == nil {
		t.Fatal("a tag on an unknown version must be refused")
	}
	if err := h.db.Create(&ProjectTag{ProjectID: p.ID, Name: "ok", VersionID: v1.ID}).Error; err != nil {
		t.Fatal(err)
	}
}

func TestCreateProjectValidatesTagsUpFront(t *testing.T) {
	h := newHarness(t)
	for _, bad := range []string{"latest", "sha-abc", "two words"} {
		req := specRequest("tag-check")
		req.Tags = []string{"ok", bad}
		if _, _, err := h.svc.CreateProject(context.Background(), req); !errors.Is(err, ErrInvalidTag) {
			t.Fatalf("tag %q: want ErrInvalidTag, got %v", bad, err)
		}
	}
	if h.projectCount() != 0 || exists(filepath.Join(h.projectsDir, "tag-check")) {
		t.Fatal("a refused tag must create no row and no directory")
	}
	if lock, _ := h.pixi.calls(); len(lock) != 0 {
		t.Fatal("a refused tag must start no job")
	}
}

// notStale is an error with a StaleLock method that reports false.
type notStale struct{}

func (notStale) Error() string   { return "lock check interrupted" }
func (notStale) StaleLock() bool { return false }
