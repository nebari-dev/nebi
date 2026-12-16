package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The tests here cover the reset to the server ("take theirs") of
// https://github.com/nebari-dev/nebi/issues/733 against the fake server.
// The real server's are in rebase_realserver_test.go.

// unpushedIDs returns the IDs of the project's unpushed versions as
// ListVersions reports them now: what a caller would show the user.
func (h *linkHarness) unpushedIDs(projectID uuid.UUID) []string {
	h.t.Helper()
	rows, err := h.svc.ListVersions(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatalf("ListVersions: %v", err)
	}
	var ids []string
	for _, r := range rows {
		if r.State == SyncReadyToPush || r.State == SyncNeedsRebase {
			ids = append(ids, r.Version.ID)
		}
	}
	return ids
}

// resetNow runs a reset to the server as its job does, in the test's
// goroutine, agreeing to the unpushed versions there are now, and returns
// the job's error as it is.
func (h *linkHarness) resetNow(projectID uuid.UUID, forget bool, log io.Writer) error {
	h.t.Helper()
	return h.resetAgreed(projectID, h.unpushedIDs(projectID), forget, log)
}

// resetAgreed is resetNow agreeing to delete the versions agreed.
func (h *linkHarness) resetAgreed(projectID uuid.UUID, agreed []string, forget bool, log io.Writer) error {
	h.t.Helper()
	ctx := ctxT(h.t)
	url, err := h.svc.prepareSyncJob(ctx, projectID)
	if err != nil {
		return err
	}
	if log == nil {
		log = io.Discard
	}
	set := map[string]bool{}
	for _, id := range agreed {
		set[id] = true
	}
	return h.svc.runReset(ctx, log, projectID, url, set, forget)
}

// resetJob resets through ResetToServer and its job, agreeing to the
// unpushed versions there are now, waits for the job and returns it
// whatever its status.
func (h *linkHarness) resetJob(projectID uuid.UUID, forget bool) jobs.Job {
	h.t.Helper()
	job, err := h.svc.ResetToServer(ctxT(h.t), ResetToServerRequest{ProjectID: projectID, UnpushedVersionIDs: h.unpushedIDs(projectID), ForgetPublications: forget})
	if err != nil {
		h.t.Fatalf("ResetToServer: %v", err)
	}
	if job.Type != jobs.TypeResetToServer || job.ProjectID != projectID {
		h.t.Fatalf("ResetToServer returned job %+v", *job)
	}
	done, err := h.runner.Wait(ctxT(h.t), job.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return done
}

// mustReset resets through ResetToServer and fails the test unless the job
// completes.
func (h *linkHarness) mustReset(projectID uuid.UUID, forget bool) {
	h.t.Helper()
	if done := h.resetJob(projectID, forget); done.Status != jobs.StatusCompleted {
		h.t.Fatalf("reset job ended %s: %s", done.Status, done.Error)
	}
}

// A reset deletes the unpushed versions and pulls the server's line. The
// tags on the deleted versions go with them: one only this machine had is
// gone, and one this machine had moved there off a version of the server's
// goes back where the server has it, in sync. A tag changed here on a
// version both sides have stays changed here, and the server's tag changes
// come down. Nothing is written to the project directory or the server.
func TestResetToServer(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	h.mustPull(PullRequest{ProjectID: p.ID})
	h.fake.setTag(serverID, "qa", v1.ID)
	h.fake.setTag(serverID, "prod", v1.ID)
	h.setTag(p, "qa", v1.ID)
	h.setTag(p, "prod", v1.ID)
	h.refresh(p.ID) // qa and prod agreed on v1
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "")
	s4 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "polars >=1"), "")
	h.fake.setTag(serverID, "stable", s4.ID)
	u1 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	u2 := h.createVersion(p, "python >=3.12", "numpy >=2", "scipy >=1")
	h.setTag(p, "qa", u1.ID)
	h.setTag(p, "prod", s2.ID)
	h.setTag(p, "only", u2.ID)
	ps := h.refresh(p.ID)
	if ps.State != StateDiverged || !reflect.DeepEqual(tagsOf(ps), []string{
		tagLine("only", TagChangedHere, u2.ID, ""),
		tagLine("prod", TagChangedHere, s2.ID, v1.ID),
		tagLine("qa", TagChangedHere, u1.ID, v1.ID),
		tagLine("stable", TagChangedOnServer, "", s4.ID),
	}) {
		t.Fatalf("before the reset: %+v, tags %v", ps, tagsOf(ps))
	}
	dir := h.project(p.ID).Path
	files := dirState(t, dir)
	writes := h.serverWrites()

	var log bytes.Buffer
	if err := h.resetNow(p.ID, false, &log); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s4.ID, s3.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions %v", got)
	}
	for _, u := range []*local.ProjectVersion{u1, u2} {
		if _, err := h.local.ResolveVersion(ctxT(t), p.ID, u.ID); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("unpushed version %s is still here: %v", local.ShortID(u.ID), err)
		}
		if !strings.Contains(log.String(), "deleted unpushed version "+local.ShortID(u.ID)+"\n") {
			t.Fatalf("the log does not name %s:\n%s", local.ShortID(u.ID), log.String())
		}
	}
	if got, want := h.tagsHere(p.ID), map[string]string{"qa": v1.ID, "prod": s2.ID, "stable": s4.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags here %v, want %v", got, want)
	}
	ps = h.sync(p.ID)
	if ps.State != StateInSync || ps.Unpushed != 0 || !ps.TagsDiverged ||
		!reflect.DeepEqual(tagsOf(ps), []string{tagLine("prod", TagChangedHere, s2.ID, v1.ID)}) {
		t.Fatalf("after the reset: %+v, tags %v", ps, tagsOf(ps))
	}
	link := h.linkOf(p.ID)
	short := func(id string) string { return local.ShortID(id) }
	if got := h.copyTags(link.ID); !reflect.DeepEqual(got, []string{
		"prod " + short(v1.ID) + " " + short(v1.ID), "qa " + short(v1.ID) + " " + short(v1.ID), "stable " + short(s4.ID) + " " + short(s4.ID),
	}) {
		t.Fatalf("the copy's tags %v", got)
	}
	if dirState(t, dir) != files {
		t.Fatal("the reset wrote to the project directory")
	}
	if h.serverWrites() != writes {
		t.Fatal("the reset wrote to the server")
	}
}

// With nothing unpushed, a reset is a pull: a project that is behind gets
// the server's versions, and one in sync stays as it is.
func TestResetNothingUnpushed(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	here := h.localState(p.ID)
	h.mustReset(p.ID, false)
	if h.localState(p.ID) != here {
		t.Fatal("a reset of a project in sync changed it")
	}
	s2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	h.mustReset(p.ID, false)
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s2.ID, v1.ID}) {
		t.Fatalf("versions %v", got)
	}
}

// The delete is refused, and nothing changes, while an unpushed version is
// installed, while one is published and the publications are not
// forgotten, while another server's line holds one, and when the project
// shares no version with the server. Forgetting the publications deletes
// them with the versions, and sends nothing to the server.
func TestResetRefusals(t *testing.T) {
	t.Parallel()

	t.Run("installed", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		job, err := h.local.InstallVersion(ctxT(t), local.InstallRequest{ProjectID: d.p.ID, VersionID: &d.u1.ID})
		if err != nil {
			t.Fatal(err)
		}
		h.wait(job)
		here := h.localState(d.p.ID)
		if err := h.resetNow(d.p.ID, false, nil); !errors.Is(err, local.ErrVersionInstalled) || !strings.Contains(err.Error(), local.ShortID(d.u1.ID)) {
			t.Fatalf("reset = %v, want ErrVersionInstalled naming u1", err)
		}
		if done := h.resetJob(d.p.ID, true); done.Status != jobs.StatusFailed || !strings.Contains(done.Error, local.ErrVersionInstalled.Error()) {
			t.Fatalf("reset job %s %q", done.Status, done.Error)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a refused reset changed the versions")
		}
	})

	t.Run("published", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.setRefs(d.p.ID, ref(d.u1.ID, "acme/demo", "one"), ref(d.v1.ID, "acme/demo", "zero"))
		here := h.localState(d.p.ID)
		var pe *local.VersionPublishedError
		if err := h.resetNow(d.p.ID, false, nil); !errors.As(err, &pe) || pe.VersionID != d.u1.ID || len(pe.Publications) != 1 {
			t.Fatalf("reset = %v, want a VersionPublishedError naming u1", err)
		}
		if h.localState(d.p.ID) != here || len(h.publishedHere(d.p.ID)) != 2 {
			t.Fatal("a refused reset changed the versions or the publications")
		}
		h.mustReset(d.p.ID, true)
		if got := h.publishedHere(d.p.ID); !reflect.DeepEqual(got, []string{"ghcr.io/acme/demo:zero " + local.ShortID(d.v1.ID)}) {
			t.Fatalf("publications here %v", got)
		}
		if got := h.serverPubs(d.serverID); len(got) != 0 {
			t.Fatalf("the reset sent records to the server: %v", got)
		}
		if ps := h.sync(d.p.ID); ps.State != StateInSync || ps.PublicationsToSend != 1 {
			t.Fatalf("after the reset: %+v", ps)
		}
	})

	t.Run("another server holds an unpushed version", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.otherLink(d.p.ID, "https://b.example.com", d.v1, d.u1)
		here := h.localState(d.p.ID)
		if err := h.resetNow(d.p.ID, true, nil); !errors.Is(err, local.ErrVersionOnServer) || !strings.Contains(err.Error(), "b.example.com") {
			t.Fatalf("reset = %v, want ErrVersionOnServer naming the other server", err)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a refused reset changed the versions")
		}
	})

	t.Run("no version shared with the server", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _ := h.createProject("demo", "python >=3.12")
		serverID := h.fake.addProject("demo")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		h.link(p, serverID)
		if ps := h.sync(p.ID); ps.State != StateDiverged {
			t.Fatalf("before the reset: %+v", ps)
		}
		here := h.localState(p.ID)
		if err := h.resetNow(p.ID, false, nil); !errors.Is(err, local.ErrOnlyVersion) {
			t.Fatalf("reset = %v, want ErrOnlyVersion", err)
		}
		if h.localState(p.ID) != here {
			t.Fatal("a refused reset changed the versions")
		}
	})

	t.Run("not connected", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		if err := h.svc.Disconnect(ctxT(t)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.ResetToServer(ctxT(t), ResetToServerRequest{ProjectID: d.p.ID}); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("ResetToServer = %v", err)
		}
	})

	t.Run("not linked", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _ := h.createProject("demo", "python >=3.12")
		if _, err := h.svc.ResetToServer(ctxT(t), ResetToServerRequest{ProjectID: p.ID}); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("ResetToServer = %v, want ErrNotLinked", err)
		}
		if _, err := h.svc.ResetToServer(ctxT(t), ResetToServerRequest{ProjectID: uuid.New()}); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("ResetToServer of an unknown project = %v, want ErrNotFound", err)
		}
	})

	for _, c := range []struct {
		name   string
		breaks func(h *linkHarness, serverID string)
		want   error
		state  ProjectState
	}{
		{"gone", func(h *linkHarness, id string) { h.fake.deleteProject(id) }, ErrServerProjectGone, StateGone},
		{"cannot view", func(h *linkHarness, id string) { h.fake.deny(id, true) }, ErrForbidden, StateDenied},
		{"unreachable", func(h *linkHarness, _ string) { h.ts.down.Store(true) }, ErrUnreachable, StateDiverged},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			d := h.divergedProject()
			here := h.localState(d.p.ID)
			c.breaks(h, d.serverID)
			if err := h.resetNow(d.p.ID, true, nil); !errors.Is(err, c.want) {
				t.Fatalf("reset = %v, want %v", err, c.want)
			}
			if h.localState(d.p.ID) != here {
				t.Fatal("a failed reset changed the versions")
			}
			if ps := h.sync(d.p.ID); ps.State != c.state {
				t.Fatalf("after the reset: %+v", ps)
			}
		})
	}
}

// A reset waits its turn behind another job of the project; while it is
// pending a push, a pull, a rebase and another reset are refused.
func TestResetBusy(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	ctx := ctxT(t)
	release := make(chan struct{})
	held, err := h.local.SubmitWhenIdle(ctx, d.p.ID, func() (*local.IdleJob, error) {
		return &local.IdleJob{Type: jobs.TypeInstall, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	reset, err := h.svc.ResetToServer(ctx, ResetToServerRequest{ProjectID: d.p.ID, UnpushedVersionIDs: h.unpushedIDs(d.p.ID)})
	if err != nil || reset.Status != jobs.StatusPending {
		t.Fatalf("ResetToServer behind a running install = %+v, %v", reset, err)
	}
	var busy *local.BusyError
	if _, err := h.svc.ResetToServer(ctx, ResetToServerRequest{ProjectID: d.p.ID}); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != reset.ID {
		t.Fatalf("a second ResetToServer = %v, want a BusyError naming %s", err, reset.ID)
	}
	for name, call := range map[string]func() error{
		"Push":   func() error { _, err := h.svc.Push(ctx, PushRequest{ProjectID: d.p.ID}); return err },
		"Pull":   func() error { _, err := h.svc.Pull(ctx, PullRequest{ProjectID: d.p.ID}); return err },
		"Rebase": func() error { _, err := h.svc.Rebase(ctx, d.p.ID); return err },
	} {
		if err := call(); !errors.Is(err, local.ErrProjectBusy) {
			t.Fatalf("%s while a reset is pending = %v", name, err)
		}
	}
	close(release)
	h.wait(held)
	h.wait(reset)
	if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{d.s3.ID, d.s2.ID, d.v1.ID}) {
		t.Fatalf("versions %v", got)
	}
}

// A reset job that is cancelled keeps what it did: cancelled before the
// delete it changes nothing; cancelled during the pull the unpushed
// versions are gone and what it pulled stays. Running it again finishes.
func TestResetCancelled(t *testing.T) {
	t.Parallel()
	cancelJob := func(t *testing.T, h *linkHarness, ctx context.Context) {
		id, _ := jobs.IDFromContext(ctx)
		if err := h.runner.Cancel(context.Background(), id); err != nil {
			t.Error(err)
		}
		<-ctx.Done()
	}

	t.Run("before the delete", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		here := h.localState(d.p.ID)
		h.beforeStepOnce("delete_versions", func(ctx context.Context) { cancelJob(t, h, ctx) })
		if done := h.resetJob(d.p.ID, false); done.Status != jobs.StatusCancelled {
			t.Fatalf("job %s %q", done.Status, done.Error)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a reset cancelled before its delete changed the versions")
		}
		h.mustReset(d.p.ID, false)
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{d.s3.ID, d.s2.ID, d.v1.ID}) {
			t.Fatalf("versions %v", got)
		}
	})

	t.Run("during the pull", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		var once sync.Once
		h.svc.pulled = func(ctx context.Context, _ string) { once.Do(func() { cancelJob(t, h, ctx) }) }
		if done := h.resetJob(d.p.ID, false); done.Status != jobs.StatusCancelled {
			t.Fatalf("job %s %q", done.Status, done.Error)
		}
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{d.s2.ID, d.v1.ID}) {
			t.Fatalf("versions after the cancelled reset %v", got)
		}
		if ps := h.sync(d.p.ID); ps.State != StateBehind {
			t.Fatalf("after the cancelled reset: %+v", ps)
		}
		h.mustReset(d.p.ID, false)
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{d.s3.ID, d.s2.ID, d.v1.ID}) {
			t.Fatalf("versions %v", got)
		}
	})
}

// What a reset read can change before it deletes: a teammate's push does
// not break it, and the next pull gets the new version; a version recorded
// here, the delete of the project or the removal of the link make it fail
// with nothing deleted.
func TestResetWhatItReadChanges(t *testing.T) {
	t.Parallel()

	t.Run("a teammate pushes", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		var s4 fakeVersion
		h.beforeStepOnce("delete_versions", func(context.Context) {
			s4 = h.fake.commit(d.serverID, testManifest("demo", "scipy >=1"), "")
		})
		h.mustReset(d.p.ID, false)
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{d.s3.ID, d.s2.ID, d.v1.ID}) {
			t.Fatalf("versions %v", got)
		}
		if ps := h.refresh(d.p.ID); ps.State != StateBehind {
			t.Fatalf("after the reset: %+v", ps)
		}
		h.mustPull(PullRequest{ProjectID: d.p.ID})
		if got := h.chainIDs(d.p.ID); got[0] != s4.ID {
			t.Fatalf("versions %v", got)
		}
	})

	t.Run("a version is recorded here", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		var u3 *local.ProjectVersion
		h.beforeStepOnce("delete_versions", func(context.Context) {
			u3 = h.createVersion(d.p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1")
		})
		if err := h.resetNow(d.p.ID, false, nil); !errors.Is(err, ErrConcurrentChange) || !strings.Contains(err.Error(), "reset again") {
			t.Fatalf("reset = %v, want ErrConcurrentChange saying to reset again", err)
		}
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{u3.ID, d.u2.ID, d.u1.ID, d.v1.ID}) {
			t.Fatalf("versions %v", got)
		}
	})

	t.Run("the project is deleted", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.beforeStepOnce("delete_versions", func(ctx context.Context) {
			if _, err := h.local.DeleteProject(ctx, d.p.ID, local.DeleteProjectOptions{}); err != nil {
				t.Error(err)
			}
		})
		if err := h.resetNow(d.p.ID, false, nil); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("reset = %v, want ErrNotFound", err)
		}
	})

	t.Run("the link is removed", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.beforeStepOnce("delete_versions", func(context.Context) {
			h.withDB(func(tx *gorm.DB) error { return DeleteLinks(tx, d.p.ID) })
		})
		if err := h.resetNow(d.p.ID, false, nil); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("reset = %v, want ErrNotLinked", err)
		}
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{d.u2.ID, d.u1.ID, d.v1.ID}) {
			t.Fatalf("versions %v", got)
		}
	})
}

// A reset that stops after its delete has already put back a tag this
// machine had moved off a version both sides agreed on, onto a version the
// reset deletes: the tag reads in sync, and no automatic pull, manual pull
// or push that follows removes it from the server. It stops at each point
// after the delete: a cancel during the pull of the versions, a version
// recorded here that diverges the project, and a pull that fails.
func TestResetInterruptedKeepsTheServerTags(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// interrupt makes the reset stop after its delete, and check says
		// how it stopped.
		interrupt func(t *testing.T, h *linkHarness, p *local.Project)
		check     func(t *testing.T, h *linkHarness, p *local.Project)
		diverged  bool
	}{
		{"cancelled during the pull", func(t *testing.T, h *linkHarness, _ *local.Project) {
			var once sync.Once
			h.svc.pulled = func(ctx context.Context, _ string) {
				once.Do(func() {
					id, _ := jobs.IDFromContext(ctx)
					if err := h.runner.Cancel(context.Background(), id); err != nil {
						t.Error(err)
					}
					<-ctx.Done()
				})
			}
		}, func(t *testing.T, h *linkHarness, p *local.Project) {
			if done := h.resetJob(p.ID, false); done.Status != jobs.StatusCancelled {
				t.Fatalf("reset job %s %q", done.Status, done.Error)
			}
			h.svc.pulled = nil
		}, false},
		{"diverged after the delete", func(t *testing.T, h *linkHarness, p *local.Project) {
			h.beforeStepOnce("pull_versions", func(context.Context) {
				h.createVersion(p, "python >=3.12", "pandas >=2", "scipy >=1")
			})
		}, func(t *testing.T, h *linkHarness, p *local.Project) {
			if err := h.resetNow(p.ID, false, nil); !errors.Is(err, ErrDiverged) {
				t.Fatalf("reset = %v, want ErrDiverged", err)
			}
		}, true},
		{"the pull fails", func(t *testing.T, h *linkHarness, p *local.Project) {
			h.beforeStepOnce("pull_versions", func(context.Context) {
				link := h.linkOf(p.ID)
				h.withDB(func(tx *gorm.DB) error {
					return tx.Model(&ServerVersion{}).Where("link_id = ?", link.ID).Updates(map[string]any{"manifest": "", "lock": ""}).Error
				})
			})
		}, func(t *testing.T, h *linkHarness, p *local.Project) {
			if err := h.resetNow(p.ID, false, nil); !errors.Is(err, errLineChanged) {
				t.Fatalf("reset = %v, want errLineChanged", err)
			}
		}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1, serverID := h.linkedProject("demo", "python >=3.12")
			h.fake.setTag(serverID, "stable", v1.ID)
			h.setTag(p, "stable", v1.ID)
			h.refresh(p.ID) // stable agreed on v1
			h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
			h.fake.commit(serverID, testManifest("demo", "python >=3.12", "scipy >=1"), "")
			u1 := h.createVersion(p, "python >=3.12", "pandas >=2")
			h.setTag(p, "stable", u1.ID)
			h.setTag(p, "mine", u1.ID)

			c.interrupt(t, h, p)
			c.check(t, h, p)
			h.svc.beforeStep = nil
			if got := h.tagsHere(p.ID); got["stable"] != v1.ID || got["mine"] != "" {
				t.Fatalf("tags here after the interrupted reset %v, want stable on v1 and no mine", got)
			}
			ps := h.sync(p.ID)
			if ps.TagsDiverged || len(ps.Tags) != 0 {
				t.Fatalf("after the interrupted reset: %+v, tags %v", ps, tagsOf(ps))
			}

			// The automatic pull, then a manual pull, then a push.
			if end, _ := h.svc.runRound(ctxT(t)); end != roundDone {
				t.Fatalf("round ended %v", end)
			}
			if c.diverged {
				h.waitPulls(p.ID, 0)
				var de *DivergedError
				if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.As(err, &de) {
					t.Fatalf("pull = %v, want a DivergedError", err)
				}
				h.mustRebase(p.ID)
			} else {
				h.waitPulls(p.ID, 1)
				h.mustPull(PullRequest{ProjectID: p.ID})
			}
			if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil && !errors.Is(err, ErrNothingToPush) {
				t.Fatalf("push: %v", err)
			}
			if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(v1.ID)}) {
				t.Fatalf("the server's tags %v, want stable on v1", got)
			}
			if ps := h.refresh(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
				t.Fatalf("at the end: %+v, tags %v", ps, tagsOf(ps))
			}
		})
	}
}

// A tag whose agreed version is not on this machine, which the copy never
// holds in practice, is not left reading removed here: the reset forgets
// the agreement, the tag reads changed on the server, its pull brings the
// server's tag down, and a push leaves it on the server.
func TestResetForgetsAnAgreementItCannotPutBack(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	h.fake.setTag(serverID, "stable", s2.ID)
	u1 := h.createVersion(p, "python >=3.12", "pandas >=2")
	h.setTag(p, "stable", u1.ID)
	link := h.linkOf(p.ID)
	h.refresh(p.ID)
	h.withDB(func(tx *gorm.DB) error {
		return tx.Model(&ServerTag{}).Where("link_id = ? AND name = ?", link.ID, "stable").Update("synced_version_id", s2.ID).Error
	})
	if err := h.resetNow(p.ID, false, nil); err != nil {
		t.Fatalf("reset: %v", err)
	}
	if got := h.tagsHere(p.ID); got["stable"] != s2.ID {
		t.Fatalf("tags here %v, want stable on s2", got)
	}
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil && !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("push: %v", err)
	}
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(s2.ID)}) {
		t.Fatalf("the server's tags %v, want stable on s2", got)
	}
}

// A reset deletes exactly the unpushed versions its caller agreed to: when
// the project's unpushed versions are not those, it fails with
// ErrConcurrentChange and deletes nothing, whether one more was recorded
// after the caller listed them, one of them is left out, or none was
// agreed to.
func TestResetDeletesOnlyTheAgreedVersions(t *testing.T) {
	t.Parallel()
	cases := map[string]func(d divergedProject, h *linkHarness) []string{
		"one more recorded after the list": func(d divergedProject, h *linkHarness) []string {
			agreed := h.unpushedIDs(d.p.ID)
			h.createVersion(d.p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1")
			return agreed
		},
		"one left out":    func(d divergedProject, _ *linkHarness) []string { return []string{d.u2.ID} },
		"none agreed to":  func(divergedProject, *linkHarness) []string { return nil },
		"one not of them": func(d divergedProject, _ *linkHarness) []string { return []string{d.u2.ID, d.u1.ID, d.v1.ID} },
	}
	for name, agreed := range cases {
		t.Run(strings.ReplaceAll(name, " ", "_"), func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			d := h.divergedProject()
			ids := agreed(d, h)
			before := h.chainIDs(d.p.ID)
			err := h.resetAgreed(d.p.ID, ids, false, nil)
			if !errors.Is(err, ErrConcurrentChange) {
				t.Fatalf("reset = %v, want ErrConcurrentChange", err)
			}
			if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, before) {
				t.Fatalf("versions %v, want %v", got, before)
			}
		})
	}
}

// The check is made again in the delete's transaction: a version of the
// project that is not in the copy of the server's line when the delete
// runs (here, the server deleted its head version and a refresh between
// the job's read and its delete dropped it from the copy) fails the reset
// with ErrConcurrentChange, and nothing is deleted.
func TestResetChecksTheUnpushedVersionsInItsDelete(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	before := h.chainIDs(d.p.ID)
	h.beforeStepOnce("delete_versions", func(context.Context) {
		h.withDB(func(tx *gorm.DB) error {
			return tx.Where("link_id = ? AND id = ?", h.linkOf(d.p.ID).ID, d.v1.ID).Delete(&ServerVersion{}).Error
		})
	})
	if err := h.resetNow(d.p.ID, false, nil); !errors.Is(err, ErrConcurrentChange) {
		t.Fatalf("reset = %v, want ErrConcurrentChange", err)
	}
	if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, before) {
		t.Fatalf("versions %v, want %v", got, before)
	}
}

// A reset that completes reports the versions it deleted, newest first,
// and the versions it pulled, oldest first.
func TestResetReportsWhatItDid(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	done := h.resetJob(d.p.ID, false)
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("reset ended %s: %s", done.Status, done.Error)
	}
	var got ResetResult
	if err := json.Unmarshal(done.Result, &got); err != nil {
		t.Fatalf("result %s: %v", done.Result, err)
	}
	if want := (ResetResult{Deleted: []string{d.u2.ID, d.u1.ID}, Pulled: []string{d.s2.ID, d.s3.ID}}); !reflect.DeepEqual(got, want) {
		t.Fatalf("result %+v, want %+v", got, want)
	}
}
