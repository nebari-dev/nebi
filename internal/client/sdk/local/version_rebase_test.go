package local

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// The tests here cover the rebase entry point of
// https://github.com/nebari-dev/nebi/issues/733.

// rebaseFixture is a project with one version both sides have (shared),
// two unpushed versions on it, and two server versions that are not on
// this machine, also on it.
type rebaseFixture struct {
	h        *harness
	p        *Project
	shared   ProjectVersion
	unpushed []ProjectVersion // oldest first
	server   []PulledVersion  // oldest first
	hooks    *hookRecorder
	// at is the clock at the rebase.
	at time.Time
}

func newRebaseFixture(t *testing.T) *rebaseFixture {
	t.Helper()
	f := &rebaseFixture{hooks: &hookRecorder{}}
	f.h = newHarness(t, func(o *Options) { o.VersionHooks = []VersionHook{f.hooks.hook} })
	h := f.h
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	move := h.setClock(start)
	f.p, f.shared = h.newProject("rebased", true)

	// The second unpushed version is dated before the first: the chain
	// orders them, not the clock.
	move(start.Add(time.Hour))
	u1 := h.copyOf(f.p, f.shared.ID, "first unpushed", "mine")
	move(start.Add(-time.Hour))
	_, done := h.createVersion(CreateVersionRequest{ProjectID: f.p.ID, FromVersionID: u1.ID, Spec: newerSpec(), Description: "second unpushed", Tags: []string{"stable"}})
	u2, err := versionByID(h.db, f.p.ID, *done.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	f.unpushed = []ProjectVersion{u1, *u2}
	if !f.unpushed[1].CreatedAt.Before(f.unpushed[0].CreatedAt) {
		t.Fatal("the fixture needs creation times out of order")
	}
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: f.p.ID, Name: "base", VersionID: f.shared.ID}); err != nil {
		t.Fatal(err)
	}
	// Every pointer names an unpushed version. Installed and installing
	// cannot both be set by an install; the rebase moves each on its own.
	h.setPointers(f.p.ID, map[string]any{
		"installed_version_id":      u2.ID,
		"last_installed_version_id": u2.ID,
		"installing_version_id":     u1.ID,
		"working_copy_version_id":   u1.ID,
	})

	s1 := pulledOn(&f.shared.ID, "server-one", "alice", start.Add(30*time.Minute))
	s2 := pulledOn(&s1.ID, "server-two", "bob", start.Add(10*time.Minute))
	f.server = []PulledVersion{s1, s2}
	f.at = start.Add(3 * time.Hour)
	move(f.at)
	return f
}

// request is the rebase that moves the unpushed versions onto the server's.
func (f *rebaseFixture) request() RebaseRequest {
	return RebaseRequest{
		ProjectID:      f.p.ID,
		ServerVersions: append([]PulledVersion(nil), f.server...),
		Unpushed:       []string{f.unpushed[0].ID, f.unpushed[1].ID},
		Onto:           f.server[len(f.server)-1].ID,
	}
}

// projectState is everything of a project a rebase may change.
type projectState struct {
	versions []ProjectVersion
	tags     map[string]string
	row      Project
	files    map[string]fileState
}

func (h *harness) stateOf(p *Project) projectState {
	h.t.Helper()
	return projectState{
		versions: h.versions.versionsOf(h.t, p.ID),
		tags:     h.versions.tagsOf(h.t, p.ID),
		row:      h.projectRow(p.ID),
		files:    snapshotDir(h.t, p.Path),
	}
}

func (h *harness) wantState(p *Project, want projectState) {
	h.t.Helper()
	got := h.stateOf(p)
	if !reflect.DeepEqual(got.versions, want.versions) {
		h.t.Fatal("the versions changed")
	}
	if !reflect.DeepEqual(got.tags, want.tags) {
		h.t.Fatalf("the tags changed: %v, want %v", got.tags, want.tags)
	}
	if !reflect.DeepEqual(got.row, want.row) {
		h.t.Fatalf("the project row changed: %+v, want %+v", got.row, want.row)
	}
	if !reflect.DeepEqual(got.files, want.files) {
		h.t.Fatal("the project directory was written")
	}
}

// A rebase records the server's versions and moves the unpushed chain onto
// them, in the order of the chain, with the same files, author,
// description and origin, new IDs and creation times; the tags, the four
// pointers and the hooks follow; the old rows are gone; and no file is
// written.
func TestRebaseVersionsMovesTheUnpushedChain(t *testing.T) {
	f := newRebaseFixture(t)
	h := f.h
	before := snapshotDir(t, f.p.Path)

	moved, err := h.svc.RebaseVersions(context.Background(), f.request())
	if err != nil {
		t.Fatalf("RebaseVersions: %v", err)
	}
	if len(moved) != 2 || moved[0].OldID != f.unpushed[0].ID || moved[1].OldID != f.unpushed[1].ID {
		t.Fatalf("moved = %+v, want the unpushed versions in the order of the chain", moved)
	}

	chain := h.versions.versionsOf(t, f.p.ID) // oldest first, and one chain
	wantIDs := []string{f.shared.ID, f.server[0].ID, f.server[1].ID, moved[0].NewID, moved[1].NewID}
	if len(chain) != len(wantIDs) {
		t.Fatalf("want %d versions, got %d", len(wantIDs), len(chain))
	}
	for i, v := range chain {
		if v.ID != wantIDs[i] {
			t.Fatalf("version %d of the chain is %s, want %s", i+1, ShortID(v.ID), ShortID(wantIDs[i]))
		}
	}
	for _, s := range f.server {
		h.wantPulled(f.p, s)
	}
	for i, m := range moved {
		old, nv := f.unpushed[i], chain[3+i]
		if m.NewID == m.OldID {
			t.Fatalf("version %d kept its ID", i+1)
		}
		if nv.EnvironmentSpecification != old.EnvironmentSpecification || nv.ContentHash != old.ContentHash ||
			nv.Author != old.Author || nv.Description != old.Description || nv.Origin != old.Origin {
			t.Fatalf("version %d changed: %+v, was %+v", i+1, nv, old)
		}
		if !nv.CreatedAt.Equal(f.at) {
			t.Fatalf("version %d is dated %s, want the clock at the rebase %s", i+1, nv.CreatedAt, f.at)
		}
		if versionIDOf(nv.BaseVersionID, nv) != nv.ID {
			t.Fatalf("version %d's ID does not hash from its fields", i+1)
		}
		if _, err := versionByID(h.db, f.p.ID, m.OldID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("the old row of version %d must be gone: %v", i+1, err)
		}
	}

	wantTags := map[string]string{"base": f.shared.ID, "mine": moved[0].NewID, "stable": moved[1].NewID}
	if tags := h.versions.tagsOf(t, f.p.ID); !reflect.DeepEqual(tags, wantTags) {
		t.Fatalf("tags = %v, want %v", tags, wantTags)
	}
	row := h.projectRow(f.p.ID)
	for name, got := range map[string]*string{
		"installed": row.InstalledVersionID, "last installed": row.LastInstalledVersionID,
		"installing": row.InstallingVersionID, "working copy": row.WorkingCopyVersionID,
	} {
		want := moved[1].NewID
		if name == "installing" || name == "working copy" {
			want = moved[0].NewID
		}
		if got == nil || *got != want {
			t.Fatalf("the %s version is %v, want %s", name, deref(got), ShortID(want))
		}
	}
	want := []hookCall{{moved[0].OldID, moved[0].NewID}, {moved[1].OldID, moved[1].NewID}}
	if got := f.hooks.seen(); !reflect.DeepEqual(got, want) {
		t.Fatalf("hooks saw %v, want %v", got, want)
	}
	wantDirUnchanged(t, f.p.Path, before)
	h.wantLatest(f.p, moved[1].NewID)
}

// With no server version to record, a rebase onto the version the chain is
// on dates the chain again, as for a creation time the server refused.
func TestRebaseVersionsOntoTheSameBaseDatesTheChainAgain(t *testing.T) {
	f := newRebaseFixture(t)
	req := f.request()
	req.ServerVersions, req.Onto = nil, f.shared.ID
	moved, err := f.h.svc.RebaseVersions(context.Background(), req)
	if err != nil {
		t.Fatalf("RebaseVersions: %v", err)
	}
	chain := f.h.versions.versionsOf(t, f.p.ID)
	if len(chain) != 3 || *chain[1].BaseVersionID != f.shared.ID || chain[2].ID != moved[1].NewID || !chain[1].CreatedAt.Equal(f.at) {
		t.Fatalf("want the chain on version 1, dated again: %+v", chain)
	}
}

// Then runs in the rebase's transaction after the hooks, with the moved
// pairs and the new rows readable through tx; an error from it undoes the
// whole rebase.
func TestRebaseVersionsThen(t *testing.T) {
	f := newRebaseFixture(t)
	h := f.h
	before := h.stateOf(f.p)
	req := f.request()
	var seen []RebasedVersion
	hooksBefore := -1
	req.Then = func(tx *gorm.DB, moved []RebasedVersion) error {
		seen = append([]RebasedVersion(nil), moved...)
		hooksBefore = len(f.hooks.seen())
		if _, err := versionByID(tx, f.p.ID, moved[1].NewID); err != nil {
			t.Errorf("the new row is not readable in Then: %v", err)
		}
		return errors.New("the caller's copy changed")
	}
	if _, err := h.svc.RebaseVersions(context.Background(), req); err == nil || !strings.Contains(err.Error(), "the caller's copy changed") {
		t.Fatalf("want Then's error, got %v", err)
	}
	if len(seen) != 2 || seen[0].OldID != f.unpushed[0].ID || seen[1].OldID != f.unpushed[1].ID || hooksBefore != 2 {
		t.Fatalf("Then saw %+v after %d hook calls, want both pairs after both hooks", seen, hooksBefore)
	}
	h.wantState(f.p, before)

	req.Then = func(*gorm.DB, []RebasedVersion) error { return nil }
	moved, err := h.svc.RebaseVersions(context.Background(), req)
	if err != nil {
		t.Fatalf("RebaseVersions: %v", err)
	}
	h.wantLatest(f.p, moved[1].NewID)
}

// A project that shares no version with the server takes the server's line
// from its first version, and its own versions on top.
func TestRebaseVersionsWithNoSharedVersion(t *testing.T) {
	h := newHarness(t)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	p, v1 := h.newProject("rebase-unshared", false)
	r1 := pulledOn(nil, "their-first", "alice", at)
	moved, err := h.svc.RebaseVersions(context.Background(), RebaseRequest{
		ProjectID: p.ID, ServerVersions: []PulledVersion{r1}, Unpushed: []string{v1.ID}, Onto: r1.ID,
	})
	if err != nil {
		t.Fatalf("RebaseVersions: %v", err)
	}
	chain := h.versions.versionsOf(t, p.ID)
	if len(chain) != 2 || chain[0].ID != r1.ID || chain[1].ID != moved[0].NewID {
		t.Fatalf("want the server's first version, then version 1 moved onto it: %+v", chain)
	}
	if row := h.projectRow(p.ID); row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != moved[0].NewID {
		t.Fatalf("the working copy must follow version 1: %+v", row)
	}
}

// A rebase that fails anywhere leaves every row, tag, pointer and file as
// it was.
func TestRebaseVersionsFailureChangesNothing(t *testing.T) {
	cases := []struct {
		name   string
		change func(f *rebaseFixture, req *RebaseRequest)
		want   error
	}{
		{"a hook fails on the second pair", func(f *rebaseFixture, _ *RebaseRequest) { f.hooks.failAt = 2 }, nil},
		{"inserting a version fails", func(f *rebaseFixture, _ *RebaseRequest) { f.h.versions.setRecordErr(errors.New("disk full")) }, nil},
		{"a server version's ID does not match", func(_ *rebaseFixture, req *RebaseRequest) {
			req.ServerVersions[1].Lock += "# tampered\n"
		}, ErrVersionIDMismatch},
		{"no versions to move", func(_ *rebaseFixture, req *RebaseRequest) { req.Unpushed = nil }, ErrInvalidRequest},
		{"the versions to move are not the head", func(f *rebaseFixture, req *RebaseRequest) {
			req.Unpushed = req.Unpushed[:1]
		}, ErrRebaseMismatch},
		{"the versions to move are out of order", func(f *rebaseFixture, req *RebaseRequest) {
			req.Unpushed[0], req.Unpushed[1] = req.Unpushed[1], req.Unpushed[0]
		}, ErrRebaseMismatch},
		{"more versions to move than the project has", func(f *rebaseFixture, req *RebaseRequest) {
			req.Unpushed = []string{f.shared.ID, f.unpushed[0].ID, f.unpushed[1].ID, f.unpushed[1].ID}
		}, ErrRebaseMismatch},
		{"the server's versions skip the shared version", func(f *rebaseFixture, req *RebaseRequest) {
			req.ServerVersions = req.ServerVersions[1:]
		}, ErrRebaseMismatch},
		{"a server version is based on an unpushed one", func(f *rebaseFixture, req *RebaseRequest) {
			s := pulledOn(&f.unpushed[0].ID, "on-mine", "alice", f.at)
			req.ServerVersions, req.Onto = []PulledVersion{s}, s.ID
		}, ErrRebaseMismatch},
		{"onto is not where the server's versions end", func(f *rebaseFixture, req *RebaseRequest) {
			req.Onto = f.server[0].ID
		}, ErrRebaseMismatch},
		{"onto is empty", func(_ *rebaseFixture, req *RebaseRequest) { req.Onto = "" }, ErrRebaseMismatch},
		{"another project", func(_ *rebaseFixture, req *RebaseRequest) { req.ProjectID = uuid.New() }, ErrNotFound},
	}
	for _, c := range cases {
		t.Run(strings.ReplaceAll(c.name, " ", "_"), func(t *testing.T) {
			f := newRebaseFixture(t)
			before := f.h.stateOf(f.p)
			req := f.request()
			c.change(f, &req)
			moved, err := f.h.svc.RebaseVersions(context.Background(), req)
			if err == nil {
				t.Fatalf("want an error, got %+v", moved)
			}
			if c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("want %v, got %v", c.want, err)
			}
			f.h.versions.setRecordErr(nil)
			f.h.wantState(f.p, before)
			// The two failures in the middle came after the old rows were
			// deleted, and the hook after the first pair was moved.
			if f.hooks.failAt == 2 && len(f.hooks.seen()) != 2 {
				t.Fatalf("the hook must have failed on the second pair, saw %v", f.hooks.seen())
			}
			if c.want == nil && f.h.versions.deletes() == 0 {
				t.Fatal("the failure must come after the old rows were deleted")
			}
		})
	}
}

// Outside a job, a rebase is refused while a job of the project is pending
// or running, and changes nothing. From the body of the project's running
// job, such as a rebase job, it goes through.
func TestRebaseVersionsAndTheProjectsJobs(t *testing.T) {
	f := newRebaseFixture(t)
	h := f.h
	ctx := context.Background()
	var moved []RebasedVersion
	inJob, release := h.heldJob(f.p, func(ctx context.Context) error {
		var err error
		moved, err = h.svc.RebaseVersions(ctx, f.request())
		return err
	})
	before := h.stateOf(f.p)
	var busy *BusyError
	if _, err := h.svc.RebaseVersions(ctx, f.request()); !errors.As(err, &busy) || busy.JobIDs[0] != inJob.ID {
		t.Fatalf("outside the job: want a BusyError naming the running job, got %v", err)
	}
	h.wantState(f.p, before)
	close(release)
	if done := h.wait(inJob); done.Status != jobs.StatusCompleted {
		t.Fatalf("a rebase from the project's running job must go through: %+v", done)
	}
	if len(moved) != 2 {
		t.Fatalf("moved = %+v, want both unpushed versions", moved)
	}
	h.wantLatest(f.p, moved[1].NewID)
}
