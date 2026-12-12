package server

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file push to the real reworked server, in-process
// (internal/server/servertest), on each database driver of coretest. While
// the server's handlers for versions, tags and publication records answer
// 501 not_implemented, each test skips at the first such answer and names
// the operation; any other failure fails it.

// newRealHarness is a linkHarness connected, as username with a token, to
// the real server srv. It has no stand-in server: ts and fake are nil.
func newRealHarness(t *testing.T, srv *servertest.Server, username string) *linkHarness {
	t.Helper()
	h := &linkHarness{harness: newHarness(t), runner: jobs.NewMemory(jobs.Options{}), refs: map[uuid.UUID][]PublishedRef{}}
	svc, err := local.New(local.Options{
		DB:                  h.db,
		Jobs:                h.runner,
		Pixi:                fakePixi{},
		DataDir:             t.TempDir(),
		ProjectsDir:         filepath.Join(t.TempDir(), "projects"),
		Author:              username,
		DeleteHooks:         []local.DeleteHook{DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{CheckVersionDelete},
		VersionHooks:        []local.VersionHook{VersionChanged},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.runner.Close()
		svc.Close()
	})
	h.local = svc
	h.publications = func(_ context.Context, projectID uuid.UUID) ([]PublishedRef, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return append([]PublishedRef(nil), h.refs[projectID]...), nil
	}
	h.svc = h.newService()
	h.token = srv.Token(username)
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: srv.URL, Token: h.token}); err != nil {
		t.Fatal(err)
	}
	return h
}

// skipIfNotBuilt skips the test when err is the server's 501 for what:
// its handler is not built yet.
func skipIfNotBuilt(t *testing.T, err error, what string) {
	t.Helper()
	var se *ServerError
	if errors.As(err, &se) && se.Status == http.StatusNotImplemented {
		t.Skipf("the reworked server answers 501 not_implemented for %s: its handler in internal/server/api is not built yet", what)
	}
}

// realPush pushes as pushNow does, skipping the test on a 501.
func (h *linkHarness) realPush(t *testing.T, req PushRequest) error {
	t.Helper()
	err := h.pushNow(req, nil)
	skipIfNotBuilt(t, err, "a push (createProject, pushVersion, listVersions, getVersion, the tag or the publication operations)")
	return err
}

// realRefresh refreshes, skipping the test on a 501.
func (h *linkHarness) realRefresh(t *testing.T, projectID uuid.UUID) *ProjectSync {
	t.Helper()
	ps, err := h.svc.Refresh(ctxT(t), projectID)
	skipIfNotBuilt(t, err, "a refresh (listVersions, listTags, listPublications)")
	if err != nil {
		t.Fatalf("Refresh: %v", err)
	}
	return ps
}

// startServer starts the real server for d, with a clock that runs.
func startServer(t *testing.T, d coretest.Database) *servertest.Server {
	t.Helper()
	return servertest.Start(t, d, servertest.Options{Clock: coretest.NewClock(time.Now().UTC().Add(time.Minute))})
}

// The main flow against the real server: a first push with a tag and a
// publication record, a push of a later version with a tag move and an
// unpublish, and nothing left to push.
func TestRealServerPush(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1 := h.createProject("demo", "python >=3.12")
		v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
		h.setTag(p, "stable", v1.ID)
		h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))

		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		link := h.linkOf(p.ID)
		if link.ServerProjectName != "demo" {
			t.Fatalf("link %+v", *link)
		}
		ps := h.realRefresh(t, p.ID)
		if ps.State != StateInSync || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
			t.Fatalf("after the first push: %+v", ps)
		}
		if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID}) {
			t.Fatalf("copy %v", got)
		}
		if got := h.copyPubs(link.ID); len(got) != 1 || got[0] != "ghcr.io/acme/demo:one "+local.ShortID(v1.ID)+" sha256:oooooooo true" {
			t.Fatalf("copy records %v", got)
		}
		rows := h.rows(p.ID)
		if rows[0].Server == nil || rows[0].Server.PushedBy != "alice" {
			t.Fatalf("rows %+v", rows[0])
		}

		v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
		h.setTag(p, "stable", v3.ID)
		h.setRefs(p.ID)
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("push: %v", err)
		}
		ps = h.realRefresh(t, p.ID)
		if ps.State != StateInSync || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
			t.Fatalf("after the push: %+v", ps)
		}
		if got := h.copyPubs(link.ID); len(got) != 0 {
			t.Fatalf("copy records %v", got)
		}
		var tag ServerTag
		if err := h.db.Where("link_id = ? AND name = ?", link.ID, "stable").First(&tag).Error; err != nil || deref(tag.VersionID) != v3.ID {
			t.Fatalf("server tag %+v, %v", tag, err)
		}
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); !errors.Is(err, ErrNothingToPush) {
			t.Fatalf("push with nothing to send = %v", err)
		}

		// The name is taken for a second project.
		q, _ := h.createProject("other", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: q.ID, ServerName: "demo"}); !errors.Is(err, ErrServerNameTaken) {
			t.Fatalf("first push under a taken name = %v", err)
		}
	})
}

// teammatePush pushes a version onto the server's latest from another
// machine of the same user, through the generated client.
func (h *linkHarness) teammatePush(t *testing.T, serverID string, base string, deps ...string) string {
	t.Helper()
	manifest := testManifest("demo", deps...)
	b := base
	v := coretest.NewVersion(&b, manifest, fakeLockFor(manifest), "alice-laptop", time.Now())
	c, err := h.svc.connected(ctxT(t))
	if err != nil {
		t.Fatal(err)
	}
	resp, err := c.api.PushVersionWithResponse(ctxT(t), serverID, serverapi.PushVersionRequest{
		ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
		Description: "from the laptop", CreatedAt: v.CreatedAt, Manifest: v.Manifest, Lock: v.Lock,
	})
	if err := c.check(resp, err); err != nil {
		skipIfNotBuilt(t, err, "pushVersion")
		t.Fatal(err)
	}
	return v.ID
}

// A push refused because the server's line moved, and a tag conflict,
// against the real server.
func TestRealServerRefusedPush(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1 := h.createProject("demo", "python >=3.12")
		h.setTag(p, "stable", v1.ID)
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		serverID := h.linkOf(p.ID).ServerProjectID

		b2 := h.teammatePush(t, serverID, v1.ID, "python >=3.12", "seaborn >=0.13")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		before := h.localState(p.ID)
		err := h.realPush(t, PushRequest{ProjectID: p.ID})
		var nl *NotLatestError
		if !errors.As(err, &nl) || len(nl.Missing) != 1 || nl.Missing[0].ID != b2 || nl.Missing[0].PushedBy != "alice" ||
			!reflect.DeepEqual(nl.Missing[0].Added, []string{"seaborn >=0.13"}) {
			t.Fatalf("push = %v (%+v), want a NotLatestError naming b2", err, nl)
		}
		if h.localState(p.ID) != before {
			t.Fatal("a refused push changed the versions here")
		}
		if ps := h.sync(p.ID); ps.State != StateDiverged {
			t.Fatalf("after the refused push: %+v", ps)
		}

		// A tag moved on the server and removed here: a conflict.
		c, err := h.svc.connected(ctxT(t))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.api.SetTagWithResponse(ctxT(t), serverID, "stable", serverapi.SetTagRequest{VersionID: b2, Overwrite: true})
		if err := c.check(resp, err); err != nil {
			skipIfNotBuilt(t, err, "setTag")
			t.Fatal(err)
		}
		h.deleteTag(p, "stable")
		err = h.realPush(t, PushRequest{ProjectID: p.ID, VersionID: v1.ID})
		var tc *TagConflictError
		if !errors.As(err, &tc) || len(tc.Tags) != 1 || tc.Tags[0].ServerVersionID != b2 {
			t.Fatalf("push = %v, want a TagConflictError naming stable", err)
		}
		if err := h.realPush(t, PushRequest{ProjectID: p.ID, VersionID: v1.ID, OverwriteTags: true}); err != nil {
			t.Fatalf("push with the overwrite: %v", err)
		}
		if ps := h.realRefresh(t, p.ID); len(ps.Tags) != 0 {
			t.Fatalf("tags after the overwrite: %+v", ps.Tags)
		}
	})
}

// A user who can view the project and not edit it is refused with
// ErrForbidden, for a version, a tag and a publication record, and the
// link is not marked denied.
func TestRealServerViewerPush(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "bob")
		p, v1 := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		link := h.linkOf(p.ID)
		serverID, err := uuid.Parse(link.ServerProjectID)
		if err != nil {
			t.Fatal(err)
		}
		// Bob is made a viewer of the project he created, and alice its
		// owner.
		var bob core.User
		if err := srv.DB.Where("username = ?", "bob").First(&bob).Error; err != nil {
			t.Fatal(err)
		}
		alice := coretest.AddUser(t, srv.DB, "alice")
		coretest.AddUserShare(t, srv.DB, core.Project{ID: serverID, CreatedBy: bob.ID}, alice, core.RoleOwner)
		if err := srv.DB.Model(&core.ProjectShare{}).Where("project_id = ? AND subject_id = ?", serverID, bob.ID).
			Update("role", core.RoleView).Error; err != nil {
			t.Fatal(err)
		}

		h.createVersion(p, "python >=3.12", "numpy >=2")
		// The push's refresh succeeds for a viewer and records when it read
		// the line: refresh first, so the copy is compared as of now.
		h.realRefresh(t, p.ID)
		before := h.snapshot(link.ID)
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); !errors.Is(err, ErrForbidden) {
			t.Fatalf("push as a viewer = %v, want ErrForbidden", err)
		}
		if l := h.linkOf(p.ID); l.Status != linkOK {
			t.Fatalf("the refused push marked the link %s", l.Status)
		}
		if after := h.snapshot(link.ID); after != before {
			t.Fatalf("the refused push changed the copy:\n%s\nwant\n%s", after, before)
		}
		if ps := h.sync(p.ID); ps.State != StateAhead {
			t.Fatalf("after the refused push: %+v", ps)
		}

		// A tag and a publication record are writes too: each is refused
		// with ErrForbidden, on its own, and the link stays ok.
		for _, c := range []struct {
			what   string
			change func()
		}{
			{"a tag", func() { h.setTag(p, "stable", v1.ID) }},
			{"a publication record", func() { h.deleteTag(p, "stable"); h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one")) }},
		} {
			c.change()
			h.realRefresh(t, p.ID)
			before := h.snapshot(link.ID)
			if err := h.realPush(t, PushRequest{ProjectID: p.ID, VersionID: v1.ID}); !errors.Is(err, ErrForbidden) {
				t.Fatalf("push of %s as a viewer = %v, want ErrForbidden", c.what, err)
			}
			if l := h.linkOf(p.ID); l.Status != linkOK {
				t.Fatalf("the refused push of %s marked the link %s", c.what, l.Status)
			}
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the refused push of %s changed the copy:\n%s\nwant\n%s", c.what, after, before)
			}
		}
	})
}
