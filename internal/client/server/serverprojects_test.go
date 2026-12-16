package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file run the handlers of the server project list, the
// import from a server and the server links against the real reworked
// server, in-process, and the error rows that need a server that misbehaves
// against the stand-in.

// netGate is the transport of the server SDK in these tests: it counts the
// requests to the server and, once closed, refuses them, failing the test,
// so a route that must not contact the server is shown not to.
type netGate struct {
	t      *testing.T
	n      atomic.Int64
	closed atomic.Bool
}

func (g *netGate) RoundTrip(r *http.Request) (*http.Response, error) {
	if g.closed.Load() {
		g.t.Errorf("a request to %s %s while the network is forbidden", r.Method, r.URL.Path)
		return nil, errors.New("the network is forbidden in this test")
	}
	g.n.Add(1)
	return http.DefaultTransport.RoundTrip(r)
}

// offline runs fn with the network forbidden.
func (g *netGate) offline(fn func()) {
	g.closed.Store(true)
	defer g.closed.Store(false)
	fn()
}

// blockingPixi is fakePixi whose install waits until release is closed, so
// a test can hold a job of a project running.
type blockingPixi struct {
	fakePixi
	release chan struct{}
}

func (p blockingPixi) Install(ctx context.Context, _ string, _ io.Writer) error {
	select {
	case <-p.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// serverProjectsEnv is a client API handler whose server SDK reaches the
// network through a netGate.
type serverProjectsEnv struct {
	h    http.Handler
	opts Options
	gate *netGate
	db   *gorm.DB
}

func newServerProjectsEnv(t *testing.T, pixi blockingPixi) serverProjectsEnv {
	t.Helper()
	opts, db := testOptionsDB(t, jobs.Options{}, pixi, secrets.NewMemoryStore(secrets.KindKeyring), nil)
	gate := &netGate{t: t}
	conn, err := sdkserver.New(sdkserver.Options{DB: db, Local: opts.Service, Secrets: secrets.NewMemoryStore(secrets.KindKeyring),
		HTTPClient: &http.Client{Transport: gate}})
	if err != nil {
		t.Fatal(err)
	}
	opts.Server = conn
	return serverProjectsEnv{h: newHandler(t, opts), opts: opts, gate: gate, db: db}
}

// startRealServer starts the reworked server on SQLite.
func startRealServer(t *testing.T) *servertest.Server {
	t.Helper()
	return servertest.Start(t, coretest.Database{Options: core.DatabaseOptions{
		Driver: core.DriverSQLite, DSN: filepath.Join(t.TempDir(), "nebi-server.db"),
	}}, servertest.Options{})
}

// realUser returns the server's user with the username. The server creates
// a user at its first request.
func realUser(t *testing.T, srv *servertest.Server, username string) core.User {
	t.Helper()
	var u core.User
	if err := srv.DB.Where("username = ?", username).First(&u).Error; err != nil {
		t.Fatalf("user %s: %v", username, err)
	}
	return u
}

// meet makes the server create the user, with a request of theirs.
func meet(t *testing.T, srv *servertest.Server, token string) {
	t.Helper()
	req, _ := http.NewRequest(http.MethodGet, srv.BaseURL+"/auth/me", nil)
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("auth/me = %d", resp.StatusCode)
	}
}

// serverProject inserts a project owned by owner with n versions, and
// returns its ID.
func serverProject(t *testing.T, srv *servertest.Server, name string, owner core.User, n int) string {
	t.Helper()
	p := coretest.AddProject(t, srv.DB, name, owner)
	coretest.AddUserShare(t, srv.DB, p, owner, core.RoleOwner)
	coretest.AddVersions(t, srv.DB, p, owner, n, nil)
	return p.ID.String()
}

func waitJob(t *testing.T, e serverProjectsEnv, id string) jobs.Job {
	t.Helper()
	j, err := e.opts.Jobs.Wait(t.Context(), uuid.MustParse(id))
	if err != nil {
		t.Fatal(err)
	}
	return j
}

func TestServerProjectsAndLinks(t *testing.T) {
	srv := startRealServer(t)
	aliceToken, bobToken := srv.Token("alice"), srv.Token("bob")
	meet(t, srv, aliceToken)
	meet(t, srv, bobToken)
	alice, bob := realUser(t, srv, "alice"), realUser(t, srv, "bob")
	demoID := serverProject(t, srv, "demo", alice, 3)
	serverProject(t, srv, "other-thing", alice, 1)
	bobsID := serverProject(t, srv, "bobs", bob, 1)

	release := make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-release:
		default:
			close(release)
		}
	})
	e := newServerProjectsEnv(t, blockingPixi{release: release})
	h := e.h
	random := uuid.NewString()

	// Without a connection.
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects"), http.StatusConflict, api.CodeNotConnected)
	wantError(t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusConflict, api.CodeNotConnected)
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+demoID), http.StatusConflict, api.CodeNotConnected)
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", fmt.Sprintf(`{"server_project_id":%q,"name":"demo"}`, demoID)),
		http.StatusConflict, api.CodeNotConnected)
	if st := getServer(t, h); st.LinkedProjects != 0 {
		t.Fatalf("GET /server without a connection = %+v", st)
	}

	// Connect as alice: the list is read.
	if rec := postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":%q}`, srv.URL, aliceToken)); rec.Code != http.StatusOK {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}

	var list api.ServerProjectList
	e.gate.offline(func() {
		rec := do(h, http.MethodGet, "/api/v1/server/projects")
		noSecrets(t, rec.Body.String(), aliceToken, "alice@example.com")
		list = decodeResponse[api.ServerProjectList](t, rec, http.StatusOK)
	})
	if list.SyncedAt == nil || len(list.Projects) != 2 || list.Projects[0].Name != "demo" || list.Projects[1].Name != "other-thing" {
		t.Fatalf("list = %+v", list)
	}
	demo := list.Projects[0]
	if demo.ID != demoID || demo.Role != api.ServerRoleOwner || !slices.Equal(ownerNames(demo.Owners), []string{"alice"}) || demo.VersionCount != 3 ||
		demo.LatestPushedBy != "alice" || demo.LocalProjects == nil || len(demo.LocalProjects) != 0 || demo.LatestVersionID == "" {
		t.Fatalf("demo = %+v", demo)
	}
	// Who pushed it is known by ID too: the connection's user_id, as
	// alice is the one connected.
	if conn := getServer(t, h).Connection; demo.LatestPushedByID != alice.ID.String() || conn.UserID != alice.ID.String() {
		t.Fatalf("demo latest_pushed_by_id = %q, connection user_id = %q, want alice's %s",
			demo.LatestPushedByID, conn.UserID, alice.ID)
	}
	e.gate.offline(func() {
		got := decodeResponse[api.ServerProjectList](t, do(h, http.MethodGet, "/api/v1/server/projects?search=%20DEM%20"), http.StatusOK)
		if len(got.Projects) != 1 || got.Projects[0].ID != demoID {
			t.Fatalf("search = %+v", got)
		}
		got = decodeResponse[api.ServerProjectList](t, do(h, http.MethodGet, "/api/v1/server/projects?search=zzz"), http.StatusOK)
		if got.Projects == nil || len(got.Projects) != 0 {
			t.Fatalf("search with no match = %+v", got)
		}
	})

	// Refresh and get contact the server.
	before := e.gate.n.Load()
	refreshed := decodeResponse[api.ServerProjectList](t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusOK)
	if len(refreshed.Projects) != 2 || e.gate.n.Load() == before || refreshed.SyncedAt == nil || refreshed.SyncedAt.Before(*list.SyncedAt) {
		t.Fatalf("refresh = %+v", refreshed)
	}
	rec := do(h, http.MethodGet, "/api/v1/server/projects/"+demoID)
	noSecrets(t, rec.Body.String(), aliceToken, "alice@example.com")
	if got := decodeResponse[api.ServerProject](t, rec, http.StatusOK); got.ID != demoID || got.Name != "demo" {
		t.Fatalf("get = %+v", got)
	}
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/not-a-uuid"), http.StatusNotFound, api.CodeServerProjectNotFound)
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+random), http.StatusNotFound, api.CodeServerProjectNotFound)
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+bobsID), http.StatusConflict, api.CodeServerDenied)
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/refresh"), http.StatusMethodNotAllowed, api.CodeMethodNotAllowed)

	// Import, under a name of its own, then again under another.
	importBody := func(name, extra string) string {
		return fmt.Sprintf(`{"server_project_id":%q,"name":%q%s}`, demoID, name, extra)
	}
	created := decodeResponse[api.CreatedProject](t, postJSON(h, "/api/v1/projects/import-from-server", importBody("my-demo", "")), http.StatusAccepted)
	if created.Project.Name != "my-demo" || created.Job.Type != string(jobs.TypeServerImport) || created.Job.ProjectName != "my-demo" {
		t.Fatalf("import = %+v", created)
	}
	if j := waitJob(t, e, created.Job.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("import job = %+v", j)
	}
	second := decodeResponse[api.CreatedProject](t, postJSON(h, "/api/v1/projects/import-from-server", importBody("demo", `,"version":"latest"`)), http.StatusAccepted)
	if j := waitJob(t, e, second.Job.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("second import job = %+v", j)
	}

	// The import's refusals, before anything is created.
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", importBody("demo", "")), http.StatusConflict, api.CodeNameTaken)
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", importBody("Bad Name", "")), http.StatusUnprocessableEntity, api.CodeInvalidName)
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", importBody("", "")), http.StatusUnprocessableEntity, api.CodeInvalidName)
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", importBody("rel", `,"path":"rel/dir"`)), http.StatusUnprocessableEntity, api.CodeInvalidPath)
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", `{"server_project_id":"nope","name":"x"}`), http.StatusNotFound, api.CodeServerProjectNotFound)
	wantError(t, postJSON(h, "/api/v1/projects/import-from-server", importBody("x", `,"extra":1`)), http.StatusBadRequest, api.CodeInvalidBody)

	// A failure inside the job fails the job, not the request, and the
	// job carries the error's code, as GET /jobs/{id} returns it: bob's
	// project is not shared with alice, no project has a random ID, a
	// version that is not in the line names nothing, and a prefix too
	// short is not a version ref.
	for _, tc := range []struct{ body, code string }{
		{fmt.Sprintf(`{"server_project_id":%q,"name":"denied"}`, bobsID), api.CodeServerDenied},
		{fmt.Sprintf(`{"server_project_id":%q,"name":"gone"}`, random), api.CodeServerProjectNotFound},
		{importBody("noversion", `,"version":"nosuchtag"`), api.CodeNotFound},
		{importBody("shortprefix", `,"version":"abc"`), api.CodeInvalidRequest},
	} {
		c := decodeResponse[api.CreatedProject](t, postJSON(h, "/api/v1/projects/import-from-server", tc.body), http.StatusAccepted)
		if j := waitJob(t, e, c.Job.ID); j.Status != jobs.StatusFailed || j.Error == "" {
			t.Fatalf("import %s: job %+v", tc.body, j)
		}
		got := decodeResponse[api.Job](t, do(h, http.MethodGet, "/api/v1/jobs/"+c.Job.ID), http.StatusOK)
		if got.Status != string(jobs.StatusFailed) || got.ErrorCode != tc.code {
			t.Errorf("import %s: GET /jobs/{id} = %+v, want error_code %s", tc.body, got, tc.code)
		}
		wantError(t, do(h, http.MethodGet, "/api/v1/projects/"+c.Project.ID), http.StatusNotFound, api.CodeNotFound)
	}

	// The projects list carries the links, with no server call.
	var projects api.ProjectList
	e.gate.offline(func() {
		projects = decodeResponse[api.ProjectList](t, do(h, http.MethodGet, "/api/v1/projects"), http.StatusOK)
	})
	if len(projects.Projects) != 2 {
		t.Fatalf("projects = %+v", projects)
	}
	for _, p := range projects.Projects {
		if len(p.ServerLinks) != 1 || p.ServerLinks[0].ServerURL != srv.URL || p.ServerLinks[0].ServerProjectID != demoID ||
			p.ServerLinks[0].ServerProjectName != "demo" || p.ServerLinks[0].Status != api.ServerLinkOK || !p.ServerLinks[0].Active {
			t.Fatalf("project %s: server links %+v", p.Name, p.ServerLinks)
		}
	}
	linkID := projects.Projects[1].ServerLinks[0].ID // my-demo
	otherLinkID := projects.Projects[0].ServerLinks[0].ID
	e.gate.offline(func() {
		d := decodeResponse[api.ProjectDetail](t, do(h, http.MethodGet, "/api/v1/projects/"+created.Project.ID), http.StatusOK)
		if len(d.ServerLinks) != 1 || d.ServerLinks[0].ID != linkID {
			t.Fatalf("detail server links %+v", d.ServerLinks)
		}
		l := decodeResponse[api.ServerProjectList](t, do(h, http.MethodGet, "/api/v1/server/projects?search=demo"), http.StatusOK)
		if got := l.Projects[0].LocalProjects; len(got) != 2 || got[0].Name != "demo" || got[1].Name != "my-demo" {
			t.Fatalf("local projects of demo: %+v", got)
		}
		if st := getServer(t, h); st.LinkedProjects != 2 {
			t.Fatalf("GET /server = %+v, want 2 linked projects", st)
		}
	})

	// The links of a project, with no server call.
	linksPath := "/api/v1/projects/" + created.Project.ID + "/server-links"
	e.gate.offline(func() {
		rec := do(h, http.MethodGet, linksPath)
		noSecrets(t, rec.Body.String(), aliceToken, "alice@example.com")
		links := decodeResponse[api.ServerLinkList](t, rec, http.StatusOK).ServerLinks
		if len(links) != 1 {
			t.Fatalf("links = %+v", links)
		}
		l := links[0]
		if l.ID != linkID || !l.Active || l.Role == nil || *l.Role != api.ServerRoleOwner || !slices.Equal(ownerNames(l.Owners), []string{"alice"}) ||
			l.Sync == nil || l.Sync.State != "in_sync" || l.ServerVersions != 3 || l.SyncedAt == nil || l.LatestVersionID == nil {
			t.Fatalf("link = %+v, sync %+v", l, l.Sync)
		}
		wantError(t, do(h, http.MethodGet, "/api/v1/projects/"+random+"/server-links"), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(h, http.MethodGet, "/api/v1/projects/nope/server-links"), http.StatusNotFound, api.CodeNotFound)
	})

	// A busy project's link is not removed.
	job := decodeResponse[api.JobResponse](t, postJSON(h, "/api/v1/projects/"+created.Project.ID+"/install", `{}`), http.StatusAccepted)
	busy := wantError(t, do(h, http.MethodDelete, linksPath+"/"+linkID), http.StatusConflict, api.CodeProjectBusy)
	if ids, _ := busy.Details["job_ids"].([]any); len(ids) != 1 || ids[0] != job.Job.ID {
		t.Fatalf("busy details %+v, want job %s", busy.Details, job.Job.ID)
	}
	close(release)
	waitJob(t, e, job.Job.ID)

	// Removing a link: unknown links and another project's link are not
	// found, and the removal makes no server call.
	e.gate.offline(func() {
		wantError(t, do(h, http.MethodDelete, linksPath+"/"+random), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(h, http.MethodDelete, linksPath+"/nope"), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(h, http.MethodDelete, linksPath+"/"+otherLinkID), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(h, http.MethodDelete, "/api/v1/projects/"+random+"/server-links/"+linkID), http.StatusNotFound, api.CodeNotFound)
		// A copy of the server's line that is not one chain: the links
		// cannot be listed, and the link can still be removed.
		if err := e.db.Model(&sdkserver.ServerVersion{}).Where("link_id = ?", linkID).Update("base_version_id", "nosuch").Error; err != nil {
			t.Fatal(err)
		}
		if rec := do(h, http.MethodGet, linksPath); rec.Code == http.StatusOK {
			t.Fatalf("the links of a broken copy = %s", rec.Body)
		}
		if rec := do(h, http.MethodDelete, linksPath+"/"+linkID); rec.Code != http.StatusNoContent {
			t.Fatalf("remove = %d %s", rec.Code, rec.Body)
		}
		wantError(t, do(h, http.MethodDelete, linksPath+"/"+linkID), http.StatusNotFound, api.CodeNotFound)
		if links := decodeResponse[api.ServerLinkList](t, do(h, http.MethodGet, linksPath), http.StatusOK); links.ServerLinks == nil || len(links.ServerLinks) != 0 {
			t.Fatalf("links after the removal = %+v", links)
		}
		if d := decodeResponse[api.ProjectDetail](t, do(h, http.MethodGet, "/api/v1/projects/"+created.Project.ID), http.StatusOK); d.ServerLinks == nil || len(d.ServerLinks) != 0 || d.VersionCount != 3 {
			t.Fatalf("detail after the removal = %+v", d)
		}
	})

	// The project is deleted on the server: a refresh marks the link gone.
	req, _ := http.NewRequest(http.MethodDelete, srv.BaseURL+"/projects/"+demoID, nil)
	req.Header.Set("Authorization", "Bearer "+aliceToken)
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		t.Fatalf("delete on the server = %d", resp.StatusCode)
	}
	decodeResponse[api.ServerProjectList](t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusOK)
	otherLinks := "/api/v1/projects/" + second.Project.ID + "/server-links"
	e.gate.offline(func() {
		l := decodeResponse[api.ServerLinkList](t, do(h, http.MethodGet, otherLinks), http.StatusOK).ServerLinks
		if len(l) != 1 || l[0].Status != api.ServerLinkGone || l[0].StatusAt == nil || l[0].Sync == nil || l[0].Sync.State != "gone" ||
			l[0].ServerProjectName != "demo" || l[0].Role != nil || l[0].Owners != nil {
			t.Fatalf("link of a gone project = %+v", l)
		}
	})

	// After a disconnect the links stay, inactive, and the list is gone.
	if rec := do(h, http.MethodDelete, "/api/v1/server"); rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
	}
	e.gate.offline(func() {
		wantError(t, do(h, http.MethodGet, "/api/v1/server/projects"), http.StatusConflict, api.CodeNotConnected)
		rec := do(h, http.MethodGet, otherLinks)
		var raw struct {
			ServerLinks []map[string]json.RawMessage `json:"server_links"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil || len(raw.ServerLinks) != 1 {
			t.Fatalf("links after a disconnect: %s", rec.Body)
		}
		for _, k := range []string{"owners", "role", "sync"} {
			if string(raw.ServerLinks[0][k]) != "null" {
				t.Errorf("%s of an inactive link = %s, want null", k, raw.ServerLinks[0][k])
			}
		}
		l := decodeResponse[api.ServerLinkList](t, rec, http.StatusOK).ServerLinks[0]
		if l.Active || l.ServerProjectName != "demo" || l.Status != api.ServerLinkGone {
			t.Fatalf("inactive link = %+v", l)
		}
		p := decodeResponse[api.ProjectDetail](t, do(h, http.MethodGet, "/api/v1/projects/"+second.Project.ID), http.StatusOK)
		if len(p.ServerLinks) != 1 || p.ServerLinks[0].Active {
			t.Fatalf("project after a disconnect: %+v", p.ServerLinks)
		}
	})
}

// noSecrets fails the test when body holds any of secrets: a token, or
// an email the server knows.
func noSecrets(t *testing.T, body string, secrets ...string) {
	t.Helper()
	for _, s := range secrets {
		if strings.Contains(body, s) {
			t.Fatalf("the body holds %q: %s", s, body)
		}
	}
}

// The rows of the error table that need a server that misbehaves: expired
// credentials, an unreachable server, an answer that is not the spec's and
// an error the client does not know.
func TestServerProjectsServerErrors(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindKeyring))
	if rec := postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":%q}`, si.URL(), si.idp.Token(alice))); rec.Code != http.StatusOK {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	id := uuid.NewString()

	// The stand-in has no project list: it is not a server this client can
	// use, and an unknown error answer is the server's.
	wantError(t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusBadGateway, api.CodeUnsupportedServer)
	si.fail.Store(true)
	body := wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+id), http.StatusBadGateway, api.CodeServerError)
	if body.Details["status"] != float64(http.StatusInternalServerError) {
		t.Fatalf("server_error details %+v", body.Details)
	}
	si.fail.Store(false)

	si.refuse.Store(true)
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+id), http.StatusConflict, api.CodeServerAuthExpired)
	wantError(t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusConflict, api.CodeServerAuthExpired)
	// Expired credentials do not hide the copy.
	decodeResponse[api.ServerProjectList](t, do(h, http.MethodGet, "/api/v1/server/projects"), http.StatusOK)
	si.refuse.Store(false)

	si.srv.Close()
	wantError(t, do(h, http.MethodGet, "/api/v1/server/projects/"+id), http.StatusBadGateway, api.CodeServerUnreachable)
	wantError(t, do(h, http.MethodPost, "/api/v1/server/projects/refresh"), http.StatusBadGateway, api.CodeServerUnreachable)
}

// Each error of the server project list, the import and the links maps to
// its status and code by its type, wrapped or not.
func TestServerProjectsErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{sdkserver.ErrServerProjectNotFound, http.StatusNotFound, api.CodeServerProjectNotFound},
		{sdkserver.ErrForbidden, http.StatusConflict, api.CodeServerDenied},
		{sdkserver.ErrLinkNotFound, http.StatusNotFound, api.CodeNotFound},
		{sdkserver.ErrNotConnected, http.StatusConflict, api.CodeNotConnected},
		{sdkserver.ErrUnreachable, http.StatusBadGateway, api.CodeServerUnreachable},
		{sdkserver.ErrAuthExpired, http.StatusConflict, api.CodeServerAuthExpired},
	} {
		err := fmt.Errorf("%w: host: project x", tt.err)
		if status, body := m.resolve(err); status != tt.status || body.Code != tt.code {
			t.Errorf("resolve(%v) = %d %s, want %d %s", err, status, body.Code, tt.status, tt.code)
		}
	}
}

// ownerNames are the names of owners, a group's with "group:" before it.
func ownerNames(owners []api.ServerSubject) []string {
	out := make([]string, len(owners))
	for i, o := range owners {
		out[i] = o.Name
		if o.Kind == api.ServerSubjectGroup {
			out[i] = "group:" + o.Name
		}
	}
	return out
}
