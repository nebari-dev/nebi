package core_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// projectsFixture is a server with projects of several owners, and users
// with each kind of role on them.
type projectsFixture struct {
	svc *core.Service
	db  *gorm.DB
	// ada owns alpha (3 versions) and beta (1 version); bob owns gamma (2
	// versions) and was given Owner on alpha too, as was the group ops,
	// which has no member.
	ada, bob core.Caller
	// viewer can view alpha directly; member can edit beta through the
	// group data; both has Can view on gamma directly and Can edit on it
	// through data; stranger has no role; admin is an admin.
	viewer, member, both, stranger, admin core.Caller
	alpha, beta, gamma                    core.Project
	lines                                 map[string][]core.VersionSummary
}

func newProjects(t *testing.T, d coretest.Database) *projectsFixture {
	t.Helper()
	f := &projectsFixture{lines: map[string][]core.VersionSummary{}}
	f.svc, f.db = d.Service(t, core.Options{Now: coretest.NewClock(clockAt).Now})
	user := func(name string) core.Caller { return core.Caller{User: coretest.AddUser(t, f.db, name)} }
	f.ada, f.bob = user("ada"), user("bob")
	f.viewer, f.member, f.both, f.stranger = user("viewer"), user("member"), user("both"), user("stranger")
	f.admin = user("root")
	f.admin.Admin = true
	push := func(c core.Caller, name string, n int) core.Project {
		p, line := coretest.PushLine(t, f.svc, c, name, n)
		f.lines[name] = line
		return p
	}
	f.alpha = push(f.ada, "alpha", 3)
	f.beta = push(f.ada, "beta", 1)
	f.gamma = push(f.bob, "gamma", 2)
	coretest.AddUserShare(t, f.db, f.alpha, f.bob.User, core.RoleOwner)
	coretest.AddUserShare(t, f.db, f.alpha, f.viewer.User, core.RoleView)
	// A group with no member that has signed in is an owner of alpha.
	coretest.AddGroupShare(t, f.db, f.alpha, coretest.AddGroup(t, f.db, "ops"), core.RoleOwner)
	data := coretest.AddGroup(t, f.db, "data", f.member.User, f.both.User)
	coretest.AddGroupShare(t, f.db, f.beta, data, core.RoleEdit)
	coretest.AddUserShare(t, f.db, f.gamma, f.both.User, core.RoleView)
	coretest.AddGroupShare(t, f.db, f.gamma, data, core.RoleEdit)
	return f
}

// listAllProjects reads every page of the caller's project list.
func listAllProjects(t *testing.T, svc *core.Service, c core.Caller, limit int) []core.ProjectEntry {
	t.Helper()
	var all []core.ProjectEntry
	req := core.PageRequest{Limit: &limit}
	for i := 0; ; i++ {
		p, err := svc.ListProjects(context.Background(), c, req)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if p.Items == nil || len(p.Items) > limit {
			t.Fatalf("page %d has %v, limit %d", i, p.Items, limit)
		}
		all = append(all, p.Items...)
		if p.NextCursor == "" {
			return all
		}
		req.Cursor = p.NextCursor
	}
}

func entryNames(es []core.ProjectEntry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Project.Name
	}
	return out
}

// ownerNames are the names of owners: a user's username, and a group's
// name after "group ".
func ownerNames(os []core.Subject) []string {
	out := make([]string, len(os))
	for i, o := range os {
		out[i] = o.Name
		if o.Kind == core.SubjectGroup {
			out[i] = "group " + o.Name
		}
	}
	return out
}

// checkEntry checks an entry against the project's line and owners.
func (f *projectsFixture) checkEntry(t *testing.T, what string, e core.ProjectEntry, role core.Role, owners ...string) {
	t.Helper()
	line := f.lines[e.Project.Name]
	if e.Role != role {
		t.Errorf("%s: %s: role %q, want %q", what, e.Project.Name, e.Role, role)
	}
	if got := ownerNames(e.Owners); !slices.Equal(got, owners) {
		t.Errorf("%s: %s: owners %v, want %v", what, e.Project.Name, got, owners)
	}
	if e.VersionCount != len(line) {
		t.Errorf("%s: %s: %d versions, want %d", what, e.Project.Name, e.VersionCount, len(line))
	}
	if !sameVersion(e.LatestVersion, line[len(line)-1]) {
		t.Errorf("%s: %s: latest %+v, want %+v", what, e.Project.Name, e.LatestVersion, line[len(line)-1])
	}
	if e.LatestVersion.PushedBy.Username == "" || e.LatestVersion.PushedAt.IsZero() || e.Project.CreatedAt.IsZero() {
		t.Errorf("%s: %s: incomplete entry %+v", what, e.Project.Name, e)
	}
}

// TestListProjects checks acceptance criterion Access of
// https://github.com/nebari-dev/nebi/issues/734: the list holds exactly
// the projects the caller has a role on, directly or through a group,
// with the caller's highest role, and every project for an admin, who is
// told owner; each entry has its owners, its latest version and its
// version count.
func TestListProjects(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newProjects(t, d)
		type want struct {
			role   core.Role
			owners []string
		}
		alpha := []string{"ada", "bob", "group ops"}
		for _, tc := range []struct {
			name   string
			caller core.Caller
			want   map[string]want
		}{
			{"ada, owner of two", f.ada, map[string]want{"alpha": {core.RoleOwner, alpha}, "beta": {core.RoleOwner, []string{"ada"}}}},
			{"bob, given Owner on alpha", f.bob, map[string]want{"alpha": {core.RoleOwner, alpha}, "gamma": {core.RoleOwner, []string{"bob"}}}},
			{"viewer, a direct role", f.viewer, map[string]want{"alpha": {core.RoleView, alpha}}},
			{"member, a group's role", f.member, map[string]want{"beta": {core.RoleEdit, []string{"ada"}}, "gamma": {core.RoleEdit, []string{"bob"}}}},
			{"both, the higher of two roles", f.both, map[string]want{"beta": {core.RoleEdit, []string{"ada"}}, "gamma": {core.RoleEdit, []string{"bob"}}}},
			{"stranger, no role", f.stranger, map[string]want{}},
			{"admin", f.admin, map[string]want{"alpha": {core.RoleOwner, alpha}, "beta": {core.RoleOwner, []string{"ada"}}, "gamma": {core.RoleOwner, []string{"bob"}}}},
		} {
			got := listAllProjects(t, f.svc, tc.caller, 2)
			var wantNames []string
			for n := range tc.want {
				wantNames = append(wantNames, n)
			}
			slices.Sort(wantNames)
			if names := entryNames(got); !slices.Equal(names, wantNames) {
				t.Errorf("%s: lists %v, want %v", tc.name, names, wantNames)
				continue
			}
			for _, e := range got {
				w := tc.want[e.Project.Name]
				f.checkEntry(t, tc.name, e, w.role, w.owners...)
			}
		}
	})
}

// TestListProjectsPaging checks the paging rule on the project list: the
// limit, the cursor, the order by name byte by byte, refused limits and
// cursors, and a project deleted between two pages.
func TestListProjectsPaging(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{Now: coretest.NewClock(clockAt).Now})
		ctx := context.Background()
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		// "-" sorts before the digits, and the digits before the letters.
		names := []string{"p1", "p-2", "p10", "q", "p", "p-1", "a9", "pa"}
		byName := map[string]core.Project{}
		for _, n := range names {
			byName[n], _ = coretest.PushLine(t, svc, ada, n, 1)
		}
		slices.Sort(names)
		for _, limit := range []int{1, 3, len(names), core.MaxLimit} {
			if got := entryNames(listAllProjects(t, svc, ada, limit)); !slices.Equal(got, names) {
				t.Errorf("limit %d: %v, want %v", limit, got, names)
			}
		}
		first, err := svc.ListProjects(ctx, ada, core.PageRequest{})
		if err != nil || len(first.Items) != len(names) || first.NextCursor != "" {
			t.Errorf("no limit: %d entries, next %q, %v", len(first.Items), first.NextCursor, err)
		}

		// A project deleted between two pages: the next page starts after
		// the cursor and leaves it out.
		page1, err := svc.ListProjects(ctx, ada, core.PageRequest{Limit: coretest.IntPtr(3)})
		if err != nil {
			t.Fatal(err)
		}
		if err := svc.DeleteProject(ctx, ada, byName[names[3]].ID); err != nil {
			t.Fatal(err)
		}
		if err := svc.DeleteProject(ctx, ada, byName[names[2]].ID); err != nil {
			t.Fatal(err)
		}
		page2, err := svc.ListProjects(ctx, ada, core.PageRequest{Limit: coretest.IntPtr(3), Cursor: page1.NextCursor})
		if err != nil {
			t.Fatal(err)
		}
		if got, want := entryNames(page2.Items), names[4:7]; !slices.Equal(got, want) {
			t.Errorf("after the delete: %v, want %v", got, want)
		}

		for _, limit := range []int{0, -1, core.MaxLimit + 1} {
			_, err := svc.ListProjects(ctx, ada, core.PageRequest{Limit: &limit})
			var ip *core.InvalidParameterError
			if !errors.As(err, &ip) || ip.Name != "limit" {
				t.Errorf("limit %d: %v, want an invalid limit", limit, err)
			}
		}
		tags, err := svc.AuditLog(ctx, core.Caller{User: ada.User, Admin: true}, core.PageRequest{Limit: coretest.IntPtr(1)})
		if err != nil || tags.NextCursor == "" {
			t.Fatalf("audit log: %v", err)
		}
		for _, cursor := range []string{"nope", tags.NextCursor} {
			_, err := svc.ListProjects(ctx, ada, core.PageRequest{Cursor: cursor})
			var ip *core.InvalidParameterError
			if !errors.As(err, &ip) || ip.Name != "cursor" {
				t.Errorf("cursor %q: %v, want an invalid cursor", cursor, err)
			}
		}
	})
}

// TestListProjectsQueries checks that a page of the list is a fixed
// number of queries, whatever its size, and that no query reads a
// version's files.
func TestListProjectsQueries(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{Now: coretest.NewClock(clockAt).Now})
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		var (
			mu      sync.Mutex
			queries []string
			on      bool
		)
		record := func(db *gorm.DB) {
			mu.Lock()
			defer mu.Unlock()
			// A subquery is built by a dry run, which runs nothing.
			if on && !db.DryRun {
				queries = append(queries, db.Statement.SQL.String())
			}
		}
		if err := db.Callback().Query().After("gorm:query").Register("test:record_query", record); err != nil {
			t.Fatal(err)
		}
		if err := db.Callback().Row().After("gorm:row").Register("test:record_row", record); err != nil {
			t.Fatal(err)
		}
		if err := db.Callback().Raw().After("gorm:raw").Register("test:record_raw", record); err != nil {
			t.Fatal(err)
		}
		count := func(n int) []string {
			mu.Lock()
			queries, on = nil, true
			mu.Unlock()
			p, err := svc.ListProjects(context.Background(), ada, core.PageRequest{})
			mu.Lock()
			defer mu.Unlock()
			on = false
			if err != nil || len(p.Items) != n {
				t.Fatalf("%d entries, want %d: %v", len(p.Items), n, err)
			}
			return queries
		}
		coretest.PushLine(t, svc, ada, "p0", 2)
		one := count(1)
		for i := 1; i < 12; i++ {
			coretest.PushLine(t, svc, ada, fmt.Sprintf("p%d", i), 1+i%3)
		}
		many := count(12)
		if len(one) != len(many) || len(many) > 3 {
			t.Errorf("a page of 1 is %d queries and a page of 12 is %d, want the same, at most 3:\n%s", len(one), len(many), strings.Join(many, "\n"))
		}
		for _, q := range many {
			lower := strings.ToLower(q)
			if strings.Contains(lower, "manifest") || strings.Contains(lower, ".lock") || strings.Contains(lower, "project_versions.*") || strings.Contains(lower, "select *") {
				t.Errorf("a query may read a version's files: %s", q)
			}
		}
	})
}

// TestGetProject checks the read of one project: the entry for each role,
// and the refusals.
func TestGetProject(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newProjects(t, d)
		ctx := context.Background()
		for _, tc := range []struct {
			caller core.Caller
			p      core.Project
			role   core.Role
			owners []string
		}{
			{f.viewer, f.alpha, core.RoleView, []string{"ada", "bob", "group ops"}},
			{f.bob, f.alpha, core.RoleOwner, []string{"ada", "bob", "group ops"}},
			{f.both, f.gamma, core.RoleEdit, []string{"bob"}},
			{f.member, f.beta, core.RoleEdit, []string{"ada"}},
			{f.admin, f.beta, core.RoleOwner, []string{"ada"}},
		} {
			e, err := f.svc.GetProject(ctx, tc.caller, tc.p.ID)
			if err != nil {
				t.Errorf("%s reads %s: %v", tc.caller.User.Username, tc.p.Name, err)
				continue
			}
			if e.Project.ID != tc.p.ID || e.Project.Name != tc.p.Name {
				t.Errorf("%s reads %s: got %+v", tc.caller.User.Username, tc.p.Name, e.Project)
			}
			f.checkEntry(t, tc.caller.User.Username, *e, tc.role, tc.owners...)
		}
		for _, tc := range []struct {
			caller core.Caller
			id     uuid.UUID
			want   error
		}{
			{f.stranger, f.alpha.ID, core.ErrForbidden},
			{f.viewer, f.beta.ID, core.ErrForbidden},
			{f.viewer, uuid.New(), core.ErrNotFound},
			{f.admin, uuid.New(), core.ErrNotFound},
		} {
			if _, err := f.svc.GetProject(ctx, tc.caller, tc.id); !errors.Is(err, tc.want) {
				t.Errorf("%s reads %s: %v, want %v", tc.caller.User.Username, tc.id, err, tc.want)
			}
		}
	})
}

// projectRows counts, for each table that holds rows of a project, the
// rows of the project.
func projectRows(t *testing.T, db *gorm.DB, projectID uuid.UUID) map[string]int64 {
	t.Helper()
	return map[string]int64{
		"projects":             count(t, db, &core.Project{}, "id = ?", projectID),
		"project_shares":       count(t, db, &core.ProjectShare{}, "project_id = ?", projectID),
		"project_versions":     count(t, db, &core.ProjectVersion{}, "project_id = ?", projectID),
		"project_tags":         count(t, db, &core.ProjectTag{}, "project_id = ?", projectID),
		"project_publications": count(t, db, &core.ProjectPublication{}, "project_id = ?", projectID),
	}
}

// fill gives a project tags and publication records.
func (f *projectsFixture) fill(t *testing.T, p core.Project) {
	t.Helper()
	ctx := context.Background()
	line := f.lines[p.Name]
	for i, name := range []string{"stable", "dev"} {
		v := line[min(i, len(line)-1)].ID
		if _, err := f.svc.SetTag(ctx, f.admin, p.ID, core.SetTagRequest{Name: name, VersionID: v}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SetPublication(ctx, f.admin, p.ID, core.SetPublicationRequest{
			VersionID:      v,
			PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "org/" + p.Name, Tag: name},
			Digest:         "sha256:" + strings.Repeat("a", 64),
		}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestDeleteProject checks acceptance criterion "Delete on the server" of
// https://github.com/nebari-dev/nebi/issues/734: only an owner or an
// admin deletes; the project, its versions, tags, publication records and
// shares are gone when the call returns, and nothing of another project;
// project.delete records what went; and the name is free again.
func TestDeleteProject(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newProjects(t, d)
		ctx := context.Background()
		f.fill(t, f.alpha)
		f.fill(t, f.gamma)
		editor := core.Caller{User: coretest.AddUser(t, f.db, "editor")}
		coretest.AddUserShare(t, f.db, f.alpha, editor.User, core.RoleEdit)

		// Refusals change nothing.
		before := projectRows(t, f.db, f.alpha.ID)
		entriesBefore := count(t, f.db, &core.AuditEntry{})
		for _, tc := range []struct {
			caller core.Caller
			id     uuid.UUID
			want   error
		}{
			{editor, f.alpha.ID, core.ErrForbidden},
			{f.viewer, f.alpha.ID, core.ErrForbidden},
			{f.member, f.beta.ID, core.ErrForbidden},
			{f.stranger, f.alpha.ID, core.ErrForbidden},
			{f.ada, uuid.New(), core.ErrNotFound},
			{f.admin, uuid.New(), core.ErrNotFound},
		} {
			if err := f.svc.DeleteProject(ctx, tc.caller, tc.id); !errors.Is(err, tc.want) {
				t.Errorf("%s deletes %s: %v, want %v", tc.caller.User.Username, tc.id, err, tc.want)
			}
		}
		if after := projectRows(t, f.db, f.alpha.ID); fmt.Sprint(after) != fmt.Sprint(before) {
			t.Errorf("refused deletes changed rows: %v, then %v", before, after)
		}
		if n := count(t, f.db, &core.AuditEntry{}); n != entriesBefore {
			t.Errorf("refused deletes wrote %d entries", n-entriesBefore)
		}

		// bob was given Owner on alpha, by ada: he can delete it.
		gammaBefore := projectRows(t, f.db, f.gamma.ID)
		betaBefore := projectRows(t, f.db, f.beta.ID)
		if want := map[string]int64{"projects": 1, "project_shares": 5, "project_versions": 3, "project_tags": 2, "project_publications": 2}; fmt.Sprint(before) != fmt.Sprint(want) {
			t.Fatalf("alpha has %v before the delete, want %v", before, want)
		}
		if err := f.svc.DeleteProject(ctx, f.bob, f.alpha.ID); err != nil {
			t.Fatalf("an owner deletes: %v", err)
		}
		for table, n := range projectRows(t, f.db, f.alpha.ID) {
			if n != 0 {
				t.Errorf("%s: %d rows of the deleted project", table, n)
			}
		}
		if got := projectRows(t, f.db, f.gamma.ID); fmt.Sprint(got) != fmt.Sprint(gammaBefore) {
			t.Errorf("gamma changed: %v, then %v", gammaBefore, got)
		}
		if got := projectRows(t, f.db, f.beta.ID); fmt.Sprint(got) != fmt.Sprint(betaBefore) {
			t.Errorf("beta changed: %v, then %v", betaBefore, got)
		}

		// The entry.
		var e core.AuditEntry
		if err := f.db.Take(&e, "action = ?", core.ActionProjectDelete).Error; err != nil {
			t.Fatal(err)
		}
		if e.Action != string(core.ActionProjectDelete) || e.ActorID != f.bob.User.ID || e.TargetKind != core.TargetProject ||
			e.TargetID != f.alpha.ID.String() || e.TargetName != "alpha" || !e.At.Equal(clockAt) {
			t.Errorf("entry %+v", e)
		}
		var details struct {
			Name            string         `json:"name"`
			CreatedBy       string         `json:"created_by"`
			LatestVersionID string         `json:"latest_version_id"`
			Owners          []core.Subject `json:"owners"`
			VersionCount    int            `json:"version_count"`
			Tags            []struct {
				Name      string `json:"name"`
				VersionID string `json:"version_id"`
			} `json:"tags"`
			PublicationCount int `json:"publication_count"`
			Shares           []struct {
				SubjectKind string `json:"subject_kind"`
				SubjectID   string `json:"subject_id"`
				SubjectName string `json:"subject_name"`
				Role        string `json:"role"`
			} `json:"shares"`
		}
		if err := json.Unmarshal([]byte(e.Details), &details); err != nil {
			t.Fatal(err)
		}
		line := f.lines["alpha"]
		if details.Name != "alpha" || details.CreatedBy != f.ada.User.ID.String() || details.LatestVersionID != line[2].ID ||
			details.VersionCount != 3 || details.PublicationCount != 2 {
			t.Errorf("details %s", e.Details)
		}
		if got := ownerNames(details.Owners); !slices.Equal(got, []string{"ada", "bob", "group ops"}) || details.Owners[0].ID != f.ada.User.ID {
			t.Errorf("owners in the details: %+v", details.Owners)
		}
		if got := fmt.Sprint(details.Tags); got != fmt.Sprint([]struct{ a, b string }{{"dev", line[1].ID}, {"stable", line[0].ID}}) {
			t.Errorf("tags in the details: %s", got)
		}
		var shares []string
		for _, s := range details.Shares {
			shares = append(shares, s.SubjectKind+" "+s.SubjectName+" "+s.Role)
		}
		if want := []string{"user ada owner", "user bob owner", "user editor edit", "user viewer view", "group ops owner"}; !slices.Equal(shares, want) {
			t.Errorf("shares in the details: %v, want %v", shares, want)
		}
		for _, w := range []string{"email", "manifest", "lock"} {
			if strings.Contains(e.Details, w) {
				t.Errorf("the details hold %q: %s", w, e.Details)
			}
		}

		// The project is gone for every read and write.
		if _, err := f.svc.GetProject(ctx, f.admin, f.alpha.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("read after the delete: %v", err)
		}
		if _, err := f.svc.ListVersions(ctx, f.admin, f.alpha.ID, core.ListVersionsRequest{}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("version list after the delete: %v", err)
		}
		if _, err := f.svc.PushVersion(ctx, f.ada, f.alpha.ID, coretest.VersionOn(coretest.Ptr(line[2].ID), 99)); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("push after the delete: %v", err)
		}
		if _, err := f.svc.SetTag(ctx, f.ada, f.alpha.ID, core.SetTagRequest{Name: "stable", VersionID: line[2].ID}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("tag after the delete: %v", err)
		}
		if err := f.svc.DeleteProject(ctx, f.bob, f.alpha.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("delete again: %v", err)
		}
		if got := entryNames(listAllProjects(t, f.svc, f.admin, 10)); !slices.Equal(got, []string{"beta", "gamma"}) {
			t.Errorf("admin lists %v after the delete", got)
		}

		// The name is free: a first push under it is a new project, of
		// which the pusher is the only owner, with the version it pushed.
		created, err := f.svc.CreateProject(ctx, f.stranger, core.CreateProjectRequest{Name: "alpha", Version: coretest.VersionOn(nil, 7)})
		if err != nil {
			t.Fatalf("first push under the deleted name: %v", err)
		}
		if created.Project.ID == f.alpha.ID {
			t.Error("the new project has the deleted project's ID")
		}
		e2, err := f.svc.GetProject(ctx, f.stranger, created.Project.ID)
		if err != nil || e2.VersionCount != 1 || !slices.Equal(ownerNames(e2.Owners), []string{"stranger"}) || e2.Role != core.RoleOwner {
			t.Errorf("the new project: %+v, %v", e2, err)
		}
		if _, err := f.svc.GetProject(ctx, f.viewer, created.Project.ID); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("the old project's viewer reads the new one: %v", err)
		}

		// An admin who holds no role deletes.
		if err := f.svc.DeleteProject(ctx, f.admin, f.gamma.ID); err != nil {
			t.Fatalf("an admin deletes: %v", err)
		}
		for table, n := range projectRows(t, f.db, f.gamma.ID) {
			if n != 0 {
				t.Errorf("%s: %d rows of gamma", table, n)
			}
		}
		if n := count(t, f.db, &core.AuditEntry{}, "action = ? AND actor_id = ? AND target_id = ?", core.ActionProjectDelete, f.admin.User.ID, f.gamma.ID.String()); n != 1 {
			t.Errorf("the admin's delete wrote %d entries", n)
		}
	})
}

// TestDeleteProjectFailedEntryRollsBack checks that nothing is deleted
// when project.delete cannot be written.
func TestDeleteProjectFailedEntryRollsBack(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newProjects(t, d)
		f.fill(t, f.alpha)
		before := projectRows(t, f.db, f.alpha.ID)
		fail := failAuditInserts(t, f.db)
		fail.Store(true)
		if err := f.svc.DeleteProject(context.Background(), f.ada, f.alpha.ID); err == nil || !strings.Contains(err.Error(), "the audit insert failed") {
			t.Fatalf("delete with the entry failing: %v", err)
		}
		if after := projectRows(t, f.db, f.alpha.ID); fmt.Sprint(after) != fmt.Sprint(before) {
			t.Errorf("rows after a failed entry: %v, want %v", after, before)
		}
		fail.Store(false)
		if err := f.svc.DeleteProject(context.Background(), f.ada, f.alpha.ID); err != nil {
			t.Errorf("delete after: %v", err)
		}
	})
}

// TestDeleteProjectConcurrentWrites deletes a project while versions are
// pushed to it, tags set and publication records reported, and while
// another delete of it runs: each write either lands before the delete
// and is removed with the project, or comes after and answers
// ErrNotFound. No row of the project is left, and of two deletes one
// succeeds and the other finds no project.
func TestDeleteProjectConcurrentWrites(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newProjects(t, d)
		ctx := context.Background()
		for round := range 5 {
			p, line := coretest.PushLine(t, f.svc, f.ada, fmt.Sprintf("round%d", round), 2)
			var (
				wg      sync.WaitGroup
				mu      sync.Mutex
				errs    []error
				deletes []error
			)
			stop := make(chan struct{})
			keep := func(err error) {
				mu.Lock()
				defer mu.Unlock()
				errs = append(errs, err)
			}
			loop := func(write func(i int) error) {
				wg.Add(1)
				go func() {
					defer wg.Done()
					for i := 0; ; i++ {
						err := write(i)
						keep(err)
						if err != nil {
							return
						}
						// A pause lets the deletes in on SQLite, whose
						// busy wait is not first come, first served.
						select {
						case <-stop:
							return
						case <-time.After(time.Millisecond):
						}
					}
				}()
			}
			latest := line[len(line)-1].ID
			loop(func(i int) error {
				res, err := f.svc.PushVersion(ctx, f.ada, p.ID, coretest.VersionOn(&latest, 100*round+i))
				if err == nil {
					latest = res.Version.ID
				}
				return err
			})
			loop(func(i int) error {
				_, err := f.svc.SetTag(ctx, f.ada, p.ID, core.SetTagRequest{Name: fmt.Sprintf("t%d", i), VersionID: line[0].ID})
				return err
			})
			loop(func(i int) error {
				_, err := f.svc.SetPublication(ctx, f.ada, p.ID, core.SetPublicationRequest{
					VersionID:      line[0].ID,
					PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "org/" + p.Name, Tag: fmt.Sprintf("t%d", i)},
					Digest:         "sha256:" + strings.Repeat("b", 64),
				})
				return err
			})
			time.Sleep(time.Duration(round+1) * 5 * time.Millisecond)
			var dwg sync.WaitGroup
			for _, c := range []core.Caller{f.ada, f.admin} {
				dwg.Add(1)
				go func() {
					defer dwg.Done()
					err := f.svc.DeleteProject(ctx, c, p.ID)
					mu.Lock()
					deletes = append(deletes, err)
					mu.Unlock()
				}()
			}
			dwg.Wait()
			close(stop)
			wg.Wait()

			var ok, notFound int
			for _, err := range deletes {
				switch {
				case err == nil:
					ok++
				case errors.Is(err, core.ErrNotFound):
					notFound++
				default:
					t.Errorf("round %d: delete: %v", round, err)
				}
			}
			if ok != 1 || notFound != 1 {
				t.Errorf("round %d: deletes %v, want one success and one not found", round, deletes)
			}
			for _, err := range errs {
				if err != nil && !errors.Is(err, core.ErrNotFound) {
					t.Errorf("round %d: a write during the delete: %v", round, err)
				}
			}
			for table, n := range projectRows(t, f.db, p.ID) {
				if n != 0 {
					t.Errorf("round %d: %s: %d rows of the deleted project", round, table, n)
				}
			}
		}
	})
}

// TestWritesWaitForADelete checks the lock behind
// TestDeleteProjectConcurrentWrites on Postgres: while a transaction holds
// a project's row as DeleteProject does, a write to the project waits for
// it, and a read does not.
func TestWritesWaitForADelete(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		if d.Options.Driver != core.DriverPostgres {
			t.Skip("SQLite has no row locks: its write transactions run one at a time")
		}
		f := newProjects(t, d)
		line := f.lines["alpha"]
		holder := f.db.Begin()
		if err := holder.Exec("SELECT id FROM projects WHERE id = ? FOR UPDATE", f.alpha.ID).Error; err != nil {
			t.Fatal(err)
		}
		defer holder.Rollback()

		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		if _, err := f.svc.GetProject(ctx, f.viewer, f.alpha.ID); err != nil {
			t.Errorf("a read while the row is held: %v", err)
		}
		if _, err := f.svc.ListVersions(ctx, f.viewer, f.alpha.ID, core.ListVersionsRequest{}); err != nil {
			t.Errorf("a version list while the row is held: %v", err)
		}

		short, cancelShort := context.WithTimeout(context.Background(), 300*time.Millisecond)
		defer cancelShort()
		if _, err := f.svc.SetTag(short, f.ada, f.alpha.ID, core.SetTagRequest{Name: "stable", VersionID: line[0].ID}); err == nil {
			t.Error("a tag write did not wait for the held row")
		}
		holder.Rollback()
		if _, err := f.svc.SetTag(context.Background(), f.ada, f.alpha.ID, core.SetTagRequest{Name: "stable", VersionID: line[0].ID}); err != nil {
			t.Errorf("a tag write after the row is free: %v", err)
		}
	})
}
