package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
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
	v2 := h.copyOf(p, v1.ID, "copy", "on-two")
	v3 := h.copyOf(p, v1.ID, "copy", "on-three")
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
	v2 := h.copyOf(p, v1.ID, "copy", "two")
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
	v2 := h.copyOf(p, v1.ID, "copy")
	v3 := h.copyOf(p, v1.ID, "copy")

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
	w2 := h.copyOf(q, w1.ID, "copy")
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

// The tests below cover DeleteVersions, the delete of several versions in
// one transaction that "take theirs" needs
// (https://github.com/nebari-dev/nebi/issues/733).

// publishedCheck stands in for sdk/registry's CheckVersionDelete: it
// refuses the versions in published unless the request forgets
// publications, and records every request it sees.
type publishedCheck struct {
	mu        sync.Mutex
	published map[string]bool
	// refused is a version the check refuses with ErrVersionOnServer,
	// after its publication check, as sdk/server's check would.
	refused string
	seen    []DeleteVersionRequest
}

func (c *publishedCheck) check(_ *gorm.DB, req DeleteVersionRequest) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.seen = append(c.seen, req)
	if c.published[req.VersionID] && !req.ForgetPublications {
		return &VersionPublishedError{ProjectID: req.ProjectID, VersionID: req.VersionID,
			Publications: []VersionPublication{{Host: "ghcr.io", Repository: "team/env", Tag: ShortID(req.VersionID), Status: "published"}}}
	}
	if req.VersionID == c.refused {
		return fmt.Errorf("%w: version %s", ErrVersionOnServer, ShortID(req.VersionID))
	}
	return nil
}

func (c *publishedCheck) requests() []DeleteVersionRequest {
	c.mu.Lock()
	defer c.mu.Unlock()
	return append([]DeleteVersionRequest(nil), c.seen...)
}

// deleteFixture is a project with version 1 and three unpushed versions on
// it, u1 to u3, oldest first, each with a tag.
type deleteFixture struct {
	h      *harness
	p      *Project
	v1     ProjectVersion
	u      []ProjectVersion // oldest first
	hooks  *hookRecorder
	checks *publishedCheck
}

func newDeleteFixture(t *testing.T) *deleteFixture {
	t.Helper()
	f := &deleteFixture{hooks: &hookRecorder{}, checks: &publishedCheck{published: map[string]bool{}}}
	f.h = newHarness(t, func(o *Options) {
		o.VersionHooks = []VersionHook{f.hooks.hook}
		o.VersionDeleteChecks = []VersionDeleteCheck{f.checks.check}
	})
	f.p, f.v1 = f.h.newProject("delete-several", true)
	for i, tag := range []string{"one", "two", "three"} {
		f.u = append(f.u, f.h.copyOf(f.p, f.v1.ID, "unpushed", tag))
		if i == 1 {
			if _, err := f.h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: f.p.ID, Name: "also-two", VersionID: f.u[1].ID}); err != nil {
				t.Fatal(err)
			}
		}
	}
	return f
}

// ids returns the IDs of the unpushed versions at the given indexes, in
// that order.
func (f *deleteFixture) ids(idx ...int) []string {
	out := make([]string, len(idx))
	for i, n := range idx {
		out[i] = f.u[n].ID
	}
	return out
}

// "Take theirs" deletes every unpushed version, newest first. When one of
// them is refused, none is deleted, and the refusal names the version.
func TestDeleteVersionsIsAllOrNothing(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *deleteFixture)
		want  error
		// names is the version the refusal must name, as an index of f.u.
		names int
	}{
		{"the oldest is published", func(f *deleteFixture) { f.checks.published[f.u[0].ID] = true }, ErrVersionPublished, 0},
		{"the middle one is installed", func(f *deleteFixture) {
			f.h.setPointers(f.p.ID, map[string]any{"installed_version_id": f.u[1].ID})
		}, ErrVersionInstalled, 1},
		{"the middle one's install did not finish", func(f *deleteFixture) {
			f.h.setPointers(f.p.ID, map[string]any{"installed_version_id": nil, "installing_version_id": f.u[1].ID})
		}, ErrVersionInstalled, 1},
		// A publication is the last refusal: the newest version being
		// published does not hide that an older one is installed, so a
		// caller that unpublishes on ErrVersionPublished knows nothing else
		// refuses the delete.
		{"the newest is published and the oldest installed", func(f *deleteFixture) {
			f.checks.published[f.u[2].ID] = true
			f.h.setPointers(f.p.ID, map[string]any{"installed_version_id": f.u[0].ID})
		}, ErrVersionInstalled, 0},
		{"the newest is published and the oldest refused by another check", func(f *deleteFixture) {
			f.checks.published[f.u[2].ID] = true
			f.checks.refused = f.u[0].ID
		}, ErrVersionOnServer, 0},
		{"the newest and the oldest are published", func(f *deleteFixture) {
			f.checks.published[f.u[2].ID] = true
			f.checks.published[f.u[0].ID] = true
		}, ErrVersionPublished, 2},
	}
	for _, c := range cases {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			f := newDeleteFixture(t)
			c.setup(f)
			before := f.h.stateOf(f.p)
			err := f.h.svc.DeleteVersions(context.Background(), DeleteVersionsRequest{ProjectID: f.p.ID, VersionIDs: f.ids(2, 1, 0)})
			if !errors.Is(err, c.want) {
				t.Fatalf("want %v, got %v", c.want, err)
			}
			if !strings.Contains(err.Error(), ShortID(f.u[c.names].ID)) {
				t.Fatalf("the refusal must name version %s: %v", ShortID(f.u[c.names].ID), err)
			}
			var pubErr *VersionPublishedError
			if errors.As(err, &pubErr) && pubErr.VersionID != f.u[c.names].ID {
				t.Fatalf("the publication error carries version %s, want %s", ShortID(pubErr.VersionID), ShortID(f.u[c.names].ID))
			}
			f.h.wantState(f.p, before)
		})
	}
}

// A list that is not the head of the chain, newest first with no gap, or
// that would leave the project with no version, is refused before anything
// is deleted, and so is one with a missing or unknown ID.
func TestDeleteVersionsRefusesAListThatIsNotTheHead(t *testing.T) {
	f := newDeleteFixture(t)
	before := f.h.stateOf(f.p)
	cases := []struct {
		name string
		ids  []string
		want error
	}{
		{"no version", nil, ErrInvalidRequest},
		{"an empty ID", []string{f.u[2].ID, ""}, ErrInvalidRequest},
		{"an unknown version", []string{f.u[2].ID, "abc"}, ErrNotFound},
		{"oldest first", f.ids(1, 2), ErrVersionNotHead},
		{"a gap", f.ids(2, 0), ErrVersionNotHead},
		{"not starting at the latest", f.ids(1, 0), ErrVersionNotHead},
		{"a version twice", f.ids(2, 2), ErrVersionNotHead},
		{"every version", append(f.ids(2, 1, 0), f.v1.ID), ErrOnlyVersion},
	}
	for _, c := range cases {
		err := f.h.svc.DeleteVersions(context.Background(), DeleteVersionsRequest{ProjectID: f.p.ID, VersionIDs: c.ids})
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: want %v, got %v", c.name, c.want, err)
		}
		f.h.wantState(f.p, before)
	}
	if calls := f.hooks.seen(); len(calls) != 0 {
		t.Fatalf("a refused list must run no hook, saw %v", calls)
	}
	if reqs := f.checks.requests(); len(reqs) != 0 {
		t.Fatalf("a list refused for its shape must run no check, saw %+v", reqs)
	}
}

// The newest versions are deleted together with their tags, the pointers
// that named them are cleared, and each check and hook runs once per
// version, newest first, with the request's ForgetPublications.
func TestDeleteVersionsDeletesTheHeadOfTheChain(t *testing.T) {
	f := newDeleteFixture(t)
	f.checks.published[f.u[1].ID] = true
	f.checks.published[f.u[2].ID] = true
	f.h.setPointers(f.p.ID, map[string]any{"last_installed_version_id": f.u[1].ID, "working_copy_version_id": f.u[2].ID})
	files := snapshotDir(t, f.p.Path)

	err := f.h.svc.DeleteVersions(context.Background(), DeleteVersionsRequest{ProjectID: f.p.ID, VersionIDs: f.ids(2, 1), ForgetPublications: true})
	if err != nil {
		t.Fatalf("DeleteVersions: %v", err)
	}
	if list := f.h.versions.versionsOf(t, f.p.ID); len(list) != 2 || list[1].ID != f.u[0].ID {
		t.Fatalf("want version 1 and u1 left, got %d versions", len(list))
	}
	if tags := f.h.versions.tagsOf(t, f.p.ID); !reflect.DeepEqual(tags, map[string]string{"one": f.u[0].ID}) {
		t.Fatalf("tags = %v, want only one on u1", tags)
	}
	row := f.h.projectRow(f.p.ID)
	if row.LastInstalledVersionID != nil || row.WorkingCopyVersionID != nil {
		t.Fatalf("the pointers that named the deleted versions must be cleared: %+v", row)
	}
	if row.InstalledVersionID == nil || *row.InstalledVersionID != f.v1.ID {
		t.Fatalf("version 1 must stay installed: %+v", row)
	}
	if got, want := f.hooks.seen(), []hookCall{{f.u[2].ID, ""}, {f.u[1].ID, ""}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("hooks saw %v, want %v", got, want)
	}
	want := []DeleteVersionRequest{
		{ProjectID: f.p.ID, VersionID: f.u[2].ID, ForgetPublications: true},
		{ProjectID: f.p.ID, VersionID: f.u[1].ID, ForgetPublications: true},
	}
	if got := f.checks.requests(); !reflect.DeepEqual(got, want) {
		t.Fatalf("checks saw %+v, want %+v", got, want)
	}
	wantDirUnchanged(t, f.p.Path, files)
	f.h.wantLatest(f.p, f.u[0].ID)
	f.h.wantNoMissingVersion(f.p)
}

// Outside a job, DeleteVersions is refused while a job of the project is
// pending or running. From the body of the project's running job, such as
// a reset to the server, it goes through.
func TestDeleteVersionsAndTheProjectsJobs(t *testing.T) {
	f := newDeleteFixture(t)
	h, p := f.h, f.p
	ctx := context.Background()
	req := DeleteVersionsRequest{ProjectID: p.ID, VersionIDs: f.ids(2, 1, 0)}
	inJob, release := h.heldJob(p, func(ctx context.Context) error { return h.svc.DeleteVersions(ctx, req) })
	var busy *BusyError
	if err := h.svc.DeleteVersions(ctx, req); !errors.As(err, &busy) || busy.JobIDs[0] != inJob.ID {
		t.Fatalf("want a BusyError naming the running job, got %v", err)
	}
	if len(h.versions.versionsOf(t, p.ID)) != 4 {
		t.Fatal("a refused delete must delete nothing")
	}
	close(release)
	if done := h.wait(inJob); done.Status != jobs.StatusCompleted {
		t.Fatalf("a delete from the project's running job must go through: %+v", done)
	}
	h.wantLatest(p, f.v1.ID)
}

// A delete's Then runs in its transaction after the last version is
// deleted, with the tags the deleted versions had, and the tags it returns
// are put back in the same transaction. A tag it cannot put back, and an
// error from it, undo the whole delete.
func TestDeleteVersionsThenPutsTagsBack(t *testing.T) {
	t.Run("put back", func(t *testing.T) {
		f := newDeleteFixture(t)
		var got map[string]string
		err := f.h.svc.DeleteVersions(context.Background(), DeleteVersionsRequest{
			ProjectID:  f.p.ID,
			VersionIDs: f.ids(2, 1),
			Then: func(tx *gorm.DB, deleted map[string]string) (map[string]string, error) {
				got = deleted
				var n int64
				if err := tx.Model(&ProjectVersion{}).Where("project_id = ? AND id IN ?", f.p.ID, f.ids(2, 1)).Count(&n).Error; err != nil || n != 0 {
					t.Errorf("Then ran before the versions were deleted: %d left, %v", n, err)
				}
				return map[string]string{"three": f.v1.ID, "also-two": f.u[0].ID}, nil
			},
		})
		if err != nil {
			t.Fatalf("DeleteVersions: %v", err)
		}
		if want := map[string]string{"three": f.u[2].ID, "two": f.u[1].ID, "also-two": f.u[1].ID}; !reflect.DeepEqual(got, want) {
			t.Fatalf("Then was given %v, want %v", got, want)
		}
		if tags, want := f.h.versions.tagsOf(t, f.p.ID), map[string]string{"one": f.u[0].ID, "three": f.v1.ID, "also-two": f.u[0].ID}; !reflect.DeepEqual(tags, want) {
			t.Fatalf("tags = %v, want %v", tags, want)
		}
		f.h.wantLatest(f.p, f.u[0].ID)
	})

	cases := []struct {
		name string
		then func(f *deleteFixture) (map[string]string, error)
		want error
	}{
		{"an error", func(*deleteFixture) (map[string]string, error) { return nil, errors.New("no") }, nil},
		{"a tag that was on no deleted version", func(f *deleteFixture) (map[string]string, error) {
			return map[string]string{"new": f.v1.ID}, nil
		}, ErrInvalidRequest},
		{"onto a deleted version", func(f *deleteFixture) (map[string]string, error) {
			return map[string]string{"two": f.u[2].ID}, nil
		}, ErrNotFound},
	}
	for _, c := range cases {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			f := newDeleteFixture(t)
			before := f.h.stateOf(f.p)
			tags := f.h.versions.tagsOf(t, f.p.ID)
			err := f.h.svc.DeleteVersions(context.Background(), DeleteVersionsRequest{
				ProjectID:  f.p.ID,
				VersionIDs: f.ids(2, 1),
				Then:       func(*gorm.DB, map[string]string) (map[string]string, error) { return c.then(f) },
			})
			if err == nil || (c.want != nil && !errors.Is(err, c.want)) {
				t.Fatalf("DeleteVersions = %v, want %v", err, c.want)
			}
			f.h.wantState(f.p, before)
			if got := f.h.versions.tagsOf(t, f.p.ID); !reflect.DeepEqual(got, tags) {
				t.Fatalf("tags = %v, want %v", got, tags)
			}
		})
	}
}
