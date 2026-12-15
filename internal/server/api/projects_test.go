package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// projectServer is a server with three projects and users with each kind
// of role on them, signed in with tokens.
type projectServer struct {
	srv *servertest.Server
	// Tokens: alice owns alpha (3 versions) and beta (1); bob owns gamma
	// (2) and was given Owner on alpha; viewer can view alpha; editor can
	// edit alpha; carol, in the group data, can edit beta and gamma
	// through it, and was given Can view on gamma directly; stranger has no
	// role; root is an admin.
	alice, bob, viewer, editor, carol, stranger, root string
	callers                                           map[string]core.Caller
	alpha, beta, gamma                                core.Project
	lines                                             map[string][]core.VersionSummary
}

func startProjects(t *testing.T, d coretest.Database) *projectServer {
	t.Helper()
	srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
	s := &projectServer{srv: srv, callers: map[string]core.Caller{}, lines: map[string][]core.VersionSummary{}}
	token := func(name string, groups ...string) string {
		tok := srv.Token(name, groups...)
		s.callers[name] = mustAuthenticate(t, srv, tok)
		return tok
	}
	s.alice, s.bob, s.viewer, s.editor = token("alice"), token("bob"), token("viewer"), token("editor")
	s.carol, s.stranger, s.root = token("carol", "data"), token("stranger"), token("root", "admins")
	push := func(owner, name string, n int) core.Project {
		p, line := coretest.PushLine(t, srv.Core, s.callers[owner], name, n)
		s.lines[name] = line
		return p
	}
	s.alpha, s.beta, s.gamma = push("alice", "alpha", 3), push("alice", "beta", 1), push("bob", "gamma", 2)
	var data core.Group
	if err := srv.DB.Take(&data, "name = ?", "data").Error; err != nil {
		t.Fatal(err)
	}
	coretest.AddUserShare(t, srv.DB, s.alpha, s.callers["bob"].User, core.RoleOwner)
	coretest.AddUserShare(t, srv.DB, s.alpha, s.callers["viewer"].User, core.RoleView)
	coretest.AddUserShare(t, srv.DB, s.alpha, s.callers["editor"].User, core.RoleEdit)
	coretest.AddGroupShare(t, srv.DB, s.beta, data, core.RoleEdit)
	coretest.AddGroupShare(t, srv.DB, s.gamma, data, core.RoleEdit)
	coretest.AddUserShare(t, srv.DB, s.gamma, s.callers["carol"].User, core.RoleView)
	return s
}

// checkProject checks a project of a response against the rows.
func (s *projectServer) checkProject(t *testing.T, what string, p apigen.Project, role apigen.Role, owners ...string) {
	t.Helper()
	line := s.lines[p.Name]
	if len(line) == 0 {
		t.Fatalf("%s: unknown project %q", what, p.Name)
	}
	latest := line[len(line)-1]
	var row core.Project
	if err := s.srv.DB.Take(&row, "name = ?", p.Name).Error; err != nil {
		t.Fatal(err)
	}
	var gotOwners []string
	for _, o := range p.Owners {
		gotOwners = append(gotOwners, o.Name)
		if o.Kind != apigen.SubjectKindUser || o.ID != s.callers[o.Name].User.ID.String() {
			t.Errorf("%s: %s: owner %+v has the wrong kind or ID", what, p.Name, o)
		}
	}
	if p.ID != row.ID.String() || p.Role != role || !slices.Equal(gotOwners, owners) || p.VersionCount != len(line) ||
		!p.CreatedAt.Equal(row.CreatedAt) || p.LatestVersion.ID != latest.ID || p.LatestVersion.Description != latest.Description ||
		p.LatestVersion.PushedBy.Username != latest.PushedBy.Username || p.LatestVersion.PushedBy.ID != latest.PushedBy.ID.String() ||
		!p.LatestVersion.PushedAt.Equal(latest.PushedAt) {
		t.Errorf("%s: %+v, want role %s, owners %v, %d versions, latest %s", what, p, role, owners, len(line), latest.ID)
	}
}

// checkNoEmail fails when a response body holds an email.
func checkNoEmail(t *testing.T, what string, body []byte) {
	t.Helper()
	if strings.Contains(string(body), "@example.com") || strings.Contains(string(body), "email") {
		t.Errorf("%s: the body holds an email: %s", what, body)
	}
}

// listProjects reads every page of GET /projects with the limit.
func listProjects(t *testing.T, srv *servertest.Server, token string, limit int) []apigen.Project {
	t.Helper()
	var all []apigen.Project
	cursor := ""
	for i := 0; ; i++ {
		path := fmt.Sprintf("/projects?limit=%d", limit)
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		r := call(t, srv, http.MethodGet, path, token)
		checkNoEmail(t, path, r.body)
		var page apigen.ProjectList
		decode(t, path, r, &page)
		if page.Projects == nil || len(page.Projects) > limit {
			t.Fatalf("page %d: %s", i, r.body)
		}
		all = append(all, page.Projects...)
		if page.NextCursor == "" {
			return all
		}
		cursor = page.NextCursor
	}
}

func projectNames(ps []apigen.Project) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Name
	}
	return out
}

// TestListProjectsEndpoint checks GET /projects: each caller gets the
// projects they hold a role on, directly or through a group, with their
// highest role, and an admin every project as owner; each entry has the
// fields of the spec and no email.
func TestListProjectsEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startProjects(t, d)
		alphaOwners := []string{"alice", "bob"}
		type want struct {
			role   apigen.Role
			owners []string
		}
		for _, tc := range []struct {
			name, token string
			want        map[string]want
		}{
			{"alice", s.alice, map[string]want{"alpha": {apigen.RoleOwner, alphaOwners}, "beta": {apigen.RoleOwner, []string{"alice"}}}},
			{"bob", s.bob, map[string]want{"alpha": {apigen.RoleOwner, alphaOwners}, "gamma": {apigen.RoleOwner, []string{"bob"}}}},
			{"viewer", s.viewer, map[string]want{"alpha": {apigen.RoleView, alphaOwners}}},
			{"editor", s.editor, map[string]want{"alpha": {apigen.RoleEdit, alphaOwners}}},
			{"carol", s.carol, map[string]want{"beta": {apigen.RoleEdit, []string{"alice"}}, "gamma": {apigen.RoleEdit, []string{"bob"}}}},
			{"stranger", s.stranger, map[string]want{}},
			{"root", s.root, map[string]want{
				"alpha": {apigen.RoleOwner, alphaOwners}, "beta": {apigen.RoleOwner, []string{"alice"}}, "gamma": {apigen.RoleOwner, []string{"bob"}},
			}},
		} {
			got := listProjects(t, s.srv, tc.token, 2)
			var names []string
			for n := range tc.want {
				names = append(names, n)
			}
			slices.Sort(names)
			if !slices.Equal(projectNames(got), names) {
				t.Errorf("%s lists %v, want %v", tc.name, projectNames(got), names)
				continue
			}
			for _, p := range got {
				s.checkProject(t, tc.name, p, tc.want[p.Name].role, tc.want[p.Name].owners...)
			}
		}

		// Times are RFC 3339 in UTC, and an empty list is [].
		r := call(t, s.srv, http.MethodGet, "/projects", s.root)
		var raw struct {
			Projects []struct {
				CreatedAt     string `json:"created_at"`
				LatestVersion struct {
					PushedAt string `json:"pushed_at"`
				} `json:"latest_version"`
			} `json:"projects"`
		}
		if err := json.Unmarshal(r.body, &raw); err != nil {
			t.Fatal(err)
		}
		for _, p := range raw.Projects {
			for _, ts := range []string{p.CreatedAt, p.LatestVersion.PushedAt} {
				if _, err := time.Parse(time.RFC3339Nano, ts); err != nil || !strings.HasSuffix(ts, "Z") {
					t.Errorf("time %q is not RFC 3339 in UTC", ts)
				}
			}
		}
		if r := call(t, s.srv, http.MethodGet, "/projects", s.stranger); string(r.body) != `{"next_cursor":"","projects":[]}`+"\n" && string(r.body) != `{"next_cursor":"","projects":[]}` {
			t.Errorf("an empty list: %s", r.body)
		}

		wantError(t, "no token", call(t, s.srv, http.MethodGet, "/projects", ""), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
	})
}

// TestListProjectsEndpointPaging checks the paging rule on GET /projects:
// the limit, the cursor, the order by name, the refused parameters, and a
// project deleted between two pages.
func TestListProjectsEndpointPaging(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		token := srv.Token("ada")
		ada := mustAuthenticate(t, srv, token)
		names := []string{"p1", "p-2", "p10", "q", "p", "p-1", "a9", "pa"}
		byName := map[string]core.Project{}
		for _, n := range names {
			byName[n], _ = coretest.PushLine(t, srv.Core, ada, n, 1)
		}
		slices.Sort(names)
		for _, limit := range []int{1, 3, 500} {
			if got := projectNames(listProjects(t, srv, token, limit)); !slices.Equal(got, names) {
				t.Errorf("limit %d: %v, want %v", limit, got, names)
			}
		}
		var page apigen.ProjectList
		decode(t, "no limit", call(t, srv, http.MethodGet, "/projects", token), &page)
		if len(page.Projects) != len(names) || page.NextCursor != "" {
			t.Errorf("no limit: %d projects, next %q", len(page.Projects), page.NextCursor)
		}

		// A project deleted between two pages is left out, and the read
		// goes on after the cursor.
		decode(t, "page 1", call(t, srv, http.MethodGet, "/projects?limit=3", token), &page)
		if r := call(t, srv, http.MethodDelete, "/projects/"+byName[names[3]].ID.String(), token); r.status != http.StatusNoContent {
			t.Fatalf("delete: %d %s", r.status, r.body)
		}
		decode(t, "page 2", call(t, srv, http.MethodGet, "/projects?limit=3&cursor="+page.NextCursor, token), &page)
		if got, want := projectNames(page.Projects), names[4:7]; !slices.Equal(got, want) {
			t.Errorf("after the delete: %v, want %v", got, want)
		}

		for q, param := range map[string]string{
			"limit=0": "limit", "limit=501": "limit", "limit=-1": "limit", "limit=many": "limit",
			"cursor=nope": "cursor", "cursor=eyJsIjoiYXVkaXRfbG9nIiwiayI6WyJhIiwiYiJdfQ": "cursor",
		} {
			e := wantError(t, q, call(t, srv, http.MethodGet, "/projects?"+q, token), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
			if e.Details["parameter"] != param || e.Details["value"] != strings.SplitN(q, "=", 2)[1] {
				t.Errorf("%s: details %v", q, e.Details)
			}
		}
	})
}

// TestGetProjectEndpoint checks GET /projects/{id} for each role and its
// refusals.
func TestGetProjectEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startProjects(t, d)
		for _, tc := range []struct {
			name, token string
			p           core.Project
			role        apigen.Role
			owners      []string
		}{
			{"viewer", s.viewer, s.alpha, apigen.RoleView, []string{"alice", "bob"}},
			{"editor", s.editor, s.alpha, apigen.RoleEdit, []string{"alice", "bob"}},
			{"bob", s.bob, s.alpha, apigen.RoleOwner, []string{"alice", "bob"}},
			{"carol", s.carol, s.gamma, apigen.RoleEdit, []string{"bob"}},
			{"root", s.root, s.beta, apigen.RoleOwner, []string{"alice"}},
		} {
			path := "/projects/" + tc.p.ID.String()
			r := call(t, s.srv, http.MethodGet, path, tc.token)
			checkNoEmail(t, tc.name+" GET "+path, r.body)
			var p apigen.Project
			decode(t, tc.name+" GET "+path, r, &p)
			s.checkProject(t, tc.name, p, tc.role, tc.owners...)
		}
		for _, tc := range []struct {
			name, token, id string
			status          int
			code            apigen.ErrorCode
		}{
			{"a stranger", s.stranger, s.alpha.ID.String(), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"a viewer of another project", s.viewer, s.beta.ID.String(), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"an unknown ID", s.alice, uuid.NewString(), http.StatusNotFound, apigen.ErrorCodeNotFound},
			{"an unknown ID, as an admin", s.root, uuid.NewString(), http.StatusNotFound, apigen.ErrorCodeNotFound},
			{"a malformed ID", s.alice, "not-a-uuid", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter},
			{"no token", "", s.alpha.ID.String(), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized},
		} {
			e := wantError(t, tc.name, call(t, s.srv, http.MethodGet, "/projects/"+tc.id, tc.token), tc.status, tc.code)
			if tc.code == apigen.ErrorCodeInvalidParameter && (e.Details["parameter"] != "id" || e.Details["value"] != tc.id) {
				t.Errorf("%s: details %v", tc.name, e.Details)
			}
		}
	})
}

// rowsOf counts the rows of a project in every table that holds some.
func rowsOf(t *testing.T, srv *servertest.Server, id uuid.UUID) map[string]int64 {
	t.Helper()
	return map[string]int64{
		"projects":             countRows(t, srv, &core.Project{}, "id = ?", id),
		"project_shares":       countRows(t, srv, &core.ProjectShare{}, "project_id = ?", id),
		"project_versions":     countRows(t, srv, &core.ProjectVersion{}, "project_id = ?", id),
		"project_tags":         countRows(t, srv, &core.ProjectTag{}, "project_id = ?", id),
		"project_publications": countRows(t, srv, &core.ProjectPublication{}, "project_id = ?", id),
	}
}

// TestDeleteProjectEndpoint checks DELETE /projects/{id}: who may delete,
// what the delete removes, its audit entry, what answers after it, and
// that the name is free again.
func TestDeleteProjectEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startProjects(t, d)
		ctx := context.Background()
		line := s.lines["alpha"]
		root := s.callers["root"]
		if _, err := s.srv.Core.SetTag(ctx, root, s.alpha.ID, core.SetTagRequest{Name: "stable", VersionID: line[1].ID}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.srv.Core.SetPublication(ctx, root, s.alpha.ID, core.SetPublicationRequest{
			VersionID: line[1].ID, PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "org/alpha", Tag: "stable"},
			Digest: "sha256:" + strings.Repeat("c", 64),
		}); err != nil {
			t.Fatal(err)
		}
		before := rowsOf(t, s.srv, s.alpha.ID)
		if want := map[string]int64{"projects": 1, "project_shares": 4, "project_versions": 3, "project_tags": 1, "project_publications": 1}; fmt.Sprint(before) != fmt.Sprint(want) {
			t.Fatalf("alpha has %v, want %v", before, want)
		}
		path := "/projects/" + s.alpha.ID.String()
		for _, tc := range []struct {
			name, token, path string
			status            int
			code              apigen.ErrorCode
		}{
			{"an editor", s.editor, path, http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"a viewer", s.viewer, path, http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"a group editor", s.carol, "/projects/" + s.beta.ID.String(), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"a stranger", s.stranger, path, http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"an unknown ID", s.alice, "/projects/" + uuid.NewString(), http.StatusNotFound, apigen.ErrorCodeNotFound},
			{"a malformed ID", s.alice, "/projects/42", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter},
			{"no token", "", path, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized},
		} {
			wantError(t, tc.name, call(t, s.srv, http.MethodDelete, tc.path, tc.token), tc.status, tc.code)
		}
		if got := rowsOf(t, s.srv, s.alpha.ID); fmt.Sprint(got) != fmt.Sprint(before) {
			t.Fatalf("refused deletes changed rows: %v", got)
		}
		if n := countRows(t, s.srv, &core.AuditEntry{}, "action = ?", core.ActionProjectDelete); n != 0 {
			t.Fatalf("refused deletes wrote %d entries", n)
		}

		// bob, given Owner by alice, deletes alpha. The clock moves on, so
		// that its entry is the newest.
		s.srv.Clock.Advance(time.Second)
		r := call(t, s.srv, http.MethodDelete, path, s.bob)
		if r.status != http.StatusNoContent || len(r.body) != 0 {
			t.Fatalf("an owner deletes: %d %s", r.status, r.body)
		}
		for table, n := range rowsOf(t, s.srv, s.alpha.ID) {
			if n != 0 {
				t.Errorf("%s: %d rows of the deleted project", table, n)
			}
		}
		for _, other := range []core.Project{s.beta, s.gamma} {
			if rows := rowsOf(t, s.srv, other.ID); rows["projects"] != 1 || rows["project_versions"] == 0 || rows["project_shares"] == 0 {
				t.Errorf("%s changed: %v", other.Name, rows)
			}
		}

		// The entry, through the audit log.
		var log apigen.AuditLog
		decode(t, "audit log", call(t, s.srv, http.MethodGet, "/admin/audit-log?limit=1", s.root), &log)
		e := log.Entries[0]
		if e.Action != "project.delete" || e.Actor.Username != "bob" || e.TargetKind != "project" || e.TargetID != s.alpha.ID.String() || e.TargetName != "alpha" {
			t.Errorf("entry %+v", e)
		}
		details, _ := json.Marshal(e.Details)
		for _, want := range []string{
			`"name":"alpha"`, `"version_count":3`, `"publication_count":1`, `"latest_version_id":"` + line[2].ID + `"`,
			`"tags":[{"name":"stable","version_id":"` + line[1].ID + `"}]`,
			`"owners":[{"id":"` + s.callers["alice"].User.ID.String() + `","kind":"user","name":"alice"},{"id":"` + s.callers["bob"].User.ID.String() + `","kind":"user","name":"bob"}]`,
			`{"role":"edit","subject_id":"` + s.callers["editor"].User.ID.String() + `","subject_kind":"user","subject_name":"editor"}`,
		} {
			if !strings.Contains(string(details), want) {
				t.Errorf("details lack %s: %s", want, details)
			}
		}
		checkNoEmail(t, "the entry", details)

		// After the delete: a read, a delete, a push and a tag write answer
		// not found, and the list leaves it out.
		wantError(t, "read after", call(t, s.srv, http.MethodGet, path, s.alice), http.StatusNotFound, apigen.ErrorCodeNotFound)
		wantError(t, "delete again", call(t, s.srv, http.MethodDelete, path, s.root), http.StatusNotFound, apigen.ErrorCodeNotFound)
		if _, err := s.srv.Core.PushVersion(ctx, s.callers["alice"], s.alpha.ID, coretest.VersionOn(&line[2].ID, 50)); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("push after: %v", err)
		}
		if _, err := s.srv.Core.SetTag(ctx, s.callers["alice"], s.alpha.ID, core.SetTagRequest{Name: "dev", VersionID: line[2].ID}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("tag after: %v", err)
		}
		if got := projectNames(listProjects(t, s.srv, s.root, 10)); !slices.Equal(got, []string{"beta", "gamma"}) {
			t.Errorf("listed after the delete: %v", got)
		}

		// The name is free: a first push makes a new project.
		created, err := s.srv.Core.CreateProject(ctx, s.callers["stranger"], core.CreateProjectRequest{Name: "alpha", Version: coretest.VersionOn(nil, 9)})
		if err != nil {
			t.Fatalf("first push under the deleted name: %v", err)
		}
		if created.Project.ID == s.alpha.ID {
			t.Error("the new project has the old ID")
		}
		var p apigen.Project
		decode(t, "the new project", call(t, s.srv, http.MethodGet, "/projects/"+created.Project.ID.String(), s.stranger), &p)
		if p.Name != "alpha" || p.VersionCount != 1 || len(p.Owners) != 1 || p.Owners[0].Name != "stranger" || p.Role != apigen.RoleOwner {
			t.Errorf("the new project: %+v", p)
		}
		wantError(t, "the old viewer reads the new project", call(t, s.srv, http.MethodGet, "/projects/"+created.Project.ID.String(), s.viewer),
			http.StatusForbidden, apigen.ErrorCodeForbidden)

		// An admin with no role deletes.
		if r := call(t, s.srv, http.MethodDelete, "/projects/"+s.gamma.ID.String(), s.root); r.status != http.StatusNoContent {
			t.Errorf("an admin deletes: %d %s", r.status, r.body)
		}
		if rows := rowsOf(t, s.srv, s.gamma.ID); rows["projects"]+rows["project_versions"]+rows["project_shares"] != 0 {
			t.Errorf("gamma after the admin's delete: %v", rows)
		}
	})
}

// TestProjectsThroughTheClient lists, reads and deletes projects with the
// client the SDK uses, generated from the same spec.
func TestProjectsThroughTheClient(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		s := startProjects(t, d)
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
		bob := client(s.bob)

		limit := serverapi.Limit(1)
		var listed []serverapi.Project
		params := &serverapi.ListProjectsParams{Limit: &limit}
		for {
			resp, err := bob.ListProjectsWithResponse(ctx, params)
			if err != nil || resp.JSON200 == nil {
				t.Fatalf("list: %v, %d %s", err, resp.StatusCode(), resp.Body)
			}
			listed = append(listed, resp.JSON200.Projects...)
			if resp.JSON200.NextCursor == "" {
				break
			}
			cursor := resp.JSON200.NextCursor
			params.Cursor = &cursor
		}
		if len(listed) != 2 || listed[0].Name != "alpha" || listed[1].Name != "gamma" || listed[0].Role != serverapi.RoleOwner ||
			listed[0].VersionCount != 3 || listed[0].LatestVersion.ID != s.lines["alpha"][2].ID || len(listed[0].Owners) != 2 {
			t.Errorf("bob lists %+v", listed)
		}

		got, err := client(s.viewer).GetProjectWithResponse(ctx, s.alpha.ID.String())
		if err != nil || got.JSON200 == nil || got.JSON200.Role != serverapi.RoleView || got.JSON200.ID != s.alpha.ID.String() {
			t.Fatalf("viewer reads alpha: %v, %d %s", err, got.StatusCode(), got.Body)
		}
		refused, err := client(s.stranger).GetProjectWithResponse(ctx, s.alpha.ID.String())
		if err != nil || refused.JSON403 == nil || refused.JSON403.Error.Code != serverapi.ErrorCodeForbidden {
			t.Fatalf("a stranger reads alpha: %v, %d %s", err, refused.StatusCode(), refused.Body)
		}
		denied, err := client(s.editor).DeleteProjectWithResponse(ctx, s.alpha.ID.String())
		if err != nil || denied.JSON403 == nil || denied.JSON403.Error.Code != serverapi.ErrorCodeForbidden {
			t.Fatalf("an editor deletes alpha: %v, %d %s", err, denied.StatusCode(), denied.Body)
		}
		deleted, err := bob.DeleteProjectWithResponse(ctx, s.alpha.ID.String())
		if err != nil || deleted.StatusCode() != http.StatusNoContent {
			t.Fatalf("bob deletes alpha: %v, %d %s", err, deleted.StatusCode(), deleted.Body)
		}
		gone, err := bob.GetProjectWithResponse(ctx, s.alpha.ID.String())
		if err != nil || gone.JSON404 == nil || gone.JSON404.Error.Code != serverapi.ErrorCodeNotFound {
			t.Fatalf("bob reads alpha after: %v, %d %s", err, gone.StatusCode(), gone.Body)
		}
	})
}

// TestProjectsOnADummyServer checks that on a dummy server a user in an
// admin group lists, reads and deletes every project as owner, and a user
// in none sees none of them.
func TestProjectsOnADummyServer(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admins"}})
		ada := core.Caller{User: coretest.AddUser(t, srv.DB, "ada")}
		p, _ := coretest.PushLine(t, srv.Core, ada, "demo", 2)
		var page apigen.ProjectList
		decode(t, "list as a stranger", call(t, srv, http.MethodGet, "/projects", srv.Token("st")), &page)
		if len(page.Projects) != 0 {
			t.Errorf("a stranger lists %+v", page)
		}
		admin := srv.Token("root", "admins")
		decode(t, "list", call(t, srv, http.MethodGet, "/projects", admin), &page)
		if len(page.Projects) != 1 || page.Projects[0].Role != apigen.RoleOwner || page.Projects[0].Owners[0].Name != "ada" {
			t.Errorf("list: %+v", page)
		}
		if r := call(t, srv, http.MethodDelete, "/projects/"+p.ID.String(), admin); r.status != http.StatusNoContent {
			t.Errorf("delete: %d %s", r.status, r.body)
		}
	})
}
