package server

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// The tests in this file rebase and reset against the real reworked
// server, in-process, on each database driver, as push_realserver_test.go
// and pull_realserver_test.go push and pull: alice and bob each have a
// machine of their own. They call the server through the SDK only, and
// skip nothing.

// realTeam is alice's project, pushed to the real server, and bob's import
// of it, which bob can edit.
func realTeam(t *testing.T, d coretest.Database) (alice, bob *linkHarness, p, bp *local.Project, v1 *local.ProjectVersion) {
	t.Helper()
	srv := startServer(t, d)
	alice = newRealHarness(t, srv, "alice")
	p, v1 = alice.createProject("demo", "python >=3.12")
	if err := alice.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
		t.Fatalf("first push: %v", err)
	}
	link := alice.linkOf(p.ID)
	bob = newRealHarness(t, srv, "bob")
	share(t, srv, link.ServerProjectID, "bob", core.RoleEdit)
	bp = bob.importServer(link.ServerProjectID, "demo")
	return alice, bob, p, bp, v1
}

// A push the server refuses because a teammate pushed first is fixed with
// a rebase and a push; the teammate then pulls the rebased version.
func TestRealServerRebase(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		h, bob, p, bp, v1 := realTeam(t, d)
		b2 := bob.createVersion(bp, "python >=3.12", "seaborn >=0.13")
		if err := bob.pushNow(PushRequest{ProjectID: bp.ID}, nil); err != nil {
			t.Fatalf("bob's push: %v", err)
		}
		a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
		h.setTag(p, "mine", a2.ID)

		var nl *NotLatestError
		err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
		if !errors.As(err, &nl) || nl.MissingCount != 1 || nl.Missing[0].ID != b2.ID || nl.Missing[0].PushedBy != "bob" ||
			!reflect.DeepEqual(nl.Missing[0].Added, []string{"seaborn >=0.13"}) {
			t.Fatalf("push = %v (%+v), want a NotLatestError naming b2", err, nl)
		}
		moved := h.mustRebase(p.ID)
		if len(moved) != 1 || moved[0].OldID != a2.ID {
			t.Fatalf("moved %+v", moved)
		}
		if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{moved[0].NewID, b2.ID, v1.ID}) {
			t.Fatalf("versions %v", got)
		}
		if got := h.version(p.ID, moved[0].NewID); got.Manifest != a2.Manifest || got.Lock != a2.Lock || got.Author != "alice" {
			t.Fatalf("the rebased version %+v", got)
		}
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("push after the rebase: %v", err)
		}
		if ps := h.refresh(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
			t.Fatalf("after the push: %+v", ps)
		}

		if err := bob.pullNow(PullRequest{ProjectID: bp.ID}, nil); err != nil {
			t.Fatalf("bob's pull: %v", err)
		}
		if got := bob.chainIDs(bp.ID); !reflect.DeepEqual(got, []string{moved[0].NewID, b2.ID, v1.ID}) {
			t.Fatalf("bob's versions %v", got)
		}
		if got := bob.tagsHere(bp.ID); got["mine"] != moved[0].NewID {
			t.Fatalf("bob's tags %v", got)
		}
	})
}

// A diverged project reset to the server holds the server's line, with
// the server's tags, and is in sync.
func TestRealServerResetToServer(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		h, bob, p, bp, v1 := realTeam(t, d)
		b2 := bob.createVersion(bp, "python >=3.12", "seaborn >=0.13")
		bob.setTag(bp, "stable", b2.ID)
		if err := bob.pushNow(PushRequest{ProjectID: bp.ID}, nil); err != nil {
			t.Fatalf("bob's push: %v", err)
		}
		a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
		h.setTag(p, "mine", a2.ID)
		var de *DivergedError
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.As(err, &de) {
			t.Fatalf("pull = %v, want a DivergedError", err)
		}

		h.mustReset(p.ID, false)
		if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{b2.ID, v1.ID}) {
			t.Fatalf("versions %v", got)
		}
		if got := h.tagsHere(p.ID); !reflect.DeepEqual(got, map[string]string{"stable": b2.ID}) {
			t.Fatalf("tags %v", got)
		}
		if ps := h.refresh(p.ID); ps.State != StateInSync || ps.Unpushed != 0 || len(ps.Tags) != 0 {
			t.Fatalf("after the reset: %+v", ps)
		}
	})
}

// A reset cancelled during its pull has already put back a tag this
// machine had moved off the version both sides agreed on, onto a version
// the reset deletes: the automatic pull, a pull and a push that follow
// leave the tag on the real server where it was.
func TestRealServerResetCancelledKeepsTheServerTags(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		h, bob, p, bp, v1 := realTeam(t, d)
		h.setTag(p, "stable", v1.ID)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("push of the tag: %v", err)
		}
		if err := bob.pullNow(PullRequest{ProjectID: bp.ID}, nil); err != nil {
			t.Fatalf("bob's pull: %v", err)
		}
		bob.createVersion(bp, "python >=3.12", "seaborn >=0.13")
		bob.createVersion(bp, "python >=3.12", "polars >=1")
		if err := bob.pushNow(PushRequest{ProjectID: bp.ID}, nil); err != nil {
			t.Fatalf("bob's push: %v", err)
		}
		u1 := h.createVersion(p, "python >=3.12", "numpy >=2")
		h.setTag(p, "stable", u1.ID)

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
		if done := h.resetJob(p.ID, false); done.Status != jobs.StatusCancelled {
			t.Fatalf("reset job %s %q", done.Status, done.Error)
		}
		h.svc.pulled = nil
		if got := h.tagsHere(p.ID); got["stable"] != v1.ID {
			t.Fatalf("tags here after the cancelled reset %v, want stable on v1", got)
		}

		if end, _ := h.svc.runRound(ctxT(t)); end != roundDone {
			t.Fatalf("round ended %v", end)
		}
		h.waitPulls(p.ID, 1)
		h.mustPull(PullRequest{ProjectID: p.ID})
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil && !errors.Is(err, ErrNothingToPush) {
			t.Fatalf("push: %v", err)
		}
		if ps := bob.refresh(bp.ID); len(ps.Tags) != 0 {
			t.Fatalf("bob after alice's push: %+v, tags %v", ps, tagsOf(ps))
		}
		short := local.ShortID(v1.ID)
		if got := bob.copyTags(bob.linkOf(bp.ID).ID); !reflect.DeepEqual(got, []string{"stable " + short + " " + short}) {
			t.Fatalf("the server's tags, as bob read them: %v", got)
		}
	})
}

// A version the real server refuses because it is dated more than five
// minutes after its clock is pushed once a rebase has dated it again.
func TestRealServerRebaseCreationTime(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		h, _, p, _, v1 := realTeam(t, d)
		u := h.recordAt(p, testManifest("demo", "python >=3.12", "numpy >=2"), time.Now().Add(time.Hour))
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrVersionRejected) || !strings.Contains(err.Error(), "five minutes") {
			t.Fatalf("push = %v, want ErrVersionRejected for the creation time", err)
		}
		moved := h.mustRebase(p.ID)
		if len(moved) != 1 || moved[0].OldID != u.ID {
			t.Fatalf("moved %+v", moved)
		}
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("push after the rebase: %v", err)
		}
		if ps := h.refresh(p.ID); ps.State != StateInSync {
			t.Fatalf("after the push: %+v", ps)
		}
		if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{moved[0].NewID, v1.ID}) {
			t.Fatalf("versions %v", got)
		}
	})
}
