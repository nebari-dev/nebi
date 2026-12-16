package server

import (
	"context"
	"fmt"
	"net/http"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// fakeProjectList is the server side of the server project list
// (https://github.com/nebari-dev/nebi/issues/734): listProjects and
// getProject over the projects of a fakeServer, with the spec's rules. The
// list holds the projects the user can view (not denied) that have a line
// (a server never holds an empty project), ordered by name and then by ID,
// in keyed pages of at most fs.pageSize; a limit out of 1 to 500 or a
// cursor the server did not issue is a 422 invalid_parameter. getProject
// answers 404 not_found for an unknown project and 403 forbidden for a
// denied one. fs's refuse runs before each, with the operation's name.
type fakeProjectList struct {
	fs *fakeServer

	mu sync.Mutex
	// roles and owners override the caller's role (owner) and the owners
	// (fs.user) of a project, by ID.
	roles  map[string]apigen.Role
	owners map[string][]apigen.Subject
	// answer, when set, answers listProjects in place of the list, for a
	// server that does not keep the spec. ok false falls back to the list.
	answer func(cursor *string) (apigen.ListProjectsResponseObject, bool)
	// edit, when set, changes each page or project the server answers.
	edit func(p *apigen.Project)
	// limits are the limits the client asked for, in order.
	limits []*int
}

// installProjectList puts a fakeProjectList over fs behind ts's stub.
func installProjectList(ts *testServer, fs *fakeServer) *fakeProjectList {
	pl := &fakeProjectList{fs: fs, roles: map[string]apigen.Role{}, owners: map[string][]apigen.Subject{}}
	ts.stub.ListProjectsFunc = pl.listProjects
	ts.stub.GetProjectFunc = pl.getProject
	return pl
}

func (pl *fakeProjectList) setRole(id string, role apigen.Role) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.roles[id] = role
}

func (pl *fakeProjectList) setOwners(id string, owners ...apigen.Subject) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.owners[id] = owners
}

// userOwner is the user as an owner of a project names it.
func userOwner(u apigen.UserRef) apigen.Subject {
	return apigen.Subject{Kind: apigen.SubjectKindUser, ID: u.ID, Name: u.Username}
}

// ownerNames are the names of owners, a group's with "group:" before it.
func ownerNames(owners []Subject) []string {
	out := make([]string, len(owners))
	for i, o := range owners {
		out[i] = o.Name
		if o.Kind == SubjectGroup {
			out[i] = "group:" + o.Name
		}
	}
	return out
}

func (pl *fakeProjectList) setAnswer(f func(cursor *string) (apigen.ListProjectsResponseObject, bool)) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.answer = f
}

func (pl *fakeProjectList) setEdit(f func(p *apigen.Project)) {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	pl.edit = f
}

// askedLimits returns the limit of each list request, 0 for none.
func (pl *fakeProjectList) askedLimits() []int {
	pl.mu.Lock()
	defer pl.mu.Unlock()
	out := make([]int, len(pl.limits))
	for i, l := range pl.limits {
		if l != nil {
			out[i] = *l
		}
	}
	return out
}

// renameProject renames a project on the server.
func (fs *fakeServer) renameProject(id, name string) {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	fs.projects[id].name = name
}

// entry is the project as the list returns it. fs.mu and pl.mu are held.
func (pl *fakeProjectList) entry(p *fakeProject) apigen.Project {
	out := pl.fs.projectOf(p)
	if r, ok := pl.roles[p.id]; ok {
		out.Role = r
	}
	if o, ok := pl.owners[p.id]; ok {
		out.Owners = o
	}
	if pl.edit != nil {
		pl.edit(&out)
	}
	return out
}

func (pl *fakeProjectList) listProjects(_ context.Context, req apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
	fs := pl.fs
	fs.mu.Lock()
	defer fs.mu.Unlock()
	pl.mu.Lock()
	defer pl.mu.Unlock()
	refused := func(r *refusal) (apigen.ListProjectsResponseObject, error) {
		return apigen.ListProjectsdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	pl.limits = append(pl.limits, req.Params.Limit)
	if r := fs.begin("listProjects", "", req.Params.Cursor); r != nil {
		return refused(r)
	}
	if pl.answer != nil {
		if out, ok := pl.answer(req.Params.Cursor); ok {
			return out, nil
		}
	}
	if l := req.Params.Limit; l != nil && (*l < 1 || *l > 500) {
		return refused(invalidParameter("limit", ""))
	}
	var visible []*fakeProject
	for _, p := range fs.projects {
		if !p.denied && len(p.line) > 0 {
			visible = append(visible, p)
		}
	}
	sort.Slice(visible, func(i, j int) bool {
		if visible[i].name != visible[j].name {
			return visible[i].name < visible[j].name
		}
		return visible[i].id < visible[j].id
	})
	keys := make([]string, len(visible))
	for i, p := range visible {
		keys[i] = p.name + "\n" + p.id
	}
	from, to, next, r := page(keys, req.Params.Cursor, fs.limit(req.Params.Limit))
	if r != nil {
		return refused(r)
	}
	out := apigen.ListProjects200JSONResponse{Projects: []apigen.Project{}, NextCursor: next}
	for _, p := range visible[from:to] {
		out.Projects = append(out.Projects, pl.entry(p))
	}
	return out, nil
}

func (pl *fakeProjectList) getProject(_ context.Context, req apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
	fs := pl.fs
	fs.mu.Lock()
	defer fs.mu.Unlock()
	pl.mu.Lock()
	defer pl.mu.Unlock()
	refused := func(r *refusal) (apigen.GetProjectResponseObject, error) {
		return apigen.GetProjectdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
	}
	if r := fs.begin("getProject", req.ID, nil); r != nil {
		return refused(r)
	}
	p, r := fs.project(req.ID)
	if r == nil && len(p.line) == 0 {
		r = &refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound}
	}
	if r != nil {
		return refused(r)
	}
	return apigen.GetProject200JSONResponse(pl.entry(p)), nil
}

// listHarness is a linkHarness whose server also lists and reads
// projects, from the fake server's projects.
type listHarness struct {
	*linkHarness
	list *fakeProjectList
}

// newListHarness returns a listHarness connected to its server, whose
// authentication type is auth. The connection is made once the list is
// served, so the connect's refresh of the list reads it.
func newListHarness(t *testing.T, auth apigen.AuthType) *listHarness {
	t.Helper()
	lh := newLinkHarnessAuth(t, auth)
	h := &listHarness{linkHarness: lh, list: installProjectList(lh.ts, lh.fake)}
	if _, err := h.svc.Connect(ctxT(t), h.connectRequest()); err != nil {
		t.Fatal(err)
	}
	return h
}

// serverProject creates a project on the fake server with n versions, and
// returns its ID.
func (h *listHarness) serverProject(name string, n int) string {
	h.t.Helper()
	id := h.fake.addProject(name)
	for i := range n {
		h.fake.commit(id, testManifest(name, fmt.Sprintf("python >=3.%d", i)), name+" version")
	}
	return id
}

// listed is ListServerProjects, with the network forbidden while it runs.
func (h *listHarness) listed(search string) *ServerProjectList {
	h.t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	l, err := h.svc.ListServerProjects(ctxT(h.t), ListServerProjectsOptions{Search: search})
	if err != nil {
		h.t.Fatalf("ListServerProjects: %v", err)
	}
	return l
}

// names returns the names of the list's projects, in order.
func names(l *ServerProjectList) []string {
	out := []string{}
	for _, p := range l.Projects {
		out = append(out, p.Name)
	}
	return out
}

// mustRefresh refreshes the list and fails the test on an error.
func (h *listHarness) mustRefresh() *ServerProjectList {
	h.t.Helper()
	l, err := h.svc.RefreshServerProjects(ctxT(h.t), ListServerProjectsOptions{})
	if err != nil {
		h.t.Fatalf("RefreshServerProjects: %v", err)
	}
	return l
}

// copyState is the copy of the list and the connection's ProjectsSyncedAt,
// to compare before and after a refresh that must change neither.
func (h *listHarness) copyState() string {
	h.t.Helper()
	var rows []ServerProject
	if err := h.db.Order("id").Find(&rows).Error; err != nil {
		h.t.Fatal(err)
	}
	s := ""
	for _, r := range rows {
		s += r.ID + " " + r.Name + " " + r.LatestVersionID + " " + string(r.Role) + "\n"
	}
	var synced string
	if conn := h.harness.rows(); len(conn) == 1 && conn[0].ProjectsSyncedAt != nil {
		synced = conn[0].ProjectsSyncedAt.UTC().String()
	}
	return s + "synced " + synced
}

// stallAnswer makes the first answer of op, listProjects or getProject,
// wait after the server computed it, until release is called. reached is
// closed when that answer is ready. The later answers are not held.
func (h *listHarness) stallAnswer(op string) (reached <-chan struct{}, release func()) {
	ready, gate := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	var once sync.Once
	hold := func() {
		if first.CompareAndSwap(false, true) {
			close(ready)
			<-gate
		}
	}
	switch op {
	case "listProjects":
		h.ts.stub.ListProjectsFunc = func(ctx context.Context, req apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
			out, err := h.list.listProjects(ctx, req)
			hold()
			return out, err
		}
	case "getProject":
		h.ts.stub.GetProjectFunc = func(ctx context.Context, req apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
			out, err := h.list.getProject(ctx, req)
			hold()
			return out, err
		}
	default:
		h.t.Fatalf("stallAnswer: unknown operation %s", op)
	}
	h.t.Cleanup(func() { once.Do(func() { close(gate) }) })
	return ready, func() { once.Do(func() { close(gate) }) }
}

// holdListRequest makes the first request for the project list wait
// before it is sent, so the server computes the page only once release is
// called. started receives a value when that request is held.
func (h *listHarness) holdListRequest() (started <-chan struct{}, release func()) {
	ch, gate := make(chan struct{}, 1), make(chan struct{})
	var n atomic.Int32
	var once sync.Once
	h.net.onRequest(func(r *http.Request) {
		if strings.HasSuffix(r.URL.Path, "/projects") && n.Add(1) == 1 {
			ch <- struct{}{}
			<-gate
		}
	})
	h.t.Cleanup(func() { once.Do(func() { close(gate) }) })
	return ch, func() { once.Do(func() { close(gate) }) }
}
