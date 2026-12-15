package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

func TestDeleteRefusesWhileBusy(t *testing.T) {
	h := newHarness(t)
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.pixi.lockGate, h.pixi.lockStarted = gate, started

	p, job, err := h.svc.CreateProject(context.Background(), specRequest("busy"))
	if err != nil {
		t.Fatal(err)
	}
	<-started

	_, err = h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if !errors.Is(err, ErrProjectBusy) {
		t.Fatalf("want ErrProjectBusy, got %v", err)
	}
	var busy *BusyError
	if !errors.As(err, &busy) || busy.ProjectID != p.ID || len(busy.JobIDs) != 1 || busy.JobIDs[0] != job.ID {
		t.Fatalf("want a BusyError naming job %s, got %#v", job.ID, err)
	}
	if h.projectCount() != 1 || !exists(p.Path) {
		t.Fatal("a refused delete must change nothing")
	}
	if h.versions.deletes() != 0 {
		t.Fatal("a refused delete must not touch versions")
	}

	close(gate)
	h.wait(job)
	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
		t.Fatalf("delete after the job finished: %v", err)
	}
}

func TestDeleteProjectWithFiles(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("gone"))
	h.insertSibling(t, p.ID)

	job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if job == nil || job.Type != jobs.TypeDeleteFiles || job.ProjectID != p.ID {
		t.Fatalf("want a delete_files job, got %+v", job)
	}
	if h.projectCount() != 1 {
		t.Fatal("the row must be deleted at once, before the files; only the sibling must remain")
	}
	if _, err := h.svc.GetProject(context.Background(), p.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("deleted project: want ErrNotFound, got %v", err)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 0 {
		t.Fatalf("versions must be deleted with the project, %d left", n)
	}
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("file removal job: %+v", done)
	}
	if exists(p.Path) {
		t.Fatal("the project directory must be removed")
	}
	if !exists(h.resolved(h.projectsDir)) {
		t.Fatal("only the project directory may be removed, not the projects dir")
	}
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 {
		t.Fatalf("the moved-aside directory must be removed: %v", left)
	}
	if h.pendingCount() != 0 {
		t.Fatal("the removal record must be cleared once the directory is gone")
	}
}

// trashEntries lists the moved-aside directories in dir.
func trashEntries(t *testing.T, dir string) []string {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, e := range entries {
		if strings.Contains(e.Name(), ".deleting-") {
			out = append(out, e.Name())
		}
	}
	return out
}

// gatedDeletes holds delete_files jobs until gate is closed.
type gatedDeletes struct {
	*jobs.Memory
	gate chan struct{}
}

func (g gatedDeletes) Submit(ctx context.Context, id uuid.UUID, typ jobs.Type, run jobs.Func, opts ...jobs.SubmitOption) (*jobs.Job, error) {
	if typ == jobs.TypeDeleteFiles {
		inner := run
		run = func(ctx context.Context, log io.Writer) error {
			<-g.gate
			return inner(ctx, log)
		}
	}
	return g.Memory.Submit(ctx, id, typ, run, opts...)
}

func TestRecreateWhileFilesAreBeingRemoved(t *testing.T) {
	gate := make(chan struct{})
	var runner *jobs.Memory
	h := newHarness(t, func(o *Options) {
		runner = o.Jobs.(*jobs.Memory)
		o.Jobs = gatedDeletes{Memory: runner, gate: gate}
	})
	old, _ := h.mustCreate(specRequest("reuse"))
	delJob, err := h.svc.DeleteProject(context.Background(), old.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if exists(old.Path) {
		t.Fatal("the path must be free as soon as DeleteProject returns")
	}

	// The removal job has not run yet; create the same project again.
	p, job := h.mustCreate(specRequest("reuse"))
	if job.Status != jobs.StatusCompleted || p.Path != old.Path {
		t.Fatalf("recreate: job %+v, project %+v", job, p)
	}

	close(gate)
	if done := h.wait(delJob); done.Status != jobs.StatusCompleted {
		t.Fatalf("removal job: %+v", done)
	}
	if !exists(filepath.Join(p.Path, "pixi.toml")) {
		t.Fatal("the old project's removal must not touch the new project's files")
	}
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 {
		t.Fatalf("the moved-aside directory must be removed: %v", left)
	}
}

func TestDeleteFilesWhenDirectoryIsAlreadyGone(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("vanished"))
	if err := os.RemoveAll(p.Path); err != nil {
		t.Fatal(err)
	}
	job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("removal job: %+v", done)
	}
	if h.projectCount() != 0 {
		t.Fatal("the row must be deleted")
	}
	if h.pendingCount() != 0 {
		t.Fatal("no removal record may be left when there was nothing to move")
	}
}

// insertSibling adds an unrelated project so tests can check that a delete
// only touches its own rows.
func (h *harness) insertSibling(t *testing.T, notID uuid.UUID) {
	t.Helper()
	sib := &Project{Name: "sibling", Path: filepath.Join(t.TempDir(), "sibling")}
	h.insertRow(sib)
	if sib.ID == notID {
		t.Fatal("sibling collides")
	}
}

func TestDeleteWithoutFilesKeepsDirectory(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("keep-files"))
	job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if job != nil {
		t.Fatalf("no file removal was asked, so no job: %+v", job)
	}
	if h.projectCount() != 0 {
		t.Fatal("the row must be deleted")
	}
	if !exists(filepath.Join(p.Path, "pixi.toml")) {
		t.Fatal("files must be kept when DeleteFiles is false")
	}
}

// TestDeleteFilesRefusesHomeAndProjectsDir covers rows for directories
// CreateProject refuses, which an older client or a direct insert can
// leave in the database. The check must run on delete, because
// removeProjectDir only sees the moved-aside path.
func TestDeleteFilesRefusesHomeAndProjectsDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	h := newHarness(t)
	if err := os.MkdirAll(h.projectsDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for i, dir := range []string{h.resolved(home), filepath.Dir(h.resolved(home)), h.resolved(h.projectsDir)} {
		keep := filepath.Join(dir, "keep.txt")
		if err := os.WriteFile(keep, []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := &Project{Name: fmt.Sprintf("broad-%d", i), Path: dir}
		h.insertRow(p)
		_, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
		if !errors.Is(err, ErrProtectedPath) {
			t.Fatalf("%s: want ErrProtectedPath, got %v", dir, err)
		}
		if readFile(t, keep) != "keep" || h.pendingCount() != 0 {
			t.Fatalf("%s: a refused delete must leave the directory in place", dir)
		}
		// The refusal must restore the project: deleting it without its
		// files still works.
		if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
			t.Fatalf("%s: delete without files after a refusal: %v", dir, err)
		}
		if readFile(t, keep) != "keep" {
			t.Fatalf("%s: delete without files must keep the directory", dir)
		}
	}
}

// TestDeleteFilesWithoutHomeDirectory covers checkOwnable when the home
// directory is unknown: the default projects directory is then unknown
// too, so only a configured Options.ProjectsDir lets DeleteFiles run.
func TestDeleteFilesWithoutHomeDirectory(t *testing.T) {
	t.Setenv("HOME", "")
	t.Setenv("USERPROFILE", "")
	newProject := func(t *testing.T, h *harness) *Project {
		dir := filepath.Join(t.TempDir(), "thesis")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "keep.txt"), []byte("keep"), 0o644); err != nil {
			t.Fatal(err)
		}
		p := &Project{Name: "thesis", Path: h.resolved(dir)}
		h.insertRow(p)
		return p
	}

	t.Run("projects directory unset refuses", func(t *testing.T) {
		h := newHarness(t, func(o *Options) { o.ProjectsDir = "" })
		p := newProject(t, h)
		_, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
		if err == nil || !strings.Contains(err.Error(), "home directory") {
			t.Fatalf("want an error about the home directory, got %v", err)
		}
		if readFile(t, filepath.Join(p.Path, "keep.txt")) != "keep" || h.pendingCount() != 0 {
			t.Fatal("a refused delete must leave the directory in place")
		}
		if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
			t.Fatalf("delete without files must not need the home directory: %v", err)
		}
		if readFile(t, filepath.Join(p.Path, "keep.txt")) != "keep" {
			t.Fatal("delete without files must keep the directory")
		}
	})

	t.Run("projects directory set deletes", func(t *testing.T) {
		h := newHarness(t)
		p := newProject(t, h)
		job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
		if err != nil {
			t.Fatal(err)
		}
		if done := h.wait(job); done.Status != jobs.StatusCompleted {
			t.Fatalf("file removal job: %+v", done)
		}
		if exists(p.Path) {
			t.Fatal("the directory must be removed")
		}
	})
}

func TestDeleteFilesOfExistingDirectory(t *testing.T) {
	h := newHarness(t)
	dir := filepath.Join(t.TempDir(), "thesis")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "thesis.tex"), []byte("chapter 1"), 0o644); err != nil {
		t.Fatal(err)
	}
	req := specRequest("thesis")
	req.Path = dir
	p, _ := h.mustCreate(req)

	job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("file removal job: %+v", done)
	}
	if exists(p.Path) || h.projectCount() != 0 {
		t.Fatal("nebi owns a directory the user chose, so deleting with files removes all of it")
	}
}

func TestDeleteIsOneTransaction(t *testing.T) {
	var hookCalls []uuid.UUID
	failing := errors.New("publication rows locked")
	h := newHarness(t, func(o *Options) {
		o.DeleteHooks = []DeleteHook{func(tx *gorm.DB, id uuid.UUID) error {
			hookCalls = append(hookCalls, id)
			return failing
		}}
	})
	p, _ := h.mustCreate(specRequest("atomic"))

	_, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if !errors.Is(err, failing) {
		t.Fatalf("want the hook error, got %v", err)
	}
	if len(hookCalls) != 1 || hookCalls[0] != p.ID {
		t.Fatalf("hook calls = %v", hookCalls)
	}
	// The versions were deleted inside the transaction; the rollback must
	// bring them back together with the project row.
	if h.versions.deletes() != 1 {
		t.Fatalf("version deletes = %d, want 1", h.versions.deletes())
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 1 {
		t.Fatalf("versions must be rolled back, %d left", n)
	}
	if h.projectCount() != 1 {
		t.Fatal("the project row must be rolled back")
	}
	if !exists(filepath.Join(p.Path, "pixi.toml")) {
		t.Fatal("files must be moved back when the records could not be deleted")
	}
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 {
		t.Fatalf("no moved-aside directory may be left: %v", left)
	}
	if h.pendingCount() != 0 {
		t.Fatal("the removal record must be dropped when the delete is rolled back")
	}
	if list, _ := h.runner.ProjectJobs(context.Background(), p.ID); len(list) != 1 {
		t.Fatalf("no file removal job may be submitted, jobs: %+v", list)
	}
}

func TestDeleteVersionFailureRollsBack(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("rollback"))
	h.versions.setDeleteErr(errors.New("versions table locked"))
	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err == nil {
		t.Fatal("want an error")
	}
	if h.projectCount() != 1 || len(h.versions.versionsOf(t, p.ID)) != 1 {
		t.Fatal("project row and versions must be rolled back")
	}
}

func TestDeleteUnknownProject(t *testing.T) {
	h := newHarness(t)
	if _, err := h.svc.DeleteProject(context.Background(), uuid.New(), DeleteProjectOptions{}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("want ErrNotFound, got %v", err)
	}
}

func TestRemoveProjectDirGuards(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, dir := range []string{"", "relative/dir", string(filepath.Separator), home} {
		if err := removeProjectDir(dir); err == nil {
			t.Errorf("removeProjectDir(%q) must refuse", dir)
		}
	}
	if !exists(home) {
		t.Fatal("home must survive")
	}
}

func TestDeleteFilesRefusedWhenAnotherProjectIsInside(t *testing.T) {
	h := newHarness(t)
	outer, _ := h.mustCreate(specRequest("outer"))
	// Create refuses nested paths, but a directory can be moved inside
	// another one after it was tracked. Insert the row directly to stand
	// for that.
	innerDir := filepath.Join(outer.Path, "inner")
	if err := os.MkdirAll(innerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	inner := &Project{Name: "inner", Path: innerDir}
	h.insertRow(inner)

	_, err := h.svc.DeleteProject(context.Background(), outer.ID, DeleteProjectOptions{DeleteFiles: true})
	if !errors.Is(err, ErrPathTaken) {
		t.Fatalf("want ErrPathTaken, got %v", err)
	}
	if h.projectCount() != 2 || !exists(innerDir) {
		t.Fatal("a refused delete must keep both rows and the inner project's files")
	}

	// Deleting the inner project's files is fine: nothing else is inside it.
	job, err := h.svc.DeleteProject(context.Background(), inner.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatalf("delete inner: %v", err)
	}
	h.wait(job)
	if exists(innerDir) || !exists(outer.Path) {
		t.Fatal("only the inner directory may be removed")
	}
}

// deleteRecorder is a JobRunner that records, for each ProjectDeleted
// call, whether the project row was gone and the project's jobs then.
type deleteRecorder struct {
	*jobs.Memory
	db *gorm.DB

	mu    sync.Mutex
	calls map[uuid.UUID][]deletedCall
}

type deletedCall struct {
	rows int64
	jobs []jobs.Job
}

func (r *deleteRecorder) ProjectDeleted(ctx context.Context, id uuid.UUID) error {
	var c deletedCall
	if err := r.db.Model(&Project{}).Where("id = ?", id).Count(&c.rows).Error; err != nil {
		return err
	}
	c.jobs, _ = r.Memory.ProjectJobs(ctx, id)
	r.mu.Lock()
	r.calls[id] = append(r.calls[id], c)
	r.mu.Unlock()
	return r.Memory.ProjectDeleted(ctx, id)
}

func TestDeleteReportsProjectDeleted(t *testing.T) {
	rec := &deleteRecorder{calls: map[uuid.UUID][]deletedCall{}}
	h := newHarness(t, func(o *Options) {
		rec.Memory, rec.db = o.Jobs.(*jobs.Memory), o.DB
		o.Jobs = rec
	})
	withFiles, _ := h.mustCreate(specRequest("with-files"))
	kept, _ := h.mustCreate(specRequest("files-kept"))
	failed, _ := h.mustCreate(specRequest("failed"))

	job, err := h.svc.DeleteProject(context.Background(), withFiles.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	calls := rec.calls[withFiles.ID]
	if len(calls) != 1 || calls[0].rows != 0 {
		t.Fatalf("ProjectDeleted must be called once, after the row is deleted: %+v", calls)
	}
	if js := calls[0].jobs; len(js) == 0 || js[len(js)-1].ID != job.ID {
		t.Fatalf("ProjectDeleted must come after the removal job %s is submitted, jobs then: %+v", job.ID, js)
	}

	if _, err := h.svc.DeleteProject(context.Background(), kept.ID, DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if calls := rec.calls[kept.ID]; len(calls) != 1 || calls[0].rows != 0 {
		t.Fatalf("a delete that keeps the files must report the project deleted too: %+v", calls)
	}

	h.versions.setDeleteErr(errors.New("versions table locked"))
	if _, err := h.svc.DeleteProject(context.Background(), failed.ID, DeleteProjectOptions{}); err == nil {
		t.Fatal("want an error")
	}
	if calls := rec.calls[failed.ID]; len(calls) != 0 {
		t.Fatalf("a delete that did not happen must not report the project deleted: %+v", calls)
	}
}

func TestFailedDeleteAcceptsJobsAgain(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("kept"))
	h.versions.setDeleteErr(errors.New("versions table locked"))
	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true}); err == nil {
		t.Fatal("want an error")
	}
	job, err := h.runner.Submit(context.Background(), p.ID, jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	if err != nil {
		t.Fatalf("a project whose delete failed must accept jobs again: %v", err)
	}
	h.wait(job)
}

func TestDeleteFilesRefusedForAliasedProjectInside(t *testing.T) {
	h := newHarness(t)
	outer, _ := h.mustCreate(specRequest("outer"))
	innerDir := filepath.Join(outer.Path, "inner")
	if err := os.MkdirAll(innerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	var aliases []string
	// Create refuses these paths, but after directories are moved a
	// stored path can reach the directory through a symlink...
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(outer.Path, link); err == nil {
		aliases = append(aliases, filepath.Join(link, "inner"), link)
	}
	// ...or, on a case-insensitive filesystem, in another case.
	if caseInsensitive(t, filepath.Dir(outer.Path)) {
		upper := filepath.Join(filepath.Dir(outer.Path), "OUTER")
		aliases = append(aliases, filepath.Join(upper, "inner"), upper)
	}
	if len(aliases) == 0 {
		t.Skip("no symlinks and a case-sensitive filesystem")
	}

	for i, alias := range aliases {
		other := &Project{Name: fmt.Sprintf("alias-%d", i), Path: alias}
		h.insertRow(other)
		_, err := h.svc.DeleteProject(context.Background(), outer.ID, DeleteProjectOptions{DeleteFiles: true})
		if !errors.Is(err, ErrPathTaken) {
			t.Fatalf("%s: want ErrPathTaken, got %v", alias, err)
		}
		if !exists(innerDir) || h.pendingCount() != 0 {
			t.Fatalf("%s: a refused delete must change nothing", alias)
		}
		if err := h.db.Delete(other).Error; err != nil {
			t.Fatal(err)
		}
	}
}

// TestDeleteFilesRefusedForProjectMovedInsideBehindSymlink is the case
// where a tracked project's stored path is itself a symlink into the
// directory being deleted: a project whose directory the user moved into
// another one, leaving a symlink at the old path.
func TestDeleteFilesRefusedForProjectMovedInsideBehindSymlink(t *testing.T) {
	h := newHarness(t)
	outer, _ := h.mustCreate(specRequest("outer"))
	req := specRequest("inner")
	req.Path = filepath.Join(t.TempDir(), "inner")
	inner, _ := h.mustCreate(req)

	moved := filepath.Join(outer.Path, "inner")
	if err := os.Rename(inner.Path, moved); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(moved, inner.Path); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}

	_, err := h.svc.DeleteProject(context.Background(), outer.ID, DeleteProjectOptions{DeleteFiles: true})
	if !errors.Is(err, ErrPathTaken) {
		t.Fatalf("want ErrPathTaken, got %v", err)
	}
	if !exists(filepath.Join(moved, "pixi.toml")) || h.projectCount() != 2 || h.pendingCount() != 0 {
		t.Fatal("a refused delete must keep both rows and the inner project's files")
	}
}

// TestDeleteFilesChecksNestingAfterMovingBack covers a delete that runs
// while an earlier interrupted delete left the directory moved aside. The
// nested-project check looks at the directory on disk, so it must run
// after the directory is moved back, or it sees nothing inside.
func TestDeleteFilesChecksNestingAfterMovingBack(t *testing.T) {
	h := newHarness(t)
	outer, _ := h.mustCreate(specRequest("outer"))
	innerDir := filepath.Join(outer.Path, "inner")
	if err := os.MkdirAll(innerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	// The row reaches inner through a symlink to outer, so only the
	// on-disk check can tell it is inside outer.
	link := filepath.Join(t.TempDir(), "link")
	if err := os.Symlink(outer.Path, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	h.insertRow(&Project{Name: "inner", Path: filepath.Join(link, "inner")})
	h.crashMidDelete(outer)

	_, err := h.svc.DeleteProject(context.Background(), outer.ID, DeleteProjectOptions{DeleteFiles: true})
	if !errors.Is(err, ErrPathTaken) {
		t.Fatalf("want ErrPathTaken, got %v", err)
	}
	if !exists(innerDir) || h.projectCount() != 2 || h.pendingCount() != 0 {
		t.Fatal("the directory must be moved back and the inner project's files kept")
	}
	if left := trashEntries(t, filepath.Dir(outer.Path)); len(left) != 0 {
		t.Fatalf("no moved-aside directory may be left: %v", left)
	}
	// The project was retired before the check; the refusal must let it
	// take work again.
	h.mustAcceptJobs(outer.ID)
	if _, err := h.svc.DeleteProject(context.Background(), outer.ID, DeleteProjectOptions{}); err != nil {
		t.Fatalf("a delete without files must still succeed after the refused one: %v", err)
	}
}

// TestDeleteAcceptsJobsWhenMovingBackFails covers a delete that cannot move
// back a directory an earlier interrupted delete left aside, because
// something now sits at the project path. The project was retired before
// the move back, so the failure must let it take work again.
func TestDeleteAcceptsJobsWhenMovingBackFails(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("blocked"))
	trash := h.crashMidDelete(p)
	if err := os.MkdirAll(p.Path, 0o755); err != nil {
		t.Fatal(err)
	}

	_, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err == nil || !strings.Contains(err.Error(), "moving") {
		t.Fatalf("want a move-back error, got %v", err)
	}
	if h.projectCount() != 1 || !exists(trash) || h.pendingCount() != 1 {
		t.Fatal("a failed move back must keep the project, the moved-aside directory and its record")
	}
	h.mustAcceptJobs(p.ID)
}

// TestDeleteFilesRefusedWhenProjectCannotBeChecked covers a tracked project
// whose path cannot be resolved: its stored path is a symlink into the
// directory being deleted, inside a directory that cannot be read. The
// nested-project check cannot tell where it points, so the delete must be
// refused instead of treating it as unrelated.
func TestDeleteFilesRefusedWhenProjectCannotBeChecked(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot read")
	}
	h := newHarness(t)
	outer, _ := h.mustCreate(specRequest("outer"))
	innerDir := filepath.Join(outer.Path, "inner")
	if err := os.MkdirAll(innerDir, 0o755); err != nil {
		t.Fatal(err)
	}
	locked := filepath.Join(h.resolved(t.TempDir()), "locked")
	if err := os.MkdirAll(locked, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(locked, "inner")
	if err := os.Symlink(innerDir, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	h.insertRow(&Project{Name: "inner", Path: link})
	if err := os.Chmod(locked, 0o000); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })

	job, err := h.svc.DeleteProject(context.Background(), outer.ID, DeleteProjectOptions{DeleteFiles: true})
	if err == nil {
		h.wait(job)
		t.Fatal("want an error when another project's path cannot be checked")
	}
	if !exists(innerDir) || h.projectCount() != 2 || h.pendingCount() != 0 {
		t.Fatal("a refused delete must keep both rows and the files")
	}
	h.mustAcceptJobs(outer.ID)
}

// mustAcceptJobs fails the test unless the project accepts a new job, as
// it must after a delete that was refused or failed.
func (h *harness) mustAcceptJobs(id uuid.UUID) {
	h.t.Helper()
	job, err := h.runner.Submit(context.Background(), id, jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	if err != nil {
		h.t.Fatalf("the project must accept jobs again: %v", err)
	}
	h.wait(job)
}

func (h *harness) pendingCount() int64 {
	h.t.Helper()
	var n int64
	if err := h.db.Model(&pendingRemoval{}).Count(&n).Error; err != nil {
		h.t.Fatal(err)
	}
	return n
}

// failingDeletes is a JobRunner whose Submit fails for file removal jobs.
type failingDeletes struct{ *jobs.Memory }

func (f failingDeletes) Submit(ctx context.Context, id uuid.UUID, typ jobs.Type, run jobs.Func, opts ...jobs.SubmitOption) (*jobs.Job, error) {
	if typ == jobs.TypeDeleteFiles {
		return nil, errors.New("queue unavailable")
	}
	return f.Memory.Submit(ctx, id, typ, run, opts...)
}

// restart returns a new Service on the harness database with its own job
// runner, as after the client restarts.
func (h *harness) restart() (*Service, *jobs.Memory) {
	h.t.Helper()
	runner := jobs.NewMemory(jobs.Options{})
	svc, err := New(Options{DB: h.db, Jobs: runner, Pixi: h.pixi, DataDir: h.dataDir, ProjectsDir: h.projectsDir})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() {
		svc.Close()
		runner.Close()
	})
	return svc, runner
}

func TestRecoverDeletesAfterSubmitFailure(t *testing.T) {
	h := newHarness(t, func(o *Options) { o.Jobs = failingDeletes{o.Jobs.(*jobs.Memory)} })
	p, _ := h.mustCreate(specRequest("stranded"))

	_, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err == nil || !strings.Contains(err.Error(), "could not be started") {
		t.Fatalf("want a submit error, got %v", err)
	}
	if h.projectCount() != 0 || exists(p.Path) {
		t.Fatal("the project is deleted and its path is free")
	}
	if len(trashEntries(t, filepath.Dir(p.Path))) != 1 || h.pendingCount() != 1 {
		t.Fatal("the moved-aside directory must be recorded")
	}

	svc, runner := h.restart()
	started, err := svc.RecoverDeletes(context.Background())
	if err != nil || len(started) != 1 {
		t.Fatalf("RecoverDeletes: %v, %d jobs", err, len(started))
	}
	if done, _ := runner.Wait(context.Background(), started[0].ID); done.Status != jobs.StatusCompleted {
		t.Fatalf("removal job: %+v", done)
	}
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 || h.pendingCount() != 0 {
		t.Fatalf("the directory and its record must be gone: %v", left)
	}
}

// crashMidDelete leaves p as a delete that stopped after moving its
// directory aside: the record is written and the directory moved.
func (h *harness) crashMidDelete(p *Project) string {
	h.t.Helper()
	r, err := h.svc.moveAside(context.Background(), p)
	if err != nil || r == nil {
		h.t.Fatalf("moveAside: %v", err)
	}
	return r.TrashPath
}

func TestRecoverDeletesAfterCrash(t *testing.T) {
	t.Run("before the commit the directory is moved back", func(t *testing.T) {
		h := newHarness(t)
		p, _ := h.mustCreate(specRequest("interrupted"))
		trash := h.crashMidDelete(p)

		svc, _ := h.restart()
		started, err := svc.RecoverDeletes(context.Background())
		if err != nil || len(started) != 0 {
			t.Fatalf("RecoverDeletes: %v, %d jobs", err, len(started))
		}
		if !exists(filepath.Join(p.Path, "pixi.toml")) || exists(trash) || h.pendingCount() != 0 {
			t.Fatal("the project directory must be back and the record gone")
		}
	})
	t.Run("after the commit the directory is removed", func(t *testing.T) {
		h := newHarness(t)
		p, _ := h.mustCreate(specRequest("committed"))
		trash := h.crashMidDelete(p)
		// The delete's transaction commits: versions, then the row.
		if err := h.db.Transaction(func(tx *gorm.DB) error {
			if err := deleteProjectVersions(tx, p.ID); err != nil {
				return err
			}
			return tx.Delete(&Project{}, "id = ?", p.ID).Error
		}); err != nil {
			t.Fatal(err)
		}

		svc, runner := h.restart()
		started, err := svc.RecoverDeletes(context.Background())
		if err != nil || len(started) != 1 {
			t.Fatalf("RecoverDeletes: %v, %d jobs", err, len(started))
		}
		runner.Wait(context.Background(), started[0].ID)
		if exists(trash) || h.pendingCount() != 0 {
			t.Fatal("the moved-aside directory and its record must be gone")
		}
	})
	t.Run("a record without a moved directory is dropped", func(t *testing.T) {
		h := newHarness(t)
		p, _ := h.mustCreate(specRequest("unmoved"))
		if err := h.db.Create(&pendingRemoval{ID: uuid.New(), ProjectID: p.ID, Path: p.Path, TrashPath: p.Path + ".gone"}).Error; err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.RecoverDeletes(context.Background()); err != nil {
			t.Fatal(err)
		}
		if !exists(p.Path) || h.pendingCount() != 0 {
			t.Fatal("the project must be untouched and the record dropped")
		}
	})
}

func TestRecoverDeletesLeavesRunningRemovalAlone(t *testing.T) {
	gate := make(chan struct{})
	h := newHarness(t, func(o *Options) { o.Jobs = gatedDeletes{Memory: o.Jobs.(*jobs.Memory), gate: gate} })
	p, _ := h.mustCreate(specRequest("in-flight"))
	job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	started, err := h.svc.RecoverDeletes(context.Background())
	if err != nil || len(started) != 0 {
		t.Fatalf("RecoverDeletes: %v, %d jobs", err, len(started))
	}
	close(gate)
	h.wait(job)
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 || h.pendingCount() != 0 {
		t.Fatalf("the removal must finish and clear its record: %v", left)
	}
}

func TestDeleteMovesBackDirectoryLeftAside(t *testing.T) {
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("left-aside"))
	h.crashMidDelete(p)

	// The user deletes the record but keeps the files: they must be back
	// at the project path, not left in the hidden directory.
	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if !exists(filepath.Join(p.Path, "pixi.toml")) || h.pendingCount() != 0 {
		t.Fatal("the directory must be moved back and the record dropped")
	}
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 {
		t.Fatalf("no moved-aside directory may be left: %v", left)
	}
}

func TestDeleteMoveAsideFailureChangesNothing(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("needs a directory the test cannot write to")
	}
	h := newHarness(t)
	p, _ := h.mustCreate(specRequest("stuck"))
	parent := filepath.Dir(p.Path)
	if err := os.Chmod(parent, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(parent, 0o755) })

	if _, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true}); err == nil {
		t.Fatal("want an error when the directory cannot be moved")
	}
	if h.projectCount() != 1 || !exists(p.Path) || h.pendingCount() != 0 {
		t.Fatal("a failed move must keep the project, its files, and no record")
	}
	job, err := h.runner.Submit(context.Background(), p.ID, jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	if err != nil {
		t.Fatalf("the project must accept jobs again: %v", err)
	}
	h.wait(job)
}

func TestPendingJobKeepsProjectBusy(t *testing.T) {
	h := newHarnessWithRunner(t, jobs.Options{MaxRunning: 1})
	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.pixi.lockGate, h.pixi.lockStarted = gate, started

	_, firstJob, err := h.svc.CreateProject(context.Background(), specRequest("first"))
	if err != nil {
		t.Fatal(err)
	}
	<-started
	waiting, waitingJob, err := h.svc.CreateProject(context.Background(), specRequest("waiting"))
	if err != nil {
		t.Fatal(err)
	}
	if waitingJob.Status != jobs.StatusPending {
		t.Fatalf("precondition: the second create waits, got %+v", waitingJob)
	}

	// Project state: a pending create is creating, like a running one.
	if d := h.detail(waiting.ID); d.State != StateCreating || d.JobID == nil || *d.JobID != waitingJob.ID {
		t.Fatalf("want creating with the pending job, got %+v", d.ProjectSummary)
	}
	// Delete guard and ErrProjectBusy.
	_, err = h.svc.DeleteProject(context.Background(), waiting.ID, DeleteProjectOptions{DeleteFiles: true})
	var busy *BusyError
	if !errors.Is(err, ErrProjectBusy) || !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != waitingJob.ID {
		t.Fatalf("want a BusyError naming the pending job, got %v", err)
	}
	if h.projectCount() != 2 || !exists(waiting.Path) {
		t.Fatal("a refused delete must change nothing")
	}

	close(gate)
	h.wait(firstJob)
	if done := h.wait(waitingJob); done.Status != jobs.StatusCompleted {
		t.Fatalf("the pending create must run once the slot frees: %+v", done)
	}
	if _, err := h.svc.DeleteProject(context.Background(), waiting.ID, DeleteProjectOptions{DeleteFiles: true}); err != nil {
		t.Fatalf("delete after the job finished: %v", err)
	}
}

func TestRemovalJobCannotBeCancelled(t *testing.T) {
	gate := make(chan struct{})
	release := sync.OnceFunc(func() { close(gate) })
	h := newHarness(t, func(o *Options) {
		o.Jobs = gatedDeletes{Memory: o.Jobs.(*jobs.Memory), gate: gate}
	})
	t.Cleanup(release) // runs before the harness closes the runner
	p, _ := h.mustCreate(specRequest("removing"))
	job, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	err = h.svc.jobs.Cancel(context.Background(), job.ID)
	var nc *jobs.NotCancellableError
	if !errors.As(err, &nc) || !errors.Is(err, jobs.ErrNotCancellable) || nc.JobID != job.ID {
		t.Fatalf("want a *jobs.NotCancellableError, got %v", err)
	}
	release()
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("the removal must run to the end: %+v", done)
	}
	if left := trashEntries(t, filepath.Dir(p.Path)); len(left) != 0 || h.pendingCount() != 0 {
		t.Fatalf("the directory and its record must be gone: %v", left)
	}
}
