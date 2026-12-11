package local

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// The tests here cover DeleteVersion, the "Delete" section of
// https://github.com/nebari-dev/nebi/issues/661 with what
// https://github.com/nebari-dev/nebi/issues/733 adds to it.

// fileState is what snapshotDir keeps of one entry of a directory tree.
type fileState struct {
	mode    fs.FileMode
	content string
	modTime int64
}

// snapshotDir returns every entry under dir with its mode, content and
// modification time, so a test can tell that nothing in it was written.
func snapshotDir(t *testing.T, dir string) map[string]fileState {
	t.Helper()
	out := map[string]fileState{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		st := fileState{mode: info.Mode(), modTime: info.ModTime().UnixNano()}
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			st.content = string(b)
		}
		out[path] = st
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// wantDirUnchanged fails the test when dir differs from before.
func wantDirUnchanged(t *testing.T, dir string, before map[string]fileState) {
	t.Helper()
	if after := snapshotDir(t, dir); !reflect.DeepEqual(after, before) {
		t.Fatalf("the project directory was written:\nbefore %v\nafter  %v", before, after)
	}
}

// projectRow reads the project's row.
func (h *harness) projectRow(id uuid.UUID) Project {
	h.t.Helper()
	var p Project
	if err := h.db.First(&p, "id = ?", id).Error; err != nil {
		h.t.Fatal(err)
	}
	return p
}

// setPointers writes project pointers directly, for states an install
// would take a real environment to reach.
func (h *harness) setPointers(id uuid.UUID, cols map[string]any) {
	h.t.Helper()
	if err := h.db.Model(&Project{}).Where("id = ?", id).Updates(cols).Error; err != nil {
		h.t.Fatal(err)
	}
}

// copyOf records an unchanged copy of from on top of the latest version.
func (h *harness) copyOf(p *Project, from string, description string, tags ...string) ProjectVersion {
	h.t.Helper()
	res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{ProjectID: p.ID, FromVersionID: from, Description: description, Tags: tags})
	if err != nil || res.Version == nil {
		h.t.Fatalf("copying version %s: %+v, %v", ShortID(from), res, err)
	}
	return *res.Version
}

// hookCall is one call of a VersionHook.
type hookCall struct{ oldID, newID string }

// hookRecorder is a VersionHook that records its calls, and fails the call
// failAt (counting from 1) when it is set.
type hookRecorder struct {
	mu     sync.Mutex
	calls  []hookCall
	failAt int
}

func (r *hookRecorder) hook(_ *gorm.DB, _ uuid.UUID, oldID, newID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, hookCall{oldID, newID})
	if r.failAt == len(r.calls) {
		return errors.New("hook failed")
	}
	return nil
}

func (r *hookRecorder) seen() []hookCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]hookCall(nil), r.calls...)
}

// A head version is deleted with its tags; the pointers that named it are
// cleared, the others are kept, the hooks see it, and no file is touched.
func TestDeleteVersionDeletesAHeadVersion(t *testing.T) {
	rec := &hookRecorder{}
	var checked []DeleteVersionRequest
	h := newHarness(t, func(o *Options) {
		o.VersionHooks = []VersionHook{rec.hook}
		o.VersionDeleteChecks = []VersionDeleteCheck{func(_ *gorm.DB, req DeleteVersionRequest) error {
			checked = append(checked, req)
			return nil
		}}
	})
	ctx := context.Background()
	p, v1 := h.newProject("delete-head", true)
	v2 := h.copyOf(p, v1.ID, "two", "kept")
	v3 := h.copyOf(p, v1.ID, "three", "stable", "gone")
	h.setPointers(p.ID, map[string]any{"last_installed_version_id": v3.ID, "working_copy_version_id": v3.ID})
	before := snapshotDir(t, p.Path)

	req := DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID, ForgetPublications: true}
	if err := h.svc.DeleteVersion(ctx, req); err != nil {
		t.Fatalf("DeleteVersion: %v", err)
	}

	if list := h.versions.versionsOf(t, p.ID); len(list) != 2 || list[1].ID != v2.ID {
		t.Fatalf("want versions 1 and 2 left, got %d", len(list))
	}
	if tags := h.versions.tagsOf(t, p.ID); !reflect.DeepEqual(tags, map[string]string{"kept": v2.ID}) {
		t.Fatalf("tags = %v, want only kept on version 2", tags)
	}
	row := h.projectRow(p.ID)
	if row.LastInstalledVersionID != nil || row.WorkingCopyVersionID != nil {
		t.Fatalf("the pointers that named the version must be cleared: %+v", row)
	}
	if row.InstalledVersionID == nil || *row.InstalledVersionID != v1.ID {
		t.Fatalf("the installed version 1 must stay installed: %+v", row)
	}
	if got := rec.seen(); !reflect.DeepEqual(got, []hookCall{{v3.ID, ""}}) {
		t.Fatalf("hooks saw %v, want the deleted version with no new ID", got)
	}
	if !reflect.DeepEqual(checked, []DeleteVersionRequest{req}) {
		t.Fatalf("checks saw %+v, want the request", checked)
	}
	wantDirUnchanged(t, p.Path, before)
	h.wantLatest(p, v2.ID)

	// The new head can be deleted in turn, down to the only version.
	if err := h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}); err != nil {
		t.Fatalf("deleting the new head: %v", err)
	}
	h.wantLatest(p, v1.ID)
}

// Each refusal changes nothing: no row, tag or pointer, no hook.
func TestDeleteVersionRefusals(t *testing.T) {
	rec := &hookRecorder{}
	var refuse error
	h := newHarness(t, func(o *Options) {
		o.VersionHooks = []VersionHook{rec.hook}
		o.VersionDeleteChecks = []VersionDeleteCheck{func(*gorm.DB, DeleteVersionRequest) error { return refuse }}
	})
	ctx := context.Background()
	p, v1 := h.newProject("delete-refused", false)
	v2 := h.copyOf(p, v1.ID, "", "on-two")
	v3 := h.copyOf(p, v1.ID, "", "on-three")
	only, w1 := h.newProject("delete-only", false)

	onServer := errors.New("on the server")
	cases := []struct {
		name    string
		req     DeleteVersionRequest
		setup   func()
		refuse  error
		want    error
		cleanup func()
	}{
		{name: "no version ID", req: DeleteVersionRequest{ProjectID: p.ID}, want: ErrInvalidRequest},
		{name: "unknown version", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: "abc"}, want: ErrNotFound},
		{name: "unknown project", req: DeleteVersionRequest{ProjectID: uuid.New(), VersionID: v3.ID}, want: ErrNotFound},
		{name: "not the head", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}, want: ErrVersionNotHead},
		{name: "the first version", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: v1.ID}, want: ErrVersionNotHead},
		{name: "the only version", req: DeleteVersionRequest{ProjectID: only.ID, VersionID: w1.ID}, want: ErrOnlyVersion},
		{
			name: "installed", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}, want: ErrVersionInstalled,
			setup:   func() { h.setPointers(p.ID, map[string]any{"installed_version_id": v3.ID}) },
			cleanup: func() { h.setPointers(p.ID, map[string]any{"installed_version_id": nil}) },
		},
		{
			name: "install did not finish", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}, want: ErrVersionInstalled,
			setup:   func() { h.setPointers(p.ID, map[string]any{"installing_version_id": v3.ID}) },
			cleanup: func() { h.setPointers(p.ID, map[string]any{"installing_version_id": nil}) },
		},
		{name: "on the server", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}, refuse: onServer, want: onServer},
		{name: "on the server, forgetting publications", req: DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID, ForgetPublications: true},
			refuse: ErrVersionOnServer, want: ErrVersionOnServer},
	}
	for _, c := range cases {
		if c.setup != nil {
			c.setup()
		}
		refuse = c.refuse
		rowsBefore := h.versions.versionsOf(t, p.ID)
		tagsBefore := h.versions.tagsOf(t, p.ID)
		projectBefore := h.projectRow(p.ID)
		err := h.svc.DeleteVersion(ctx, c.req)
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: want %v, got %v", c.name, c.want, err)
		}
		if got := h.versions.versionsOf(t, p.ID); !reflect.DeepEqual(got, rowsBefore) {
			t.Fatalf("%s: the versions changed", c.name)
		}
		if got := h.versions.tagsOf(t, p.ID); !reflect.DeepEqual(got, tagsBefore) {
			t.Fatalf("%s: the tags changed: %v", c.name, got)
		}
		if got := h.projectRow(p.ID); !reflect.DeepEqual(got, projectBefore) {
			t.Fatalf("%s: the project row changed: %+v", c.name, got)
		}
		if c.cleanup != nil {
			c.cleanup()
		}
	}
	if calls := rec.seen(); len(calls) != 0 {
		t.Fatalf("a refused delete must run no hook, saw %v", calls)
	}
	if n := len(h.versions.versionsOf(t, only.ID)); n != 1 {
		t.Fatalf("the only version must be kept, %d versions", n)
	}
}

// A hook that fails undoes the whole delete.
func TestDeleteVersionHookFailureUndoesTheDelete(t *testing.T) {
	rec := &hookRecorder{failAt: 1}
	h := newHarness(t, func(o *Options) { o.VersionHooks = []VersionHook{rec.hook} })
	p, v1 := h.newProject("delete-hook-fails", false)
	v2 := h.copyOf(p, v1.ID, "", "two")
	h.setPointers(p.ID, map[string]any{"working_copy_version_id": v2.ID})
	if err := h.svc.DeleteVersion(context.Background(), DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}); err == nil {
		t.Fatal("want the hook's error")
	}
	h.wantLatest(p, v2.ID)
	if tags := h.versions.tagsOf(t, p.ID); tags["two"] != v2.ID {
		t.Fatalf("the tag must be kept: %v", tags)
	}
	if row := h.projectRow(p.ID); row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != v2.ID {
		t.Fatalf("the pointer must be kept: %+v", row)
	}
}

// Outside a job, a delete is refused while a job of the project is pending
// or running. From the body of the project's running job, such as a reset
// to the server, it goes through.
func TestDeleteVersionAndTheProjectsJobs(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("delete-jobs", false)
	v2 := h.copyOf(p, v1.ID, "")
	v3 := h.copyOf(p, v1.ID, "")

	release := make(chan struct{})
	started := make(chan struct{})
	blocker, err := h.runner.Submit(ctx, p.ID, jobs.TypeInstall, func(context.Context, io.Writer) error {
		close(started)
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	var busy *BusyError
	if err := h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}); !errors.As(err, &busy) || busy.JobIDs[0] != blocker.ID {
		t.Fatalf("want a BusyError naming the running job, got %v", err)
	}

	// A job of the project, pending behind the blocker, deletes when it runs.
	inJob, err := h.runner.Submit(ctx, p.ID, jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		if err := h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}); err != nil {
			return err
		}
		return h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID})
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}); !errors.As(err, &busy) {
		t.Fatalf("want a BusyError while a job is pending, got %v", err)
	}
	close(release)
	if done := h.wait(inJob); done.Status != jobs.StatusCompleted {
		t.Fatalf("a delete from the project's running job must go through: %+v", done)
	}
	h.wantLatest(p, v1.ID)

	// A running job of another project is no licence to skip the check.
	q, w1 := h.newProject("delete-jobs-other", false)
	w2 := h.copyOf(q, w1.ID, "")
	hold := make(chan struct{})
	holding := make(chan struct{})
	holder, err := h.runner.Submit(ctx, q.ID, jobs.TypeInstall, func(context.Context, io.Writer) error {
		close(holding)
		<-hold
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	<-holding
	other, err := h.runner.Submit(ctx, p.ID, jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		return h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: q.ID, VersionID: w2.ID})
	})
	if err != nil {
		t.Fatal(err)
	}
	done := h.wait(other)
	close(hold)
	h.wait(holder)
	if done.Status != jobs.StatusFailed {
		t.Fatalf("a job of another project must get the busy check: %+v", done)
	}
	h.wantLatest(q, w2.ID)
}
