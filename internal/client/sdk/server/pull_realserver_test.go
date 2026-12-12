package server

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file pull from the real reworked server, in-process,
// as push_realserver_test.go pushes to it: on each database driver, with
// two machines where a flow needs a teammate, skipping at the first 501
// not_implemented of a handler that is not built yet.

// realPull pulls as pullNow does, skipping the test on a 501.
func (h *linkHarness) realPull(t *testing.T, req PullRequest) error {
	t.Helper()
	err := h.pullNow(req, nil)
	skipIfNotBuilt(t, err, "a pull (listVersions, getVersion, listTags, listPublications)")
	return err
}

// share gives the user called username the role on the server project.
// The server must have met the user: a user it adds here would not be the
// one a token signs in as.
func share(t *testing.T, srv *servertest.Server, serverProjectID, username string, role core.Role) {
	t.Helper()
	id, err := uuid.Parse(serverProjectID)
	if err != nil {
		t.Fatal(err)
	}
	var p core.Project
	if err := srv.DB.Where("id = ?", id).First(&p).Error; err != nil {
		t.Fatal(err)
	}
	var users []core.User
	if err := srv.DB.Where("username = ?", username).Find(&users).Error; err != nil {
		t.Fatal(err)
	}
	if len(users) != 1 {
		t.Fatalf("the server has %d users called %s", len(users), username)
	}
	coretest.AddUserShare(t, srv.DB, p, users[0], role)
}

// A teammate's versions and tag reach this machine with a pull; a named
// version is pulled with what is before it, and the versions after it stay
// on the server only.
func TestRealServerPull(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1 := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		link := h.linkOf(p.ID)
		bob := newRealHarness(t, srv, "bob")
		share(t, srv, link.ServerProjectID, "bob", core.RoleEdit)
		bp := bob.importServer(link.ServerProjectID, "demo")
		b2 := bob.createVersion(bp, "python >=3.12", "numpy >=2")
		bob.setTag(bp, "stable", b2.ID)
		if err := bob.realPush(t, PushRequest{ProjectID: bp.ID}); err != nil {
			t.Fatalf("bob's push: %v", err)
		}

		if err := h.realPull(t, PullRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("pull: %v", err)
		}
		if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{b2.ID, v1.ID}) {
			t.Fatalf("versions here %v", got)
		}
		if got := h.version(p.ID, b2.ID); got.Author != "bob" || got.Origin != local.OriginPulled || got.Lock != b2.Lock {
			t.Fatalf("pulled %+v", got)
		}
		if got := h.tagsHere(p.ID); got["stable"] != b2.ID {
			t.Fatalf("tags here %v", got)
		}
		if ps := h.sync(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
			t.Fatalf("after the pull: %+v", ps)
		}
		rows := h.rows(p.ID)
		if rows[0].Server == nil || rows[0].Server.PushedBy != "bob" {
			t.Fatalf("rows %+v", rows[0])
		}

		// A named version.
		b3 := bob.createVersion(bp, "python >=3.12", "numpy >=2", "pandas >=2")
		b4 := bob.createVersion(bp, "python >=3.12", "pandas >=2")
		if err := bob.realPush(t, PushRequest{ProjectID: bp.ID}); err != nil {
			t.Fatalf("bob's second push: %v", err)
		}
		if err := h.realPull(t, PullRequest{ProjectID: p.ID, VersionID: b3.ID[:10]}); err != nil {
			t.Fatalf("pull of b3: %v", err)
		}
		if got := states(h.rows(p.ID)); !equal(got, want(b4.ID, SyncServerOnly, b3.ID, SyncOnServer, b2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
			t.Fatalf("rows %v", got)
		}
		if err := h.realPull(t, PullRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("pull: %v", err)
		}
		if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{b4.ID, b3.ID, b2.ID, v1.ID}) {
			t.Fatalf("versions here %v", got)
		}
	})
}

// A pull onto a project with an unpushed version that the teammate's push
// left behind is refused, and records nothing.
func TestRealServerPullDiverged(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, _ := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		link := h.linkOf(p.ID)
		bob := newRealHarness(t, srv, "bob")
		share(t, srv, link.ServerProjectID, "bob", core.RoleEdit)
		bp := bob.importServer(link.ServerProjectID, "demo")
		b2 := bob.createVersion(bp, "python >=3.12", "seaborn >=0.13")
		if err := bob.realPush(t, PushRequest{ProjectID: bp.ID}); err != nil {
			t.Fatalf("bob's push: %v", err)
		}

		h.createVersion(p, "python >=3.12", "numpy >=2")
		here := h.localState(p.ID)
		err := h.realPull(t, PullRequest{ProjectID: p.ID})
		var de *DivergedError
		if !errors.As(err, &de) || len(de.Missing) != 1 || de.Missing[0].ID != b2.ID || de.Missing[0].PushedBy != "bob" ||
			!reflect.DeepEqual(de.Missing[0].Added, []string{"seaborn >=0.13"}) || de.Unpushed != 1 {
			t.Fatalf("pull = %v (%+v), want a DivergedError naming b2", err, de)
		}
		if h.localState(p.ID) != here {
			t.Fatal("a refused pull changed the versions here")
		}
		if ps := h.sync(p.ID); ps.State != StateDiverged {
			t.Fatalf("after the refused pull: %+v", ps)
		}
	})
}

// A user who can view the project pulls from it. Once the project is no
// longer shared with the user, a pull fails with ErrForbidden, marks the
// link denied and records nothing.
func TestRealServerPullAccess(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, _ := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		link := h.linkOf(p.ID)
		carol := newRealHarness(t, srv, "carol")
		share(t, srv, link.ServerProjectID, "carol", core.RoleView)
		cp := carol.importServer(link.ServerProjectID, "demo")

		a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("push: %v", err)
		}
		if err := carol.realPull(t, PullRequest{ProjectID: cp.ID}); err != nil {
			t.Fatalf("pull as a viewer: %v", err)
		}
		if got := carol.chainIDs(cp.ID); got[0] != a2.ID {
			t.Fatalf("versions %v", got)
		}

		h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("push: %v", err)
		}
		var u core.User
		if err := srv.DB.Where("username = ?", "carol").First(&u).Error; err != nil {
			t.Fatal(err)
		}
		if err := srv.DB.Where("subject_id = ?", u.ID).Delete(&core.ProjectShare{}).Error; err != nil {
			t.Fatal(err)
		}
		here := carol.localState(cp.ID)
		if err := carol.realPull(t, PullRequest{ProjectID: cp.ID}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("pull after the share was removed = %v, want ErrForbidden", err)
		}
		if carol.localState(cp.ID) != here {
			t.Fatal("a refused pull changed the versions here")
		}
		if ps := carol.sync(cp.ID); ps.State != StateDenied {
			t.Fatalf("after the refused pull: %+v", ps)
		}
	})
}
