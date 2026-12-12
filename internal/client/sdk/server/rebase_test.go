package server

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The tests here cover the rebase of https://github.com/nebari-dev/nebi/issues/733
// ("Rebase") against the fake server. The real server's are in
// rebase_realserver_test.go.

// divergedProject is a linked project with v1 on both sides, two versions
// a teammate pushed (s2, s3) and two unpushed versions made here on v1
// (u1, u2): it is diverged, and a push is refused.
type divergedProject struct {
	p        *local.Project
	v1       *local.ProjectVersion
	serverID string
	s2, s3   fakeVersion
	u1, u2   *local.ProjectVersion
}

func (h *linkHarness) divergedProject() divergedProject {
	h.t.Helper()
	var d divergedProject
	d.p, d.v1, d.serverID = h.linkedProject("demo", "python >=3.12")
	d.s2 = h.fake.commit(d.serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "theirs")
	d.s3 = h.fake.commit(d.serverID, testManifest("demo", "python >=3.12", "polars >=1"), "")
	d.u1 = h.createVersion(d.p, "python >=3.12", "numpy >=2")
	d.u2 = h.createVersion(d.p, "python >=3.12", "numpy >=2", "pandas >=2")
	if ps := h.refresh(d.p.ID); ps.State != StateDiverged || ps.Unpushed != 2 || len(ps.Missing) != 2 {
		h.t.Fatalf("the fixture is not diverged: %+v", ps)
	}
	return d
}

// A refused push is fixed with a rebase and a push. The rebase records the
// teammate's versions, moves the unpushed chain onto them in its order with
// the same files, author, description and origin, new IDs and creation
// times; the tag, the installed marker and the publication records follow;
// the old rows are gone; the job's result lists each old ID with its new
// one; and nothing is written to the project directory, sent to the server
// or sent anywhere else.
func TestRebaseAfterRefusedPush(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	p := d.p
	h.setTag(p, "mine", d.u1.ID)
	h.setRefs(p.ID, ref(d.u2.ID, "acme/demo", "two"))
	job, err := h.local.InstallVersion(ctxT(t), local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	h.wait(job)

	var nl *NotLatestError
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.As(err, &nl) || nl.MissingCount != 2 {
		t.Fatalf("push = %v, want a NotLatestError naming 2 versions", err)
	}
	old := map[string]*local.ProjectVersion{d.u1.ID: h.version(p.ID, d.u1.ID), d.u2.ID: h.version(p.ID, d.u2.ID)}
	dir := h.project(p.ID).Path
	files := dirState(t, dir)
	link := h.linkOf(p.ID)
	serverLine := h.fake.line(d.serverID)

	h.net.reset()
	writes := h.serverWrites()
	before := time.Now().UTC().Truncate(time.Microsecond)
	moved := h.mustRebase(p.ID)
	after := time.Now().UTC()
	if n, all := h.net.count(h.ts.host(), ""), h.requestCount(); n != all {
		t.Fatalf("the rebase sent %d of its %d requests elsewhere than the server", all-n, all)
	}
	if h.serverWrites() != writes || !reflect.DeepEqual(h.fake.line(d.serverID), serverLine) {
		t.Fatal("the rebase wrote to the server")
	}

	if len(moved) != 2 || moved[0].OldID != d.u1.ID || moved[1].OldID != d.u2.ID {
		t.Fatalf("moved %+v, want u1 then u2", moved)
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{moved[1].NewID, moved[0].NewID, d.s3.ID, d.s2.ID, d.v1.ID}) {
		t.Fatalf("versions %v", got)
	}
	for _, m := range moved {
		was, now := old[m.OldID], h.version(p.ID, m.NewID)
		if m.NewID == m.OldID || now.CreatedAt.Equal(was.CreatedAt) || now.CreatedAt.Before(before) || now.CreatedAt.After(after) {
			t.Fatalf("version %s as %s: dated %s, was %s", local.ShortID(m.OldID), local.ShortID(m.NewID), now.CreatedAt, was.CreatedAt)
		}
		if now.Manifest != was.Manifest || now.Lock != was.Lock || now.ContentHash != was.ContentHash ||
			now.Author != was.Author || now.Description != was.Description || now.Origin != was.Origin {
			t.Fatalf("version %s changed: %+v, was %+v", local.ShortID(m.OldID), now, was)
		}
		if _, err := h.local.ResolveVersion(ctxT(t), p.ID, m.OldID); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("old version %s is still here: %v", local.ShortID(m.OldID), err)
		}
	}
	if got := h.version(p.ID, d.s2.ID); got.Author != "bob" || got.Origin != local.OriginPulled || got.Description != "theirs" {
		t.Fatalf("the teammate's version as recorded: %+v", got)
	}
	if sv := h.copyRow(link.ID, d.s2.ID); sv.Manifest != "" || sv.Lock != "" {
		t.Fatal("the copy kept the files of a version that is here now")
	}
	if got := h.tagsHere(p.ID); got["mine"] != moved[0].NewID {
		t.Fatalf("tags %v", got)
	}
	row := h.project(p.ID)
	if row.InstalledVersionID == nil || *row.InstalledVersionID != moved[1].NewID ||
		row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != moved[1].NewID {
		t.Fatalf("the project's pointers did not follow: %+v", row)
	}
	if got := h.publishedHere(p.ID); !reflect.DeepEqual(got, []string{"ghcr.io/acme/demo:two " + local.ShortID(moved[1].NewID)}) {
		t.Fatalf("publications here %v", got)
	}
	if dirState(t, dir) != files {
		t.Fatal("the rebase wrote to the project directory")
	}
	ps := h.sync(p.ID)
	if ps.State != StateAhead || ps.Unpushed != 2 || len(ps.Missing) != 0 ||
		!reflect.DeepEqual(tagsOf(ps), []string{tagLine("mine", TagChangedHere, moved[0].NewID, "")}) || ps.PublicationsToSend != 1 {
		t.Fatalf("after the rebase: %+v", ps)
	}

	// The push is accepted now, with the tag and the record on the new IDs.
	h.mustPush(PushRequest{ProjectID: p.ID})
	if ps := h.refresh(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
		t.Fatalf("after the push: %+v", ps)
	}
	if got := h.serverTags(d.serverID); !reflect.DeepEqual(got, []string{"mine " + local.ShortID(moved[0].NewID)}) {
		t.Fatalf("server tags %v", got)
	}
	if got := h.serverPubs(d.serverID); len(got) != 1 || !strings.HasPrefix(got[0], "ghcr.io/acme/demo:two "+local.ShortID(moved[1].NewID)) {
		t.Fatalf("server records %v", got)
	}
}

// requestCount is how many requests the service sent, to any host, since
// the network was last reset.
func (h *linkHarness) requestCount() int {
	h.net.mu.Lock()
	defer h.net.mu.Unlock()
	return len(h.net.requests)
}

// serverWrites counts the write operations the fake server ran.
func (h *linkHarness) serverWrites() int {
	n := 0
	for _, op := range []string{"createProject", "pushVersion", "setTag", "deleteTag", "setPublication", "deletePublication"} {
		n += h.fake.count(op)
	}
	return n
}

// A rebase whose job is written to the log says what it recorded and what
// it moved.
func TestRebaseLog(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	var log bytes.Buffer
	if err := h.rebaseNow(d.p.ID, &log); err != nil {
		t.Fatal(err)
	}
	moved := h.chainIDs(d.p.ID)
	for _, want := range []string{
		"recorded version " + local.ShortID(d.s2.ID) + ", pushed by bob",
		"recorded version " + local.ShortID(d.s3.ID),
		"rebased version " + local.ShortID(d.u1.ID) + " as " + local.ShortID(moved[1]) + "\n",
		"rebased version " + local.ShortID(d.u2.ID) + " as " + local.ShortID(moved[0]) + "\n",
		"moved 2 versions onto version " + local.ShortID(d.s3.ID),
	} {
		if !strings.Contains(log.String(), want) {
			t.Fatalf("the log lacks %q:\n%s", want, log.String())
		}
	}
}

// Nothing to rebase: a project in sync, one whose unpushed versions build
// on the server's latest, and one that is behind. The job fails with
// ErrNothingToRebase and changes nothing.
func TestRebaseNothingToRebase(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		setup func(h *linkHarness, p *local.Project, serverID string)
		say   string
	}{
		{"in sync", func(*linkHarness, *local.Project, string) {}, "no version here is unpushed"},
		{"ahead", func(h *linkHarness, p *local.Project, _ string) {
			h.createVersion(p, "python >=3.12", "numpy >=2")
		}, "the unpushed version builds on the server's latest version"},
		{"behind", func(h *linkHarness, _ *local.Project, serverID string) {
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		}, "pull to get the server's versions"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, _, serverID := h.linkedProject("demo", "python >=3.12")
			c.setup(h, p, serverID)
			here := h.localState(p.ID)
			err := h.rebaseNow(p.ID, nil)
			if !errors.Is(err, ErrNothingToRebase) || !strings.Contains(err.Error(), c.say) {
				t.Fatalf("rebase = %v, want ErrNothingToRebase saying %q", err, c.say)
			}
			if done := h.rebaseJob(p.ID); done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrNothingToRebase.Error()) || done.Result != nil {
				t.Fatalf("rebase job %s %q", done.Status, done.Error)
			}
			if h.localState(p.ID) != here {
				t.Fatal("a rebase with nothing to rebase changed the versions")
			}
		})
	}
}

// A version the server refused because it is dated more than five minutes
// after the server's clock is fixed by correcting the clock and rebasing:
// the rebase dates it again on the version it is on, though it needs no
// rebase, and the push is then accepted. A version dated less than five
// minutes ahead is left alone.
func TestRebaseDatesAgainAVersionTheServerRefused(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, _ := h.linkedProject("demo", "python >=3.12")
	// Made while this machine's clock was an hour ahead, and corrected since.
	u1 := h.recordAt(p, testManifest("demo", "python >=3.12", "numpy >=2"), time.Now().Add(time.Hour))
	u2 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrVersionRejected) || !strings.Contains(err.Error(), "rebase") {
		t.Fatalf("push = %v, want ErrVersionRejected saying to rebase", err)
	}
	if ps := h.sync(p.ID); ps.State != StateAhead {
		t.Fatalf("before the rebase: %+v", ps)
	}

	before := time.Now().UTC().Truncate(time.Microsecond)
	moved := h.mustRebase(p.ID)
	if len(moved) != 2 || moved[0].OldID != u1.ID || moved[1].OldID != u2.ID {
		t.Fatalf("moved %+v", moved)
	}
	n1 := h.version(p.ID, moved[0].NewID)
	if n1.BaseVersionID == nil || *n1.BaseVersionID != v1.ID || n1.CreatedAt.Before(before) || n1.CreatedAt.After(time.Now()) || n1.Manifest != u1.Manifest {
		t.Fatalf("the dated version: %+v", n1)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if ps := h.refresh(p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}

	h.createVersion(p, "python >=3.12", "polars >=1")
	if err := h.rebaseNow(p.ID, nil); !errors.Is(err, ErrNothingToRebase) || !strings.Contains(err.Error(), "correct this machine's clock") {
		t.Fatalf("rebase of a version dated before this machine's clock = %v, want ErrNothingToRebase", err)
	}
}

// With the clock skew split between this machine and the server, a
// version dated less than five minutes after this machine's clock can be
// more than five minutes after the server's: this machine was 4 minutes
// ahead when it made the version and is right now, and the server is 2
// minutes behind. The rebase dates it again, and the push is accepted.
func TestRebaseDatesAgainWithTheSkewSplit(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, _ := h.linkedProject("demo", "python >=3.12")
	h.fake.mu.Lock()
	h.fake.now = func() time.Time { return time.Now().Add(-2 * time.Minute) }
	h.fake.mu.Unlock()
	u1 := h.recordAt(p, testManifest("demo", "python >=3.12", "numpy >=2"), time.Now().Add(4*time.Minute))
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrVersionRejected) {
		t.Fatalf("push = %v, want ErrVersionRejected for the creation time", err)
	}
	moved := h.mustRebase(p.ID)
	if len(moved) != 1 || moved[0].OldID != u1.ID {
		t.Fatalf("moved %+v", moved)
	}
	if n1 := h.version(p.ID, moved[0].NewID); n1.BaseVersionID == nil || *n1.BaseVersionID != v1.ID || n1.CreatedAt.After(time.Now()) {
		t.Fatalf("the dated version: %+v", n1)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if ps := h.refresh(p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}
}

// Rebase refuses, before a job, with no connection, with no link on the
// connected server and for an unknown project; its job fails, changing
// nothing here, when the server project is gone or no longer shared (and
// the link is marked so), when the server cannot be reached, and when
// another server's line holds an unpushed version.
func TestRebaseRefusals(t *testing.T) {
	t.Parallel()

	t.Run("not connected", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		if err := h.svc.Disconnect(ctxT(t)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.Rebase(ctxT(t), d.p.ID); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("Rebase = %v", err)
		}
	})

	t.Run("not linked", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _ := h.createProject("demo", "python >=3.12")
		if _, err := h.svc.Rebase(ctxT(t), p.ID); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("Rebase = %v, want ErrNotLinked", err)
		}
		if _, err := h.svc.Rebase(ctxT(t), uuid.New()); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("Rebase of an unknown project = %v, want ErrNotFound", err)
		}
		// Linked to another server only.
		v := h.version(p.ID, "latest")
		h.otherLink(p.ID, "https://b.example.com", v)
		if _, err := h.svc.Rebase(ctxT(t), p.ID); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("Rebase with a link to another server only = %v, want ErrNotLinked", err)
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
			if err := h.rebaseNow(d.p.ID, nil); !errors.Is(err, c.want) {
				t.Fatalf("rebase = %v, want %v", err, c.want)
			}
			if h.localState(d.p.ID) != here {
				t.Fatal("a failed rebase changed the versions")
			}
			if ps := h.sync(d.p.ID); ps.State != c.state {
				t.Fatalf("after the rebase: %+v", ps)
			}
		})
	}

	t.Run("another server holds an unpushed version", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.otherLink(d.p.ID, "https://b.example.com", d.v1, d.u1)
		here := h.localState(d.p.ID)
		done := h.rebaseJob(d.p.ID)
		if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, local.ErrVersionOnServer.Error()) || !strings.Contains(done.Error, "b.example.com") {
			t.Fatalf("rebase job %s %q", done.Status, done.Error)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a refused rebase changed the versions")
		}
		if ps := h.sync(d.p.ID); ps.State != StateDiverged {
			t.Fatalf("after the refused rebase: %+v", ps)
		}
	})

	t.Run("a server version does not match its ID", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		link := h.linkOf(d.p.ID)
		here := h.localState(d.p.ID)
		// The copy's files were changed after the refresh checked them; the
		// rebase's refresh does not fetch them again.
		h.withDB(func(tx *gorm.DB) error {
			return tx.Model(&ServerVersion{}).Where("link_id = ? AND id = ?", link.ID, d.s3.ID).Update("lock", "tampered").Error
		})
		err := h.rebaseNow(d.p.ID, nil)
		var vr *VersionRejectedError
		if !errors.As(err, &vr) || vr.VersionID != d.s3.ID || vr.Reason != RejectedIDMismatch || vr.Host != "" {
			t.Fatalf("rebase = %v, want a *VersionRejectedError for %s", err, d.s3.ID)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a refused rebase changed the versions")
		}
	})
}

// beforeStepOnce makes f run once, before the job's stage, in the next
// rebase or reset.
func (h *linkHarness) beforeStepOnce(stage string, f func(ctx context.Context)) {
	var once sync.Once
	h.svc.beforeStep = func(ctx context.Context, s string) {
		if s == stage {
			once.Do(func() { f(ctx) })
		}
	}
}

// A rebase waits its turn behind another job of the project, such as an
// install. While it is pending, a push, a pull, another rebase and a reset
// are refused, and it is refused while one of them is pending.
func TestRebaseBusy(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	ctx := ctxT(t)

	hold := func() (*jobs.Job, chan struct{}) {
		release := make(chan struct{})
		held, err := h.local.SubmitWhenIdle(ctx, d.p.ID, func() (*local.IdleJob, error) {
			return &local.IdleJob{Type: jobs.TypeInstall, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
		})
		if err != nil {
			t.Fatal(err)
		}
		return held, release
	}
	held, release := hold()
	rebase, err := h.svc.Rebase(ctx, d.p.ID)
	if err != nil || rebase.Status != jobs.StatusPending {
		t.Fatalf("Rebase behind a running install = %+v, %v", rebase, err)
	}
	var busy *local.BusyError
	if _, err := h.svc.Rebase(ctx, d.p.ID); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != rebase.ID {
		t.Fatalf("a second Rebase = %v, want a BusyError naming %s", err, rebase.ID)
	}
	if _, err := h.svc.Push(ctx, PushRequest{ProjectID: d.p.ID}); !errors.Is(err, local.ErrProjectBusy) {
		t.Fatalf("Push while a rebase is pending = %v", err)
	}
	if _, err := h.svc.Pull(ctx, PullRequest{ProjectID: d.p.ID}); !errors.Is(err, local.ErrProjectBusy) {
		t.Fatalf("Pull while a rebase is pending = %v", err)
	}
	if _, err := h.svc.ResetToServer(ctx, ResetToServerRequest{ProjectID: d.p.ID}); !errors.Is(err, local.ErrProjectBusy) {
		t.Fatalf("ResetToServer while a rebase is pending = %v", err)
	}
	close(release)
	h.wait(held)
	h.wait(rebase)

	// A rebase is refused while a pull is pending.
	h.fake.commit(d.serverID, testManifest("demo", "scipy >=1"), "")
	held, release = hold()
	pull, err := h.svc.Pull(ctx, PullRequest{ProjectID: d.p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Rebase(ctx, d.p.ID); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != pull.ID {
		t.Fatalf("Rebase while a pull is pending = %v, want a BusyError naming %s", err, pull.ID)
	}
	close(release)
	h.wait(held)
	if done, _ := h.runner.Wait(ctx, pull.ID); done.Status != jobs.StatusFailed {
		t.Fatalf("the pull of a diverged project ended %s", done.Status)
	}
}

// A teammate who pushes after the rebase read the server's line does not
// break it: the chain moves onto what was read, the project is diverged
// again once the copy is refreshed, the push is refused, and a second
// rebase fixes it.
func TestRebaseTeammatePushesDuringTheRebase(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	var s4 fakeVersion
	h.beforeStepOnce("rebase", func(context.Context) {
		s4 = h.fake.commit(d.serverID, testManifest("demo", "python >=3.12", "scipy >=1"), "")
	})
	moved := h.mustRebase(d.p.ID)
	if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{moved[1].NewID, moved[0].NewID, d.s3.ID, d.s2.ID, d.v1.ID}) {
		t.Fatalf("versions %v", got)
	}
	var nl *NotLatestError
	if err := h.pushNow(PushRequest{ProjectID: d.p.ID}, nil); !errors.As(err, &nl) || len(nl.Missing) != 1 || nl.Missing[0].ID != s4.ID {
		t.Fatalf("push = %v, want a NotLatestError naming s4", err)
	}
	if ps := h.sync(d.p.ID); ps.State != StateDiverged {
		t.Fatalf("after the push: %+v", ps)
	}
	again := h.mustRebase(d.p.ID)
	if len(again) != 2 || again[0].OldID != moved[0].NewID {
		t.Fatalf("second rebase moved %+v", again)
	}
	h.mustPush(PushRequest{ProjectID: d.p.ID})
	if ps := h.refresh(d.p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}
}

// What a rebase read can change before it writes: a refresh, here or in
// another process, that finds the same line changes nothing for it; one
// that replaces the line, the removal of the link, the delete of the
// project and a version recorded here each make it fail and change
// nothing, and the next rebase goes through.
func TestRebaseWhatItReadChanges(t *testing.T) {
	t.Parallel()

	t.Run("a refresh of the same line", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		other := h.newService() // another process over the same database
		h.beforeStepOnce("rebase", func(ctx context.Context) {
			if _, err := other.Refresh(ctx, d.p.ID); err != nil {
				t.Error(err)
			}
		})
		if err := h.rebaseNow(d.p.ID, nil); err != nil {
			t.Fatalf("rebase: %v", err)
		}
		if ps := h.sync(d.p.ID); ps.State != StateAhead {
			t.Fatalf("after the rebase: %+v", ps)
		}
	})

	t.Run("a push and a pull from another process", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		other := h.newService() // another process over the same database
		h.beforeStepOnce("rebase", func(ctx context.Context) {
			c, err := other.connected(ctx)
			if err != nil {
				t.Error(err)
				return
			}
			push, err := other.preparePush(ctx, c, PushRequest{ProjectID: d.p.ID})
			if err != nil {
				t.Error(err)
				return
			}
			if err := other.runPush(ctx, io.Discard, push); !errors.Is(err, ErrNotLatest) {
				t.Errorf("the other process's push = %v, want ErrNotLatest", err)
			}
			pull, err := other.preparePull(ctx, c, PullRequest{ProjectID: d.p.ID})
			if err != nil {
				t.Error(err)
				return
			}
			if err := other.runPull(ctx, io.Discard, pull); !errors.Is(err, ErrDiverged) {
				t.Errorf("the other process's pull = %v, want ErrDiverged", err)
			}
		})
		if err := h.rebaseNow(d.p.ID, nil); err != nil {
			t.Fatalf("rebase: %v", err)
		}
		if ps := h.sync(d.p.ID); ps.State != StateAhead || ps.Unpushed != 2 {
			t.Fatalf("after the rebase: %+v", ps)
		}
	})

	t.Run("the line is replaced", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		here := h.localState(d.p.ID)
		h.beforeStepOnce("rebase", func(ctx context.Context) {
			// A server that keeps the spec never drops versions; this one
			// does, and a refresh takes its new line.
			h.fake.replaceLine(d.serverID, []fakeVersion{fakeVersionOf(d.v1)})
			if _, err := h.svc.Refresh(ctx, d.p.ID); err != nil {
				t.Error(err)
			}
		})
		if err := h.rebaseNow(d.p.ID, nil); !errors.Is(err, errRebaseLineChanged) {
			t.Fatalf("rebase = %v, want errRebaseLineChanged", err)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a failed rebase changed the versions")
		}
	})

	t.Run("the link is removed", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		here := h.localState(d.p.ID)
		h.beforeStepOnce("rebase", func(context.Context) {
			h.withDB(func(tx *gorm.DB) error { return DeleteLinks(tx, d.p.ID) })
		})
		if err := h.rebaseNow(d.p.ID, nil); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("rebase = %v, want ErrNotLinked", err)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a failed rebase changed the versions")
		}
	})

	t.Run("the project is deleted", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.beforeStepOnce("rebase", func(ctx context.Context) {
			if _, err := h.local.DeleteProject(ctx, d.p.ID, local.DeleteProjectOptions{}); err != nil {
				t.Error(err)
			}
		})
		if err := h.rebaseNow(d.p.ID, nil); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("rebase = %v, want ErrNotFound", err)
		}
		if n := h.linkCount(d.p.ID); n != 0 {
			t.Fatalf("%d links left", n)
		}
	})

	t.Run("a version is recorded here", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		var u3 *local.ProjectVersion
		h.beforeStepOnce("rebase", func(context.Context) {
			u3 = h.createVersion(d.p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1")
		})
		if err := h.rebaseNow(d.p.ID, nil); !errors.Is(err, local.ErrRebaseMismatch) || !strings.Contains(err.Error(), "rebase again") {
			t.Fatalf("rebase = %v, want ErrRebaseMismatch saying to rebase again", err)
		}
		if got := h.chainIDs(d.p.ID); !reflect.DeepEqual(got, []string{u3.ID, d.u2.ID, d.u1.ID, d.v1.ID}) {
			t.Fatalf("versions %v", got)
		}
		moved := h.mustRebase(d.p.ID)
		if len(moved) != 3 {
			t.Fatalf("moved %+v", moved)
		}
	})
}

// A rebase job cancelled before its transaction changes nothing, wherever
// it stops, and the next one finishes.
func TestRebaseCancelled(t *testing.T) {
	t.Parallel()
	cancelJob := func(t *testing.T, h *linkHarness, ctx context.Context) {
		id, _ := jobs.IDFromContext(ctx)
		if err := h.runner.Cancel(context.Background(), id); err != nil {
			t.Error(err)
		}
		<-ctx.Done()
	}

	t.Run("during the refresh", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		h.fake.commit(d.serverID, testManifest("demo", "scipy >=1"), "")
		here := h.localState(d.p.ID)
		var once sync.Once
		h.onPush(http.MethodGet, "/versions", 1, func(r *http.Request) {
			once.Do(func() { cancelJob(t, h, r.Context()) })
		})
		if done := h.rebaseJob(d.p.ID); done.Status != jobs.StatusCancelled {
			t.Fatalf("job %s %q", done.Status, done.Error)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a cancelled rebase changed the versions")
		}
		h.net.onRequest(nil)
		if moved := h.mustRebase(d.p.ID); len(moved) != 2 {
			t.Fatalf("moved %+v", moved)
		}
	})

	t.Run("before its transaction", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		d := h.divergedProject()
		here := h.localState(d.p.ID)
		h.beforeStepOnce("rebase", func(ctx context.Context) { cancelJob(t, h, ctx) })
		if done := h.rebaseJob(d.p.ID); done.Status != jobs.StatusCancelled {
			t.Fatalf("job %s %q", done.Status, done.Error)
		}
		if h.localState(d.p.ID) != here {
			t.Fatal("a cancelled rebase changed the versions")
		}
		if moved := h.mustRebase(d.p.ID); len(moved) != 2 {
			t.Fatalf("moved %+v", moved)
		}
	})
}

// A rebase changes no tag's state: a tag on an unpushed version stays
// changed here, on its new ID; a tag changed here on a version both sides
// have, and the server's own tags, are left as they are.
func TestRebaseTags(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	d := h.divergedProject()
	h.fake.setTag(d.serverID, "stable", d.s2.ID)
	h.fake.setTag(d.serverID, "prod", d.v1.ID)
	h.refresh(d.p.ID)
	h.setTag(d.p, "exp", d.u2.ID)
	h.setTag(d.p, "prod", d.v1.ID)
	h.refresh(d.p.ID) // prod agreed on v1
	h.setTag(d.p, "prod", d.u1.ID)
	link := h.linkOf(d.p.ID)
	copyTags := h.copyTags(link.ID)

	moved := h.mustRebase(d.p.ID)
	ps := h.sync(d.p.ID)
	want := []string{
		tagLine("exp", TagChangedHere, moved[1].NewID, ""),
		tagLine("prod", TagChangedHere, moved[0].NewID, d.v1.ID),
		tagLine("stable", TagChangedOnServer, "", d.s2.ID),
	}
	if got := tagsOf(ps); !reflect.DeepEqual(got, want) {
		t.Fatalf("tags %v, want %v", got, want)
	}
	if got := h.copyTags(link.ID); !reflect.DeepEqual(got, copyTags) {
		t.Fatalf("the rebase changed the copy's tags: %v, was %v", got, copyTags)
	}
}
