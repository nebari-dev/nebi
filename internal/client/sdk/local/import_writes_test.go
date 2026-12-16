package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// The tests here cover what other callers may do to a project while it is
// being imported, and to one whose import did not end and was not undone
// (part 7 of https://github.com/nebari-dev/nebi/issues/734): every write
// is refused until the import has ended or the project is gone.

// outsideWrite is one call that writes to a project, made from outside
// the project's jobs. v is a version of the project.
type outsideWrite struct {
	name string
	call func(ctx context.Context, svc *Service, projectID uuid.UUID, v string) error
}

// outsideWrites are the exported calls of Service that write to an
// existing project, other than DeleteProject, which has rules of its own.
func outsideWrites() []outsideWrite {
	changed := strings.Replace(importManifest, "3.12.*", "3.13.*", 1)
	return []outsideWrite{
		{"CreateVersion, an unchanged copy", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: id, FromVersionID: v})
			return err
		}},
		{"CreateVersion, an unchanged copy with install", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: id, FromVersionID: v, Install: true})
			return err
		}},
		{"CreateVersion, a solve", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: id, FromVersionID: v, Manifest: &changed, AllowOlderBase: true})
			return err
		}},
		{"CreateResolvedVersion", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			_, err := svc.CreateResolvedVersion(ctx, id, "mine", nil)
			return err
		}},
		{"SetTag", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.SetTag(ctx, SetTagRequest{ProjectID: id, Name: "mine", VersionID: v})
			return err
		}},
		{"DeleteTag", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			return svc.DeleteTag(ctx, DeleteTagRequest{ProjectID: id, Name: "mine"})
		}},
		{"DeleteVersion", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			return svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: id, VersionID: v})
		}},
		{"DeleteVersions", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			return svc.DeleteVersions(ctx, DeleteVersionsRequest{ProjectID: id, VersionIDs: []string{v}})
		}},
		{"RecordPulledVersion", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.RecordPulledVersion(ctx, id, pulledOn(&v, "outside", "mallory", time.Now()), nil)
			return err
		}},
		{"RebaseVersions", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.RebaseVersions(ctx, RebaseRequest{ProjectID: id, Unpushed: []string{v}})
			return err
		}},
		{"InstallVersion", func(ctx context.Context, svc *Service, id uuid.UUID, v string) error {
			_, err := svc.InstallVersion(ctx, InstallRequest{ProjectID: id, VersionID: &v})
			return err
		}},
		{"InstallVersion with no version", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			_, err := svc.InstallVersion(ctx, InstallRequest{ProjectID: id})
			return err
		}},
		{"Uninstall", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			_, err := svc.Uninstall(ctx, id)
			return err
		}},
		{"RenameProject", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			_, err := svc.RenameProject(ctx, id, "renamed")
			return err
		}},
		{"WhenIdle", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			return svc.WhenIdle(ctx, id, func() error { return errors.New("WhenIdle ran its function") })
		}},
		{"SubmitWhenIdle", func(ctx context.Context, svc *Service, id uuid.UUID, _ string) error {
			_, err := svc.SubmitWhenIdle(ctx, id, func() (*IdleJob, error) {
				return nil, errors.New("SubmitWhenIdle ran its function")
			})
			return err
		}},
	}
}

// wantImportBusy checks that err refuses a write to a project whose import
// has not ended, naming the jobs in jobIDs.
func wantImportBusy(t *testing.T, name string, err error, projectID uuid.UUID, jobIDs []uuid.UUID) {
	t.Helper()
	var busy *BusyError
	if !errors.As(err, &busy) || !errors.Is(err, ErrProjectBusy) {
		t.Errorf("%s: got %v, want a *BusyError", name, err)
		return
	}
	if busy.ProjectID != projectID || !busy.ImportUnfinished || !slices.Equal(busy.JobIDs, jobIDs) {
		t.Errorf("%s: got %+v, want project %s, ImportUnfinished, jobs %v", name, busy, projectID, jobIDs)
	}
}

// wantReadsWork checks that the reads of a project still answer.
func wantReadsWork(t *testing.T, svc *Service, projectID uuid.UUID, v string) {
	t.Helper()
	ctx := context.Background()
	if _, err := svc.GetProject(ctx, projectID); err != nil {
		t.Errorf("GetProject: %v", err)
	}
	if _, err := svc.ListVersions(ctx, projectID); err != nil {
		t.Errorf("ListVersions: %v", err)
	}
	if _, err := svc.GetVersion(ctx, projectID, v); err != nil {
		t.Errorf("GetVersion: %v", err)
	}
	if _, err := svc.GetVersionFile(ctx, projectID, v, FileManifest); err != nil {
		t.Errorf("GetVersionFile: %v", err)
	}
	if _, err := svc.ResolveVersion(ctx, projectID, LatestTag); err != nil {
		t.Errorf("ResolveVersion: %v", err)
	}
	if _, err := svc.WorkingCopyStatus(ctx, projectID); err != nil {
		t.Errorf("WorkingCopyStatus: %v", err)
	}
	if _, err := svc.ProjectJobs(ctx, projectID); err != nil {
		t.Errorf("ProjectJobs: %v", err)
	}
}

// While a line is being imported, every write to the project from outside
// the import job is refused with a *BusyError naming the import job, and
// changes nothing: the import then ends with the line as it was given.
// Without the refusal, an unchanged copy recorded between two versions
// made the next record fail with ErrBaseNotLatest, and the failed import
// deleted the copy the user had just been given.
func TestWritesDuringAnImportAreRefused(t *testing.T) {
	h := newHarness(t)
	line := serverLine(3)
	recorded, release := make(chan struct{}), make(chan struct{})
	req := lineRequest("from-server", func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
		if err := record(line[0]); err != nil {
			return "", err
		}
		close(recorded)
		<-release
		for _, pv := range line[1:] {
			if err := record(pv); err != nil {
				return "", err
			}
		}
		return line[2].ID, nil
	})
	p, job := h.startImport(req)
	<-recorded

	ctx := context.Background()
	for _, w := range outsideWrites() {
		wantImportBusy(t, w.name, w.call(ctx, h.svc, p.ID, line[0].ID), p.ID, []uuid.UUID{job.ID})
	}
	wantReadsWork(t, h.svc, p.ID, line[0].ID)
	// Deleting the project is refused while its import job runs, as for
	// any job.
	var busy *BusyError
	if _, err := h.svc.DeleteProject(ctx, p.ID, DeleteProjectOptions{DeleteFiles: true}); !errors.As(err, &busy) || !slices.Equal(busy.JobIDs, []uuid.UUID{job.ID}) {
		t.Errorf("DeleteProject during the import: %v, want a *BusyError naming the import job", err)
	}
	if d := h.detail(p.ID); d.State != StateCreating || d.JobID == nil || *d.JobID != job.ID {
		t.Errorf("during the import: %+v", d.ProjectSummary)
	}

	close(release)
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v", done)
	}
	if got := lineIDs(serverLineOf(h.versions.versionsOf(t, p.ID))); !slices.Equal(got, lineIDs(line)) {
		t.Errorf("chain = %v, want the line %v", got, lineIDs(line))
	}
	if tags := h.versions.tagsOf(t, p.ID); len(tags) != 0 {
		t.Errorf("tags = %v, want none", tags)
	}
	row := h.projectRow(p.ID)
	if row.Name != "from-server" || row.InstallingVersionID != nil || row.InstalledVersionID != nil {
		t.Errorf("row = %+v", row)
	}
	if list, _ := h.runner.ProjectJobs(ctx, p.ID); len(list) != 1 {
		t.Errorf("%d jobs for the project, want only the import", len(list))
	}

	// Once the import has ended, the same calls go through.
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "mine", VersionID: line[0].ID}); err != nil {
		t.Errorf("SetTag after the import: %v", err)
	}
	if res, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: line[0].ID}); err != nil || res.Version == nil {
		t.Errorf("CreateVersion after the import: %+v, %v", res, err)
	}
	if _, err := h.svc.RenameProject(ctx, p.ID, "renamed"); err != nil {
		t.Errorf("RenameProject after the import: %v", err)
	}
}

// The same holds for an import of one version from a registry, while its
// job runs.
func TestWritesDuringARegistryImportAreRefused(t *testing.T) {
	h := newHarness(t)
	started, release := make(chan struct{}), make(chan struct{})
	req := ImportRequest{Name: "from-registry", JobType: jobs.TypeRegistryImport, Origin: OriginRegistry,
		Fetch: func(context.Context, io.Writer) (EnvironmentSpecification, error) {
			close(started)
			<-release
			return importedSpec(), nil
		}}
	p, job := h.startImport(req)
	<-started
	ctx := context.Background()
	for _, w := range outsideWrites() {
		wantImportBusy(t, w.name, w.call(ctx, h.svc, p.ID, "0123456789abcdef"), p.ID, []uuid.UUID{job.ID})
	}
	close(release)
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v", done)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 1 {
		t.Errorf("%d versions, want 1", n)
	}
}

// failUndo makes the undo of an import into dir fail: pixi.toml there
// cannot be read, so removeImported cannot tell whether it is the import's.
// It returns the function that makes it readable again.
func failUndo(t *testing.T, dir string) func() {
	t.Helper()
	path := filepath.Join(dir, artifact.ManifestFile)
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	if _, err := os.ReadFile(path); err == nil {
		t.Skip("a file with no permissions can be read (running as root?)")
	}
	return func() {
		if err := os.Chmod(path, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// leftoverImport imports a line into an existing directory and fails the
// import in Completed with an undo that fails too, so the project, its
// versions, its files and its pendingImport row are all left. It returns
// the project, the failed job and the function that lets a later undo
// succeed.
func (h *harness) leftoverImport(line []PulledVersion) (*Project, jobs.Job, func()) {
	h.t.Helper()
	dir := filepath.Join(h.resolved(h.t.TempDir()), "env")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		h.t.Fatal(err)
	}
	writeTestFile(h.t, filepath.Join(dir, "keep.csv"), "mine")
	var fix func()
	req := lineRequest("leftover", (&lineFetch{line: line, checkout: line[len(line)-1].ID}).fetch)
	req.Path = dir
	req.Completed = func(*gorm.DB, uuid.UUID, []string, io.Writer) error {
		fix = failUndo(h.t, dir)
		return errors.New("links could not be written")
	}
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, "links could not be written") || !strings.Contains(job.Error, "undoing the import") {
		h.t.Fatalf("job = %s %q, want a failed import whose undo failed", job.Status, job.Error)
	}
	var records int64
	h.db.Model(&pendingImport{}).Where("project_id = ?", p.ID).Count(&records)
	if records != 1 || h.projectCount() != 1 || len(h.versions.versionsOf(h.t, p.ID)) != len(line) {
		h.t.Fatalf("the failed undo must leave everything: %d import records, %d projects", records, h.projectCount())
	}
	return p, job, fix
}

// A project whose import failed and whose undo failed too still has its
// pendingImport row. It never reads as a usable project: it reads as
// lock_failed, as a failed import from a registry does, linked to the
// failed job. Every write to it is refused, so RecoverImports, which
// removes it at the next start, removes nothing a user added. Reads still
// answer.
func TestALeftoverImportIsNotUsable(t *testing.T) {
	h := newHarness(t)
	line := serverLine(2)
	p, job, fix := h.leftoverImport(line)
	// The files can be read again; the import is still not undone.
	fix()

	d := h.detail(p.ID)
	if d.State != StateLockFailed || d.JobID == nil || *d.JobID != job.ID {
		t.Errorf("state = %s (job %v), want lock_failed linked to the import job %s", d.State, d.JobID, job.ID)
	}
	ctx := context.Background()
	for _, w := range outsideWrites() {
		wantImportBusy(t, w.name, w.call(ctx, h.svc, p.ID, line[0].ID), p.ID, nil)
	}
	wantReadsWork(t, h.svc, p.ID, line[0].ID)
	if got := lineIDs(serverLineOf(h.versions.versionsOf(t, p.ID))); !slices.Equal(got, lineIDs(line)) {
		t.Errorf("chain = %v, want the line %v", got, lineIDs(line))
	}
	if list, _ := h.runner.ProjectJobs(ctx, p.ID); len(list) != 1 {
		t.Errorf("%d jobs for the project, want only the import", len(list))
	}

	// After a restart there is no job, and it is still lock_failed.
	r := h.restarted()
	if d := r.detail(p.ID); d.State != StateLockFailed || d.JobID != nil {
		t.Errorf("after a restart: state %s (job %v), want lock_failed with no job", d.State, d.JobID)
	}
	_, err := r.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "mine", VersionID: line[0].ID})
	wantImportBusy(t, "SetTag after a restart", err, p.ID, nil)

	// The clean-up can be retried: RecoverImports removes it, with what the
	// import wrote, and keeps the user's file.
	if err := r.svc.RecoverImports(ctx); err != nil {
		t.Fatalf("RecoverImports: %v", err)
	}
	h.assertLineGone(p.ID)
	if got := readFile(t, filepath.Join(p.Path, "keep.csv")); got != "mine" {
		t.Errorf("the user's file = %q", got)
	}
	for _, f := range []string{artifact.ManifestFile, artifact.LockFile} {
		if exists(filepath.Join(p.Path, f)) {
			t.Errorf("%s was left in the user's directory", f)
		}
	}
}

// A leftover import can be deleted, as before: DeleteProject removes its
// rows, the pendingImport row included, so RecoverImports has nothing left
// to do.
func TestDeleteALeftoverImport(t *testing.T) {
	for _, deleteFiles := range []bool{false, true} {
		t.Run(fmt.Sprintf("delete files %v", deleteFiles), func(t *testing.T) {
			h := newHarness(t)
			p, _, fix := h.leftoverImport(serverLine(2))
			fix()
			job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: deleteFiles})
			if err != nil {
				t.Fatalf("DeleteProject: %v", err)
			}
			if job != nil {
				if done := h.wait(job); done.Status != jobs.StatusCompleted {
					t.Fatalf("removal job: %+v", done)
				}
			}
			h.assertLineGone(p.ID)
			if exists(p.Path) == deleteFiles {
				t.Errorf("the directory exists: %v, with DeleteFiles %v", exists(p.Path), deleteFiles)
			}
			if err := h.svc.RecoverImports(context.Background()); err != nil {
				t.Fatalf("RecoverImports: %v", err)
			}
		})
	}
}

// crashPoint is where an import is stopped as if the process died.
type crashPoint string

const (
	crashBeforeFirst  crashPoint = "before the first version"
	crashBetween      crashPoint = "between two versions"
	crashAtCheck      crashPoint = "during the lock check"
	crashInCompleted  crashPoint = "inside Completed"
	crashedImportName            = "crashed"
)

// reopen opens a second handle on the harness database, for a service that
// is made to crash by closing it.
func (h *harness) reopen() (*gorm.DB, func()) {
	h.t.Helper()
	var files []struct {
		Name string
		File string
	}
	if err := h.db.Raw("PRAGMA database_list").Scan(&files).Error; err != nil {
		h.t.Fatal(err)
	}
	path := ""
	for _, f := range files {
		if f.Name == "main" {
			path = f.File
		}
	}
	if path == "" {
		h.t.Fatal("no file for the main database")
	}
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)&_txlock=immediate"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		h.t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		h.t.Fatal(err)
	}
	return db, func() { _ = sqlDB.Close() }
}

// A crash at any point before the import ended leaves the project with
// its pendingImport row, which reads as lock_failed and refuses writes
// until RecoverImports, at the next start, removes the project, the
// versions recorded so far, the files written and the directories created,
// and keeps a directory the user already had with everything else in it.
//
// The crash is simulated by a first service on a database handle of its
// own, which is closed at the crash point: from then on the import job can
// neither write nor undo anything, as if the process had died, and a
// transaction it had open is rolled back. A second service on the same
// database, with a runner of its own, is the next start.
func TestRecoverImportsAfterACrashAnywhere(t *testing.T) {
	line := serverLine(3)
	for _, at := range []crashPoint{crashBeforeFirst, crashBetween, crashAtCheck, crashInCompleted} {
		for _, existing := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s, existing directory %v", at, existing), func(t *testing.T) {
				h := newHarness(t)
				db, crash := h.reopen()
				runner := jobs.NewMemory(jobs.Options{})
				t.Cleanup(runner.Close)
				first, err := New(Options{DB: db, Jobs: runner, Pixi: h.pixi, DataDir: h.dataDir, ProjectsDir: h.projectsDir})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(first.Close)

				reached, release := make(chan struct{}, 1), make(chan struct{})
				stop := func() { reached <- struct{}{}; <-release }
				req := lineRequest(crashedImportName, nil)
				recordUpTo := map[crashPoint]int{crashBeforeFirst: 0, crashBetween: 2}
				req.FetchLine = func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
					for i, pv := range line {
						if n, ok := recordUpTo[at]; ok && i == n {
							stop()
						}
						if err := record(pv); err != nil {
							return "", err
						}
					}
					return line[2].ID, nil
				}
				switch at {
				case crashAtCheck:
					h.pixi.checkGate, h.pixi.checkStarted = release, reached
				case crashInCompleted:
					req.Completed = func(*gorm.DB, uuid.UUID, []string, io.Writer) error {
						stop()
						return errors.New("the process died")
					}
				}

				base := h.resolved(t.TempDir())
				dir := filepath.Join(base, "new", "env")
				if existing {
					dir = filepath.Join(base, "env")
					if err := os.MkdirAll(filepath.Join(dir, "data"), 0o755); err != nil {
						t.Fatal(err)
					}
					writeTestFile(t, filepath.Join(dir, "data", "keep.csv"), "mine")
				}
				req.Path = dir
				p, job, err := first.ImportProject(context.Background(), req)
				if err != nil {
					t.Fatal(err)
				}
				<-reached
				crash()
				close(release)
				if done, _ := runner.Wait(context.Background(), job.ID); done.Status != jobs.StatusFailed {
					t.Fatalf("the crashed job = %+v", done)
				}

				// The next start: until RecoverImports runs, the project is
				// there, reads as lock_failed and refuses writes.
				r := h.restarted()
				d := r.detail(p.ID)
				if d.State != StateLockFailed || d.JobID != nil {
					t.Errorf("after the crash: state %s (job %v), want lock_failed with no job", d.State, d.JobID)
				}
				ctx := context.Background()
				for _, w := range outsideWrites() {
					wantImportBusy(t, w.name, w.call(ctx, r.svc, p.ID, line[0].ID), p.ID, nil)
				}
				if err := r.svc.RecoverImports(ctx); err != nil {
					t.Fatalf("RecoverImports: %v", err)
				}
				h.assertLineGone(p.ID)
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
				// The name and the path are free again.
				h.pixi.checkGate, h.pixi.checkStarted = nil, nil
				retry := lineRequest(crashedImportName, (&lineFetch{line: line, checkout: line[2].ID}).fetch)
				retry.Path = dir
				if _, job, err := r.svc.ImportProject(ctx, retry); err != nil {
					t.Errorf("import again: %v", err)
				} else if done, _ := r.runner.Wait(ctx, job.ID); done.Status != jobs.StatusCompleted {
					t.Errorf("import again: %+v", done)
				}
			})
		}
	}
}
