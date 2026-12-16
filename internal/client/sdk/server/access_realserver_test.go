package server

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// The tests in this file manage access to a project on the real reworked
// server, in-process, on each database driver of coretest
// (https://github.com/nebari-dev/nebi/issues/742, "Sharing from the
// client").

// sharesText is the shares as "kind name role" lines, in their order.
func sharesText(a *Access) []string {
	out := make([]string, len(a.Shares))
	for i, s := range a.Shares {
		out[i] = fmt.Sprintf("%s %s %s", s.Subject.Kind, s.Subject.Name, s.Role)
	}
	return out
}

// accessErr returns err as an *AccessError for want, failing the test
// otherwise.
func accessErr(t *testing.T, err, want error) *AccessError {
	t.Helper()
	mustErr(t, err, want)
	ae, ok := errors.AsType[*AccessError](err)
	if !ok {
		t.Fatalf("%v is not an *AccessError", err)
	}
	return ae
}

// The whole path against the real server: list, give, change and remove
// access by the local project and by the server project's ID, the two
// searches, a group with Owner, and each refusal of the server.
func TestRealServerAccess(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		alice := serverUser(t, srv, "alice")
		bob := coretest.AddUser(t, srv.DB, "bob")
		carol := coretest.AddUser(t, srv.DB, "carol")
		team := coretest.AddGroup(t, srv.DB, "team")

		p, _ := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatal(err)
		}
		serverID := h.linkOf(p.ID).ServerProjectID
		byLocal := AccessTarget{ProjectID: p.ID}
		byServer := AccessTarget{ServerProjectID: serverID}

		a, err := h.svc.ListAccess(ctxT(t), byLocal)
		if err != nil {
			t.Fatal(err)
		}
		if a.ServerProjectID != serverID || a.Role != RoleOwner || !a.CanManage() ||
			!reflect.DeepEqual(sharesText(a), []string{"user alice owner"}) {
			t.Fatalf("access %+v", a)
		}
		if s := a.Shares[0]; s.Subject.ID != alice.ID.String() || s.GivenBy.Username != "alice" || s.GivenAt.IsZero() {
			t.Fatalf("share %+v", s)
		}

		// The searches find bob and team by part of their names.
		users, err := h.svc.SearchUsers(ctxT(t), SearchRequest{Search: "BO"})
		if err != nil || len(users.Users) != 1 || users.Users[0] != (UserRef{ID: bob.ID.String(), Username: "bob"}) || users.NextCursor != "" {
			t.Fatalf("users %+v, %v", users, err)
		}
		groups, err := h.svc.SearchGroups(ctxT(t), SearchRequest{Search: "ea"})
		if err != nil || len(groups.Groups) != 1 || groups.Groups[0] != (GroupRef{ID: team.ID.String(), Name: "team"}) {
			t.Fatalf("groups %+v, %v", groups, err)
		}
		// Pages: one user a page, the cursor gives the next.
		page, err := h.svc.SearchUsers(ctxT(t), SearchRequest{Limit: 1})
		if err != nil || len(page.Users) != 1 || page.Users[0].Username != "alice" || page.NextCursor == "" {
			t.Fatalf("first page %+v, %v", page, err)
		}
		page, err = h.svc.SearchUsers(ctxT(t), SearchRequest{Limit: 1, Cursor: page.NextCursor})
		if err != nil || len(page.Users) != 1 || page.Users[0].Username != "bob" {
			t.Fatalf("second page %+v, %v", page, err)
		}

		// Give bob Can edit by the local project, then again: nothing
		// changes. team gets Can view by the server project's ID.
		w, err := h.svc.SetAccess(ctxT(t), byLocal, SubjectUser, bob.ID.String(), RoleEdit)
		if err != nil || !w.Changed || w.PreviousRole != "" || w.Share.Role != RoleEdit || w.Share.Subject.Name != "bob" || w.Share.GivenBy.Username != "alice" {
			t.Fatalf("set bob %+v, %v", w, err)
		}
		w, err = h.svc.SetAccess(ctxT(t), byServer, SubjectUser, strings.ToUpper(bob.ID.String()), RoleEdit)
		if err != nil || w.Changed || w.PreviousRole != RoleEdit {
			t.Fatalf("set bob again %+v, %v", w, err)
		}
		if _, err := h.svc.SetAccess(ctxT(t), byServer, SubjectGroup, team.ID.String(), RoleView); err != nil {
			t.Fatal(err)
		}
		want := []string{"user alice owner", "user bob edit", "group team view"}
		for _, target := range []AccessTarget{byLocal, byServer} {
			if a, err := h.svc.ListAccess(ctxT(t), target); err != nil || !reflect.DeepEqual(sharesText(a), want) {
				t.Fatalf("access by %+v: %v, %v", target, a, err)
			}
		}

		// Nothing is kept: a share given on the server shows at the next
		// call.
		var demo core.Project
		if err := srv.DB.Where("id = ?", serverID).First(&demo).Error; err != nil {
			t.Fatal(err)
		}
		coretest.AddUserShare(t, srv.DB, demo, carol, core.RoleView)
		if a, err := h.svc.ListAccess(ctxT(t), byLocal); err != nil || len(a.Shares) != 4 {
			t.Fatalf("after carol's share was given on the server: %+v, %v", a, err)
		}
		// Removing it twice: a missing share is no error. Each answer
		// holds the access after it.
		for i := range 2 {
			w, err := h.svc.RemoveAccess(ctxT(t), byServer, SubjectUser, carol.ID.String())
			if err != nil {
				t.Fatal(err)
			}
			if w.Changed != (i == 0) || (i == 0) != (w.PreviousRole == RoleView) || w.Access == nil || !reflect.DeepEqual(sharesText(w.Access), want) {
				t.Fatalf("remove carol, %d: %+v", i, w)
			}
		}
		if a, err := h.svc.ListAccess(ctxT(t), byLocal); err != nil || !reflect.DeepEqual(sharesText(a), want) {
			t.Fatalf("after carol's share was removed: %+v, %v", a, err)
		}

		// The last owner: alice cannot remove or lower herself.
		_, err = h.svc.RemoveAccess(ctxT(t), byLocal, SubjectUser, alice.ID.String())
		ae := accessErr(t, err, ErrLastOwner)
		if ae.Host == "" || ae.ServerProjectID != serverID {
			t.Fatalf("last owner %+v", ae)
		}
		_, err = h.svc.SetAccess(ctxT(t), byLocal, SubjectUser, alice.ID.String(), RoleView)
		accessErr(t, err, ErrLastOwner)

		// A group with Owner is an owner: then alice can leave Owner.
		if _, err := h.svc.SetAccess(ctxT(t), byLocal, SubjectGroup, team.ID.String(), RoleOwner); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.SetAccess(ctxT(t), byLocal, SubjectUser, alice.ID.String(), RoleView); err != nil {
			t.Fatal(err)
		}
		l, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		if err != nil || len(l.Projects) != 1 || !reflect.DeepEqual(l.Projects[0].Owners, []Subject{{Kind: SubjectGroup, ID: team.ID.String(), Name: "team"}}) {
			t.Fatalf("owners after team got Owner: %+v, %v", l, err)
		}
		// alice, now Can view, cannot change access: forbidden.
		_, err = h.svc.SetAccess(ctxT(t), byLocal, SubjectUser, carol.ID.String(), RoleEdit)
		accessErr(t, err, ErrAccessForbidden)
		if a, err := h.svc.ListAccess(ctxT(t), byLocal); err != nil || a.Role != RoleView || a.CanManage() {
			t.Fatalf("alice's access as Can view: %+v, %v", a, err)
		}
		// Anyone removes their own share. alice's was all that let her
		// view the project: the answer has no access list.
		if w, err := h.svc.RemoveAccess(ctxT(t), byLocal, SubjectUser, alice.ID.String()); err != nil || !w.Changed || w.PreviousRole != RoleView || w.Access != nil {
			t.Fatalf("alice removes her own: %+v, %v", w, err)
		}
		// Now alice cannot view the project: forbidden.
		_, err = h.svc.ListAccess(ctxT(t), byLocal)
		accessErr(t, err, ErrAccessForbidden)
	})
}

// The refusals that name what the server does not have, and those this
// machine gives before it asks.
func TestRealServerAccessRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, _ := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatal(err)
		}
		byLocal := AccessTarget{ProjectID: p.ID}

		// A user and a group the server does not have.
		for _, kind := range []SubjectKind{SubjectUser, SubjectGroup} {
			id := uuid.NewString()
			_, err := h.svc.SetAccess(ctxT(t), byLocal, kind, id, RoleView)
			if ae := accessErr(t, err, ErrAccessNotFound); ae.SubjectKind != kind || ae.SubjectID != id {
				t.Fatalf("%s not found: %+v", kind, ae)
			}
		}
		// A project the server does not have, and an ID that is not one.
		for _, id := range []string{uuid.NewString(), "not-an-id"} {
			_, err := h.svc.ListAccess(ctxT(t), AccessTarget{ServerProjectID: id})
			if ae := accessErr(t, err, ErrAccessNotFound); ae.SubjectKind != "" || ae.ServerProjectID != id {
				t.Fatalf("project %s not found: %+v", id, ae)
			}
		}

		// Refused here, before any request: a bad kind, subject ID or role,
		// or limit.
		_, err := h.svc.SetAccess(ctxT(t), byLocal, "team", uuid.NewString(), RoleView)
		if ae := accessErr(t, err, ErrInvalidParameter); ae.Parameter != "kind" || ae.Host != "" {
			t.Fatalf("bad kind %+v", ae)
		}
		_, err = h.svc.RemoveAccess(ctxT(t), byLocal, SubjectUser, "bob")
		if ae := accessErr(t, err, ErrInvalidParameter); ae.Parameter != "subject_id" || ae.Value != "bob" {
			t.Fatalf("bad subject %+v", ae)
		}
		_, err = h.svc.SetAccess(ctxT(t), byLocal, SubjectUser, uuid.NewString(), "admin")
		if ae := accessErr(t, err, ErrInvalidParameter); ae.Parameter != "role" {
			t.Fatalf("bad role %+v", ae)
		}
		_, err = h.svc.SearchGroups(ctxT(t), SearchRequest{Limit: pageLimit + 1})
		if ae := accessErr(t, err, ErrInvalidParameter); ae.Parameter != "limit" {
			t.Fatalf("bad limit %+v", ae)
		}
		// The server refuses a search that is too long, naming it.
		_, err = h.svc.SearchUsers(ctxT(t), SearchRequest{Search: strings.Repeat("a", 1025)})
		if ae := accessErr(t, err, ErrInvalidParameter); ae.Parameter != "search" || ae.Host == "" {
			t.Fatalf("long search %+v", ae)
		}

		// A local project that is not linked, and one that is not there.
		other, _ := h.createProject("other", "python >=3.12")
		_, err = h.svc.ListAccess(ctxT(t), AccessTarget{ProjectID: other.ID})
		mustErr(t, err, ErrNotLinked)
		_, err = h.svc.ListAccess(ctxT(t), AccessTarget{ProjectID: uuid.New()})
		mustErr(t, err, local.ErrNotFound)

		// With no connection, nothing is asked.
		if err := h.svc.Disconnect(ctxT(t)); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.ListAccess(ctxT(t), byLocal)
		mustErr(t, err, ErrNotConnected)
		_, err = h.svc.SearchUsers(ctxT(t), SearchRequest{})
		mustErr(t, err, ErrNotConnected)
	})
}
