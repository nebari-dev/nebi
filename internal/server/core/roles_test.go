package core_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"slices"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

var allRoles = []core.Role{core.RoleOwner, core.RoleEdit, core.RoleView}

// TestAuthorize checks acceptance criterion Roles: a user's or a group's
// share gives its role, Owner included (Owner for a group is
// https://github.com/nebari-dev/nebi/issues/742); the highest wins; no
// share gives none. Every case is checked against all
// three needs, with Authorize and inside a transaction. An admin with no
// share passes all three on every project and is told Owner.
func TestAuthorize(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ctx := context.Background()
		creator := coretest.AddUser(t, db, "creator")
		ada := coretest.AddUser(t, db, "ada")
		g1 := coretest.AddGroup(t, db, "g1", ada)
		g2 := coretest.AddGroup(t, db, "g2", ada)
		outside := coretest.AddGroup(t, db, "outside", creator)

		cases := []struct {
			name   string
			shares func(p core.Project)
			want   core.Role // "" is none
		}{
			{"no share", func(core.Project) {}, ""},
			{"user owner", func(p core.Project) { coretest.AddUserShare(t, db, p, ada, core.RoleOwner) }, core.RoleOwner},
			{"user edit", func(p core.Project) { coretest.AddUserShare(t, db, p, ada, core.RoleEdit) }, core.RoleEdit},
			{"user view", func(p core.Project) { coretest.AddUserShare(t, db, p, ada, core.RoleView) }, core.RoleView},
			{"group owner", func(p core.Project) { coretest.AddGroupShare(t, db, p, g1, core.RoleOwner) }, core.RoleOwner},
			{"group edit", func(p core.Project) { coretest.AddGroupShare(t, db, p, g1, core.RoleEdit) }, core.RoleEdit},
			{"group view", func(p core.Project) { coretest.AddGroupShare(t, db, p, g1, core.RoleView) }, core.RoleView},
			{"user view, group edit", func(p core.Project) {
				coretest.AddUserShare(t, db, p, ada, core.RoleView)
				coretest.AddGroupShare(t, db, p, g1, core.RoleEdit)
			}, core.RoleEdit},
			{"user owner, group view", func(p core.Project) {
				coretest.AddUserShare(t, db, p, ada, core.RoleOwner)
				coretest.AddGroupShare(t, db, p, g1, core.RoleView)
			}, core.RoleOwner},
			{"two groups", func(p core.Project) {
				coretest.AddGroupShare(t, db, p, g1, core.RoleView)
				coretest.AddGroupShare(t, db, p, g2, core.RoleEdit)
			}, core.RoleEdit},
			{"other subjects only", func(p core.Project) {
				coretest.AddUserShare(t, db, p, creator, core.RoleOwner)
				coretest.AddGroupShare(t, db, p, outside, core.RoleEdit)
			}, ""},
		}
		caller := core.Caller{User: ada}
		admin := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
		authorizers := map[string]func(core.Caller, uuid.UUID, core.Role) (*core.Project, core.Role, error){
			"Authorize": func(c core.Caller, id uuid.UUID, need core.Role) (*core.Project, core.Role, error) {
				return svc.Authorize(ctx, c, id, need)
			},
			"in a transaction": func(c core.Caller, id uuid.UUID, need core.Role) (*core.Project, core.Role, error) {
				return core.AuthorizeInTransaction(svc, c, id, need)
			},
		}
		for i, c := range cases {
			p := coretest.AddProject(t, db, fmt.Sprintf("p%d", i), creator)
			// A share on another project does not count.
			other := coretest.AddProject(t, db, fmt.Sprintf("other%d", i), creator)
			coretest.AddUserShare(t, db, other, ada, core.RoleOwner)
			c.shares(p)
			for how, authorize := range authorizers {
				for _, need := range allRoles {
					got, role, err := authorize(caller, p.ID, need)
					pass := c.want != "" && slices.Index(allRoles, c.want) <= slices.Index(allRoles, need)
					switch {
					case pass && (err != nil || got == nil || got.ID != p.ID || role != c.want):
						t.Errorf("%s, %s, need %s: %v, %q, %v; want %q", c.name, how, need, got, role, err, c.want)
					case !pass && (!errors.Is(err, core.ErrForbidden) || errors.Is(err, core.ErrNotFound) || got != nil):
						t.Errorf("%s, %s, need %s: %v, %v; want ErrForbidden", c.name, how, need, got, err)
					}
					if got, role, err := authorize(admin, p.ID, need); err != nil || got.ID != p.ID || role != core.RoleOwner {
						t.Errorf("%s, %s, admin, need %s: %v, %q, %v", c.name, how, need, got, role, err)
					}
				}
			}
		}

		for how, authorize := range authorizers {
			for _, c := range []core.Caller{caller, admin} {
				if _, _, err := authorize(c, uuid.New(), core.RoleView); !errors.Is(err, core.ErrNotFound) || errors.Is(err, core.ErrForbidden) {
					t.Errorf("%s, no project, admin %v: %v, want ErrNotFound", how, c.Admin, err)
				}
			}
		}
		if _, _, err := svc.Authorize(ctx, admin, uuid.New(), "admin"); err == nil || errors.Is(err, core.ErrNotFound) {
			t.Errorf("an unknown need: %v", err)
		}

		// Membership is read on each check: leaving the group ends its
		// role.
		p := coretest.AddProject(t, db, "membership", creator)
		coretest.AddGroupShare(t, db, p, g1, core.RoleEdit)
		if _, _, err := svc.Authorize(ctx, caller, p.ID, core.RoleEdit); err != nil {
			t.Fatal(err)
		}
		if err := db.Where("group_id = ? AND user_id = ?", g1.ID, ada.ID).Delete(&core.GroupMember{}).Error; err != nil {
			t.Fatal(err)
		}
		if _, _, err := svc.Authorize(ctx, caller, p.ID, core.RoleView); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("after leaving the group: %v", err)
		}
	})
}

// TestShareRules checks the primitive a first push uses: each role goes to
// a user or a group, Owner included, the share records who gave it and
// when, and it writes no entry. The database refuses an unknown kind or
// role, and takes a group share with Owner.
func TestShareRules(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		at := time.Date(2030, 3, 4, 5, 6, 7, 0, time.UTC)
		svc, db := d.Service(t, core.Options{Now: func() time.Time { return at }})
		ada := coretest.AddUser(t, db, "ada")
		g := coretest.AddGroup(t, db, "g", ada)
		p := coretest.AddProject(t, db, "demo", ada)

		for _, c := range []struct {
			kind string
			role core.Role
		}{{"team", core.RoleView}, {core.SubjectUser, "admin"}, {core.SubjectUser, ""}} {
			if _, err := core.CreateShare(svc, p.ID, c.kind, ada.ID, c.role, ada.ID); err == nil {
				t.Errorf("a share %s/%q: want an error", c.kind, c.role)
			}
		}
		sh, err := core.CreateShare(svc, p.ID, core.SubjectUser, ada.ID, core.RoleOwner, ada.ID)
		if err != nil || !sh.GivenAt.Equal(at) || sh.GivenBy != ada.ID {
			t.Fatalf("an owner share: %+v, %v", sh, err)
		}
		if _, err := core.CreateShare(svc, p.ID, core.SubjectUser, ada.ID, core.RoleEdit, ada.ID); !core.IsDuplicateKey(err) {
			t.Errorf("a second share for the same user: %v, want a duplicate key", err)
		}
		if _, err := core.CreateShare(svc, p.ID, core.SubjectGroup, g.ID, core.RoleOwner, ada.ID); err != nil {
			t.Errorf("a group share with Owner: %v", err)
		}
		if n := count(t, db, &core.AuditEntry{}); n != 0 {
			t.Errorf("createShare wrote %d entries: the caller's action records it", n)
		}

		// Directly, the database refuses an unknown kind or role.
		for _, sh := range []core.ProjectShare{
			{ProjectID: p.ID, SubjectKind: "team", SubjectID: uuid.New(), Role: core.RoleView, GivenBy: ada.ID},
			{ProjectID: p.ID, SubjectKind: core.SubjectUser, SubjectID: uuid.New(), Role: "admin", GivenBy: ada.ID},
		} {
			if err := db.Create(&sh).Error; err == nil {
				t.Errorf("the database took %+v", sh)
			}
		}
		other := coretest.AddGroup(t, db, "other")
		coretest.AddGroupShare(t, db, p, other, core.RoleOwner)
		if err := db.Model(&core.ProjectShare{}).Where("subject_kind = ?", core.SubjectGroup).Update("role", core.RoleEdit).Error; err != nil {
			t.Errorf("a group share from Owner to Can edit: %v", err)
		}
	})
}

// TestProjectOwners checks the owners lookup: the users and the groups
// that were given Owner, by project, users first, then groups, each by
// name, byte by byte.
func TestProjectOwners(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ada, bob, cy := coretest.AddUser(t, db, "ada"), coretest.AddUser(t, db, "Bob"), coretest.AddUser(t, db, "cy")
		g := coretest.AddGroup(t, db, "g", cy)
		admins, data := coretest.AddGroup(t, db, "admins"), coretest.AddGroup(t, db, "Data")
		p1, p2, p3 := coretest.AddProject(t, db, "p1", ada), coretest.AddProject(t, db, "p2", ada), coretest.AddProject(t, db, "p3", ada)
		p4 := coretest.AddProject(t, db, "p4", ada)
		coretest.AddUserShare(t, db, p1, ada, core.RoleOwner)
		coretest.AddUserShare(t, db, p1, bob, core.RoleOwner)
		coretest.AddUserShare(t, db, p1, cy, core.RoleEdit)
		coretest.AddGroupShare(t, db, p1, g, core.RoleEdit)
		coretest.AddGroupShare(t, db, p1, admins, core.RoleOwner)
		coretest.AddGroupShare(t, db, p1, data, core.RoleOwner)
		coretest.AddUserShare(t, db, p2, cy, core.RoleOwner)
		coretest.AddUserShare(t, db, p3, ada, core.RoleOwner)
		coretest.AddGroupShare(t, db, p4, g, core.RoleOwner)

		got, err := core.ProjectOwners(svc, []uuid.UUID{p1.ID, p2.ID, p4.ID, uuid.New()})
		if err != nil {
			t.Fatal(err)
		}
		user := func(u core.User) core.Subject {
			return core.Subject{Kind: core.SubjectUser, ID: u.ID, Name: u.Username}
		}
		group := func(g core.Group) core.Subject { return core.Subject{Kind: core.SubjectGroup, ID: g.ID, Name: g.Name} }
		want := map[uuid.UUID][]core.Subject{
			// Byte order: "Bob" < "ada", and "Data" < "admins".
			p1.ID: {user(bob), user(ada), group(data), group(admins)},
			p2.ID: {user(cy)},
			p4.ID: {group(g)},
		}
		if fmt.Sprint(got) != fmt.Sprint(want) {
			t.Errorf("owners %v, want %v", got, want)
		}
		if got, err := core.ProjectOwners(svc, nil); err != nil || len(got) != 0 {
			t.Errorf("no projects: %v, %v", got, err)
		}
	})
}

// readAll reads every page of the visible projects with the limit, and
// calls between after each page.
func readAll(t *testing.T, svc *core.Service, c core.Caller, limit int, between func(page int)) []core.VisibleProject {
	t.Helper()
	var all []core.VisibleProject
	req := core.PageRequest{Limit: &limit}
	for i := 0; ; i++ {
		p, err := svc.VisibleProjects(context.Background(), c, req)
		if err != nil {
			t.Fatalf("page %d: %v", i, err)
		}
		if len(p.Items) > limit || (p.NextCursor != "" && len(p.Items) != limit) {
			t.Fatalf("page %d has %d rows, limit %d, next %q", i, len(p.Items), limit, p.NextCursor)
		}
		all = append(all, p.Items...)
		if p.NextCursor == "" {
			return all
		}
		if between != nil {
			between(i)
		}
		req.Cursor = p.NextCursor
	}
}

func names(ps []core.VisibleProject) []string {
	out := make([]string, len(ps))
	for i, p := range ps {
		out[i] = p.Project.Name
	}
	return out
}

// TestVisibleProjects checks acceptance criterion Visible projects: the
// query returns exactly the projects the caller has a role on, with that
// role, and every project for an admin, in name order, byte by byte.
func TestVisibleProjects(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ada, bob := coretest.AddUser(t, db, "ada"), coretest.AddUser(t, db, "bob")
		g := coretest.AddGroup(t, db, "g", ada)
		other := coretest.AddGroup(t, db, "other", bob)

		want := map[string]core.Role{}
		var all []string
		add := func(name string, share func(core.Project), role core.Role) {
			p := coretest.AddProject(t, db, name, bob)
			coretest.AddUserShare(t, db, p, bob, core.RoleOwner)
			share(p)
			all = append(all, name)
			if role != "" {
				want[name] = role
			}
		}
		add("b-owned", func(p core.Project) { coretest.AddUserShare(t, db, p, ada, core.RoleOwner) }, core.RoleOwner)
		add("B-edit", func(p core.Project) { coretest.AddUserShare(t, db, p, ada, core.RoleEdit) }, core.RoleEdit)
		add("a_view", func(p core.Project) { coretest.AddUserShare(t, db, p, ada, core.RoleView) }, core.RoleView)
		add("a-group", func(p core.Project) { coretest.AddGroupShare(t, db, p, g, core.RoleEdit) }, core.RoleEdit)
		add("ab-both", func(p core.Project) {
			coretest.AddUserShare(t, db, p, ada, core.RoleView)
			coretest.AddGroupShare(t, db, p, g, core.RoleEdit)
		}, core.RoleEdit)
		add("aa-hidden", func(core.Project) {}, "")
		add("zz-other-group", func(p core.Project) { coretest.AddGroupShare(t, db, p, other, core.RoleEdit) }, "")

		got := readAll(t, svc, core.Caller{User: ada}, 2, nil)
		var gotNames []string
		for _, p := range got {
			gotNames = append(gotNames, p.Project.Name)
			if p.Role != want[p.Project.Name] {
				t.Errorf("%s: role %q, want %q", p.Project.Name, p.Role, want[p.Project.Name])
			}
		}
		var wantNames []string
		for n := range want {
			wantNames = append(wantNames, n)
		}
		slices.Sort(wantNames)
		if !slices.Equal(gotNames, wantNames) {
			t.Errorf("visible %v, want %v", gotNames, wantNames)
		}

		admin := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
		got = readAll(t, svc, admin, 3, nil)
		slices.Sort(all)
		if !slices.Equal(names(got), all) {
			t.Errorf("admin sees %v, want %v", names(got), all)
		}
		for _, p := range got {
			if p.Role != core.RoleOwner {
				t.Errorf("admin's role on %s: %q", p.Project.Name, p.Role)
			}
		}
		if got := readAll(t, svc, core.Caller{User: coretest.AddUser(t, db, "nobody")}, 10, nil); len(got) != 0 {
			t.Errorf("a user with no share sees %v", names(got))
		}
	})
}

// TestPaging checks acceptance criterion Paging on the visible-projects
// list: a list longer than one page is read to the end with no row
// missing or twice, also when rows are added and removed during the read;
// and the limit and cursor rules.
func TestPaging(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ctx := context.Background()
		ada := coretest.AddUser(t, db, "ada")
		caller := core.Caller{User: ada}
		addVisible := func(name string) core.Project {
			p := coretest.AddProject(t, db, name, ada)
			coretest.AddUserShare(t, db, p, ada, core.RoleView)
			return p
		}
		var start []string
		byName := map[string]core.Project{}
		for i := range 30 {
			n := fmt.Sprintf("p%02d", i*2)
			byName[n] = addVisible(n)
			start = append(start, n)
		}
		if got := names(readAll(t, svc, caller, 7, nil)); !slices.Equal(got, start) {
			t.Fatalf("read %v, want %v", got, start)
		}

		// Rows added during the read before and after the cursor, and a
		// row removed after it.
		var added []string
		removed := "p58"
		got := names(readAll(t, svc, caller, 7, func(page int) {
			for _, n := range []string{fmt.Sprintf("p%02d", page*2+1), fmt.Sprintf("p%02d", 99-page)} {
				addVisible(n)
				added = append(added, n)
			}
			if page == 1 {
				if err := db.Where("project_id = ?", byName[removed].ID).Delete(&core.ProjectShare{}).Error; err != nil {
					t.Fatal(err)
				}
			}
		}))
		seen := map[string]int{}
		for _, n := range got {
			seen[n]++
		}
		for n, c := range seen {
			if c != 1 {
				t.Errorf("%s read %d times", n, c)
			}
		}
		for _, n := range start {
			if seen[n] != 1 && n != removed {
				t.Errorf("%s, there from the start, was not read", n)
			}
		}
		if seen[removed] != 0 {
			t.Errorf("%s was removed before its page and was read", removed)
		}
		if !slices.IsSorted(got) {
			t.Errorf("not in order: %v", got)
		}
		for _, n := range added {
			// A row added after the cursor is read; one added before it is
			// not, which is not a row missing: it was not there when its
			// place was read.
			if n > "p60" && seen[n] != 1 {
				t.Errorf("%s, added after the cursor, was not read", n)
			}
		}

		// The default limit is 100 and the most is 500.
		for i := range 101 {
			addVisible(fmt.Sprintf("q%03d", i))
		}
		p, err := svc.VisibleProjects(ctx, caller, core.PageRequest{})
		if err != nil || len(p.Items) != core.DefaultLimit || p.NextCursor == "" {
			t.Errorf("no limit: %d rows, next %q, %v", len(p.Items), p.NextCursor, err)
		}
		for _, limit := range []int{1, core.MaxLimit} {
			if _, err := svc.VisibleProjects(ctx, caller, core.PageRequest{Limit: &limit}); err != nil {
				t.Errorf("limit %d: %v", limit, err)
			}
		}
		for _, limit := range []int{0, -1, core.MaxLimit + 1} {
			_, err := svc.VisibleProjects(ctx, caller, core.PageRequest{Limit: &limit})
			var ip *core.InvalidParameterError
			if !errors.As(err, &ip) || ip.Name != "limit" || ip.Value != fmt.Sprint(limit) || !errors.Is(err, core.ErrInvalidParameter) {
				t.Errorf("limit %d: %v, want an invalid limit", limit, err)
			}
		}
		b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
		for _, cursor := range []string{
			"not a cursor!",
			b64("not json"),
			b64(`{"l":"audit_log","k":["x","` + uuid.NewString() + `"]}`),
			b64(`{"l":"projects","k":["x"]}`),
			b64(`{"l":"projects","k":["x","not-a-uuid"]}`),
			b64(`{"l":"projects","k":["x","`+uuid.NewString()+`"]}`) + "=",
		} {
			_, err := svc.VisibleProjects(ctx, caller, core.PageRequest{Cursor: cursor})
			var ip *core.InvalidParameterError
			if !errors.As(err, &ip) || ip.Name != "cursor" || ip.Value != cursor {
				t.Errorf("cursor %q: %v, want an invalid cursor", cursor, err)
			}
		}
		if p, err := svc.VisibleProjects(ctx, caller, core.PageRequest{Cursor: b64(`{"l":"projects","k":["zzz","` + uuid.NewString() + `"]}`)}); err != nil || len(p.Items) != 0 || p.NextCursor != "" || p.Items == nil {
			t.Errorf("past the end: %+v, %v", p, err)
		}
	})
}
