package server

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The tests in this file run the access routes against the real reworked
// server, in-process, and the error rows that need a server that
// misbehaves against the stand-in
// (https://github.com/nebari-dev/nebi/issues/742).

// sharesOf is the shares as "kind name role" lines, in their order.
func sharesOf(a api.ServerAccess) []string {
	out := make([]string, len(a.Shares))
	for i, s := range a.Shares {
		out[i] = fmt.Sprintf("%s %s %s", s.Subject.Kind, s.Subject.Name, s.Role)
	}
	return out
}

// rowCounts is how many rows each table of the client's database holds.
func rowCounts(t *testing.T, db *gorm.DB) string {
	t.Helper()
	var tables []string
	if err := db.Raw("SELECT name FROM sqlite_master WHERE type = 'table' ORDER BY name").Scan(&tables).Error; err != nil {
		t.Fatal(err)
	}
	out := ""
	for _, name := range tables {
		var n int64
		if err := db.Table(name).Count(&n).Error; err != nil {
			t.Fatal(err)
		}
		out += fmt.Sprintf("%s %d\n", name, n)
	}
	return out
}

func putRole(h http.Handler, path, role string) *httptest.ResponseRecorder {
	return do(h, http.MethodPut, path, withBody(fmt.Sprintf(`{"role":%q}`, role)))
}

func TestAccessRoutes(t *testing.T) {
	srv := startRealServer(t)
	aliceToken, bobToken := srv.Token("alice"), srv.Token("bob")
	meet(t, srv, aliceToken)
	meet(t, srv, bobToken)
	meet(t, srv, srv.Token("carl", "team"))
	alice, bob := realUser(t, srv, "alice"), realUser(t, srv, "bob")
	var team core.Group
	if err := srv.DB.Where("name = ?", "team").First(&team).Error; err != nil {
		t.Fatal(err)
	}
	demoID := serverProject(t, srv, "demo", alice, 1)
	bobsID := serverProject(t, srv, "bobs", bob, 1)

	release := make(chan struct{})
	close(release)
	e := newServerProjectsEnv(t, blockingPixi{release: release})
	h := e.h
	random := uuid.NewString()

	// Without a connection, nothing is asked.
	e.gate.offline(func() {
		wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+demoID+"/access"), http.StatusConflict, api.CodeNotConnected)
		wantError(t, do(h, http.MethodGet, "/api/v1/projects/"+random+"/access"), http.StatusConflict, api.CodeNotConnected)
		wantError(t, do(h, http.MethodGet, "/api/v1/server/users"), http.StatusConflict, api.CodeNotConnected)
		wantError(t, do(h, http.MethodGet, "/api/v1/server/groups"), http.StatusConflict, api.CodeNotConnected)
	})

	if rec := postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":%q}`, srv.URL, aliceToken)); rec.Code != http.StatusOK {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	created := decodeResponse[api.CreatedProject](t, postJSON(h, "/api/v1/projects/import-from-server",
		fmt.Sprintf(`{"server_project_id":%q,"name":"demo"}`, demoID)), http.StatusAccepted)
	if j := waitJob(t, e, created.Job.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("import job = %+v", j)
	}
	loose := decodeResponse[api.CreatedProject](t, postJSON(h, "/api/v1/projects", createFakeProjectBody(t, "loose")), http.StatusAccepted)
	waitJob(t, e, loose.Job.ID)

	byLocal := "/api/v1/projects/" + created.Project.ID + "/access"
	byServer := "/api/v1/server/projects/" + demoID + "/access"
	stored := rowCounts(t, e.db)

	// The list, by the local project and by the server project's ID: each
	// asks the server.
	for _, path := range []string{byLocal, byServer, byLocal} {
		before := e.gate.n.Load()
		rec := do(h, http.MethodGet, path)
		noSecrets(t, rec.Body.String(), aliceToken, "alice@example.com")
		a := decodeResponse[api.ServerAccess](t, rec, http.StatusOK)
		if a.ServerProjectID != demoID || a.Role != api.ServerRoleOwner || !a.CanManage || !slices.Equal(sharesOf(a), []string{"user alice owner"}) ||
			a.Shares[0].Subject.ID != alice.ID.String() || a.Shares[0].GivenBy.Username != "alice" || a.Shares[0].GivenAt.IsZero() {
			t.Fatalf("GET %s = %+v", path, a)
		}
		if e.gate.n.Load() == before {
			t.Fatalf("GET %s did not ask the server", path)
		}
	}

	// The searches.
	users := decodeResponse[api.ServerUserList](t, do(h, http.MethodGet, "/api/v1/server/users?search=BO"), http.StatusOK)
	if len(users.Users) != 1 || users.Users[0] != (api.ServerUser{ID: bob.ID.String(), Username: "bob"}) || users.NextCursor != "" {
		t.Fatalf("users = %+v", users)
	}
	groups := decodeResponse[api.ServerGroupList](t, do(h, http.MethodGet, "/api/v1/server/groups?search=tea"), http.StatusOK)
	if len(groups.Groups) != 1 || groups.Groups[0] != (api.ServerGroup{ID: team.ID.String(), Name: "team"}) {
		t.Fatalf("groups = %+v", groups)
	}
	first := decodeResponse[api.ServerUserList](t, do(h, http.MethodGet, "/api/v1/server/users?limit=1"), http.StatusOK)
	if len(first.Users) != 1 || first.Users[0].Username != "alice" || first.NextCursor == "" {
		t.Fatalf("first page = %+v", first)
	}
	second := decodeResponse[api.ServerUserList](t, do(h, http.MethodGet, "/api/v1/server/users?limit=1&cursor="+url.QueryEscape(first.NextCursor)), http.StatusOK)
	if len(second.Users) != 1 || second.Users[0].Username != "bob" {
		t.Fatalf("second page = %+v", second)
	}
	for _, q := range []string{"limit=0", "limit=x", "limit=501"} {
		body := wantError(t, do(h, http.MethodGet, "/api/v1/server/groups?"+q), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
		if body.Details["parameter"] != "limit" {
			t.Fatalf("%s: details %+v", q, body.Details)
		}
	}
	body := wantError(t, do(h, http.MethodGet, "/api/v1/server/users?search="+strings.Repeat("a", 1025)), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
	if body.Details["parameter"] != "search" {
		t.Fatalf("long search: details %+v", body.Details)
	}

	// Give bob Can edit, then again: nothing changes. team gets Can view
	// by the server project's ID.
	bobPath := byLocal + "/user/" + bob.ID.String()
	w := decodeResponse[api.ServerAccessWrite](t, putRole(h, bobPath, "edit"), http.StatusOK)
	if !w.Changed || w.PreviousRole != nil || w.Share == nil || w.Share.Role != api.ServerRoleEdit ||
		w.Share.Subject != (api.ServerSubject{Kind: "user", ID: bob.ID.String(), Name: "bob"}) || w.Share.GivenBy.Username != "alice" {
		t.Fatalf("PUT bob = %+v", w)
	}
	// The answer holds the access after the write: GET's body.
	if w.Access == nil || !reflect.DeepEqual(*w.Access, decodeResponse[api.ServerAccess](t, do(h, http.MethodGet, byLocal), http.StatusOK)) {
		t.Fatalf("PUT bob access = %+v", w.Access)
	}
	w = decodeResponse[api.ServerAccessWrite](t, putRole(h, bobPath, "edit"), http.StatusOK)
	if w.Changed || w.PreviousRole == nil || *w.PreviousRole != api.ServerRoleEdit {
		t.Fatalf("PUT bob again = %+v", w)
	}
	teamPath := byServer + "/group/" + team.ID.String()
	decodeResponse[api.ServerAccessWrite](t, putRole(h, teamPath, "view"), http.StatusOK)
	want := []string{"user alice owner", "user bob edit", "group team view"}
	if a := decodeResponse[api.ServerAccess](t, do(h, http.MethodGet, byServer), http.StatusOK); !slices.Equal(sharesOf(a), want) {
		t.Fatalf("shares = %v", sharesOf(a))
	}

	// Refused here, before any request.
	e.gate.offline(func() {
		body := wantError(t, putRole(h, bobPath, "admin"), http.StatusBadRequest, api.CodeInvalidBody)
		if body.Details["field"] != "role" {
			t.Fatalf("bad role: details %+v", body.Details)
		}
		wantError(t, do(h, http.MethodPut, bobPath, withBody(`{"role":"edit","extra":1}`)), http.StatusBadRequest, api.CodeInvalidBody)
		body = wantError(t, putRole(h, byLocal+"/team/"+random, "view"), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
		if body.Details["parameter"] != "kind" || body.Details["value"] != "team" {
			t.Fatalf("bad kind: details %+v", body.Details)
		}
		body = wantError(t, do(h, http.MethodDelete, byLocal+"/user/bob"), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
		if body.Details["parameter"] != "subject_id" || body.Details["value"] != "bob" {
			t.Fatalf("bad subject: details %+v", body.Details)
		}
		body = wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/nope/access"), http.StatusNotFound, api.CodeNotFound)
		if body.Details["server_project_id"] != "nope" {
			t.Fatalf("bad server project ID: details %+v", body.Details)
		}
	})
	// No such local project: not_found, no details. A project with no link
	// to the connected server: not_linked.
	for _, id := range []string{random, "nope"} {
		if body := wantError(t, do(h, http.MethodGet, "/api/v1/projects/"+id+"/access"), http.StatusNotFound, api.CodeNotFound); len(body.Details) != 0 {
			t.Fatalf("local project %s: details %+v", id, body.Details)
		}
	}
	wantError(t, do(h, http.MethodGet, "/api/v1/projects/"+loose.Project.ID+"/access"), http.StatusConflict, api.CodeNotLinked)
	wantError(t, putRole(h, "/api/v1/projects/"+loose.Project.ID+"/access/user/"+bob.ID.String(), "view"), http.StatusConflict, api.CodeNotLinked)

	// The server's refusals pass through with its codes.
	body = wantError(t, putRole(h, byLocal+"/user/"+random, "view"), http.StatusNotFound, api.CodeNotFound)
	if body.Details["subject_kind"] != "user" || body.Details["subject_id"] != random {
		t.Fatalf("no such user: details %+v", body.Details)
	}
	body = wantError(t, putRole(h, byLocal+"/group/"+random, "view"), http.StatusNotFound, api.CodeNotFound)
	if body.Details["subject_kind"] != "group" {
		t.Fatalf("no such group: details %+v", body.Details)
	}
	body = wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+random+"/access"), http.StatusNotFound, api.CodeNotFound)
	if body.Details["server_project_id"] != random {
		t.Fatalf("no such server project: details %+v", body.Details)
	}
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+bobsID+"/access"), http.StatusConflict, api.CodeForbidden)
	alicePath := byLocal + "/user/" + alice.ID.String()
	wantError(t, do(h, http.MethodDelete, alicePath), http.StatusConflict, api.CodeLastOwner)
	wantError(t, putRole(h, alicePath, "view"), http.StatusConflict, api.CodeLastOwner)

	// Remove bob, twice: a missing share is no error. The answer holds
	// the access after it.
	for i := range 2 {
		w := decodeResponse[api.ServerAccessWrite](t, do(h, http.MethodDelete, strings.Replace(bobPath, byLocal, byServer, 1)), http.StatusOK)
		removed := w.PreviousRole != nil && *w.PreviousRole == api.ServerRoleEdit
		if w.Changed != (i == 0) || removed != (i == 0) || w.Share != nil || w.Access == nil || !slices.Equal(sharesOf(*w.Access), []string{"user alice owner", "group team view"}) {
			t.Fatalf("DELETE bob, %d = %+v", i, w)
		}
	}

	// team gets Owner, and alice leaves it: she can view, and cannot
	// change access.
	decodeResponse[api.ServerAccessWrite](t, putRole(h, teamPath, "owner"), http.StatusOK)
	decodeResponse[api.ServerAccessWrite](t, putRole(h, alicePath, "view"), http.StatusOK)
	a := decodeResponse[api.ServerAccess](t, do(h, http.MethodGet, byLocal), http.StatusOK)
	if a.Role != api.ServerRoleView || a.CanManage || !slices.Equal(sharesOf(a), []string{"user alice view", "group team owner"}) {
		t.Fatalf("access as Can view = %+v", a)
	}
	wantError(t, putRole(h, bobPath, "view"), http.StatusConflict, api.CodeForbidden)
	// The server project list shows team as the owner.
	l := decodeResponse[api.ServerProjectList](t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusOK)
	if len(l.Projects) != 1 || !slices.Equal(ownerNames(l.Projects[0].Owners), []string{"group:team"}) || l.Projects[0].Owners[0].ID != team.ID.String() {
		t.Fatalf("list after team got Owner: %+v", l.Projects)
	}

	// None of the access routes stored anything; the refresh replaced the
	// one row of the list.
	if after := rowCounts(t, e.db); after != stored {
		t.Fatalf("rows before the access calls:\n%s\nafter:\n%s", stored, after)
	}
}

// The rows of the error table that need a server that misbehaves: an
// error the client does not know, expired credentials and an unreachable
// server.
func TestAccessServerErrors(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindKeyring))
	if rec := postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":%q}`, si.URL(), si.idp.Token(alice))); rec.Code != http.StatusOK {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	paths := []struct{ method, path string }{
		{http.MethodGet, "/api/v1/server/projects/" + uuid.NewString() + "/access"},
		{http.MethodDelete, "/api/v1/server/projects/" + uuid.NewString() + "/access/group/" + uuid.NewString()},
		{http.MethodGet, "/api/v1/server/users?search=a"},
		{http.MethodGet, "/api/v1/server/groups"},
	}

	si.fail.Store(true)
	for _, p := range paths {
		body := wantError(t, do(h, p.method, p.path), http.StatusBadGateway, api.CodeServerError)
		if body.Details["status"] != float64(http.StatusInternalServerError) {
			t.Fatalf("%s %s: server_error details %+v", p.method, p.path, body.Details)
		}
	}
	si.fail.Store(false)

	si.refuse.Store(true)
	for _, p := range paths {
		wantError(t, do(h, p.method, p.path), http.StatusConflict, api.CodeServerAuthExpired)
	}
	si.refuse.Store(false)

	si.srv.Close()
	for _, p := range paths {
		wantError(t, do(h, p.method, p.path), http.StatusBadGateway, api.CodeServerUnreachable)
	}
}

// Each refusal of an access call maps to its status, code and details by
// its type, wrapped or not, before the server_error a refusal of the server
// would otherwise be.
func TestAccessErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	subject := uuid.NewString()
	for _, tt := range []struct {
		err     error
		status  int
		code    string
		details map[string]any
	}{
		{&sdkserver.AccessError{Err: sdkserver.ErrLastOwner, Host: "h"}, http.StatusConflict, api.CodeLastOwner, map[string]any{}},
		{&sdkserver.AccessError{Err: sdkserver.ErrAccessForbidden, Host: "h"}, http.StatusConflict, api.CodeForbidden, map[string]any{}},
		{&sdkserver.AccessError{Err: sdkserver.ErrAccessNotFound, Host: "h", ServerProjectID: "p", SubjectKind: sdkserver.SubjectGroup, SubjectID: subject},
			http.StatusNotFound, api.CodeNotFound, map[string]any{"subject_kind": "group", "subject_id": subject}},
		{&sdkserver.AccessError{Err: sdkserver.ErrAccessNotFound, Host: "h", ServerProjectID: "p"}, http.StatusNotFound, api.CodeNotFound, map[string]any{"server_project_id": "p"}},
		// The server named the parameter: its value is not repeated.
		{&sdkserver.AccessError{Err: sdkserver.ErrInvalidParameter, Host: "h", Parameter: "search"}, http.StatusUnprocessableEntity, api.CodeInvalidParameter, map[string]any{"parameter": "search"}},
		{&sdkserver.AccessError{Err: sdkserver.ErrInvalidParameter, Parameter: "kind", Value: "team"}, http.StatusUnprocessableEntity, api.CodeInvalidParameter, map[string]any{"parameter": "kind", "value": "team"}},
		{sdkserver.ErrNotLinked, http.StatusConflict, api.CodeNotLinked, map[string]any{}},
	} {
		err := fmt.Errorf("wrapped: %w", tt.err)
		status, body := m.resolve(err)
		if status != tt.status || body.Code != tt.code || fmt.Sprint(body.Details) != fmt.Sprint(tt.details) {
			t.Errorf("resolve(%v) = %d %s %v, want %d %s %v", err, status, body.Code, body.Details, tt.status, tt.code, tt.details)
		}
	}
}
