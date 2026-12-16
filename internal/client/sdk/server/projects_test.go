package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// The list after a connect: the projects the user can view, ordered by
// name, with every field of an entry, the linked local projects and the
// time it was read, all answered with no network call.
func TestServerProjectListAfterConnect(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	if l := h.listed(""); len(l.Projects) != 0 || l.SyncedAt == nil || !l.SyncedAt.Equal(h.clock.Now()) {
		t.Fatalf("the first list: %+v", l)
	}

	beta := h.serverProject("beta", 2)
	alpha := h.serverProject("alpha", 1)
	hidden := h.serverProject("hidden", 1)
	h.fake.deny(hidden, true)
	h.fake.addProject("empty") // no line: a server never lists it
	h.list.setRole(beta, apigen.RoleView)
	h.list.setOwners(beta, userOwner(apigen.UserRef{ID: uuid.NewString(), Username: "carol"}), userOwner(apigen.UserRef{ID: uuid.NewString(), Username: "dave"}))
	p, _ := h.createProject("mine", "python >=3.12")
	h.linkOnly(p, beta)

	h.clock.Advance(time.Minute)
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: h.ts.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	l := h.listed("")
	if got := names(l); !reflect.DeepEqual(got, []string{"alpha", "beta"}) {
		t.Fatalf("names %v", got)
	}
	if l.SyncedAt == nil || !l.SyncedAt.Equal(h.clock.Now()) {
		t.Fatalf("synced at %v, want %v", l.SyncedAt, h.clock.Now())
	}
	a, b := l.Projects[0], l.Projects[1]
	line := h.fake.line(beta)
	if a.ID != alpha || a.Role != RoleOwner || !reflect.DeepEqual(ownerNames(a.Owners), []string{"bob"}) || a.VersionCount != 1 || len(a.LocalProjects) != 0 || a.LocalProjects == nil {
		t.Fatalf("alpha %+v", a)
	}
	if b.ID != beta || b.Role != RoleView || !reflect.DeepEqual(ownerNames(b.Owners), []string{"carol", "dave"}) || b.VersionCount != 2 ||
		b.LatestVersionID != line[1] || b.LatestDescription != "beta version" || b.LatestPushedBy != "bob" ||
		!b.LatestPushedAt.Equal(h.clock.Now().Add(-time.Minute)) || b.CreatedAt.IsZero() {
		t.Fatalf("beta %+v", b)
	}
	if !reflect.DeepEqual(b.LocalProjects, []LocalProjectRef{{ID: p.ID, Name: "mine"}}) {
		t.Fatalf("beta's local projects %+v", b.LocalProjects)
	}
	raw, err := json.Marshal(l)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"local_projects":[]`) || !strings.Contains(string(raw), `"owners":[{"kind":"user","id":"`) {
		t.Fatalf("JSON %s", raw)
	}
	// The refresh asked for the largest page and verified the connection.
	for _, n := range h.list.askedLimits() {
		if n != pageLimit {
			t.Fatalf("limits %v", h.list.askedLimits())
		}
	}
	if got := h.net.count(h.ts.host(), "/api/v1/auth/me"); got < 2 {
		t.Fatalf("auth/me was asked %d times", got)
	}
}

// A list longer than a page is read to its last page.
func TestServerProjectListPages(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.fake.setPageSize(2)
	var want []string
	for i := range 7 {
		name := fmt.Sprintf("p%02d", i)
		h.serverProject(name, 1)
		want = append(want, name)
	}
	before := h.fake.count("listProjects")
	l := h.mustRefresh()
	if got := names(l); !reflect.DeepEqual(got, want) {
		t.Fatalf("names %v", got)
	}
	if got := h.fake.count("listProjects") - before; got != 4 {
		t.Fatalf("%d pages read, want 4", got)
	}
}

// A refresh that fails, at the first page or a later one, or at the
// verification, leaves the copy and the time it was read as they were, and
// returns the error the design names.
func TestServerProjectListFailedRefreshKeepsCopy(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.fake.setPageSize(1)
	h.serverProject("a", 1)
	h.serverProject("b", 1)
	h.mustRefresh()
	h.serverProject("c", 1)
	h.clock.Advance(time.Minute)
	before := h.copyState()

	refuseAt := func(page int, r *refusal) {
		h.fake.setRefuse(func(op, _ string, cursor *string) *refusal {
			if op != "listProjects" || (page == 1) != (cursor == nil) {
				return nil
			}
			return r
		})
	}
	cases := []struct {
		name string
		page int
		r    *refusal
		want error
	}{
		{"first page 500", 1, &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}, ErrUnsupportedServer},
		{"later page 500", 2, &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}, ErrUnsupportedServer},
		{"later page 503", 2, &refusal{status: http.StatusServiceUnavailable, code: apigen.ErrorCodeInternalError}, ErrUnreachable},
		{"later page 422", 2, invalidParameter("cursor", "x"), ErrUnsupportedServer},
		{"not built", 1, &refusal{status: http.StatusNotImplemented, code: apigen.ErrorCodeNotImplemented}, ErrUnsupportedServer},
	}
	for _, tc := range cases {
		refuseAt(tc.page, tc.r)
		_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		mustErr(t, err, tc.want)
		var se *ServerError
		if tc.want == ErrUnsupportedServer && (!errors.As(err, &se) || se.Status != tc.r.status) {
			t.Fatalf("%s: %v does not carry the server's answer", tc.name, err)
		}
		if after := h.copyState(); after != before {
			t.Fatalf("%s changed the copy:\n%s\nwant\n%s", tc.name, after, before)
		}
	}
	h.fake.setRefuse(nil)

	// A server that cannot be reached, at the verification.
	h.ts.down.Store(true)
	_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
	mustErr(t, err, ErrUnreachable)
	if h.harness.row().UnreachableSince == nil {
		t.Fatal("UnreachableSince is not set")
	}
	if after := h.copyState(); after != before {
		t.Fatalf("an unreachable server changed the copy:\n%s", after)
	}
	// The copy is still read, with no network call.
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"a", "b"}) {
		t.Fatalf("names %v", got)
	}
	h.ts.down.Store(false)
	if got := names(h.mustRefresh()); !reflect.DeepEqual(got, []string{"a", "b", "c"}) {
		t.Fatalf("names %v", got)
	}
	if row := h.harness.row(); row.UnreachableSince != nil || row.ProjectsSyncedAt == nil || !row.ProjectsSyncedAt.Equal(h.clock.Now()) {
		t.Fatalf("after a refresh that succeeded: %+v", row)
	}
}

// A server whose cursors never end, or come back, or whose list is longer
// than one read holds, is not one the client can use, and the copy stays.
func TestServerProjectListCursorBounds(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.serverProject("a", 1)
	h.mustRefresh()
	before := h.copyState()
	entry := func() apigen.Project {
		h.fake.mu.Lock()
		defer h.fake.mu.Unlock()
		for _, p := range h.fake.projects {
			return h.fake.projectOf(p)
		}
		return apigen.Project{}
	}()

	cases := map[string]func(cursor *string) (apigen.ListProjectsResponseObject, bool){
		"same cursor": func(*string) (apigen.ListProjectsResponseObject, bool) {
			return apigen.ListProjects200JSONResponse{Projects: []apigen.Project{}, NextCursor: "again"}, true
		},
		"cycle": func(cursor *string) (apigen.ListProjectsResponseObject, bool) {
			next := map[string]string{"": "one", "one": "two", "two": "one"}[deref(cursor)]
			return apigen.ListProjects200JSONResponse{Projects: []apigen.Project{}, NextCursor: next}, true
		},
		"never ends": func(cursor *string) (apigen.ListProjectsResponseObject, bool) {
			return apigen.ListProjects200JSONResponse{Projects: []apigen.Project{}, NextCursor: deref(cursor) + "x"}, true
		},
		"same project twice": func(cursor *string) (apigen.ListProjectsResponseObject, bool) {
			next := ""
			if cursor == nil {
				next = "one"
			}
			return apigen.ListProjects200JSONResponse{Projects: []apigen.Project{entry}, NextCursor: next}, true
		},
		"projects null": func(*string) (apigen.ListProjectsResponseObject, bool) {
			return apigen.ListProjectsdefaultJSONResponse{StatusCode: http.StatusOK}, true
		},
	}
	// The bounds of one read of a list, lowered so "never ends" ends soon.
	h.svc.listBounds.pages = 20
	for name, answer := range cases {
		h.list.setAnswer(answer)
		start := h.fake.count("listProjects")
		_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		mustErr(t, err, ErrUnsupportedServer)
		if after := h.copyState(); after != before {
			t.Fatalf("%s changed the copy", name)
		}
		if name == "never ends" {
			if got := h.fake.count("listProjects") - start; got != h.svc.listBounds.pages {
				t.Fatalf("%d pages read, want %d", got, h.svc.listBounds.pages)
			}
		}
	}

	// More projects than one read holds.
	h.list.setAnswer(nil)
	h.serverProject("b", 1)
	h.serverProject("c", 1)
	h.svc.listBounds.entries = 2
	_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
	mustErr(t, err, ErrUnsupportedServer)
	if after := h.copyState(); after != before {
		t.Fatal("a list past the bound changed the copy")
	}
}

// Every entry is checked before the copy is written: a server that breaks
// the spec in one entry changes nothing.
func TestServerProjectListRefusesBadEntries(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	id := h.serverProject("good", 1)
	h.serverProject("other", 1)
	h.mustRefresh()
	before := h.copyState()
	cases := map[string]func(p *apigen.Project){
		"non-ASCII name": func(p *apigen.Project) { p.Name = "café" },
		"uppercase name": func(p *apigen.Project) { p.Name = "Good" },
		"empty name":     func(p *apigen.Project) { p.Name = "" },
		"quote in name":  func(p *apigen.Project) { p.Name = "a'; DROP TABLE client_server_projects; --" },
		"ID not a UUID":  func(p *apigen.Project) { p.ID = "../../etc" },
		"empty ID":       func(p *apigen.Project) { p.ID = "" },
		"unknown role":   func(p *apigen.Project) { p.Role = "admin" },
		"no version":     func(p *apigen.Project) { p.LatestVersion.ID = "" },
		"bad version ID": func(p *apigen.Project) { p.LatestVersion.ID = strings.Repeat("Z", 64) },
		"no versions":    func(p *apigen.Project) { p.VersionCount = 0 },
		"no owners":      func(p *apigen.Project) { p.Owners = []apigen.Subject{} },
		"owners null":    func(p *apigen.Project) { p.Owners = nil },
		"no creation time": func(p *apigen.Project) {
			p.CreatedAt = time.Time{}
		},
		"no push time": func(p *apigen.Project) { p.LatestVersion.PushedAt = time.Time{} },
		"long description": func(p *apigen.Project) {
			p.LatestVersion.Description = strings.Repeat("é", artifact.MaxDescriptionLen+1)
		},
		"NUL in description": func(p *apigen.Project) { p.LatestVersion.Description = "a\x00b" },
		"NUL in an owner": func(p *apigen.Project) {
			p.Owners = append(p.Owners, userOwner(apigen.UserRef{ID: uuid.NewString(), Username: "carol\x00"}))
		},
		"NUL in the pusher": func(p *apigen.Project) { p.LatestVersion.PushedBy.Username = "\x00" },
		"long owner": func(p *apigen.Project) {
			p.Owners[0].Name = strings.Repeat("a", maxUsernameBytes+1)
		},
		"owner of no kind": func(p *apigen.Project) { p.Owners[0].Kind = "team" },
		"owner ID not a UUID": func(p *apigen.Project) {
			p.Owners[0].ID = "1"
		},
		"long group owner": func(p *apigen.Project) {
			p.Owners = append(p.Owners, apigen.Subject{Kind: apigen.SubjectKindGroup, ID: uuid.NewString(), Name: strings.Repeat("g", maxGroupNameBytes+1)})
		},
		"long pusher": func(p *apigen.Project) {
			p.LatestVersion.PushedBy.Username = strings.Repeat("a", maxUsernameBytes+1)
		},
	}
	for name, edit := range cases {
		h.list.setEdit(func(p *apigen.Project) {
			if p.ID == id {
				edit(p)
			}
		})
		_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		mustErr(t, err, ErrUnsupportedServer)
		if after := h.copyState(); after != before {
			t.Fatalf("%s changed the copy", name)
		}
	}
	h.list.setEdit(nil)
	if got := names(h.mustRefresh()); !reflect.DeepEqual(got, []string{"good", "other"}) {
		t.Fatalf("names %v", got)
	}
}

// What the server can send is kept as it is: a description of
// artifact.MaxDescriptionLen characters, and control characters in a
// description or a username, which the server stores (a client escapes them
// where it shows them).
func TestServerProjectListKeepsServerText(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	id := h.serverProject("demo", 1)
	long := strings.Repeat("é", artifact.MaxDescriptionLen)
	odd := "line one\nline two\r\n\x1b[31mred\x1b[0m\u202e"
	user := "eve\x1b]0;title\x07"
	for _, desc := range []string{long, odd} {
		h.list.setEdit(func(p *apigen.Project) {
			p.LatestVersion.Description = desc
			p.LatestVersion.PushedBy.Username = user
			p.Owners = []apigen.Subject{userOwner(apigen.UserRef{ID: uuid.NewString(), Username: user})}
		})
		l := h.mustRefresh()
		got := l.Projects[0]
		if got.ID != id || got.LatestDescription != desc || got.LatestPushedBy != user || !reflect.DeepEqual(ownerNames(got.Owners), []string{user}) {
			t.Fatalf("stored %q by %q, owners %q", got.LatestDescription, got.LatestPushedBy, got.Owners)
		}
	}
	h.list.setEdit(nil)
}

// The pages one refresh reads are bounded in bytes in all: a server that
// sends more, even one small page at a time, is not one the client can
// use, and the copy stays.
func TestServerProjectListByteBound(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.fake.setPageSize(1)
	for i := range 4 {
		h.serverProject(fmt.Sprintf("p%d", i), 1)
	}
	h.mustRefresh()
	before := h.copyState()
	h.list.setEdit(func(p *apigen.Project) { p.LatestVersion.Description = strings.Repeat("x", 3000) })
	// Each page is about 3.5 KB: three fit, four do not.
	h.svc.projectListBytes = 12_000
	_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
	mustErr(t, err, ErrUnsupportedServer)
	if after := h.copyState(); after != before {
		t.Fatal("a list past the byte bound changed the copy")
	}
	h.svc.projectListBytes = 16_000
	if l := h.mustRefresh(); len(l.Projects) != 4 {
		t.Fatalf("%d projects", len(l.Projects))
	}
}

// A user in a response is stored by username: an email the server sends
// next to it is not stored.
func TestServerProjectListStoresNoEmail(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	id := h.serverProject("demo", 1)
	latest := h.fake.line(id)[0]
	inner := h.ts.stub.Handler("/api/v1")
	h.ts.answer(func(w http.ResponseWriter, r *http.Request) {
		if !strings.HasSuffix(r.URL.Path, "/projects") {
			// The answer replaces the test server's handler, so the caller
			// is read here, as the test server does.
			if user, _, ok := apitest.DummyCaller(r); ok {
				r = r.WithContext(context.WithValue(r.Context(), identityKey{}, authtest.Identity{Username: user}))
			}
			inner.ServeHTTP(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"projects":[{"id":%q,"name":"demo","role":"owner","version_count":1,"created_at":"2026-12-01T00:00:00Z",
			"owners":[{"kind":"user","id":%q,"name":"carol","email":"carol@example.com"}],
			"latest_version":{"id":%q,"pushed_at":"2026-12-01T00:00:00Z","pushed_by":{"id":%q,"username":"dave","email":"dave@example.com"}}}],
			"next_cursor":""}`, id, uuid.NewString(), latest, uuid.NewString())
	})
	l := h.mustRefresh()
	if len(l.Projects) != 1 || !reflect.DeepEqual(ownerNames(l.Projects[0].Owners), []string{"carol"}) || l.Projects[0].LatestPushedBy != "dave" {
		t.Fatalf("list %+v", l)
	}
	var rows []map[string]any
	if err := h.db.Table(ServerProject{}.TableName()).Find(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if raw := fmt.Sprint(rows); strings.Contains(raw, "@") {
		t.Fatalf("an email is stored: %s", raw)
	}
}

// Search matches the name only, ignoring case and the spaces around the
// query, literally, and an empty or blank query keeps every project.
func TestServerProjectListSearch(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	if l := h.listed("anything"); l.Projects == nil || len(l.Projects) != 0 {
		t.Fatalf("an empty copy: %+v", l)
	}
	for _, name := range []string{"data_science", "data-tools", "web.app", "geo"} {
		h.serverProject(name, 1)
	}
	desc := h.serverProject("other", 1)
	h.fake.commit(desc, testManifest("other", "numpy"), "DATA in the description")
	h.mustRefresh()
	cases := map[string][]string{
		"":             {"data-tools", "data_science", "geo", "other", "web.app"},
		"   ":          {"data-tools", "data_science", "geo", "other", "web.app"},
		"data":         {"data-tools", "data_science"},
		"  DATA ":      {"data-tools", "data_science"},
		" Data　":       {"data-tools", "data_science"},
		"_":            {"data_science"},
		".":            {"web.app"},
		"%":            {},
		"d%a":          {},
		"é":            {},
		"ＤＡＴＡ":         {},
		"data science": {},
		"geo ":         {"geo"},
	}
	for q, want := range cases {
		l := h.listed(q)
		if got := names(l); !reflect.DeepEqual(got, want) {
			t.Errorf("search %q = %v, want %v", q, got, want)
		}
		if l.SyncedAt == nil {
			t.Errorf("search %q has no SyncedAt", q)
		}
	}
}

// The order is by name, ignoring case, then by ID.
func TestSearchProjectsOrder(t *testing.T) {
	t.Parallel()
	rows := []ServerProject{{ID: "3", Name: "b"}, {ID: "2", Name: "B"}, {ID: "1", Name: "a"}, {ID: "0", Name: "b"}}
	got := []string{}
	for _, r := range searchProjects(rows, " B ") {
		got = append(got, r.ID+r.Name)
	}
	if want := []string{"0b", "2B", "3b"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("order %v, want %v", got, want)
	}
}

// With no connection the list is ErrNotConnected, and a disconnect empties
// the copy with no network call.
func TestServerProjectListDisconnect(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.serverProject("demo", 1)
	h.mustRefresh()
	h.net.forbid.Store(true)
	if err := h.svc.Disconnect(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	_, err := h.svc.ListServerProjects(ctxT(t), ListServerProjectsOptions{})
	mustErr(t, err, ErrNotConnected)
	h.net.forbid.Store(false)
	_, err = h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
	mustErr(t, err, ErrNotConnected)
	_, err = h.svc.GetServerProject(ctxT(t), uuid.NewString())
	mustErr(t, err, ErrNotConnected)
	var n int64
	h.db.Model(&ServerProject{}).Count(&n)
	if n != 0 {
		t.Fatalf("%d rows left in the copy", n)
	}
}

// Connecting to another server replaces the copy with that server's list,
// and connecting again to the same one empties it first: a connect whose
// refresh fails leaves no copy and no last-synced time.
func TestServerProjectListReplacedConnection(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.serverProject("first", 1)
	h.mustRefresh()

	other := newTestServer(t, apigen.AuthTypeDummy)
	otherFake := newFakeServer(other, h.clock.Now)
	installProjectList(other, otherFake)
	id := otherFake.addProject("second")
	otherFake.commit(id, testManifest("second"), "")
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: other.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"second"}) {
		t.Fatalf("names on the other server %v", got)
	}

	h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
		if op == "listProjects" {
			return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
		}
		return nil
	})
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: h.ts.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	l := h.listed("")
	if len(l.Projects) != 0 || l.SyncedAt != nil {
		t.Fatalf("after a connect whose refresh failed: %+v", l)
	}
}

// A refresh in another process whose copy another refresh replaced while
// it read reads the list again instead of storing what it read over the
// newer copy, and one whose connection was replaced while it read stores
// nothing.
func TestServerProjectListStaleRefresh(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	old := h.serverProject("old", 1)
	other := h.newService()

	// The slow refresh, in another process, reads a list with "old" only.
	read, release := h.stallAnswer("listProjects")
	slow := make(chan error, 1)
	go func() {
		_, err := other.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		slow <- err
	}()
	<-read
	h.clock.Advance(time.Second)
	h.serverProject("new", 1)
	if got := names(h.mustRefresh()); !reflect.DeepEqual(got, []string{"new", "old"}) {
		t.Fatalf("names %v", got)
	}
	h.fake.deleteProject(old)
	reads := h.fake.count("listProjects")
	release()
	if err := wait(t, slow, "the slow refresh to end"); err != nil {
		t.Fatalf("the slow refresh: %v", err)
	}
	// It found the copy changed, and read the list again.
	if got := h.fake.count("listProjects") - reads; got != 1 {
		t.Fatalf("the slow refresh read %d pages after it was released, want 1", got)
	}
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"new"}) {
		t.Fatalf("names after the slow refresh %v", got)
	}

	// The connection is replaced while a refresh reads.
	started, release := h.holdListRequest()
	go func() {
		_, err := other.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		slow <- err
	}()
	wait(t, started, "the slow refresh")
	h.serverProject("third", 1)
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: h.ts.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	replaced := h.copyState()
	release()
	mustErr(t, wait(t, slow, "the slow refresh to end"), ErrNotConnected)
	if after := h.copyState(); after != replaced {
		t.Fatalf("a refresh of the replaced connection wrote the copy:\n%s\nwant\n%s", after, replaced)
	}
	h.net.onRequest(nil)
}

// The order of the writes to the copy does not depend on the clock: after
// the clock is set back, a refresh still stores what it read, and the
// last-synced time is the new clock's.
func TestServerProjectListClockSetBack(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.serverProject("first", 1)
	h.mustRefresh()
	h.clock.Advance(-time.Hour)
	h.serverProject("second", 1)
	l := h.mustRefresh()
	if got := names(l); !reflect.DeepEqual(got, []string{"first", "second"}) {
		t.Fatalf("names after the clock was set back %v", got)
	}
	if l.SyncedAt == nil || !l.SyncedAt.Equal(h.clock.Now()) {
		t.Fatalf("synced at %v, want %v", l.SyncedAt, h.clock.Now())
	}
	// GetServerProject writes its row too.
	h.clock.Advance(-time.Hour)
	third := h.serverProject("third", 1)
	if _, err := h.svc.GetServerProject(ctxT(t), third); err != nil {
		t.Fatal(err)
	}
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"first", "second", "third"}) {
		t.Fatalf("names after GetServerProject %v", got)
	}
}

// A GetServerProject that read a project before a refresh that began
// earlier stored a list without it (the project was deleted in between)
// does not bring the project back: it reads the server again, finds the
// project gone and leaves it out of the copy.
func TestGetServerProjectAfterNewerRefresh(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.serverProject("kept", 1)
	id := h.serverProject("deleted", 1)
	h.mustRefresh()

	// The refresh begins, and its request waits before the server reads
	// the list.
	listHeld, releaseList := h.holdListRequest()
	refreshed := make(chan error, 1)
	go func() {
		_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
		refreshed <- err
	}()
	wait(t, listHeld, "the refresh's request")
	h.net.onRequest(nil)

	// GetServerProject begins after it, and reads the project.
	h.clock.Advance(time.Second)
	read, releaseGet := h.stallAnswer("getProject")
	got := make(chan error, 1)
	go func() {
		_, err := h.svc.GetServerProject(ctxT(t), id)
		got <- err
	}()
	<-read

	// The project is deleted, and the refresh reads and stores the list.
	h.fake.deleteProject(id)
	releaseList()
	if err := wait(t, refreshed, "the refresh"); err != nil {
		t.Fatal(err)
	}
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"kept"}) {
		t.Fatalf("names after the refresh %v", got)
	}
	releaseGet()
	mustErr(t, wait(t, got, "GetServerProject"), ErrServerProjectNotFound)
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"kept"}) {
		t.Fatalf("GetServerProject brought a deleted project back: %v", got)
	}
}

// A GetServerProject whose copy other writes keep changing reads the
// server at most maxRefreshAttempts times, then returns its last answer
// and leaves the copy as those writes made it.
func TestGetServerProjectGivesUp(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	id := h.serverProject("demo", 1)
	h.mustRefresh()
	h.list.setEdit(func(p *apigen.Project) {
		// Another write to the copy for every read of the project.
		if err := h.db.Model(&Connection{}).Where("1 = 1").
			UpdateColumn("projects_revision", gorm.Expr("projects_revision + 1")).Error; err != nil {
			t.Error(err)
		}
		p.LatestVersion.Description = "read by GetServerProject"
	})
	before := h.fake.count("getProject")
	p, err := h.svc.GetServerProject(ctxT(t), id)
	h.list.setEdit(nil)
	if err != nil || p.LatestDescription != "read by GetServerProject" {
		t.Fatalf("GetServerProject = %+v, %v", p, err)
	}
	if n := h.fake.count("getProject") - before; n != maxRefreshAttempts {
		t.Fatalf("%d reads, want %d", n, maxRefreshAttempts)
	}
	if l := h.listed(""); l.Projects[0].LatestDescription == "read by GetServerProject" {
		t.Fatal("the copy was written after another write changed it")
	}
}

// Refreshes that run at the same time all succeed and leave one copy.
func TestServerProjectListConcurrentRefreshes(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	h.fake.setPageSize(3)
	for i := range 10 {
		h.serverProject(fmt.Sprintf("p%d", i), 1)
	}
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
			errs <- err
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	if l := h.listed(""); len(l.Projects) != 10 {
		t.Fatalf("%d projects", len(l.Projects))
	}
}

// A refresh of the list updates the links on the server: the name of a
// renamed project, the copy of a project whose latest version moved, and
// the status of one that is gone, no longer shared or shared again. A link
// whose project did not change is not refreshed, and one on another server
// is not touched.
func TestServerProjectListUpdatesLinks(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	moved, _, movedID := h.linkedProject("moved", "python >=3.12")
	same, _, sameID := h.linkedProject("same", "python >=3.12")
	gone, _, goneID := h.linkedProject("gone", "python >=3.12")
	denied, _, deniedID := h.linkedProject("denied", "python >=3.12")
	h.mustRefresh()

	elsewhere, _ := h.createProject("elsewhere", "python >=3.12")
	var elsewhereLink *ProjectLink
	if err := h.db.Transaction(func(tx *gorm.DB) error {
		var err error
		elsewhereLink, err = createLink(tx, newLink{ProjectID: elsewhere.ID, ServerURL: "https://other.example.com", ServerProjectID: sameID, ServerProjectName: "kept"}, h.clock.Now())
		return err
	}); err != nil {
		t.Fatal(err)
	}

	h.fake.renameProject(sameID, "renamed")
	b2 := h.fake.commit(movedID, testManifest("moved", "numpy"), "from a teammate")
	h.fake.deleteProject(goneID)
	h.fake.deny(deniedID, true)
	sameLink := h.linkOf(same.ID)
	before := h.fake.count("listTags")
	h.clock.Advance(time.Minute)

	l := h.mustRefresh()
	if got := names(l); !reflect.DeepEqual(got, []string{"moved", "renamed"}) {
		t.Fatalf("names %v", got)
	}
	if got := h.linkOf(same.ID); got.ServerProjectName != "renamed" || !timePtrEqual(got.SyncedAt, sameLink.SyncedAt) {
		t.Fatalf("the renamed project's link %+v", *got)
	}
	if got := h.fake.count("listTags") - before; got != 3 {
		t.Fatalf("%d links refreshed, want 3 (moved, gone, denied)", got)
	}
	if ps := h.sync(moved.ID); ps.State != StateBehind || len(ps.Missing) != 1 || ps.Missing[0].ID != b2.ID {
		t.Fatalf("the moved project: %+v", ps)
	}
	if ps := h.sync(gone.ID); ps.State != StateGone {
		t.Fatalf("the deleted project: %+v", ps)
	}
	if ps := h.sync(denied.ID); ps.State != StateDenied {
		t.Fatalf("the project no longer shared: %+v", ps)
	}
	if got := h.linkOf(gone.ID); got.ServerProjectName != "gone" {
		t.Fatalf("the deleted project's link lost its name: %+v", *got)
	}
	if got, err := linkByID(h.db, elsewhereLink.ID); err != nil || got.ServerProjectName != "kept" || got.SyncedAt != nil {
		t.Fatalf("the link on another server: %+v, %v", got, err)
	}

	// Shared again: the list refresh marks the link ok.
	h.fake.deny(deniedID, false)
	h.mustRefresh()
	if ps := h.sync(denied.ID); ps.State != StateInSync {
		t.Fatalf("the project shared again: %+v", ps)
	}
	// Nothing changed: no link is refreshed.
	before = h.fake.count("listTags")
	h.mustRefresh()
	if got := h.fake.count("listTags") - before; got != 1 {
		t.Fatalf("%d links refreshed, want 1 (gone)", got)
	}
}

// A link refresh that fails does not fail the refresh of the list.
func TestServerProjectListLinkRefreshFailure(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	p, _, id := h.linkedProject("demo", "python >=3.12")
	h.fake.commit(id, testManifest("demo", "numpy"), "")
	h.fake.setTamper(func(v *apigen.VersionWithFiles) { v.Lock += "x" })
	if l := h.mustRefresh(); len(l.Projects) != 1 {
		t.Fatalf("list %+v", l)
	}
	if ps := h.sync(p.ID); ps.State != StateBehind {
		t.Fatalf("after the refresh: %+v", ps)
	}
}

// The refreshes of linked projects that follow a refresh of the list stop
// at the first that finds the server unreachable, the credentials expired
// or the connection gone: the others would fail the same way.
func TestServerProjectListLinkRefreshesStop(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		// refuse runs at each request of a link refresh.
		refuse func(h *listHarness) *refusal
		// list is the error of the refresh of the list.
		list error
		// stopped says that the first link refresh met the error.
		stopped func(h *listHarness) bool
	}{
		{"unreachable", func(*listHarness) *refusal {
			return &refusal{status: http.StatusServiceUnavailable, code: apigen.ErrorCodeInternalError}
		}, nil, func(h *listHarness) bool { return h.harness.row().UnreachableSince != nil }},
		{"credentials expired", func(*listHarness) *refusal {
			return &refusal{status: http.StatusUnauthorized, code: apigen.ErrorCodeUnauthorized}
		}, nil, func(h *listHarness) bool { return h.harness.row().AuthExpired }},
		{"connection gone", func(h *listHarness) *refusal {
			// The next request of this link refresh finds the connection
			// removed.
			if len(h.harness.rows()) == 1 {
				if err := h.svc.Disconnect(ctxT(h.t)); err != nil {
					h.t.Error(err)
				}
			}
			return nil
		}, ErrNotConnected, func(h *listHarness) bool { return len(h.harness.rows()) == 0 }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newListHarness(t, apigen.AuthTypeOIDC)
			var ids []string
			for _, name := range []string{"one", "two", "three"} {
				_, _, id := h.linkedProject(name, "python >=3.12")
				h.fake.commit(id, testManifest(name, "numpy"), "from a teammate")
				ids = append(ids, id)
			}
			h.svc.linkLocks.Clear()
			var refused []string
			var mu sync.Mutex
			h.fake.setRefuse(func(op, id string, _ *string) *refusal {
				if id == "" || op == "getProject" {
					return nil
				}
				mu.Lock()
				defer mu.Unlock()
				if len(refused) == 0 {
					refused = append(refused, id)
					return tc.refuse(h)
				}
				if id != refused[len(refused)-1] {
					refused = append(refused, id)
				}
				return tc.refuse(h)
			})
			_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
			if tc.list == nil && err != nil {
				t.Fatalf("RefreshServerProjects: %v", err)
			}
			if tc.list != nil {
				mustErr(t, err, tc.list)
			}
			if !tc.stopped(h) {
				t.Fatal("the first link refresh did not meet the error")
			}
			locked := 0
			h.svc.linkLocks.Range(func(any, any) bool { locked++; return true })
			if locked != 1 {
				t.Fatalf("%d links refreshed, want 1", locked)
			}
			mu.Lock()
			defer mu.Unlock()
			if len(refused) != 1 {
				t.Fatalf("the server was asked about %d linked projects, want 1", len(refused))
			}
		})
	}
}

// A first push adds the project to the list, linked to the pushed project.
func TestServerProjectListAfterFirstPush(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	realClock(h.linkHarness)
	p, _ := h.createProject("demo", "python >=3.12")
	h.mustPush(PushRequest{ProjectID: p.ID})
	l := h.listed("")
	if len(l.Projects) != 1 || l.Projects[0].Name != "demo" ||
		!reflect.DeepEqual(l.Projects[0].LocalProjects, []LocalProjectRef{{ID: p.ID, Name: "demo"}}) {
		t.Fatalf("list after the first push: %+v", l)
	}
}

// Expired credentials do not hide the list, and a refresh with them is
// ErrAuthExpired; a signed-in connection lists, and so does a token one.
func TestServerProjectListAuth(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeOIDC)
	h.serverProject("demo", 1)
	h.mustRefresh()
	before := h.copyState()
	h.ts.revoke(h.token)
	_, err := h.svc.RefreshServerProjects(ctxT(t), ListServerProjectsOptions{})
	mustErr(t, err, ErrAuthExpired)
	if after := h.copyState(); after != before {
		t.Fatal("a refused refresh changed the copy")
	}
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"demo"}) {
		t.Fatalf("names with expired credentials %v", got)
	}
	if !h.harness.row().AuthExpired {
		t.Fatal("AuthExpired is not set")
	}

	// Signing in again replaces the connection, which empties the copy
	// (another user may have signed in): with the refresh after the
	// sign-in failing, the copy is empty and has no last-synced time.
	h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
		if op == "listProjects" {
			return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
		}
		return nil
	})
	h.signIn(h.ts)
	if l := h.listed(""); len(l.Projects) != 0 || l.SyncedAt != nil {
		t.Fatalf("after signing in again with the list refused: %+v", l)
	}
	if h.harness.row().AuthExpired {
		t.Fatal("AuthExpired is still set")
	}
	// The refresh after a sign-in fills it.
	h.fake.setRefuse(nil)
	h.signIn(h.ts)
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"demo"}) {
		t.Fatalf("names after signing in %v", got)
	}
}

// GetServerProject reads one project and updates its row in the copy; a
// project that is gone or not shared is removed from the copy.
func TestGetServerProject(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	p, _, id := h.linkedProject("demo", "python >=3.12")
	other := h.serverProject("other", 1)
	h.mustRefresh()

	b2 := h.fake.commit(id, testManifest("demo", "numpy"), "new")
	got, err := h.svc.GetServerProject(ctxT(t), id)
	if err != nil {
		t.Fatal(err)
	}
	if got.LatestVersionID != b2.ID || got.VersionCount != 2 || !reflect.DeepEqual(got.LocalProjects, []LocalProjectRef{{ID: p.ID, Name: "demo"}}) {
		t.Fatalf("project %+v", got)
	}
	if l := h.listed("demo"); l.Projects[0].LatestVersionID != b2.ID {
		t.Fatalf("the copy was not updated: %+v", l.Projects[0])
	}
	// An ID in another form of the same UUID is looked up canonically.
	if got, err := h.svc.GetServerProject(ctxT(t), strings.ToUpper(id)); err != nil || got.ID != id {
		t.Fatalf("GetServerProject(upper case) = %+v, %v", got, err)
	}

	// A project shared after the last refresh is added.
	third := h.serverProject("third", 1)
	if _, err := h.svc.GetServerProject(ctxT(t), third); err != nil {
		t.Fatal(err)
	}
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"demo", "other", "third"}) {
		t.Fatalf("names %v", got)
	}

	h.fake.deny(other, true)
	_, err = h.svc.GetServerProject(ctxT(t), other)
	mustErr(t, err, ErrForbidden)
	h.fake.deleteProject(third)
	_, err = h.svc.GetServerProject(ctxT(t), third)
	mustErr(t, err, ErrServerProjectNotFound)
	if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"demo"}) {
		t.Fatalf("names after the refusals %v", got)
	}
	_, err = h.svc.GetServerProject(ctxT(t), uuid.NewString())
	mustErr(t, err, ErrServerProjectNotFound)

	// A 404 or a 403 from a proxy is not the server's answer: it is the
	// *ServerError, and the project stays in the copy.
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("<html><body>proxy says no</body></html>"))
		})
		_, err = h.svc.GetServerProject(ctxT(t), id)
		h.ts.answer(nil)
		var se *ServerError
		if !errors.As(err, &se) || se.Status != status || errors.Is(err, ErrServerProjectNotFound) || errors.Is(err, ErrForbidden) {
			t.Fatalf("GetServerProject with a proxy's %d = %v", status, err)
		}
		if got := names(h.listed("")); !reflect.DeepEqual(got, []string{"demo"}) {
			t.Fatalf("names after a proxy's %d: %v", status, got)
		}
	}

	// An ID that is not a UUID is not looked up.
	h.net.forbid.Store(true)
	for _, bad := range []string{"", "demo", "../projects", strings.ToUpper(id) + "x"} {
		_, err = h.svc.GetServerProject(ctxT(t), bad)
		mustErr(t, err, ErrServerProjectNotFound)
	}
	h.net.forbid.Store(false)

	// Another project in the answer, or a bad one, is refused.
	h.list.setEdit(func(pr *apigen.Project) { pr.ID = other })
	_, err = h.svc.GetServerProject(ctxT(t), id)
	mustErr(t, err, ErrUnsupportedServer)
	h.list.setEdit(func(pr *apigen.Project) { pr.Name = "Not Valid" })
	_, err = h.svc.GetServerProject(ctxT(t), id)
	mustErr(t, err, ErrUnsupportedServer)
	h.list.setEdit(nil)

	h.ts.down.Store(true)
	_, err = h.svc.GetServerProject(ctxT(t), id)
	mustErr(t, err, ErrUnreachable)
}
