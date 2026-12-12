package server

import (
	"reflect"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// The automatic pull against the real reworked server, in-process, on each
// database driver: machine A pushes a version and a tag, and machine B's
// next round of Run brings them down with no user action, without touching
// B's project directory. A version B records meanwhile diverges the
// project, and the round after A's next push records nothing.
func TestRealServerAutomaticPull(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		a := newRealHarness(t, srv, "alice")
		ap, v1 := a.createProject("demo", "python >=3.12")
		if err := a.pushNow(PushRequest{ProjectID: ap.ID}, nil); err != nil {
			t.Fatalf("first push: %v", err)
		}
		serverID := a.linkOf(ap.ID).ServerProjectID
		b := newRealHarness(t, srv, "bob")
		share(t, srv, serverID, "bob", core.RoleEdit)
		bp := b.importServer(serverID, "demo")
		dir := dirState(t, b.project(bp.ID).Path)

		rt, _ := b.startRun()
		w := rt.next()
		if got := b.jobsOf(bp.ID, jobs.TypePull); len(got) != 0 {
			t.Fatalf("a project in sync got %d pull jobs", len(got))
		}

		v2 := a.createVersion(ap, "python >=3.12", "numpy >=2")
		a.setTag(ap, "stable", v2.ID)
		if err := a.pushNow(PushRequest{ProjectID: ap.ID}, nil); err != nil {
			t.Fatalf("push: %v", err)
		}
		w = rt.tick(w)
		b.waitPulls(bp.ID, 1)
		if got := b.chainIDs(bp.ID); !reflect.DeepEqual(got, []string{v2.ID, v1.ID}) {
			t.Fatalf("versions on B %v", got)
		}
		if got := b.tagsHere(bp.ID); got["stable"] != v2.ID {
			t.Fatalf("tags on B %v", got)
		}
		if ps := b.sync(bp.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
			t.Fatalf("B after the automatic pull: %+v", ps)
		}
		if got := dirState(t, b.project(bp.ID).Path); got != dir {
			t.Fatalf("the automatic pull touched B's project directory:\nbefore\n%s\nafter\n%s", dir, got)
		}

		// B records a version of its own; A pushes another. B's project is
		// diverged, and its next round records nothing.
		b.createVersion(bp, "python >=3.12", "scipy >=1")
		here := b.localState(bp.ID)
		v3 := a.createVersion(ap, "python >=3.12", "numpy >=2", "pandas >=2")
		if err := a.pushNow(PushRequest{ProjectID: ap.ID}, nil); err != nil {
			t.Fatalf("push: %v", err)
		}
		rt.tick(w)
		b.waitPulls(bp.ID, 1)
		if b.localState(bp.ID) != here {
			t.Fatal("the automatic pull changed a diverged project")
		}
		if ps := b.sync(bp.ID); ps.State != StateDiverged || len(ps.Missing) != 1 || ps.Missing[0].ID != v3.ID || ps.Missing[0].PushedBy != "alice" {
			t.Fatalf("B diverged: %+v", ps)
		}
	})
}
