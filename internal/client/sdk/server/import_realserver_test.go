package server

import (
	"errors"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file import from the real reworked server, in-process,
// on each database driver of coretest, as push_realserver_test.go pushes
// to it.

// newRealImportHarness is an importHarness of its own machine (a database
// and a data directory), connected as username with a token to the real
// server srv. It has no stand-in server.
func newRealImportHarness(t *testing.T, srv *servertest.Server, username string) *importHarness {
	t.Helper()
	h := &linkHarness{harness: newHarness(t), runner: jobs.NewMemory(jobs.Options{})}
	runner := &errRunner{Memory: h.runner, errs: map[uuid.UUID]error{}}
	h.newLocalWith(runner, fakePixi{}, username)
	h.svc = h.newService()
	h.token = srv.Token(username)
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: srv.URL, Token: h.token}); err != nil {
		t.Fatal(err)
	}
	return &importHarness{listHarness: &listHarness{linkHarness: h}, jobs: runner}
}

// Alice pushes a project with several versions, two tags and a publication
// record. Bob, who was given Can edit, imports it on his machine under
// another name: he has the same line, tags and records, is in sync, and
// pushes a version alice then pulls. Carol, who can view it, imports it
// and is refused a push. Dave, who has no role on it, and an ID no project
// has, are refused, and leave nothing behind.
func TestRealServerImport(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		alice := newRealImportHarness(t, srv, "alice")
		p, v1 := alice.createProject("demo", "python >=3.12")
		v2 := alice.createVersion(p, "python >=3.12", "numpy >=2")
		v3 := alice.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
		alice.setTag(p, "stable", v1.ID)
		alice.setTag(p, "beta", v3.ID)
		alice.setRefs(p.ID, ref(v2.ID, "acme/demo", "two"))
		if err := alice.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("alice's push: %v", err)
		}
		aliceLink := alice.linkOf(p.ID)
		serverID := aliceLink.ServerProjectID
		project := core.Project{ID: uuid.MustParse(serverID), CreatedBy: serverUser(t, srv, "alice").ID}

		bob := newRealImportHarness(t, srv, "bob")
		coretest.AddUserShare(t, srv.DB, project, serverUser(t, srv, "bob"), core.RoleEdit)
		bp := bob.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "bobs-demo", Version: "stable"})

		wantIDs := []string{v3.ID, v2.ID, v1.ID}
		if got := bob.chainIDs(bp.ID); !reflect.DeepEqual(got, wantIDs) {
			t.Fatalf("bob's chain %v, want %v", got, wantIDs)
		}
		for _, v := range []*local.ProjectVersion{v1, v2, v3} {
			got := bob.version(bp.ID, v.ID)
			if !sameID(got.BaseVersionID, v.BaseVersionID) || got.Author != "alice" || !got.CreatedAt.Equal(v.CreatedAt) ||
				got.Manifest != v.Manifest || got.Lock != v.Lock || got.Origin != local.OriginPulled {
				t.Fatalf("bob's version %s: %+v, want alice's %+v", local.ShortID(v.ID), got, v)
			}
		}
		// The version named, the first, is in the project directory.
		wantOnDisk(t, bp.Path, fakeVersion{Version: apigen.Version{ID: v1.ID}, manifest: v1.Manifest, lock: v1.Lock})
		if d, err := bob.local.GetProject(ctxT(t), bp.ID); err != nil || d.State != local.StateNotInstalled {
			t.Fatalf("bob's project %+v, %v", d, err)
		}
		if got := bob.tagsHere(bp.ID); !reflect.DeepEqual(got, map[string]string{"stable": v1.ID, "beta": v3.ID}) {
			t.Fatalf("bob's tags %v", got)
		}
		link := bob.linkOf(bp.ID)
		if link.ServerProjectID != serverID || link.ServerProjectName != "demo" || deref(link.LatestVersionID) != v3.ID {
			t.Fatalf("bob's link %+v", *link)
		}
		short := local.ShortID
		if got, want := bob.copyTags(link.ID), []string{"beta " + short(v3.ID) + " " + short(v3.ID), "stable " + short(v1.ID) + " " + short(v1.ID)}; !reflect.DeepEqual(got, want) {
			t.Fatalf("bob's copy of the tags %v, want %v", got, want)
		}
		if got := bob.copyPubs(link.ID); !reflect.DeepEqual(got, []string{"ghcr.io/acme/demo:two " + short(v2.ID) + " sha256:tttttttt false"}) {
			t.Fatalf("bob's copy of the records %v", got)
		}
		if ps := bob.sync(bp.ID); ps.State != StateInSync || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
			t.Fatalf("bob's sync after the import: %+v", ps)
		}
		if l, err := bob.svc.ListServerProjects(ctxT(t), ListServerProjectsOptions{}); err != nil || len(l.Projects) != 1 ||
			!reflect.DeepEqual(l.Projects[0].LocalProjects, []LocalProjectRef{{ID: bp.ID, Name: "bobs-demo"}}) {
			t.Fatalf("bob's server project list %+v, %v", l, err)
		}
		if ps, err := bob.svc.Refresh(ctxT(t), bp.ID); err != nil || ps.State != StateInSync || len(ps.Tags) != 0 {
			t.Fatalf("bob's refresh after the import: %+v, %v", ps, err)
		}
		if err := bob.pushNow(PushRequest{ProjectID: bp.ID}, nil); !errors.Is(err, ErrNothingToPush) {
			t.Fatalf("bob's push with nothing new = %v", err)
		}

		// Bob can edit: his version goes up, and alice pulls it.
		b4 := bob.createVersion(bp, "python >=3.12", "numpy >=2", "pandas >=2", "polars >=1")
		if err := bob.pushNow(PushRequest{ProjectID: bp.ID}, nil); err != nil {
			t.Fatalf("bob's push: %v", err)
		}
		if ps := bob.sync(bp.ID); ps.State != StateInSync {
			t.Fatalf("bob's sync after his push: %+v", ps)
		}
		if err := alice.pullNow(PullRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("alice's pull: %v", err)
		}
		if got := alice.version(p.ID, "latest"); got.ID != b4.ID || got.Author != "bob" {
			t.Fatalf("alice's latest after the pull: %+v", got)
		}

		// Carol can view: she imports, and her push is refused.
		carol := newRealImportHarness(t, srv, "carol")
		coretest.AddUserShare(t, srv.DB, project, serverUser(t, srv, "carol"), core.RoleView)
		cp := carol.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "demo"})
		if got := carol.chainIDs(cp.ID); !reflect.DeepEqual(got, append([]string{b4.ID}, wantIDs...)) {
			t.Fatalf("carol's chain %v", got)
		}
		if ps := carol.sync(cp.ID); ps.State != StateInSync {
			t.Fatalf("carol's sync after the import: %+v", ps)
		}
		carol.createVersion(cp, "python >=3.13")
		if err := carol.pushNow(PushRequest{ProjectID: cp.ID}, nil); !errors.Is(err, ErrForbidden) {
			t.Fatalf("carol's push as a viewer = %v, want ErrForbidden", err)
		}

		// Dave has no role on it, and no project has a random ID.
		dave := newRealImportHarness(t, srv, "dave")
		dp, err := dave.importNow(ImportServerProjectRequest{ServerProjectID: serverID, Name: "demo"})
		mustErr(t, err, ErrForbidden)
		dave.assertNothingLeft(dp)
		dp, err = dave.importNow(ImportServerProjectRequest{ServerProjectID: uuid.NewString(), Name: "demo"})
		mustErr(t, err, ErrServerProjectNotFound)
		dave.assertNothingLeft(dp)
	})
}
