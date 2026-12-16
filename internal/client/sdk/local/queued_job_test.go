package local

import (
	"context"
	"errors"
	"io"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The tests here cover jobs that wait behind a job of their project that
// rebases or deletes versions, as the pull, rebase and reset jobs of
// https://github.com/nebari-dev/nebi/issues/733 do: a job reads the
// versions it works on when it starts, and fails when they are gone.

// wantNoMissingVersion fails the test when a project pointer, a tag or an
// in-place solve record of the project names a version that does not
// exist, or the versions are not one chain.
func (h *harness) wantNoMissingVersion(p *Project) {
	h.t.Helper()
	have := map[string]bool{}
	for _, v := range h.versions.versionsOf(h.t, p.ID) {
		have[v.ID] = true
	}
	row := h.projectRow(p.ID)
	for name, id := range map[string]*string{
		"installed": row.InstalledVersionID, "last installed": row.LastInstalledVersionID,
		"installing": row.InstallingVersionID, "working copy": row.WorkingCopyVersionID,
	} {
		if id != nil && !have[*id] {
			h.t.Fatalf("the %s version %s does not exist", name, ShortID(*id))
		}
	}
	for tag, id := range h.versions.tagsOf(h.t, p.ID) {
		if !have[id] {
			h.t.Fatalf("tag %s names version %s, which does not exist", tag, ShortID(id))
		}
	}
	var restores []pendingRestore
	if err := h.db.Where("project_id = ?", p.ID).Find(&restores).Error; err != nil {
		h.t.Fatal(err)
	}
	for _, r := range restores {
		if !have[r.VersionID] {
			h.t.Fatalf("an in-place solve record names version %s, which does not exist", ShortID(r.VersionID))
		}
	}
}

// heldJob submits a job of the project that waits until release is closed
// and then runs body, as a pull, rebase or reset job of sdk/server does. It
// returns once the job runs.
func (h *harness) heldJob(p *Project, body func(ctx context.Context) error) (job *jobs.Job, release chan struct{}) {
	h.t.Helper()
	release, started := make(chan struct{}), make(chan struct{})
	job, err := h.runner.Submit(context.Background(), p.ID, jobs.TypePublish, func(ctx context.Context, _ io.Writer) error {
		close(started)
		<-release
		return body(ctx)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	<-started
	return job, release
}

// The two ways an earlier job of the project makes a version go away: it
// rebases the version (which gives it a new ID) or deletes it. Each reads
// the project's latest version when it runs and moves or deletes it.
var versionRemovers = []struct {
	name   string
	remove func(h *harness, p *Project, base string) func(ctx context.Context) error
}{
	{"rebase", func(h *harness, p *Project, base string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			latest, err := latestVersion(h.db, p.ID, "id")
			if err != nil {
				return err
			}
			s1 := pulledOn(&base, "server-one", "alice", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
			_, err = h.svc.RebaseVersions(ctx, RebaseRequest{
				ProjectID: p.ID, ServerVersions: []PulledVersion{s1}, Unpushed: []string{latest.ID}, Onto: s1.ID,
			})
			return err
		}
	}},
	{"delete", func(h *harness, p *Project, _ string) func(ctx context.Context) error {
		return func(ctx context.Context) error {
			latest, err := latestVersion(h.db, p.ID, "id")
			if err != nil {
				return err
			}
			return h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: latest.ID})
		}
	}},
}

// An unchanged copy with install is recorded at once and its install
// queued behind a running job, which then rebases or deletes the copy. The
// install fails when it starts, before it writes anything, and no pointer
// names the gone version.
func TestAQueuedInstallOfAVersionThatIsGoneFails(t *testing.T) {
	for _, r := range versionRemovers {
		t.Run(r.name, func(t *testing.T) {
			h := newHarness(t)
			p, v1 := h.newProject("queued-install-"+r.name, true)
			running, release := h.heldJob(p, r.remove(h, p, v1.ID))

			copied, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Install: true})
			if err != nil || copied.Version == nil || copied.Job == nil {
				t.Fatalf("want the copy recorded with a queued install: %+v, %v", copied, err)
			}
			close(release)
			if done := h.wait(running); done.Status != jobs.StatusCompleted {
				t.Fatalf("the %s job: %+v", r.name, done)
			}
			done := h.wait(copied.Job)
			if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrNotFound.Error()) ||
				!strings.Contains(done.Error, "deleted or rebased while this job waited") {
				t.Fatalf("want the install to fail because its version is gone, got %+v", done)
			}
			if _, err := versionByID(h.db, p.ID, copied.Version.ID); !errors.Is(err, ErrNotFound) {
				t.Fatalf("precondition: the copy must be gone: %v", err)
			}
			h.wantNoMissingVersion(p)
			// It failed before writing anything, so version 1 is still
			// installed, and the project does not report a failed install.
			h.wantInstallState(p, v1)
		})
	}
}

// A create_version job queued behind a job that rebases or deletes the
// version it starts from fails when it starts: it records nothing and
// leaves the project directory and its pointers as they were.
func TestAQueuedCreateFromAVersionThatIsGoneFails(t *testing.T) {
	for _, r := range versionRemovers {
		t.Run(r.name, func(t *testing.T) {
			h := newHarness(t)
			p, v1 := h.newProject("queued-create-"+r.name, true)
			v2 := h.copyOf(p, v1.ID, "to go")
			running, release := h.heldJob(p, r.remove(h, p, v1.ID))

			res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, Spec: newerSpec(), Install: true})
			if err != nil || res.Job == nil {
				t.Fatalf("want a queued create_version job: %+v, %v", res, err)
			}
			close(release)
			if done := h.wait(running); done.Status != jobs.StatusCompleted {
				t.Fatalf("the %s job: %+v", r.name, done)
			}
			before := h.stateOf(p)
			done := h.wait(res.Job)
			if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrNotFound.Error()) ||
				!strings.Contains(done.Error, "deleted or rebased while this job waited") || done.VersionID != nil {
				t.Fatalf("want the create to fail because the version it starts from is gone, got %+v", done)
			}
			h.wantState(p, before)
			if lock, _ := h.pixi.calls(); len(lock) != 1 {
				t.Fatalf("the create must not solve: pixi lock ran %d times", len(lock))
			}
			if n := h.pendingRestores(); n != 0 {
				t.Fatalf("%d in-place solve records left", n)
			}
			h.wantNoMissingVersion(p)
			h.wantInstallState(p, v1)
		})
	}
}

// The reverse order: a copy is recorded, and its install queued, while a
// running job has read the chain to rebase or to delete and not written
// yet. Its request no longer matches the chain, so it is refused and
// changes nothing; the copy stays the latest version, on the chain, and is
// installed when its turn comes.
func TestACopyRecordedWhileAJobHoldsAStaleChainIsKept(t *testing.T) {
	cases := []struct {
		name  string
		write func(h *harness, ctx context.Context, p *Project, base, latest string) error
		want  error
	}{
		{"rebase", func(h *harness, ctx context.Context, p *Project, base, latest string) error {
			s1 := pulledOn(&base, "server-one", "alice", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))
			_, err := h.svc.RebaseVersions(ctx, RebaseRequest{
				ProjectID: p.ID, ServerVersions: []PulledVersion{s1}, Unpushed: []string{latest}, Onto: s1.ID,
			})
			return err
		}, ErrRebaseMismatch},
		{"delete", func(h *harness, ctx context.Context, p *Project, _, latest string) error {
			return h.svc.DeleteVersion(ctx, DeleteVersionRequest{ProjectID: p.ID, VersionID: latest})
		}, ErrVersionNotHead},
		{"pull", func(h *harness, ctx context.Context, p *Project, _, latest string) error {
			_, err := h.svc.RecordPulledVersion(ctx, p.ID, pulledOn(&latest, "server-one", "alice", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)), nil)
			return err
		}, ErrBaseNotLatest},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHarness(t)
			p, v1 := h.newProject("stale-chain-"+c.name, true)
			v2 := h.copyOf(p, v1.ID, "unpushed")
			// The job read the chain before it was held: v2 is the latest.
			running, release := h.heldJob(p, func(ctx context.Context) error {
				return c.write(h, ctx, p, v1.ID, v2.ID)
			})
			copied, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Install: true})
			if err != nil || copied.Version == nil || copied.Job == nil {
				t.Fatalf("want the copy recorded with a queued install: %+v, %v", copied, err)
			}
			versions, tags := h.versions.versionsOf(t, p.ID), h.versions.tagsOf(t, p.ID)
			close(release)
			done := h.wait(running)
			if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, c.want.Error()) {
				t.Fatalf("want the %s refused with %v, got %+v", c.name, c.want, done)
			}
			// The install of the copy may be running by now; it writes no
			// version or tag.
			if got := h.versions.versionsOf(t, p.ID); !reflect.DeepEqual(got, versions) {
				t.Fatal("the versions changed")
			}
			if got := h.versions.tagsOf(t, p.ID); !reflect.DeepEqual(got, tags) {
				t.Fatalf("the tags changed: %v", got)
			}
			h.wantLatest(p, copied.Version.ID)
			if done := h.wait(copied.Job); done.Status != jobs.StatusCompleted {
				t.Fatalf("the install of the copy: %+v", done)
			}
			h.wantNoMissingVersion(p)
			h.wantInstallState(p, *copied.Version)
		})
	}
}
