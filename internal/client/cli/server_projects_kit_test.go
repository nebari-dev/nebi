package cli

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The kit of the tests of the server project, import and server link
// commands: the real reworked server, in-process (servertest), with
// projects set up on it directly, and a second machine that pushes to it
// through the SDK. Its names start with sp so they stay apart from the
// kits of other commands.

// spSQLite is a new SQLite database for the real server.
func spSQLite(t *testing.T) coretest.Database {
	t.Helper()

	return coretest.Database{Options: core.DatabaseOptions{Driver: core.DriverSQLite, DSN: filepath.Join(t.TempDir(), "nebi-server.db")}}
}

// spServer is the real server with alice and bob, who have each made a
// request, and the projects a test added.
type spServer struct {
	t          *testing.T
	srv        *servertest.Server
	aliceToken string
	bobToken   string
	alice, bob core.User
	// ids are the server projects' IDs by name, versions their lines,
	// first first.
	ids      map[string]string
	versions map[string][]string
}

func newSPServer(t *testing.T, d coretest.Database) *spServer {
	t.Helper()

	srv := servertest.Start(t, d, servertest.Options{Clock: coretest.NewClock(time.Now().UTC().Add(time.Minute).Truncate(time.Microsecond))})
	s := &spServer{t: t, srv: srv, aliceToken: srv.Token("alice"), bobToken: srv.Token("bob"),
		ids: map[string]string{}, versions: map[string][]string{}}
	s.alice = s.meet(s.aliceToken, "alice")
	s.bob = s.meet(s.bobToken, "bob")

	return s
}

// URL is the server's URL, as a client connects to it.
func (s *spServer) URL() string { return s.srv.URL }

// host is its host and port.
func (s *spServer) host() string { return strings.TrimPrefix(s.srv.URL, "http://") }

// meet makes the server create the user of token, and returns it.
func (s *spServer) meet(token, username string) core.User {
	s.t.Helper()

	s.call(http.MethodGet, "/auth/me", token, http.StatusOK)

	var u core.User
	if err := s.srv.DB.Where("username = ?", username).First(&u).Error; err != nil {
		s.t.Fatalf("user %s: %v", username, err)
	}

	return u
}

// call sends a request with token and wants the status.
func (s *spServer) call(method, path, token string, status int) {
	s.t.Helper()

	req, err := http.NewRequest(method, s.srv.BaseURL+path, nil)
	if err != nil {
		s.t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+token)

	resp, err := s.srv.Client().Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	resp.Body.Close()

	if resp.StatusCode != status {
		s.t.Fatalf("%s %s = %d, want %d", method, path, resp.StatusCode, status)
	}
}

// project adds a project owned by owner with n versions, with the IDs a
// client computes, the same on every server.
func (s *spServer) project(name string, owner core.User, n int) string {
	s.t.Helper()

	p := coretest.AddProject(s.t, s.srv.DB, name, owner)
	coretest.AddUserShare(s.t, s.srv.DB, p, owner, core.RoleOwner)

	for _, v := range coretest.AddVersions(s.t, s.srv.DB, p, owner, n, nil) {
		s.versions[name] = append(s.versions[name], v.ID)
	}

	s.ids[name] = p.ID.String()

	return p.ID.String()
}

func (s *spServer) row(name string) core.Project {
	s.t.Helper()

	var p core.Project
	if err := s.srv.DB.Where("id = ?", uuid.MustParse(s.ids[name])).First(&p).Error; err != nil {
		s.t.Fatalf("project %s: %v", name, err)
	}

	return p
}

// share gives the user the role on the project.
func (s *spServer) share(name string, u core.User, role core.Role) {
	s.t.Helper()

	coretest.AddUserShare(s.t, s.srv.DB, s.row(name), u, role)
}

// unshare takes the user's role on the project away.
func (s *spServer) unshare(name string, u core.User) {
	s.t.Helper()

	if err := s.srv.DB.Where("project_id = ? AND subject_id = ?", uuid.MustParse(s.ids[name]), u.ID).Delete(&core.ProjectShare{}).Error; err != nil {
		s.t.Fatal(err)
	}
}

// tag sets a tag on the i-th version of the project.
func (s *spServer) tag(name, tag string, i int) {
	s.t.Helper()

	row := core.ProjectTag{ProjectID: uuid.MustParse(s.ids[name]), Name: tag, VersionID: s.versions[name][i], UpdatedBy: s.alice.ID, UpdatedAt: s.srv.Clock.Now()}
	if err := s.srv.DB.Create(&row).Error; err != nil {
		s.t.Fatal(err)
	}
}

// delete deletes the project through the server's API, as its owner alice.
func (s *spServer) delete(name string) {
	s.t.Helper()

	s.call(http.MethodDelete, "/projects/"+s.ids[name], s.aliceToken, http.StatusNoContent)
}

// update sets a column of rows of the server's database, for data no
// request of the server would write, such as a username with a control
// character.
func (s *spServer) update(model any, where string, arg any, column string, value any) {
	s.t.Helper()

	if err := s.srv.DB.Model(model).Where(where, arg).Update(column, value).Error; err != nil {
		s.t.Fatal(err)
	}
}

// spMachine is another machine, with its own database and data directory,
// that runs the SDKs in this process: a teammate who pushes a project.
type spMachine struct {
	t      *testing.T
	db     *gorm.DB
	runner *jobs.Memory
	local  *local.Service
	server *sdkserver.Service
	// refs are the publications the machine reports for a push.
	refs []sdkserver.PublishedRef
}

func newSPMachine(t *testing.T, url, token string) *spMachine {
	t.Helper()

	dir := t.TempDir()

	db, err := setup.OpenDatabase(filepath.Join(dir, setup.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	if err := local.Migrate(db); err != nil {
		t.Fatal(err)
	}

	if err := sdkserver.Migrate(db); err != nil {
		t.Fatal(err)
	}

	m := &spMachine{t: t, db: db, runner: jobs.NewMemory(jobs.Options{})}
	t.Cleanup(m.runner.Close)

	m.local, err = local.New(local.Options{DB: db, Jobs: m.runner, Pixi: fakePixi{}, DataDir: dir, ProjectsDir: t.TempDir(),
		DeleteHooks: []local.DeleteHook{sdkserver.DeleteLinks}, VersionDeleteChecks: []local.VersionDeleteCheck{sdkserver.CheckVersionDelete},
		VersionHooks: []local.VersionHook{sdkserver.VersionChanged}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.local.Close)

	m.server, err = sdkserver.New(sdkserver.Options{DB: db, Local: m.local, Secrets: secrets.NewMemoryStore(secrets.KindKeyring),
		Publications: func(context.Context, uuid.UUID) ([]sdkserver.PublishedRef, error) { return m.refs, nil }})
	if err != nil {
		t.Fatal(err)
	}

	if _, err := m.server.Connect(t.Context(), sdkserver.ConnectRequest{URL: url, Token: token}); err != nil {
		t.Fatalf("machine A connect: %v", err)
	}

	return m
}

// wait waits for the job to complete.
func (m *spMachine) wait(j *jobs.Job) {
	m.t.Helper()

	got, err := m.runner.Wait(m.t.Context(), j.ID)
	if err != nil || got.Status != jobs.StatusCompleted {
		m.t.Fatalf("job %s: %+v, %v", j.Type, got, err)
	}
}

// createProject creates a project with a first version of the python
// release, tagged with tags.
func (m *spMachine) createProject(name, python string, tags ...string) *local.Project {
	m.t.Helper()

	p, j, err := m.local.CreateProject(m.t.Context(), local.CreateProjectRequest{Description: "First version", Name: name, Manifest: spManifest(name, python), Tags: tags})
	if err != nil {
		m.t.Fatal(err)
	}

	m.wait(j)

	return p
}

// createVersion records a version of the python release on the latest,
// tagged with tags, and returns its ID.
func (m *spMachine) createVersion(p *local.Project, python, description string, tags ...string) string {
	m.t.Helper()

	latest, err := m.local.GetVersion(m.t.Context(), p.ID, local.LatestTag)
	if err != nil {
		m.t.Fatal(err)
	}

	manifest := spManifest(p.Name, python)

	res, err := m.local.CreateVersion(m.t.Context(), local.CreateVersionRequest{ProjectID: p.ID, FromVersionID: latest.ID, Manifest: &manifest, Description: description, Tags: tags})
	if err != nil {
		m.t.Fatal(err)
	}

	if res.Job != nil {
		m.wait(res.Job)
	}

	v, err := m.local.GetVersion(m.t.Context(), p.ID, local.LatestTag)
	if err != nil {
		m.t.Fatal(err)
	}

	return v.ID
}

// push pushes the project's versions, a first push or not.
func (m *spMachine) push(p *local.Project) {
	m.t.Helper()

	j, err := m.server.Push(m.t.Context(), sdkserver.PushRequest{ProjectID: p.ID})
	if err != nil {
		m.t.Fatalf("push: %v", err)
	}

	m.wait(j)
}

func spManifest(name, python string) string {
	return "[workspace]\nname = \"" + name + "\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\npython = \"" + python + "\"\n"
}

// spProxy is a proxy in front of the real server that, once told to, answers
// the requests whose path contains a text with a status and a body of its
// own, as a hostile server or a proxy could.
type spProxy struct {
	srv *httptest.Server
	// rule is the answer, nil to pass every request on.
	rule atomic.Pointer[spProxyRule]
}

type spProxyRule struct {
	path   string
	status int
	body   string
}

func newSPProxy(t *testing.T, s *spServer) *spProxy {
	t.Helper()

	target, err := url.Parse(s.URL())
	if err != nil {
		t.Fatal(err)
	}

	p := &spProxy{}
	proxy := httputil.NewSingleHostReverseProxy(target)
	p.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if rule := p.rule.Load(); rule != nil && strings.Contains(r.URL.Path, rule.path) {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(rule.status)
			_, _ = w.Write([]byte(rule.body))

			return
		}

		proxy.ServeHTTP(w, r)
	}))
	t.Cleanup(p.srv.Close)

	return p
}

// answer makes the proxy answer requests whose path contains path with
// status and body.
func (p *spProxy) answer(path string, status int, body string) {
	p.rule.Store(&spProxyRule{path: path, status: status, body: body})
}
