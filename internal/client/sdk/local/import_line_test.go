package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// The tests here cover the import of a whole line of versions, the
// "sdk/local: import a whole line" part of
// https://github.com/nebari-dev/nebi/issues/734.

// serverLine returns a line of n versions as a server would hold it,
// oldest first: each based on the one before, by two authors, with
// creation times that are not in the order of the line.
func serverLine(n int) []PulledVersion {
	at := time.Date(2026, 12, 1, 9, 0, 0, 123456000, time.UTC)
	var line []PulledVersion
	var base *string
	for i := range n {
		author := []string{"alice", "bob"}[i%2]
		pv := pulledOn(base, fmt.Sprintf("line-%d", i+1), author, at.Add(time.Duration((i*7)%5)*time.Hour))
		line = append(line, pv)
		base = &line[i].ID
	}
	return line
}

// lineIDs returns the IDs of line, in order.
func lineIDs(line []PulledVersion) []string {
	ids := make([]string, len(line))
	for i, pv := range line {
		ids[i] = pv.ID
	}
	return ids
}

// lineFetch is a FetchLine that records line, oldest first, and returns
// checkout, or err once the line is recorded. It counts its calls.
type lineFetch struct {
	calls    atomic.Int32
	line     []PulledVersion
	checkout string
	err      error
}

func (f *lineFetch) fetch(_ context.Context, log io.Writer, record func(PulledVersion) error) (string, error) {
	f.calls.Add(1)
	for _, pv := range f.line {
		fmt.Fprintf(log, "pulling version %s\n", ShortID(pv.ID))
		if err := record(pv); err != nil {
			return "", err
		}
	}
	return f.checkout, f.err
}

func lineRequest(name string, fetch func(context.Context, io.Writer, func(PulledVersion) error) (string, error)) ImportRequest {
	return ImportRequest{Name: name, JobType: jobs.TypeServerImport, FetchLine: fetch}
}

// startImport imports without waiting for the job.
func (h *harness) startImport(req ImportRequest) (*Project, *jobs.Job) {
	h.t.Helper()
	p, job, err := h.svc.ImportProject(context.Background(), req)
	if err != nil {
		h.t.Fatalf("ImportProject(%q): %v", req.Name, err)
	}
	return p, job
}

// assertLineGone is assertImportGone, and no tag either.
func (h *harness) assertLineGone(id uuid.UUID) {
	h.t.Helper()
	h.assertImportGone(id)
	var tags int64
	if err := h.db.Model(&ProjectTag{}).Where("project_id = ?", id).Count(&tags).Error; err != nil {
		h.t.Fatal(err)
	}
	if tags != 0 {
		h.t.Errorf("%d tags left for project %s", tags, id)
	}
}

// wantOnDisk checks that the project directory holds pv's files.
func wantOnDisk(t *testing.T, dir string, pv PulledVersion) {
	t.Helper()
	if got := readFile(t, filepath.Join(dir, artifact.ManifestFile)); got != pv.Manifest {
		t.Errorf("pixi.toml on disk = %q, want version %s's", got, ShortID(pv.ID))
	}
	if got := readFile(t, filepath.Join(dir, artifact.LockFile)); got != pv.Lock {
		t.Errorf("pixi.lock on disk = %q, want version %s's", got, ShortID(pv.ID))
	}
}

// A line is recorded in order with every field as it was given, the latest
// version is written to the directory, and Completed runs in the
// transaction that ends the import, with the IDs in order.
func TestImportLine(t *testing.T) {
	h := newHarness(t)
	line := serverLine(4)
	latest := line[3]
	f := &lineFetch{line: line, checkout: latest.ID}

	// The project's ID is known once ImportProject returns; FetchLine waits
	// for it, so Completed can write a row of the project.
	var projectID uuid.UUID
	ready := make(chan struct{})
	req := lineRequest("from-server", func(ctx context.Context, log io.Writer, record func(PulledVersion) error) (string, error) {
		<-ready
		return f.fetch(ctx, log, record)
	})
	var completedIDs []string
	var completedJob uuid.UUID
	req.Completed = func(tx *gorm.DB, id uuid.UUID, ids []string, log io.Writer) error {
		if id != projectID {
			return fmt.Errorf("Completed was given project %s, want %s", id, projectID)
		}
		completedIDs = ids
		completedJob, _ = jobs.IDFromContext(tx.Statement.Context)
		fmt.Fprintln(log, "links recorded")
		// The import record is still there: the import has not ended
		// until this transaction commits.
		var records int64
		if err := tx.Model(&pendingImport{}).Where("project_id = ?", projectID).Count(&records).Error; err != nil {
			return err
		}
		if records != 1 {
			return fmt.Errorf("%d import records in Completed", records)
		}
		// A write here is committed with the end of the import.
		return tx.Create(&ProjectTag{ProjectID: projectID, Name: "server-tag", VersionID: ids[1]}).Error
	}
	p, job := h.startImport(req)
	projectID = p.ID
	close(ready)
	done := h.wait(job)
	if done.Status != jobs.StatusCompleted || done.Type != jobs.TypeServerImport || done.Stage != StageCheck {
		t.Fatalf("job = %+v", done)
	}

	// Every version is there, as it was given, in one chain in the order of
	// the line.
	stored := h.versions.versionsOf(t, p.ID)
	if got := lineIDs(serverLineOf(stored)); !slices.Equal(got, lineIDs(line)) {
		t.Fatalf("chain = %v, want %v", got, lineIDs(line))
	}
	for _, pv := range line {
		h.wantPulled(p, pv)
	}
	h.wantLatest(p, latest.ID)
	if !slices.Equal(completedIDs, lineIDs(line)) || completedJob != job.ID {
		t.Errorf("Completed got %v in job %s, want %v in job %s", completedIDs, completedJob, lineIDs(line), job.ID)
	}
	if tags := h.versions.tagsOf(t, p.ID); tags["server-tag"] != line[1].ID {
		t.Errorf("the write Completed made was not committed: %v", tags)
	}

	wantOnDisk(t, p.Path, latest)
	row := h.projectRow(p.ID)
	if row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != latest.ID || row.InstalledVersionID != nil || row.LastInstalledVersionID != nil || row.InstallingVersionID != nil {
		t.Errorf("row = %+v", row)
	}
	if done.VersionID == nil || *done.VersionID != latest.ID {
		t.Errorf("job version = %v, want %s", done.VersionID, latest.ID)
	}
	d := h.detail(p.ID)
	if d.State != StateNotInstalled || d.VersionCount != 4 || d.LatestVersionID == nil || *d.LatestVersionID != latest.ID {
		t.Errorf("detail = %+v", d.ProjectSummary)
	}
	if status, err := h.svc.WorkingCopyStatus(context.Background(), p.ID); err != nil || status != WorkingCopyNoBase {
		t.Errorf("working copy status = %s, %v; want %s", status, err, WorkingCopyNoBase)
	}
	var records int64
	h.db.Model(&pendingImport{}).Count(&records)
	if records != 0 {
		t.Errorf("%d import records left after a successful import", records)
	}
	logs, _ := h.runner.Logs(job.ID)
	for _, want := range []string{"pulling version " + ShortID(line[0].ID), "pixi lock --check", "links recorded"} {
		if !strings.Contains(string(logs), want) {
			t.Errorf("job log lacks %q:\n%s", want, logs)
		}
	}
	if _, install := h.pixi.calls(); len(install) != 0 {
		t.Errorf("installed without Install: %q", install)
	}
}

// serverLineOf turns stored versions back into the fields a line gives.
func serverLineOf(list []ProjectVersion) []PulledVersion {
	out := make([]PulledVersion, len(list))
	for i, v := range list {
		out[i] = PulledVersion{ID: v.ID, BaseVersionID: v.BaseVersionID}
	}
	return out
}

// The version written to the directory need not be the latest. The
// project's pointers then name it, and the latest stays the head of the
// chain (https://github.com/nebari-dev/nebi/issues/735): the working copy
// version is not a base.
func TestImportLineChecksOutAVersion(t *testing.T) {
	line := serverLine(4)
	for _, c := range []struct {
		name     string
		checkout PulledVersion
		install  bool
	}{
		{"the latest", line[3], false},
		{"the latest, installed", line[3], true},
		{"an older one", line[1], false},
		{"an older one, installed", line[1], true},
		{"the first", line[0], true},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			req := lineRequest("from-server", (&lineFetch{line: line, checkout: c.checkout.ID}).fetch)
			req.Install = c.install
			p, job := h.mustImport(req)
			if job.Status != jobs.StatusCompleted || job.VersionID == nil || *job.VersionID != c.checkout.ID {
				t.Fatalf("job = %+v", job)
			}
			wantOnDisk(t, p.Path, c.checkout)
			h.wantLatest(p, line[3].ID)
			row := h.projectRow(p.ID)
			if row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != c.checkout.ID {
				t.Errorf("working copy version = %v, want %s", row.WorkingCopyVersionID, ShortID(c.checkout.ID))
			}
			ctx := context.Background()
			status, err := h.svc.WorkingCopyStatus(ctx, p.ID)
			if err != nil {
				t.Fatal(err)
			}
			d := h.detail(p.ID)
			_, installs := h.pixi.calls()
			if c.install {
				saw, _ := h.pixi.lastInstallSaw()
				if len(installs) != 1 || saw != c.checkout.EnvironmentSpecification {
					t.Errorf("pixi install ran %d times, on %+v", len(installs), saw)
				}
				if row.InstalledVersionID == nil || *row.InstalledVersionID != c.checkout.ID ||
					row.LastInstalledVersionID == nil || *row.LastInstalledVersionID != c.checkout.ID || row.InstallingVersionID != nil {
					t.Errorf("row = %+v", row)
				}
				if job.Stage != StageInstall || d.State != StateInstalled || status != WorkingCopyClean {
					t.Errorf("stage %s, state %s, working copy %s", job.Stage, d.State, status)
				}
			} else {
				if len(installs) != 0 || row.InstalledVersionID != nil || row.LastInstalledVersionID != nil {
					t.Errorf("installed without Install: %d calls, row %+v", len(installs), row)
				}
				if job.Stage != StageCheck || d.State != StateNotInstalled || status != WorkingCopyNoBase {
					t.Errorf("stage %s, state %s, working copy %s", job.Stage, d.State, status)
				}
			}
			// The files on disk are a recorded version, so installing the
			// latest replaces them with no confirmation.
			latestID := line[3].ID
			install, err := h.svc.InstallVersion(ctx, InstallRequest{ProjectID: p.ID, VersionID: &latestID})
			if err != nil {
				t.Fatalf("InstallVersion(latest): %v", err)
			}
			if done := h.wait(install); done.Status != jobs.StatusCompleted {
				t.Fatalf("install = %+v", done)
			}
			wantOnDisk(t, p.Path, line[3])
		})
	}
}

// Every failure before the import ended removes the project with every
// version recorded so far, its tags, the files written and the directory
// the import created.
func TestImportLineFailureLeavesNothing(t *testing.T) {
	line := serverLine(3)
	errFetch := errors.New("server went away")

	tampered := slices.Clone(line)
	tampered[1].Lock += "# changed on the way\n"
	tamperedLast := line[2]
	tamperedLast.Lock += "# changed on the way\n"
	skipped := []PulledVersion{line[0], line[2]}
	withBase := slices.Clone(line[1:])
	stale := pulledOn(&line[2].ID, "stale", "alice", time.Date(2026, 12, 2, 0, 0, 0, 0, time.UTC))
	stale.Lock = "version: 6\n# some other lock\n"
	stale.ID = artifact.VersionID(artifact.VersionInputs{Base: stale.BaseVersionID, Manifest: stale.Manifest, Lock: stale.Lock, Author: stale.Author, CreatedAt: stale.CreatedAt})
	withStale := append(slices.Clone(line), stale)

	for _, c := range []struct {
		name  string
		fetch func(context.Context, io.Writer, func(PulledVersion) error) (string, error)
		setup func(h *harness)
		// completed fails the import from Completed.
		completed func(*gorm.DB, uuid.UUID, []string, io.Writer) error
		want      string
	}{
		{name: "before the first version", fetch: (&lineFetch{err: errFetch}).fetch, want: errFetch.Error()},
		{name: "between two versions", fetch: func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
			if err := record(line[0]); err != nil {
				return "", err
			}
			if err := record(line[1]); err != nil {
				return "", err
			}
			return "", errFetch
		}, want: errFetch.Error()},
		{name: "after the last version", fetch: (&lineFetch{line: line, err: errFetch}).fetch, want: errFetch.Error()},
		{name: "a version that does not match its ID", fetch: (&lineFetch{line: tampered, checkout: line[2].ID}).fetch, want: ErrVersionIDMismatch.Error()},
		{name: "a record error FetchLine ignores", fetch: func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
			for _, pv := range []PulledVersion{line[0], line[1], tamperedLast} {
				_ = record(pv)
			}
			return line[1].ID, nil
		}, want: ErrVersionIDMismatch.Error()},
		{name: "a version whose base was not recorded", fetch: (&lineFetch{line: skipped, checkout: line[2].ID}).fetch, want: ErrBaseNotLatest.Error()},
		{name: "a first version with a base", fetch: (&lineFetch{line: withBase, checkout: line[2].ID}).fetch, want: ErrBaseNotLatest.Error()},
		{name: "an empty line", fetch: (&lineFetch{checkout: line[0].ID}).fetch, want: ErrNoVersions.Error()},
		{name: "a checkout that was not recorded", fetch: (&lineFetch{line: line[:2], checkout: line[2].ID}).fetch, want: ErrInvalidRequest.Error()},
		{name: "no checkout", fetch: (&lineFetch{line: line}).fetch, want: ErrInvalidRequest.Error()},
		{name: "a stale lock in the version checked out", fetch: (&lineFetch{line: withStale, checkout: stale.ID}).fetch, want: ErrLockStale.Error()},
		{name: "the lock check cannot run", fetch: (&lineFetch{line: line, checkout: line[2].ID}).fetch,
			setup: func(h *harness) { h.pixi.checkErr = errors.New("pixi is broken") }, want: "pixi is broken"},
		{name: "Completed fails", fetch: (&lineFetch{line: line, checkout: line[2].ID}).fetch,
			completed: func(tx *gorm.DB, _ uuid.UUID, ids []string, _ io.Writer) error {
				// What it wrote before failing goes with the transaction.
				var r pendingImport
				if err := tx.First(&r).Error; err != nil {
					return err
				}
				if err := tx.Create(&ProjectTag{ProjectID: r.ProjectID, Name: "server-tag", VersionID: ids[0]}).Error; err != nil {
					return err
				}
				return errors.New("links could not be written")
			}, want: "links could not be written"},
		{name: "Completed panics", fetch: (&lineFetch{line: line, checkout: line[2].ID}).fetch,
			completed: func(*gorm.DB, uuid.UUID, []string, io.Writer) error { panic("boom") }, want: "job panicked: boom"},
		{name: "FetchLine panics", fetch: func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
			if err := record(line[0]); err != nil {
				return "", err
			}
			panic("boom")
		}, want: "job panicked: boom"},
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
				req := lineRequest("from-server", c.fetch)
				req.Path = dir
				req.Completed = c.completed
				p, job := h.mustImport(req)
				if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, c.want) {
					t.Fatalf("job = %s %q, want failed with %q", job.Status, job.Error, c.want)
				}
				if job.VersionID != nil {
					t.Errorf("a failed import reported version %s", *job.VersionID)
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
				// The name and path are free again.
				h.pixi.checkErr = nil
				retry := lineRequest("from-server", (&lineFetch{line: line, checkout: line[2].ID}).fetch)
				retry.Path = dir
				if _, job := h.mustImport(retry); job.Status != jobs.StatusCompleted {
					t.Errorf("retry: %+v", job)
				}
			})
		}
	}
}

// sideRow stands for a row another part of the client keeps for a project,
// which it removes with the project through a DeleteHook, such as a link to
// a server project.
type sideRow struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey"`
	Name      string    `gorm:"primaryKey"`
}

func (sideRow) TableName() string { return "test_side_rows" }

// The clean-up of a failed import removes everything recorded for the
// project before the end, not only versions: tags set on its versions
// meanwhile, and the rows of the DeleteHooks.
func TestImportLineFailureRemovesTagsAndHookRows(t *testing.T) {
	h := newHarness(t, func(o *Options) {
		o.DeleteHooks = []DeleteHook{func(tx *gorm.DB, id uuid.UUID) error {
			return tx.Delete(&sideRow{}, "project_id = ?", id).Error
		}}
	})
	if err := h.db.AutoMigrate(&sideRow{}); err != nil {
		t.Fatal(err)
	}
	line := serverLine(2)
	var projectID uuid.UUID
	ready := make(chan struct{})
	req := lineRequest("from-server", func(ctx context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
		<-ready
		for _, pv := range line {
			if err := record(pv); err != nil {
				return "", err
			}
		}
		if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: projectID, Name: "early", VersionID: line[0].ID}); err != nil {
			return "", err
		}
		if err := h.db.Create(&sideRow{ProjectID: projectID, Name: "link"}).Error; err != nil {
			return "", err
		}
		return "", errors.New("server went away")
	})
	p, job := h.startImport(req)
	projectID = p.ID
	close(ready)
	if done := h.wait(job); done.Status != jobs.StatusFailed {
		t.Fatalf("job = %+v", done)
	}
	h.assertLineGone(p.ID)
	var rows int64
	h.db.Model(&sideRow{}).Count(&rows)
	if rows != 0 {
		t.Errorf("%d hook rows left", rows)
	}
}

// Versions are recorded as they arrive: each is committed when record
// returns, and nothing is locked while FetchLine waits for the next one.
// Outside the job, the project is busy.
func TestImportLineRecordsVersionsAsTheyArrive(t *testing.T) {
	h := newHarness(t)
	other, otherV := h.newProject("other", false)
	line := serverLine(3)
	var projectID uuid.UUID
	ready := make(chan struct{})
	var saved func(PulledVersion) error
	req := lineRequest("from-server", func(ctx context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
		<-ready
		saved = record
		for i, pv := range line {
			if err := record(pv); err != nil {
				return "", err
			}
			// Committed: another connection sees it.
			var n int64
			if err := h.db.Model(&ProjectVersion{}).Where("project_id = ?", projectID).Count(&n).Error; err != nil {
				return "", err
			}
			if n != int64(i+1) {
				return "", fmt.Errorf("after %d records, %d versions are committed", i+1, n)
			}
			// No lock is held while the caller waits: another version write
			// goes through at once.
			wctx, cancel := context.WithTimeout(ctx, 5*time.Second)
			_, err := h.svc.SetTag(wctx, SetTagRequest{ProjectID: other.ID, Name: fmt.Sprintf("during-%d", i), VersionID: otherV.ID})
			cancel()
			if err != nil {
				return "", fmt.Errorf("a version write while FetchLine waits: %w", err)
			}
			// From outside the job, recording on the project is refused.
			next := pulledOn(&pv.ID, "outside", "mallory", time.Now())
			var busy *BusyError
			if _, err := h.svc.RecordPulledVersion(context.Background(), projectID, next, nil); !errors.As(err, &busy) {
				return "", fmt.Errorf("RecordPulledVersion from outside the job: %v, want a BusyError", err)
			}
		}
		return line[2].ID, nil
	})
	p, job := h.startImport(req)
	projectID = p.ID
	close(ready)
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v", done)
	}
	// record refuses once FetchLine has returned.
	if err := saved(pulledOn(&line[2].ID, "late", "alice", time.Now())); !errors.Is(err, ErrInvalidRequest) {
		t.Errorf("record after FetchLine returned: %v, want ErrInvalidRequest", err)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 3 {
		t.Errorf("%d versions, want 3", n)
	}
	if ins := h.versions.inserts(); len(ins) == 0 || slices.Contains(ins, false) {
		t.Errorf("versions inserted outside a transaction: %v", ins)
	}
	if tags := h.versions.tagsOf(t, other.ID); len(tags) != 3 {
		t.Errorf("the other project's tags = %v", tags)
	}
}

// A project being imported from a server reads as creating, linked to the
// import job, also once versions are recorded.
func TestServerImportIsCreating(t *testing.T) {
	h := newHarness(t)
	line := serverLine(2)
	release, recorded := make(chan struct{}), make(chan struct{})
	req := lineRequest("from-server", func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
		if err := record(line[0]); err != nil {
			return "", err
		}
		close(recorded)
		<-release
		if err := record(line[1]); err != nil {
			return "", err
		}
		return line[1].ID, nil
	})
	p, job := h.startImport(req)
	<-recorded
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

	started := time.Now()
	running := jobs.Job{ID: uuid.New(), Type: jobs.TypeServerImport, Status: jobs.StatusRunning, Stage: StageFetch, StartedAt: &started}
	if got, gotJob := deriveState(1, false, []jobs.Job{running}, false, false, false); got != StateCreating || gotJob == nil || *gotJob != running.ID {
		t.Errorf("deriveState with a running server_import = %s %v", got, gotJob)
	}
}

// A cancel between two versions stops the import and leaves nothing: record
// refuses once the job is cancelled.
func TestCancelImportLineBetweenVersions(t *testing.T) {
	h := newHarness(t)
	line := serverLine(3)
	recorded := make(chan struct{})
	var afterCancel atomic.Value
	req := lineRequest("from-server", func(ctx context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
		for _, pv := range line[:2] {
			if err := record(pv); err != nil {
				return "", err
			}
		}
		close(recorded)
		<-ctx.Done()
		err := record(line[2])
		afterCancel.Store(fmt.Sprint(err))
		return "", err
	})
	p, job := h.startImport(req)
	<-recorded
	if n := len(h.versions.versionsOf(t, p.ID)); n != 2 {
		t.Fatalf("%d versions before the cancel, want 2", n)
	}
	if err := h.runner.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	if done := h.wait(job); done.Status != jobs.StatusCancelled {
		t.Fatalf("job = %+v", done)
	}
	if got := afterCancel.Load(); got != context.Canceled.Error() {
		t.Errorf("record after the cancel returned %v, want %v", got, context.Canceled)
	}
	h.assertLineGone(p.ID)
	if exists(p.Path) {
		t.Error("the project directory was left behind")
	}
}

// A cancel while the version checked out is being checked leaves nothing:
// the transaction that ends the import does not run.
func TestCancelImportLineDuringTheCheckout(t *testing.T) {
	h := newHarness(t)
	h.pixi.checkGate = make(chan struct{})
	h.pixi.checkStarted = make(chan struct{}, 1)
	line := serverLine(2)
	completed := false
	req := lineRequest("from-server", (&lineFetch{line: line, checkout: line[1].ID}).fetch)
	req.Completed = func(*gorm.DB, uuid.UUID, []string, io.Writer) error { completed = true; return nil }
	p, job := h.startImport(req)
	<-h.pixi.checkStarted
	wantOnDisk(t, p.Path, line[1])
	if err := h.runner.Cancel(context.Background(), job.ID); err != nil {
		t.Fatal(err)
	}
	close(h.pixi.checkGate)
	if done := h.wait(job); done.Status != jobs.StatusCancelled {
		t.Fatalf("job = %+v", done)
	}
	if completed {
		t.Error("Completed ran in a cancelled import")
	}
	h.assertLineGone(p.ID)
	if exists(p.Path) {
		t.Error("the project directory was left behind")
	}
}

// An install that fails or is cancelled after the import ended keeps the
// project with its whole line, in install_failed, as a create with install
// does: the import has happened.
func TestImportLineInstallFailureKeepsProject(t *testing.T) {
	line := serverLine(3)
	for _, cancel := range []bool{false, true} {
		t.Run(fmt.Sprintf("cancelled %v", cancel), func(t *testing.T) {
			h := newHarness(t)
			if cancel {
				h.pixi.installGate = make(chan struct{})
				h.pixi.installStarted = make(chan struct{}, 1)
			} else {
				h.pixi.installErr = errors.New("solver exploded")
			}
			req := lineRequest("from-server", (&lineFetch{line: line, checkout: line[1].ID}).fetch)
			req.Install = true
			p, job := h.startImport(req)
			if cancel {
				<-h.pixi.installStarted
				if err := h.runner.Cancel(context.Background(), job.ID); err != nil {
					t.Fatal(err)
				}
			}
			done := h.wait(job)
			if done.Status == jobs.StatusCompleted || done.Stage != StageInstall || done.VersionID == nil || *done.VersionID != line[1].ID {
				t.Fatalf("job = %+v", done)
			}
			d := h.detail(p.ID)
			if d.State != StateInstallFailed || d.VersionCount != 3 {
				t.Errorf("detail = %+v", d.ProjectSummary)
			}
			h.wantLatest(p, line[2].ID)
			row := h.projectRow(p.ID)
			if row.InstallingVersionID == nil || *row.InstallingVersionID != line[1].ID || row.InstalledVersionID != nil ||
				row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != line[1].ID {
				t.Errorf("row = %+v", row)
			}
			var records int64
			h.db.Model(&pendingImport{}).Count(&records)
			if records != 0 {
				t.Errorf("%d import records left", records)
			}
			// A restart does not undo it.
			if err := h.svc.RecoverImports(context.Background()); err != nil {
				t.Fatal(err)
			}
			if h.projectCount() != 1 {
				t.Error("RecoverImports removed an import that had ended")
			}
		})
	}
}

// A crash at any point before the import ended is undone at the next
// start by RecoverImports: the project, the versions recorded so far, the
// files written and the directory created all go. The crash is simulated
// by a second service over the same database with a runner of its own,
// which does not know the first one's running job, as after a restart.
func TestRecoverImportsAfterACrashedLineImport(t *testing.T) {
	line := serverLine(3)
	for _, at := range []string{"between two versions", "during the checkout"} {
		t.Run(at, func(t *testing.T) {
			h := newHarness(t)
			release := make(chan struct{})
			reached := make(chan struct{}, 1)
			req := lineRequest("from-server", nil)
			if at == "between two versions" {
				req.FetchLine = func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
					for _, pv := range line[:2] {
						if err := record(pv); err != nil {
							return "", err
						}
					}
					reached <- struct{}{}
					<-release
					if err := record(line[2]); err != nil {
						return "", err
					}
					return line[2].ID, nil
				}
			} else {
				h.pixi.checkGate = release
				h.pixi.checkStarted = reached
				req.FetchLine = (&lineFetch{line: line, checkout: line[2].ID}).fetch
			}
			dir := filepath.Join(h.resolved(t.TempDir()), "new", "env")
			req.Path = dir
			p, job := h.startImport(req)
			<-reached

			runner := jobs.NewMemory(jobs.Options{})
			defer runner.Close()
			restarted, err := New(Options{DB: h.db, Jobs: runner, Pixi: h.pixi, DataDir: h.dataDir, ProjectsDir: h.projectsDir})
			if err != nil {
				t.Fatal(err)
			}
			defer restarted.Close()
			if err := restarted.RecoverImports(context.Background()); err != nil {
				t.Fatalf("RecoverImports: %v", err)
			}
			h.assertLineGone(p.ID)
			if exists(filepath.Dir(dir)) {
				t.Error("the directories the import created were left behind")
			}

			// The job of the run that "crashed" cannot bring the project back.
			close(release)
			if done := h.wait(job); done.Status != jobs.StatusFailed {
				t.Fatalf("job = %+v", done)
			}
			h.assertLineGone(p.ID)
		})
	}
}

// Exactly one of Fetch and FetchLine is set, and each goes with its own
// callback.
func TestImportLineRequestValidation(t *testing.T) {
	h := newHarness(t)
	f := &lineFetch{line: serverLine(1)}
	one := &fetchCounter{spec: importedSpec()}
	completed := func(*gorm.DB, uuid.UUID, []string, io.Writer) error { return nil }
	recorded := func(*gorm.DB, *ProjectVersion, io.Writer) error { return nil }
	for name, req := range map[string]ImportRequest{
		"neither":                 {Name: "a", JobType: jobs.TypeServerImport},
		"both":                    {Name: "a", JobType: jobs.TypeServerImport, Fetch: one.fetch, FetchLine: f.fetch},
		"Completed with Fetch":    {Name: "a", JobType: jobs.TypeRegistryImport, Origin: OriginRegistry, Fetch: one.fetch, Completed: completed},
		"Recorded with FetchLine": {Name: "a", JobType: jobs.TypeServerImport, FetchLine: f.fetch, Recorded: recorded},
		"another origin":          {Name: "a", JobType: jobs.TypeServerImport, Origin: OriginRegistry, FetchLine: f.fetch},
		"not an import job":       {Name: "a", JobType: jobs.TypeCreate, FetchLine: f.fetch},
	} {
		if _, _, err := h.svc.ImportProject(context.Background(), req); !errors.Is(err, ErrInvalidRequest) {
			t.Errorf("%s: got %v, want ErrInvalidRequest", name, err)
		}
	}
	if h.projectCount() != 0 || f.calls.Load() != 0 || one.calls.Load() != 0 {
		t.Error("a refused import created a project or fetched")
	}
	// Origin pulled is allowed, and is what the versions get anyway.
	req := lineRequest("a", (&lineFetch{line: serverLine(1), checkout: serverLine(1)[0].ID}).fetch)
	req.Origin = OriginPulled
	if _, job := h.mustImport(req); job.Status != jobs.StatusCompleted {
		t.Errorf("origin pulled: %+v", job)
	}
}

// The name and the path are checked before FetchLine runs, with the rules
// of create.
func TestImportLineChecksNameAndPathFirst(t *testing.T) {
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
		f := &lineFetch{line: serverLine(1)}
		req := lineRequest(c.project, f.fetch)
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
}

// The same line can be imported again, under another name: every project
// keeps its own copy of the versions.
func TestImportLineAgain(t *testing.T) {
	h := newHarness(t)
	line := serverLine(2)
	var projects []*Project
	for _, name := range []string{"first", "second"} {
		p, job := h.mustImport(lineRequest(name, (&lineFetch{line: line, checkout: line[1].ID}).fetch))
		if job.Status != jobs.StatusCompleted {
			t.Fatalf("%s: %+v", name, job)
		}
		projects = append(projects, p)
	}
	for _, p := range projects {
		for _, pv := range line {
			h.wantPulled(p, pv)
		}
	}
}

// The first error record returns fails the import, also when FetchLine
// does not return it, and every later call to record is refused with it,
// so a line with a version missing in the middle is never recorded.
func TestImportLineKeepsTheFirstRecordError(t *testing.T) {
	h := newHarness(t)
	line := serverLine(3)
	tampered := line[1]
	tampered.Lock += "# changed on the way\n"
	var later []error
	req := lineRequest("from-server", func(_ context.Context, _ io.Writer, record func(PulledVersion) error) (string, error) {
		if err := record(line[0]); err != nil {
			return "", err
		}
		if err := record(tampered); !errors.Is(err, ErrVersionIDMismatch) {
			return "", fmt.Errorf("record(tampered) = %v, want ErrVersionIDMismatch", err)
		}
		// The genuine version would chain on the first one, but the line
		// has already failed.
		for _, pv := range line[1:] {
			later = append(later, record(pv))
		}
		return line[0].ID, nil
	})
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, ErrVersionIDMismatch.Error()) {
		t.Fatalf("job = %s %q, want failed with %q", job.Status, job.Error, ErrVersionIDMismatch)
	}
	for i, err := range later {
		if !errors.Is(err, ErrVersionIDMismatch) {
			t.Errorf("record after the error, call %d: %v, want the first error", i+1, err)
		}
	}
	h.assertLineGone(p.ID)
	if n := len(h.versions.inserts()); n != 1 {
		t.Errorf("%d versions inserted, want only the first", n)
	}
}

// TagImportedVersions sets tags on the versions of a line in the
// transaction that ends its import, so they are committed with the end or
// not at all; it refuses a bad name, a version that is not the project's
// and a tag the project has, setting none, and refuses a project that is
// not being imported.
func TestTagImportedVersions(t *testing.T) {
	h := newHarness(t)
	line := serverLine(3)
	var refusals []error
	req := lineRequest("from-server", (&lineFetch{line: line, checkout: line[2].ID}).fetch)
	req.Completed = func(tx *gorm.DB, projectID uuid.UUID, ids []string, _ io.Writer) error {
		refusals = append(refusals,
			TagImportedVersions(tx, projectID, map[string]string{"stable": ids[0], "latest": ids[1]}),
			TagImportedVersions(tx, projectID, map[string]string{"stable": ids[0], "gone": strings.Repeat("0", 64)}),
		)
		if err := TagImportedVersions(tx, projectID, map[string]string{"stable": ids[0], "beta": ids[1]}); err != nil {
			return err
		}
		refusals = append(refusals, TagImportedVersions(tx, projectID, map[string]string{"stable": ids[2]}))
		return nil
	}
	p, job := h.mustImport(req)
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v", job)
	}
	for i, want := range []error{ErrInvalidTag, ErrNotFound, ErrTagExists} {
		if !errors.Is(refusals[i], want) {
			t.Errorf("refusal %d = %v, want %v", i+1, refusals[i], want)
		}
	}
	tags := h.versions.tagsOf(t, p.ID)
	if len(tags) != 2 || tags["stable"] != line[0].ID || tags["beta"] != line[1].ID {
		t.Fatalf("tags = %v, want stable and beta only", tags)
	}
	err := h.db.Transaction(func(tx *gorm.DB) error {
		return TagImportedVersions(tx, p.ID, map[string]string{"later": line[2].ID})
	})
	if !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("TagImportedVersions after the import ended = %v, want ErrInvalidRequest", err)
	}

	// Tags set by an import that then fails go with the project.
	req = lineRequest("failing", (&lineFetch{line: line, checkout: line[2].ID}).fetch)
	req.Completed = func(tx *gorm.DB, projectID uuid.UUID, ids []string, _ io.Writer) error {
		if err := TagImportedVersions(tx, projectID, map[string]string{"stable": ids[0]}); err != nil {
			return err
		}
		return errors.New("the link could not be recorded")
	}
	q, job := h.mustImport(req)
	if job.Status != jobs.StatusFailed {
		t.Fatalf("job = %+v", job)
	}
	h.assertLineGone(q.ID)
}

// Ended runs once, after the transaction that ends the import has
// committed, outside it, and before the install; its error is written to
// the job's log and fails nothing. A failed import does not run it, and an
// import through Fetch runs it too.
func TestImportEnded(t *testing.T) {
	line := serverLine(3)
	// ended returns an Ended that records its calls and what it saw, and
	// fails with err.
	type call struct {
		projectID uuid.UUID
		records   int64
		installs  int
	}
	ended := func(h *harness, calls *[]call, err error) func(context.Context, uuid.UUID, io.Writer) error {
		return func(ctx context.Context, id uuid.UUID, log io.Writer) error {
			c := call{projectID: id}
			// Read through another connection than the job's: it sees
			// the end of the import, which has committed. A write would
			// wait for a transaction still open.
			if err := h.db.Model(&pendingImport{}).Where("project_id = ?", id).Count(&c.records).Error; err != nil {
				return err
			}
			if err := h.db.Create(&ProjectTag{ProjectID: id, Name: "after", VersionID: line[0].ID}).Error; err != nil {
				return err
			}
			_, installs := h.pixi.calls()
			c.installs = len(installs)
			*calls = append(*calls, c)
			return err
		}
	}

	t.Run("after the import, before the install", func(t *testing.T) {
		h := newHarness(t)
		var calls []call
		req := lineRequest("from-server", (&lineFetch{line: line, checkout: line[2].ID}).fetch)
		req.Install = true
		req.Ended = ended(h, &calls, errors.New("the list was not refreshed"))
		p, job := h.startImport(req)
		if done := h.wait(job); done.Status != jobs.StatusCompleted {
			t.Fatalf("job = %+v", done)
		}
		if want := []call{{projectID: p.ID}}; !reflect.DeepEqual(calls, want) {
			t.Fatalf("Ended saw %+v, want %+v", calls, want)
		}
		if _, installs := h.pixi.calls(); len(installs) != 1 {
			t.Fatalf("%d installs", len(installs))
		}
		logs, _ := h.runner.Logs(job.ID)
		if !strings.Contains(string(logs), "the list was not refreshed") {
			t.Fatalf("the log lacks Ended's error:\n%s", logs)
		}
	})

	t.Run("through Fetch", func(t *testing.T) {
		h := newHarness(t)
		var calls []call
		req := importRequest("from-registry", &fetchCounter{spec: importedSpec()})
		req.Ended = func(_ context.Context, id uuid.UUID, _ io.Writer) error {
			calls = append(calls, call{projectID: id})
			return nil
		}
		p, done := h.mustImport(req)
		if done.Status != jobs.StatusCompleted || len(calls) != 1 || calls[0].projectID != p.ID {
			t.Fatalf("job %+v, Ended saw %+v", done, calls)
		}
	})

	t.Run("a failed import", func(t *testing.T) {
		h := newHarness(t)
		var calls []call
		req := lineRequest("from-server", (&lineFetch{line: line, err: errors.New("server went away")}).fetch)
		req.Ended = ended(h, &calls, nil)
		req.Completed = func(*gorm.DB, uuid.UUID, []string, io.Writer) error { return nil }
		p, job := h.startImport(req)
		if done := h.wait(job); done.Status != jobs.StatusFailed {
			t.Fatalf("job = %+v", done)
		}
		if len(calls) != 0 {
			t.Fatalf("a failed import ran Ended: %+v", calls)
		}
		h.assertLineGone(p.ID)
	})
}
