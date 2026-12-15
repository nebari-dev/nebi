package server

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file read the server project list of the real
// reworked server, in-process, on each database driver of coretest, as
// push_realserver_test.go does. While the server answers listProjects or
// getProject with 501 not_implemented, each test skips at the first such
// answer; any other failure fails it.

// realListRefresh refreshes the list, skipping the test on a 501.
func realListRefresh(t *testing.T, h *harness) *ServerProjectList {
	t.Helper()
	l, err := h.svc.RefreshServerProjects(ctxT(t))
	skipIfNotBuilt(t, err, "listProjects")
	if err != nil {
		t.Fatalf("RefreshServerProjects: %v", err)
	}
	return l
}

// serverUser returns the server's user with the username.
func serverUser(t *testing.T, srv *servertest.Server, username string) core.User {
	t.Helper()
	var u core.User
	if err := srv.DB.Where("username = ?", username).First(&u).Error; err != nil {
		t.Fatalf("user %s: %v", username, err)
	}
	return u
}

// serverProjectWith inserts a project created by creator, who is its
// owner, with n versions pushed by creator, and returns it with the ID of
// its latest version.
func serverProjectWith(t *testing.T, srv *servertest.Server, name string, creator core.User, n int) (core.Project, string) {
	t.Helper()
	p := coretest.AddProject(t, srv.DB, name, creator)
	coretest.AddUserShare(t, srv.DB, p, creator, core.RoleOwner)
	line := coretest.AddVersions(t, srv.DB, p, creator, n, nil)
	return p, line[n-1].ID
}

// The list holds the projects the user has a role on, directly or through
// a group, each with the user's role, its owners and its latest version;
// a project the user cannot view is refused by GetServerProject, and a
// refresh names the links.
func TestRealServerProjectList(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		// alice is a member of team, through her token's groups claim.
		if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: srv.URL, Token: srv.Token("alice", "team")}); err != nil {
			t.Fatal(err)
		}
		if l := realListRefresh(t, h.harness); len(l.Projects) != 0 {
			t.Fatalf("a new server lists %+v", l.Projects)
		}

		alice, bob := serverUser(t, srv, "alice"), coretest.AddUser(t, srv.DB, "bob")
		var team core.Group
		if err := srv.DB.Where("name = ?", "team").First(&team).Error; err != nil {
			t.Fatal(err)
		}
		alpha, alphaLatest := serverProjectWith(t, srv, "alpha", alice, 2)
		beta, _ := serverProjectWith(t, srv, "beta", bob, 1)
		coretest.AddUserShare(t, srv.DB, beta, alice, core.RoleView)
		gamma, _ := serverProjectWith(t, srv, "gamma", bob, 1)
		coretest.AddGroupShare(t, srv.DB, gamma, team, core.RoleEdit)
		hidden, _ := serverProjectWith(t, srv, "hidden", bob, 1)

		p, _ := h.createProject("mine", "python >=3.12")
		h.linkOnly(p, alpha.ID.String())

		l := realListRefresh(t, h.harness)
		var got []string
		for _, sp := range l.Projects {
			got = append(got, fmt.Sprintf("%s %s %v %d", sp.Name, sp.Role, ownerNames(sp.Owners), sp.VersionCount))
		}
		want := []string{"alpha owner [alice] 2", "beta view [bob] 1", "gamma edit [bob] 1"}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("list %v, want %v", got, want)
		}
		a := l.Projects[0]
		if a.ID != alpha.ID.String() || a.LatestVersionID != alphaLatest || a.LatestPushedBy != "alice" ||
			!reflect.DeepEqual(a.LocalProjects, []LocalProjectRef{{ID: p.ID, Name: "mine"}}) {
			t.Fatalf("alpha %+v", a)
		}
		if link := h.linkOf(p.ID); link.ServerProjectName != "alpha" {
			t.Fatalf("the link's server project name is %q", link.ServerProjectName)
		}
		if got := h.svcList(t, "  ALP "); !reflect.DeepEqual(names(got), []string{"alpha"}) {
			t.Fatalf("search %v", names(got))
		}

		one, err := h.svc.GetServerProject(ctxT(t), beta.ID.String())
		skipIfNotBuilt(t, err, "getProject")
		if err != nil || one.Name != "beta" || one.Role != RoleView {
			t.Fatalf("GetServerProject(beta) = %+v, %v", one, err)
		}
		_, err = h.svc.GetServerProject(ctxT(t), hidden.ID.String())
		mustErr(t, err, ErrForbidden)
		_, err = h.svc.GetServerProject(ctxT(t), uuid.NewString())
		mustErr(t, err, ErrServerProjectNotFound)

		// Access removed: the next refresh drops the project.
		if err := srv.DB.Where("project_id = ? AND subject_id = ?", beta.ID, alice.ID).Delete(&core.ProjectShare{}).Error; err != nil {
			t.Fatal(err)
		}
		if got := names(realListRefresh(t, h.harness)); !reflect.DeepEqual(got, []string{"alpha", "gamma"}) {
			t.Fatalf("after the share was removed: %v", got)
		}
	})
}

// svcList is ListServerProjects with the network forbidden.
func (h *linkHarness) svcList(t *testing.T, search string) *ServerProjectList {
	t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	l, err := h.svc.ListServerProjects(ctxT(t), ListServerProjectsOptions{Search: search})
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// A list longer than the largest page is read to its last page.
func TestRealServerProjectListPages(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		realListRefresh(t, h.harness)
		alice := serverUser(t, srv, "alice")
		var want []string
		for i := range pageLimit + 1 {
			name := fmt.Sprintf("p%03d", i)
			serverProjectWith(t, srv, name, alice, 1)
			want = append(want, name)
		}
		// The server pages by pageLimit at most, so this took two pages.
		if got := names(realListRefresh(t, h.harness)); !reflect.DeepEqual(got, want) {
			t.Fatalf("%d projects listed, want %d", len(got), len(want))
		}
	})
}

// A dummy server lists every project, with the role owner, to a user who
// connected in an admin group, and none to a user in no group.
func TestRealServerProjectListDummyAdmin(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admin"}})
		bob := coretest.AddUser(t, srv.DB, "bob")
		serverProjectWith(t, srv, "theirs", bob, 1)

		plain := newHarness(t)
		if _, err := plain.svc.Connect(ctxT(t), ConnectRequest{URL: srv.URL, Username: "dev"}); err != nil {
			t.Fatal(err)
		}
		if l := realListRefresh(t, plain); len(l.Projects) != 0 {
			t.Fatalf("a user in no group lists %+v", l.Projects)
		}

		h := newHarness(t)
		conn, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: srv.URL, Username: "Alice", Groups: []string{"admin"}})
		if err != nil {
			t.Fatal(err)
		}
		if conn.Auth != AuthDummy || conn.Username != "alice" || conn.DummyUser != "alice" || !reflect.DeepEqual(conn.DummyGroups, []string{"admin"}) {
			t.Fatalf("connection %s", describe(conn))
		}
		l := realListRefresh(t, h)
		if len(l.Projects) != 1 || l.Projects[0].Role != RoleOwner || !reflect.DeepEqual(ownerNames(l.Projects[0].Owners), []string{"bob"}) {
			t.Fatalf("list %+v", l.Projects)
		}
		one, err := h.svc.GetServerProject(ctxT(t), l.Projects[0].ID)
		skipIfNotBuilt(t, err, "getProject")
		if err != nil || one.Name != "theirs" || one.Role != RoleOwner {
			t.Fatalf("GetServerProject = %+v, %v", one, err)
		}
	})
}
