package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The access endpoints of https://github.com/nebari-dev/nebi/issues/742
// ("Sharing on the server"), over HTTP, on a dummy server
// (https://github.com/nebari-dev/nebi/issues/744): a token names its user
// and groups, so "a member of the group can then ..." is one token.

// accessServer is a dummy server with a project ada pushed, so ada owns
// it, and users and groups to share it with.
type accessServer struct {
	srv *servertest.Server
	// Tokens: ada pushed demo and owns it. ed has Can edit and vi Can
	// view, directly. gus is in the group data, which has Can edit. olga
	// is in the group ops, which has no share. st has no role. root is an
	// admin with no share.
	ada, ed, vi, gus, olga, st, root string
	callers                          map[string]core.Caller
	groups                           map[string]core.Group
	project                          core.Project
}

func startAccess(t *testing.T, d coretest.Database) *accessServer {
	t.Helper()
	srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admins"}})
	s := &accessServer{srv: srv, callers: map[string]core.Caller{}, groups: map[string]core.Group{}}
	token := func(name string, groups ...string) string {
		tok := srv.Token(name, groups...)
		s.callers[name] = mustAuthenticate(t, srv, tok)
		return tok
	}
	s.ada, s.ed, s.vi, s.gus = token("ada"), token("ed"), token("vi"), token("gus", "data")
	s.olga, s.st, s.root = token("olga", "ops"), token("st"), token("root", "admins")
	for _, name := range []string{"data", "ops", "admins"} {
		var g core.Group
		if err := srv.DB.Take(&g, "name = ?", name).Error; err != nil {
			t.Fatal(err)
		}
		s.groups[name] = g
	}
	s.project, _ = coretest.PushLine(t, srv.Core, s.callers["ada"], "demo", 1)
	coretest.AddUserShare(t, srv.DB, s.project, s.callers["ed"].User, core.RoleEdit)
	coretest.AddUserShare(t, srv.DB, s.project, s.callers["vi"].User, core.RoleView)
	coretest.AddGroupShare(t, srv.DB, s.project, s.groups["data"], core.RoleEdit)
	return s
}

// accessPath is the path of the project's access, or of one share of it.
func (s *accessServer) accessPath(kind, name string) string {
	p := "/projects/" + s.project.ID.String() + "/access"
	if kind == "" {
		return p
	}
	return p + "/" + kind + "/" + s.subjectID(kind, name)
}

// subjectID is the ID of the user or the group with the name.
func (s *accessServer) subjectID(kind, name string) string {
	if kind == "group" {
		return s.groups[name].ID.String()
	}
	return s.callers[name].User.ID.String()
}

// list reads the project's access as the token's user.
func (s *accessServer) list(t *testing.T, token string) apigen.AccessList {
	t.Helper()
	r := call(t, s.srv, http.MethodGet, s.accessPath("", ""), token)
	checkNoEmail(t, "GET access", r.body)
	var l apigen.AccessList
	decode(t, "GET access", r, &l)
	return l
}

// shares are the project's shares as "kind name role", read by the admin.
func (s *accessServer) shares(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, sh := range s.list(t, s.root).Shares {
		out = append(out, string(sh.Subject.Kind)+" "+sh.Subject.Name+" "+string(sh.Role))
	}
	return out
}

// set gives the subject the role as the token's user. The clock moves on
// a second first, so the entries of the writes are in their order.
func (s *accessServer) set(t *testing.T, token, kind, name string, role apigen.Role) result {
	t.Helper()
	s.srv.Clock.Advance(time.Second)
	return postJSON(t, s.srv, token, http.MethodPut, s.accessPath(kind, name), apigen.SetAccessRequest{Role: role})
}

// remove removes the subject's share as the token's user, after the clock
// moves on a second.
func (s *accessServer) remove(t *testing.T, token, kind, name string) result {
	t.Helper()
	s.srv.Clock.Advance(time.Second)
	return call(t, s.srv, http.MethodDelete, s.accessPath(kind, name), token)
}

// shareEntries are the project's share.* entries of the audit log, oldest
// first, as "action kind name old new".
func (s *accessServer) shareEntries(t *testing.T) []string {
	t.Helper()
	var log apigen.AuditLog
	decode(t, "audit log", call(t, s.srv, http.MethodGet, "/admin/audit-log?limit=500", s.root), &log)
	var out []string
	for _, e := range slices.Backward(log.Entries) {
		if !strings.HasPrefix(e.Action, "share.") {
			continue
		}
		if e.TargetKind != "project" || e.TargetID != s.project.ID.String() || e.TargetName != "demo" {
			t.Errorf("entry %+v is not about the project", e)
		}
		subject, _ := e.Details["subject"].(map[string]any)
		role, _ := e.Details["role"].(map[string]any)
		out = append(out, fmt.Sprintf("%s by %s: %v %v %v -> %v", e.Action, e.Actor.Username, subject["kind"], subject["name"], role["old"], role["new"]))
		if subject["id"] != s.subjectID(fmt.Sprint(subject["kind"]), fmt.Sprint(subject["name"])) {
			t.Errorf("entry %+v names the wrong subject ID", e)
		}
	}
	return out
}

// TestListAccessEndpoint checks GET /projects/{id}/access: every share,
// users first, then groups, each by name, with who gave it and when, for
// anyone who can view the project, a group's member included, with the
// caller's own role; and its refusals.
func TestListAccessEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		want := []string{"user ada owner", "user ed edit", "user vi view", "group data edit"}
		for name, role := range map[string]apigen.Role{
			"ada": apigen.RoleOwner, "ed": apigen.RoleEdit, "vi": apigen.RoleView, "gus": apigen.RoleEdit, "root": apigen.RoleOwner,
		} {
			tok := map[string]string{"ada": s.ada, "ed": s.ed, "vi": s.vi, "gus": s.gus, "root": s.root}[name]
			l := s.list(t, tok)
			var got []string
			for _, sh := range l.Shares {
				got = append(got, string(sh.Subject.Kind)+" "+sh.Subject.Name+" "+string(sh.Role))
				if sh.Subject.ID != s.subjectID(string(sh.Subject.Kind), sh.Subject.Name) {
					t.Errorf("%s: %+v has the wrong ID", name, sh)
				}
			}
			if !slices.Equal(got, want) || l.Role != role {
				t.Errorf("%s: role %s, shares %v; want %s, %v", name, l.Role, got, role, want)
			}
		}
		// The first push gave ada Owner, by herself. Times are RFC 3339 in
		// UTC.
		r := call(t, s.srv, http.MethodGet, s.accessPath("", ""), s.vi)
		var raw struct {
			Shares []struct {
				GivenBy map[string]any `json:"given_by"`
				GivenAt string         `json:"given_at"`
			} `json:"shares"`
		}
		if err := json.Unmarshal(r.body, &raw); err != nil {
			t.Fatal(err)
		}
		ada := raw.Shares[0]
		if fmt.Sprint(ada.GivenBy) != fmt.Sprint(map[string]any{"id": s.subjectID("user", "ada"), "username": "ada"}) || !strings.HasSuffix(ada.GivenAt, "Z") {
			t.Errorf("ada's share: %+v", ada)
		}
		if _, err := time.Parse(time.RFC3339Nano, ada.GivenAt); err != nil {
			t.Errorf("given_at %q: %v", ada.GivenAt, err)
		}

		for _, tc := range []struct {
			name, token, path string
			status            int
			code              apigen.ErrorCode
		}{
			{"a stranger", s.st, s.accessPath("", ""), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"a member of a group with no share", s.olga, s.accessPath("", ""), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"an unknown project", s.ada, "/projects/" + uuid.NewString() + "/access", http.StatusNotFound, apigen.ErrorCodeNotFound},
			{"an unknown project, as an admin", s.root, "/projects/" + uuid.NewString() + "/access", http.StatusNotFound, apigen.ErrorCodeNotFound},
			{"a malformed ID", s.ada, "/projects/nope/access", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter},
			{"no token", "", s.accessPath("", ""), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized},
		} {
			e := wantError(t, tc.name, call(t, s.srv, http.MethodGet, tc.path, tc.token), tc.status, tc.code)
			if tc.code == apigen.ErrorCodeNotFound && len(e.Details) != 0 {
				t.Errorf("%s: details %v, want none for a project", tc.name, e.Details)
			}
			if tc.code == apigen.ErrorCodeInvalidParameter && (e.Details["parameter"] != "id" || e.Details["value"] != "nope") {
				t.Errorf("%s: details %v", tc.name, e.Details)
			}
		}
	})
}

// TestSetAccessEndpoint checks PUT /projects/{id}/access/{kind}/{subject_id}:
// giving each role to a user and a group, Owner included, changing it, a
// write that changes nothing, the answer of each, one audit entry per
// change and none for no change; and every refusal, which writes nothing.
func TestSetAccessEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		write := func(what, token, kind, name string, role apigen.Role) apigen.AccessWriteResult {
			t.Helper()
			r := s.set(t, token, kind, name, role)
			checkNoEmail(t, what, r.body)
			var w apigen.AccessWriteResult
			decode(t, what, r, &w)
			if w.Share == nil {
				t.Fatalf("%s: no share in %s", what, r.body)
			}
			if sh := w.Share; string(sh.Subject.Kind) != kind || sh.Subject.Name != name || sh.Subject.ID != s.subjectID(kind, name) || sh.Role != role {
				t.Errorf("%s: %+v", what, w)
			}
			// The answer holds the access list after the write, the body
			// of GET for the same caller.
			if list := s.list(t, token); w.Access == nil || !reflect.DeepEqual(*w.Access, list) {
				t.Errorf("%s: access %+v, GET answers %+v", what, w.Access, list)
			}
			return w
		}
		prev := func(w apigen.AccessWriteResult) string {
			if w.PreviousRole == nil {
				return "none"
			}
			return string(*w.PreviousRole)
		}

		// Give: st gets Can view from ada, at the server's clock.
		s.srv.Clock.Advance(time.Second)
		w := write("give st view", s.ada, "user", "st", apigen.RoleView)
		if !w.Changed || w.PreviousRole != nil || w.Share.GivenBy.Username != "ada" || !w.Share.GivenAt.Equal(s.srv.Clock.Now()) {
			t.Errorf("give: %+v", w)
		}
		// The same role again changes nothing, and says who gave it and
		// when.
		s.srv.Clock.Advance(time.Second)
		again := write("give st view again", s.root, "user", "st", apigen.RoleView)
		if again.Changed || prev(again) != "view" || again.Share.GivenBy.Username != "ada" || !again.Share.GivenAt.Equal(w.Share.GivenAt) {
			t.Errorf("again: %+v", again)
		}
		// Change: the admin, with no share, raises st to Can edit.
		w = write("change st to edit", s.root, "user", "st", apigen.RoleEdit)
		if !w.Changed || prev(w) != "view" || w.Share.GivenBy.Username != "root" {
			t.Errorf("change: %+v", w)
		}
		// Each role to a group, Owner included.
		for _, role := range []apigen.Role{apigen.RoleView, apigen.RoleEdit, apigen.RoleOwner} {
			if w := write("ops "+string(role), s.ada, "group", "ops", role); !w.Changed {
				t.Errorf("ops %s: %+v", role, w)
			}
		}
		// olga, an owner through ops, gives Owner to a user.
		if w := write("olga gives ed owner", s.olga, "user", "ed", apigen.RoleOwner); !w.Changed || prev(w) != "edit" || w.Share.GivenBy.Username != "olga" {
			t.Errorf("olga: %+v", w)
		}
		wantShares := []string{"user ada owner", "user ed owner", "user st edit", "user vi view", "group data edit", "group ops owner"}
		if got := s.shares(t); !slices.Equal(got, wantShares) {
			t.Fatalf("shares %v, want %v", got, wantShares)
		}
		wantEntries := []string{
			"share.give by ada: user st <nil> -> view",
			"share.change by root: user st view -> edit",
			"share.give by ada: group ops <nil> -> view",
			"share.change by ada: group ops view -> edit",
			"share.change by ada: group ops edit -> owner",
			"share.change by olga: user ed edit -> owner",
		}
		if got := s.shareEntries(t); !slices.Equal(got, wantEntries) {
			t.Fatalf("entries\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(wantEntries, "\n"))
		}

		// The refusals change nothing.
		unknownUser := s.accessPath("", "") + "/user/" + uuid.NewString()
		unknownGroup := s.accessPath("", "") + "/group/" + uuid.NewString()
		otherProject := "/projects/" + uuid.NewString() + "/access/user/" + s.subjectID("user", "st")
		body := func(role string) string { return `{"role":"` + role + `"}` }
		for _, tc := range []struct {
			name, token, path, body string
			status                  int
			code                    apigen.ErrorCode
			details                 map[string]any
		}{
			{"Can edit gives", s.st, s.accessPath("user", "vi"), body("edit"), http.StatusForbidden, apigen.ErrorCodeForbidden, nil},
			{"Can edit raises itself", s.st, s.accessPath("user", "st"), body("owner"), http.StatusForbidden, apigen.ErrorCodeForbidden, nil},
			{"Can edit through a group gives", s.gus, s.accessPath("user", "vi"), body("edit"), http.StatusForbidden, apigen.ErrorCodeForbidden, nil},
			{"Can view gives", s.vi, s.accessPath("user", "olga"), body("view"), http.StatusForbidden, apigen.ErrorCodeForbidden, nil},
			{"Can view lowers an owner", s.vi, s.accessPath("user", "ada"), body("view"), http.StatusForbidden, apigen.ErrorCodeForbidden, nil},
			{"no role", s.callersToken(t, "nobody"), s.accessPath("user", "vi"), body("edit"), http.StatusForbidden, apigen.ErrorCodeForbidden, nil},
			{"an unknown project", s.root, otherProject, body("view"), http.StatusNotFound, apigen.ErrorCodeNotFound, map[string]any{}},
			{"an unknown user", s.ada, unknownUser, body("view"), http.StatusNotFound, apigen.ErrorCodeNotFound,
				map[string]any{"subject_kind": "user", "subject_id": unknownUser[strings.LastIndexByte(unknownUser, '/')+1:]}},
			{"an unknown group", s.ada, unknownGroup, body("view"), http.StatusNotFound, apigen.ErrorCodeNotFound,
				map[string]any{"subject_kind": "group", "subject_id": unknownGroup[strings.LastIndexByte(unknownGroup, '/')+1:]}},
			{"a bad kind", s.ada, s.accessPath("", "") + "/team/" + s.subjectID("user", "st"), body("view"), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter,
				map[string]any{"parameter": "kind", "value": "team"}},
			{"a malformed subject ID", s.ada, s.accessPath("", "") + "/user/st", body("view"), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter,
				map[string]any{"parameter": "subject_id", "value": "st"}},
			{"a malformed project ID", s.ada, "/projects/x/access/user/" + s.subjectID("user", "st"), body("view"), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter,
				map[string]any{"parameter": "id", "value": "x"}},
			{"a bad role", s.ada, s.accessPath("user", "st"), body("editor"), http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "role"}},
			{"no role in the body", s.ada, s.accessPath("user", "st"), `{}`, http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "role"}},
			{"not JSON", s.ada, s.accessPath("user", "st"), `role=view`, http.StatusBadRequest, apigen.ErrorCodeInvalidBody, nil},
			{"no token", "", s.accessPath("user", "st"), body("view"), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, nil},
		} {
			r := sendJSON(t, s.srv, tc.token, http.MethodPut, tc.path, strings.NewReader(tc.body))
			e := wantError(t, tc.name, r, tc.status, tc.code)
			if tc.details != nil && fmt.Sprint(e.Details) != fmt.Sprint(tc.details) {
				t.Errorf("%s: details %v, want %v", tc.name, e.Details, tc.details)
			}
		}
		if got := s.shares(t); !slices.Equal(got, wantShares) {
			t.Errorf("the refusals changed the shares: %v", got)
		}
		if got := s.shareEntries(t); !slices.Equal(got, wantEntries) {
			t.Errorf("the refusals wrote entries: %v", got)
		}
	})
}

// callersToken signs in a new user with no role and returns its token.
func (s *accessServer) callersToken(t *testing.T, name string) string {
	t.Helper()
	tok := s.srv.Token(name)
	s.callers[name] = mustAuthenticate(t, s.srv, tok)
	return tok
}

// TestRemoveAccessEndpoint checks DELETE
// /projects/{id}/access/{kind}/{subject_id}: an owner or an admin removes
// any share, anyone else only their own; a share that is not there
// changes nothing and writes nothing; the answer holds the access list
// after the write, or none when the caller removed the share that let
// them view the project; the last owner stays, for an admin too; and the
// refusals.
func TestRemoveAccessEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		// removed checks the answer: changed, the role removed ("" for
		// none), and the access list after, which is GET's for the caller
		// when they can still view the project.
		removed := func(what, token string, r result, previous string, canView bool) {
			t.Helper()
			var w apigen.AccessWriteResult
			decode(t, what, r, &w)
			if got := string(ptrOr(w.PreviousRole)); w.Changed != (previous != "") || got != previous || w.Share != nil {
				t.Errorf("%s: %s", what, r.body)
			}
			if !canView {
				if w.Access != nil || bytes.Contains(r.body, []byte(`"access"`)) {
					t.Errorf("%s: the caller cannot view the project, and has access %s", what, r.body)
				}
				return
			}
			if list := s.list(t, token); w.Access == nil || !reflect.DeepEqual(*w.Access, list) {
				t.Errorf("%s: access %+v, GET answers %+v", what, w.Access, list)
			}
		}
		for _, tc := range []struct {
			name, token, kind, subject string
			status                     int
			code                       apigen.ErrorCode
		}{
			{"Can view removes another user", s.vi, "user", "ed", http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"Can view removes a group", s.vi, "group", "data", http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"Can edit removes an owner", s.ed, "user", "ada", http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"Can edit through a group removes its group", s.gus, "group", "data", http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"no role removes their own nothing", s.st, "user", "st", http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"the last owner removes herself", s.ada, "user", "ada", http.StatusConflict, apigen.ErrorCodeLastOwner},
			{"an admin removes the last owner", s.root, "user", "ada", http.StatusConflict, apigen.ErrorCodeLastOwner},
			{"no token", "", "user", "vi", http.StatusUnauthorized, apigen.ErrorCodeUnauthorized},
		} {
			wantError(t, tc.name, s.remove(t, tc.token, tc.kind, tc.subject), tc.status, tc.code)
		}
		for _, tc := range []struct {
			name, path string
			status     int
			code       apigen.ErrorCode
			param      string
		}{
			{"an unknown project", "/projects/" + uuid.NewString() + "/access/user/" + s.subjectID("user", "vi"), http.StatusNotFound, apigen.ErrorCodeNotFound, ""},
			{"a bad kind", s.accessPath("", "") + "/people/" + s.subjectID("user", "vi"), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, "kind"},
			{"a malformed subject ID", s.accessPath("", "") + "/user/vi", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, "subject_id"},
			{"a malformed project ID", "/projects/1/access/user/" + s.subjectID("user", "vi"), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, "id"},
		} {
			e := wantError(t, tc.name, call(t, s.srv, http.MethodDelete, tc.path, s.ada), tc.status, tc.code)
			if tc.param != "" && e.Details["parameter"] != tc.param {
				t.Errorf("%s: details %v", tc.name, e.Details)
			}
		}
		if got, want := s.shares(t), []string{"user ada owner", "user ed edit", "user vi view", "group data edit"}; !slices.Equal(got, want) {
			t.Fatalf("the refusals changed the shares: %v", got)
		}
		if got := s.shareEntries(t); len(got) != 0 {
			t.Fatalf("the refusals wrote entries: %v", got)
		}

		// Anyone removes their own share: Can view and Can edit.
		// Their share was all that let them view the project, so the
		// answer has no access list, and is no 403.
		removed("vi removes her own", s.vi, s.remove(t, s.vi, "user", "vi"), "view", false)
		removed("ed removes his own", s.ed, s.remove(t, s.ed, "user", "ed"), "edit", false)
		// An owner removes a group's; a share that is not there changes
		// nothing.
		removed("ada removes data", s.ada, s.remove(t, s.ada, "group", "data"), "edit", true)
		removed("ada removes ops, which has none", s.ada, s.remove(t, s.ada, "group", "ops"), "", true)
		removed("ada removes st, who has none", s.ada, s.remove(t, s.ada, "user", "st"), "", true)
		// The admin removes an owner who is not the last.
		if r := s.set(t, s.ada, "user", "olga", apigen.RoleOwner); r.status != http.StatusOK {
			t.Fatalf("give olga owner: %d %s", r.status, r.body)
		}
		// An admin views every project.
		removed("root removes ada", s.root, s.remove(t, s.root, "user", "ada"), "owner", true)
		if got, want := s.shares(t), []string{"user olga owner"}; !slices.Equal(got, want) {
			t.Errorf("shares %v, want %v", got, want)
		}
		want := []string{
			"share.remove by vi: user vi view -> <nil>",
			"share.remove by ed: user ed edit -> <nil>",
			"share.remove by ada: group data edit -> <nil>",
			"share.give by ada: user olga <nil> -> owner",
			"share.remove by root: user ada owner -> <nil>",
		}
		if got := s.shareEntries(t); !slices.Equal(got, want) {
			t.Errorf("entries\n%v\nwant\n%v", strings.Join(got, "\n"), strings.Join(want, "\n"))
		}
		// The versions ada pushed stay, with her name.
		var p apigen.Project
		decode(t, "the project", call(t, s.srv, http.MethodGet, "/projects/"+s.project.ID.String(), s.olga), &p)
		if p.LatestVersion.PushedBy.Username != "ada" || p.VersionCount != 1 {
			t.Errorf("the project after: %+v", p)
		}
	})
}

// TestAccessTakesEffectAtTheNextRequest checks acceptance criterion
// "Effect": a share given, removed or lowered changes what the user may do
// at their next request, with the same token, no restart and no wait. The
// server's token cache keeps the token, so its claims are not applied
// again: the role is read from the shares at every request.
func TestAccessTakesEffectAtTheNextRequest(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		project := "/projects/" + s.project.ID.String()
		read := func(token string) int { return call(t, s.srv, http.MethodGet, project, token).status }
		push := func(token string) int {
			return postJSON(t, s.srv, token, http.MethodPost, project+"/versions", pushRequest(coretest.VersionOn(nil, 7))).status
		}
		for name, tok := range map[string]string{"vi": s.vi, "ed": s.ed, "gus": s.gus} {
			if st := read(tok); st != http.StatusOK {
				t.Fatalf("%s reads: %d", name, st)
			}
		}
		if st := read(s.st); st != http.StatusForbidden {
			t.Fatalf("st reads: %d", st)
		}
		applied := s.srv.API.AppliedClaims()

		// Removed: vi directly, gus through his group.
		for _, sub := range [][2]string{{"user", "vi"}, {"group", "data"}} {
			if r := s.remove(t, s.ada, sub[0], sub[1]); r.status != http.StatusOK {
				t.Fatalf("remove %v: %d %s", sub, r.status, r.body)
			}
		}
		wantError(t, "vi after her share went", call(t, s.srv, http.MethodGet, project, s.vi), http.StatusForbidden, apigen.ErrorCodeForbidden)
		wantError(t, "gus after his group's share went", call(t, s.srv, http.MethodGet, project, s.gus), http.StatusForbidden, apigen.ErrorCodeForbidden)
		// Lowered: ed can no longer push.
		if r := s.set(t, s.ada, "user", "ed", apigen.RoleView); r.status != http.StatusOK {
			t.Fatalf("lower ed: %d %s", r.status, r.body)
		}
		if st := push(s.ed); st != http.StatusForbidden {
			t.Errorf("ed pushes after he was lowered: %d", st)
		}
		// Given: st reads at once.
		if r := s.set(t, s.ada, "user", "st", apigen.RoleView); r.status != http.StatusOK {
			t.Fatalf("give st: %d %s", r.status, r.body)
		}
		if st := read(s.st); st != http.StatusOK {
			t.Errorf("st reads after he was given view: %d", st)
		}
		// No token was applied again: the cache answered who each caller
		// is, and the role came from the shares.
		if got := s.srv.API.AppliedClaims(); got != applied {
			t.Errorf("the server applied %d tokens again", got-applied)
		}
	})
}

// TestGroupOwnerEndpoint checks acceptance criterion "Groups": a member of
// a group with Owner does what an owner does, a project whose only owner
// is a group passes the last-owner check, and owners names the group.
func TestGroupOwnerEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		ok := func(what string, r result) {
			t.Helper()
			if r.status >= http.StatusBadRequest {
				t.Fatalf("%s: %d %s", what, r.status, r.body)
			}
		}
		ok("ada gives ops owner", s.set(t, s.ada, "group", "ops", apigen.RoleOwner))
		ok("ada leaves", s.remove(t, s.ada, "user", "ada"))

		var p apigen.Project
		decode(t, "the project", call(t, s.srv, http.MethodGet, "/projects/"+s.project.ID.String(), s.olga), &p)
		if p.Role != apigen.RoleOwner || len(p.Owners) != 1 || p.Owners[0] != (apigen.Subject{Kind: apigen.SubjectKindGroup, ID: s.subjectID("group", "ops"), Name: "ops"}) {
			t.Fatalf("owned by ops alone: %+v", p)
		}
		listed := listProjects(t, s.srv, s.vi, 10)
		if len(listed) != 1 || len(listed[0].Owners) != 1 || listed[0].Owners[0].Kind != apigen.SubjectKindGroup || listed[0].Owners[0].Name != "ops" {
			t.Errorf("vi lists %+v", listed)
		}

		// The last owner is the group: it can neither go nor be lowered.
		wantError(t, "olga removes ops", s.remove(t, s.olga, "group", "ops"), http.StatusConflict, apigen.ErrorCodeLastOwner)
		wantError(t, "olga lowers ops", s.set(t, s.olga, "group", "ops", apigen.RoleEdit), http.StatusConflict, apigen.ErrorCodeLastOwner)
		wantError(t, "root removes ops", s.remove(t, s.root, "group", "ops"), http.StatusConflict, apigen.ErrorCodeLastOwner)

		// olga, a member, does what an owner does: change access, and,
		// with another owner, lower her group, then (as Can edit) she can
		// no longer.
		ok("olga gives vi owner", s.set(t, s.olga, "user", "vi", apigen.RoleOwner))
		ok("olga lowers ops", s.set(t, s.olga, "group", "ops", apigen.RoleEdit))
		wantError(t, "olga, Can edit now, gives", s.set(t, s.olga, "user", "st", apigen.RoleView), http.StatusForbidden, apigen.ErrorCodeForbidden)
		ok("vi gives ops owner again", s.set(t, s.vi, "group", "ops", apigen.RoleOwner))
		decode(t, "the project", call(t, s.srv, http.MethodGet, "/projects/"+s.project.ID.String(), s.olga), &p)
		var owners []string
		for _, o := range p.Owners {
			owners = append(owners, string(o.Kind)+" "+o.Name)
		}
		if !slices.Equal(owners, []string{"user vi", "group ops"}) {
			t.Errorf("owners %v, want users first, then groups", owners)
		}
		// And delete the project.
		if r := call(t, s.srv, http.MethodDelete, "/projects/"+s.project.ID.String(), s.olga); r.status != http.StatusNoContent {
			t.Errorf("olga deletes: %d %s", r.status, r.body)
		}
	})
}

// TestLastOwnerAtTheSameMoment checks acceptance criterion "Last owner"
// over HTTP: two owners who leave, or lower themselves, at the same moment
// never leave the project without an owner. One is accepted and the other
// is refused last_owner.
func TestLastOwnerAtTheSameMoment(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		for round := range 8 {
			// ada and the group ops (olga) own the project.
			for _, give := range [][2]string{{"user", "ada"}, {"group", "ops"}} {
				if r := s.set(t, s.root, give[0], give[1], apigen.RoleOwner); r.status != http.StatusOK {
					t.Fatalf("round %d: give %v: %d %s", round, give, r.status, r.body)
				}
			}
			var wg sync.WaitGroup
			results := make([]result, 2)
			start := make(chan struct{})
			do := []func() result{
				func() result {
					if round%2 == 0 {
						return s.remove(t, s.ada, "user", "ada")
					}
					return s.set(t, s.ada, "user", "ada", apigen.RoleEdit)
				},
				func() result {
					if round%2 == 0 {
						return s.remove(t, s.olga, "group", "ops")
					}
					return s.set(t, s.olga, "group", "ops", apigen.RoleView)
				},
			}
			for i := range do {
				wg.Go(func() {
					<-start
					results[i] = do[i]()
				})
			}
			close(start)
			wg.Wait()
			var accepted, refused int
			for _, r := range results {
				switch {
				case r.status < http.StatusBadRequest:
					accepted++
				case r.status == http.StatusConflict:
					errorOf(t, "the other", r)
					refused++
				default:
					t.Fatalf("round %d: %d %s", round, r.status, r.body)
				}
			}
			if accepted != 1 || refused != 1 {
				t.Fatalf("round %d: %d accepted, %d refused", round, accepted, refused)
			}
			if n := countRows(t, s.srv, &core.ProjectShare{}, "project_id = ? AND role = ?", s.project.ID, core.RoleOwner); n != 1 {
				t.Fatalf("round %d: %d owners", round, n)
			}
		}
	})
}

// TestSearchEndpoints checks GET /users and GET /groups: any signed-in
// user searches, by name, ignoring case; the pages; a search with no
// match; and the refusals.
func TestSearchEndpoints(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		s.callersToken(t, "adam")
		s.callersToken(t, "brad")
		users := func(query string, limit int) []string {
			t.Helper()
			var out []string
			cursor := ""
			for {
				path := fmt.Sprintf("/users?limit=%d&search=%s", limit, query)
				if cursor != "" {
					path += "&cursor=" + cursor
				}
				r := call(t, s.srv, http.MethodGet, path, s.st)
				checkNoEmail(t, path, r.body)
				var page apigen.UserList
				decode(t, path, r, &page)
				if page.Users == nil || len(page.Users) > limit {
					t.Fatalf("%s: %s", path, r.body)
				}
				for _, u := range page.Users {
					if u.ID != s.subjectID("user", u.Username) {
						t.Errorf("%s: %+v has the wrong ID", path, u)
					}
					out = append(out, u.Username)
				}
				if page.NextCursor == "" {
					return out
				}
				cursor = page.NextCursor
			}
		}
		groups := func(query string, limit int) []string {
			t.Helper()
			var out []string
			cursor := ""
			for {
				path := fmt.Sprintf("/groups?limit=%d&search=%s", limit, query)
				if cursor != "" {
					path += "&cursor=" + cursor
				}
				var page apigen.GroupList
				decode(t, path, call(t, s.srv, http.MethodGet, path, s.st), &page)
				if page.Groups == nil || len(page.Groups) > limit {
					t.Fatalf("%s: %+v", path, page)
				}
				for _, g := range page.Groups {
					if g.ID != s.subjectID("group", g.Name) {
						t.Errorf("%s: %+v has the wrong ID", path, g)
					}
					out = append(out, g.Name)
				}
				if page.NextCursor == "" {
					return out
				}
				cursor = page.NextCursor
			}
		}
		// The search ignores case: AD finds ada, adam and brad.
		all := []string{"ada", "adam", "brad", "ed", "gus", "olga", "root", "st", "vi"}
		for _, limit := range []int{1, 2, 500} {
			if got := users("", limit); !slices.Equal(got, all) {
				t.Errorf("every user, limit %d: %v", limit, got)
			}
		}
		if got := users("AD", 1); !slices.Equal(got, []string{"ada", "adam", "brad"}) {
			t.Errorf("AD: %v", got)
		}
		if got := groups("", 1); !slices.Equal(got, []string{"admins", "data", "ops"}) {
			t.Errorf("every group: %v", got)
		}
		if got := groups("A", 2); !slices.Equal(got, []string{"admins", "data"}) {
			t.Errorf("A: %v", got)
		}
		// No match is an empty page, and a wildcard of SQL matches itself.
		for _, path := range []string{"/users?search=zz", "/groups?search=zz", "/users?search=%25", "/groups?search=_"} {
			r := call(t, s.srv, http.MethodGet, path, s.st)
			if r.status != http.StatusOK || !strings.Contains(string(r.body), `[]`) || !strings.Contains(string(r.body), `"next_cursor":""`) {
				t.Errorf("%s: %d %s", path, r.status, r.body)
			}
		}
		long := strings.Repeat("a", 1025)
		for _, base := range []string{"/users", "/groups"} {
			for q, param := range map[string]string{
				"limit=0": "limit", "limit=501": "limit", "limit=x": "limit", "cursor=nope": "cursor", "search=" + long: "search",
			} {
				e := wantError(t, base+"?"+q, call(t, s.srv, http.MethodGet, base+"?"+q, s.st), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
				if e.Details["parameter"] != param {
					t.Errorf("%s?%s: details %v", base, q, e.Details)
				}
			}
			wantError(t, base+" with no token", call(t, s.srv, http.MethodGet, base, ""), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
		}
		// A cursor of one list is not one of the other.
		var page apigen.UserList
		decode(t, "users", call(t, s.srv, http.MethodGet, "/users?limit=1", s.st), &page)
		wantError(t, "a users cursor for groups", call(t, s.srv, http.MethodGet, "/groups?cursor="+page.NextCursor, s.st),
			http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
	})
}

// TestAccessThroughTheClient lists, gives, changes and removes access and
// searches with the client the SDK uses, generated from the same spec.
func TestAccessThroughTheClient(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startAccess(t, d)
		ctx := context.Background()
		client := func(token string) *serverapi.ClientWithResponses {
			c, err := serverapi.NewClientWithResponses(s.srv.BaseURL, serverapi.WithHTTPClient(s.srv.Client()),
				serverapi.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
					req.Header.Set("Authorization", "Bearer "+token)
					return nil
				}))
			if err != nil {
				t.Fatal(err)
			}
			return c
		}
		ada, id := client(s.ada), s.project.ID.String()

		found, err := ada.SearchUsersWithResponse(ctx, &serverapi.SearchUsersParams{Search: new("st")})
		if err != nil || found.JSON200 == nil || len(found.JSON200.Users) != 1 {
			t.Fatalf("search st: %v, %d %s", err, found.StatusCode(), found.Body)
		}
		st := found.JSON200.Users[0]
		set, err := ada.SetAccessWithResponse(ctx, id, serverapi.SubjectKindUser, st.ID, serverapi.SetAccessRequest{Role: serverapi.RoleEdit})
		if err != nil || set.JSON200 == nil || !set.JSON200.Changed || set.JSON200.Share == nil || set.JSON200.Share.Subject.Name != "st" || set.JSON200.Access == nil {
			t.Fatalf("give st edit: %v, %d %s", err, set.StatusCode(), set.Body)
		}
		groups, err := ada.SearchGroupsWithResponse(ctx, &serverapi.SearchGroupsParams{Search: new("ops")})
		if err != nil || groups.JSON200 == nil || len(groups.JSON200.Groups) != 1 {
			t.Fatalf("search ops: %v, %d %s", err, groups.StatusCode(), groups.Body)
		}
		if r, err := ada.SetAccessWithResponse(ctx, id, serverapi.SubjectKindGroup, groups.JSON200.Groups[0].ID, serverapi.SetAccessRequest{Role: serverapi.RoleOwner}); err != nil || r.JSON200 == nil {
			t.Fatalf("give ops owner: %v, %d %s", err, r.StatusCode(), r.Body)
		}
		list, err := client(s.st).ListAccessWithResponse(ctx, id)
		if err != nil || list.JSON200 == nil || list.JSON200.Role != serverapi.RoleEdit || len(list.JSON200.Shares) != 6 {
			t.Fatalf("st lists: %v, %d %s", err, list.StatusCode(), list.Body)
		}
		denied, err := client(s.st).SetAccessWithResponse(ctx, id, serverapi.SubjectKindUser, s.subjectID("user", "vi"), serverapi.SetAccessRequest{Role: serverapi.RoleOwner})
		if err != nil || denied.JSON403 == nil || denied.JSON403.Error.Code != serverapi.ErrorCodeForbidden {
			t.Fatalf("st gives: %v, %d %s", err, denied.StatusCode(), denied.Body)
		}
		if r, err := ada.RemoveAccessWithResponse(ctx, id, serverapi.SubjectKindGroup, groups.JSON200.Groups[0].ID); err != nil || r.StatusCode() != http.StatusOK || r.JSON200 == nil || r.JSON200.Access == nil {
			t.Fatalf("remove ops: %v", err)
		}
		last, err := ada.RemoveAccessWithResponse(ctx, id, serverapi.SubjectKindUser, s.subjectID("user", "ada"))
		if err != nil || last.JSON409 == nil || last.JSON409.Error.Code != serverapi.ErrorCodeLastOwner {
			t.Fatalf("ada leaves: %v, %d %s", err, last.StatusCode(), last.Body)
		}
		missing, err := ada.SetAccessWithResponse(ctx, id, serverapi.SubjectKindUser, uuid.NewString(), serverapi.SetAccessRequest{Role: serverapi.RoleView})
		if err != nil || missing.JSON404 == nil || missing.JSON404.Error.Details["subject_kind"] != "user" {
			t.Fatalf("an unknown user: %v, %d %s", err, missing.StatusCode(), missing.Body)
		}
	})
}

// ptrOr is *p, or the zero value when p is nil.
func ptrOr[T any](p *T) T {
	var zero T
	if p == nil {
		return zero
	}
	return *p
}
