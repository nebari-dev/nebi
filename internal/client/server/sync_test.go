package server

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file drive the sync routes of the client API against
// the real reworked server, in-process (internal/server/servertest), on
// each database driver of coretest: one client API per machine, each
// connected as its own user.

// machine is one machine's client API, connected to a server as a user.
type machine struct {
	t    *testing.T
	opts Options
	db   *gorm.DB
	h    http.Handler
}

func newMachine(t *testing.T, srv *servertest.Server, username string) *machine {
	t.Helper()
	opts, db := testOptionsDB(t, jobs.Options{}, fakePixi{}, secrets.NewMemoryStore(secrets.KindKeyring), nil)
	m := &machine{t: t, opts: opts, db: db, h: newHandler(t, opts)}
	if srv != nil {
		if _, err := opts.Server.Connect(context.Background(), sdkserver.ConnectRequest{URL: srv.URL, Token: srv.Token(username)}); err != nil {
			t.Fatal(err)
		}
	}
	return m
}

func syncManifest(name string, deps ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[workspace]\nname = %q\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\n", name)
	for _, d := range deps {
		n, spec, _ := strings.Cut(d, " ")
		fmt.Fprintf(&b, "%s = %q\n", n, spec)
	}
	return b.String()
}

func (m *machine) wait(j *jobs.Job) jobs.Job {
	m.t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	done, err := m.opts.Jobs.Wait(ctx, j.ID)
	if err != nil {
		m.t.Fatal(err)
	}
	return done
}

func (m *machine) createProject(name string) (uuid.UUID, string) {
	m.t.Helper()
	p, j, err := m.opts.Service.CreateProject(context.Background(), local.CreateProjectRequest{Description: "First version", Name: name, Manifest: syncManifest(name, "python >=3.12")})
	if err != nil {
		m.t.Fatal(err)
	}
	if done := m.wait(j); done.Status != jobs.StatusCompleted {
		m.t.Fatalf("create: %+v", done)
	}
	return p.ID, m.latest(p.ID)
}

func (m *machine) latest(projectID uuid.UUID) string {
	m.t.Helper()
	v, err := m.opts.Service.ResolveVersion(context.Background(), projectID, local.LatestTag)
	if err != nil {
		m.t.Fatal(err)
	}
	return v.ID
}

// createVersion records a version on the latest that requests deps.
func (m *machine) createVersion(projectID uuid.UUID, name string, deps ...string) string {
	m.t.Helper()
	manifest := syncManifest(name, append([]string{"python >=3.12"}, deps...)...)
	res, err := m.opts.Service.CreateVersion(context.Background(), local.CreateVersionRequest{Description: "New version", ProjectID: projectID, FromVersionID: m.latest(projectID), Manifest: &manifest})
	if err != nil {
		m.t.Fatal(err)
	}
	if res.Job != nil {
		if done := m.wait(res.Job); done.Status != jobs.StatusCompleted {
			m.t.Fatalf("create version: %+v", done)
		}
	}
	return m.latest(projectID)
}

func (m *machine) setTag(projectID uuid.UUID, name, versionID string) {
	m.t.Helper()
	if _, err := m.opts.Service.SetTag(context.Background(), local.SetTagRequest{ProjectID: projectID, Name: name, VersionID: versionID, Move: true}); err != nil {
		m.t.Fatal(err)
	}
}

// send sends a request with a JSON body, "" for none.
func (m *machine) send(method, path, body string) *httptest.ResponseRecorder {
	return do(m.h, method, api.Prefix+path, func(r *http.Request) {
		if body != "" {
			r.Body = io.NopCloser(strings.NewReader(body))
			r.Header.Set("Content-Type", "application/json")
		}
	})
}

// wantError fails the test unless rec is an error answer with status and
// code, and returns its body.
func (m *machine) wantError(what string, rec *httptest.ResponseRecorder, status int, code string) api.ErrorBody {
	m.t.Helper()
	if rec.Code != status {
		m.t.Fatalf("%s: %d %s, want %d %s", what, rec.Code, rec.Body, status, code)
	}
	body := decodeError(m.t, rec)
	if body.Code != code {
		m.t.Fatalf("%s: code %s (%s), want %s", what, body.Code, body.Message, code)
	}
	return body
}

// decode decodes rec's 200 answer into v.
func (m *machine) decode(what string, rec *httptest.ResponseRecorder, v any) {
	m.t.Helper()
	if rec.Code != http.StatusOK {
		m.t.Fatalf("%s: %d %s", what, rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), v); err != nil {
		m.t.Fatalf("%s: %v", what, err)
	}
}

// job starts a job with a request that answers 202, waits for it, and
// returns it as GET /jobs/{id} does.
func (m *machine) job(what, method, path, body string) api.Job {
	m.t.Helper()
	rec := m.send(method, path, body)
	if rec.Code != http.StatusAccepted {
		m.t.Fatalf("%s: %d %s", what, rec.Code, rec.Body)
	}
	var started api.JobResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &started); err != nil {
		m.t.Fatal(err)
	}
	id := uuid.MustParse(started.Job.ID)
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	if _, err := m.opts.Jobs.Wait(ctx, id); err != nil {
		m.t.Fatal(err)
	}
	return getJobBody(m.t, m.h, id.String())
}

// jobOK runs a job that must complete.
func (m *machine) jobOK(what, method, path, body string) api.Job {
	m.t.Helper()
	j := m.job(what, method, path, body)
	if j.Status != string(jobs.StatusCompleted) {
		m.t.Fatalf("%s: job %s: %s (%s)", what, j.Status, j.Error, j.ErrorCode)
	}
	return j
}

// jobFails runs a job that must fail with code.
func (m *machine) jobFails(what, method, path, body, code string) api.Job {
	m.t.Helper()
	j := m.job(what, method, path, body)
	if j.Status != string(jobs.StatusFailed) || j.ErrorCode != code {
		m.t.Fatalf("%s: job %s with code %q (%s), want failed with %s", what, j.Status, j.ErrorCode, j.Error, code)
	}
	return j
}

func (m *machine) sync(projectID uuid.UUID) api.ProjectSync {
	m.t.Helper()
	var ps api.ProjectSync
	m.decode("sync", m.send(http.MethodGet, "/projects/"+projectID.String()+"/sync", ""), &ps)
	return ps
}

func (m *machine) refresh(projectID uuid.UUID) api.ProjectSync {
	m.t.Helper()
	var ps api.ProjectSync
	m.decode("refresh", m.send(http.MethodPost, "/projects/"+projectID.String()+"/sync/refresh", ""), &ps)
	return ps
}

func (m *machine) versions(projectID uuid.UUID) []api.Version {
	m.t.Helper()
	var list api.VersionList
	m.decode("versions", m.send(http.MethodGet, "/projects/"+projectID.String()+"/versions", ""), &list)
	return list.Versions
}

func (m *machine) projectState(projectID uuid.UUID) string {
	m.t.Helper()
	var detail api.ProjectDetail
	m.decode("project", m.send(http.MethodGet, "/projects/"+projectID.String(), ""), &detail)
	var list api.ProjectList
	m.decode("projects", m.send(http.MethodGet, "/projects", ""), &list)
	for _, p := range list.Projects {
		if p.ID == projectID.String() && p.SyncState != detail.SyncState {
			m.t.Fatalf("the list says %s, the project %s", p.SyncState, detail.SyncState)
		}
	}
	return detail.SyncState
}

// tagConflict returns the project's tag_conflict, and checks that the list
// says the same.
func (m *machine) tagConflict(projectID uuid.UUID) bool {
	m.t.Helper()
	var detail api.ProjectDetail
	m.decode("project", m.send(http.MethodGet, "/projects/"+projectID.String(), ""), &detail)
	var list api.ProjectList
	m.decode("projects", m.send(http.MethodGet, "/projects", ""), &list)
	for _, p := range list.Projects {
		if p.ID == projectID.String() && p.TagConflict != detail.TagConflict {
			m.t.Fatalf("the list says tag_conflict %v, the project %v", p.TagConflict, detail.TagConflict)
		}
	}
	return detail.TagConflict
}

// importFrom imports the server project as a new project called name.
func (m *machine) importFrom(serverProjectID, name string) uuid.UUID {
	m.t.Helper()
	p, j, err := m.opts.Server.ImportServerProject(context.Background(), sdkserver.ImportServerProjectRequest{ServerProjectID: serverProjectID, Name: name})
	if err != nil {
		m.t.Fatal(err)
	}
	if done := m.wait(j); done.Status != jobs.StatusCompleted {
		m.t.Fatalf("import: %+v", done)
	}
	return p.ID
}

// publish records a publication of the version, as a publish that
// succeeded does.
func (m *machine) publish(projectID uuid.UUID, versionID, tag string) {
	m.t.Helper()
	row := registry.Publication{ID: uuid.New(), ProjectID: projectID, VersionID: versionID, Host: "ghcr.io", Repository: "acme/demo", Tag: tag,
		Digest: "sha256:" + strings.Repeat("0", 64), Status: registry.PublicationPublished}
	if err := m.db.Create(&row).Error; err != nil {
		m.t.Fatal(err)
	}
}

func shareWith(t *testing.T, srv *servertest.Server, serverProjectID, username string, role core.Role) {
	t.Helper()
	var p core.Project
	if err := srv.DB.Where("id = ?", uuid.MustParse(serverProjectID)).First(&p).Error; err != nil {
		t.Fatal(err)
	}
	var u core.User
	if err := srv.DB.Where("username = ?", username).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	coretest.AddUserShare(t, srv.DB, p, u, role)
}

func unshare(t *testing.T, srv *servertest.Server, username string) {
	t.Helper()
	var u core.User
	if err := srv.DB.Where("username = ?", username).First(&u).Error; err != nil {
		t.Fatal(err)
	}
	if err := srv.DB.Where("subject_id = ?", u.ID).Delete(&core.ProjectShare{}).Error; err != nil {
		t.Fatal(err)
	}
}

func startSyncServer(t *testing.T, d coretest.Database) *servertest.Server {
	t.Helper()
	return servertest.Start(t, d, servertest.Options{Clock: coretest.NewClock(time.Now().UTC().Add(time.Minute))})
}

func ids(list []api.MissingVersion) []string {
	out := make([]string, len(list))
	for i, v := range list {
		out[i] = v.ID
	}
	return out
}

// A project that is not linked: its state, and the routes that need a
// link or a connection.
func TestSyncRoutesNotLinked(t *testing.T) {
	t.Parallel()
	m := newMachine(t, nil, "")
	id, v1 := m.createProject("demo")
	p := "/projects/" + id.String()

	if ps := m.sync(id); ps.State != api.StateNotLinked || ps.Link != nil || ps.Missing == nil || ps.Tags == nil {
		t.Fatalf("sync %+v", ps)
	}
	if got := m.projectState(id); got != api.StateNotLinked {
		t.Fatalf("project state %s", got)
	}
	if list := m.versions(id); len(list) != 1 || list[0].ID != v1 || list[0].SyncState != "" || list[0].ServerTags == nil {
		t.Fatalf("versions %+v", list)
	}
	m.wantError("refresh", m.send(http.MethodPost, p+"/sync/refresh", ""), http.StatusConflict, api.CodeNotConnected)
	m.wantError("push check", m.send(http.MethodPost, p+"/push/check", "{}"), http.StatusConflict, api.CodeNotConnected)
	m.wantError("push", m.send(http.MethodPost, p+"/push", "{}"), http.StatusConflict, api.CodeNotConnected)
	m.wantError("pull", m.send(http.MethodPost, p+"/pull", "{}"), http.StatusConflict, api.CodeNotConnected)
	m.wantError("rebase", m.send(http.MethodPost, p+"/rebase", ""), http.StatusConflict, api.CodeNotConnected)
	m.wantError("reset", m.send(http.MethodPost, p+"/reset-to-server", "{}"), http.StatusConflict, api.CodeNotConnected)
	m.wantError("unknown project", m.send(http.MethodGet, "/projects/"+uuid.NewString()+"/sync", ""), http.StatusNotFound, api.CodeNotFound)
	m.wantError("bad body", m.send(http.MethodPost, p+"/push", "{"), http.StatusBadRequest, api.CodeInvalidBody)

	// DELETE /projects/{id}/versions/{version} deletes a head version, by
	// any name, and keeps the last one.
	v2 := m.createVersion(id, "demo", "numpy >=2")
	m.wantError("unknown version", m.send(http.MethodDelete, p+"/versions/nosuch", ""), http.StatusNotFound, api.CodeNotFound)
	if rec := m.send(http.MethodDelete, p+"/versions/"+v2[:7]+"?forget_publications=false", ""); rec.Code != http.StatusNoContent {
		t.Fatalf("delete: %d %s", rec.Code, rec.Body)
	}
	if got := m.latest(id); got != v1 {
		t.Fatalf("after the delete, latest %s", got)
	}
	m.wantError("only version", m.send(http.MethodDelete, p+"/versions/latest", ""), http.StatusConflict, api.CodeOnlyVersion)
}

// Every sync route against the real server: two users on two machines
// push, are refused, rebase, pull and reset, and every refusal carries its
// code and details, in the answer or in the failed job.
func TestSyncRoutesRealServer(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startSyncServer(t, d)
		alice := newMachine(t, srv, "alice")
		bob := newMachine(t, srv, "bob")
		id, v1 := alice.createProject("demo")
		p := "/projects/" + id.String()

		// A linked project's routes refuse a project with no link.
		alice.wantError("pull unlinked", alice.send(http.MethodPost, p+"/pull", "{}"), http.StatusConflict, api.CodeNotLinked)
		alice.wantError("rebase unlinked", alice.send(http.MethodPost, p+"/rebase", ""), http.StatusConflict, api.CodeNotLinked)
		alice.wantError("reset unlinked", alice.send(http.MethodPost, p+"/reset-to-server", "{}"), http.StatusConflict, api.CodeNotLinked)
		alice.wantError("refresh unlinked", alice.send(http.MethodPost, p+"/sync/refresh", ""), http.StatusConflict, api.CodeNotLinked)

		// The first push, under another name, after a check.
		var check api.PushCheck
		alice.decode("first check", alice.send(http.MethodPost, p+"/push/check", `{"server_name":"demo-team"}`), &check)
		if !check.CreatesProject || !slices.Equal(check.Versions, []string{v1}) {
			t.Fatalf("first check %+v", check)
		}
		alice.wantError("bad server name", alice.send(http.MethodPost, p+"/push", `{"server_name":"no way"}`), http.StatusUnprocessableEntity, api.CodeInvalidName)
		alice.jobOK("first push", http.MethodPost, p+"/push", `{"server_name":"demo-team"}`)
		ps := alice.sync(id)
		if ps.State != api.StateInSync || ps.Link == nil || ps.Link.ServerProjectName != "demo-team" || ps.Link.LatestVersionID == nil || *ps.Link.LatestVersionID != v1 {
			t.Fatalf("after the first push: %+v", ps)
		}
		if got := alice.projectState(id); got != api.StateInSync {
			t.Fatalf("project state %s", got)
		}
		j := alice.jobFails("nothing to push", http.MethodPost, p+"/push", "{}", api.CodeNothingToPush)
		if j.ErrorDetails != nil {
			t.Errorf("nothing_to_push details %v", j.ErrorDetails)
		}
		serverID := ps.Link.ServerProjectID

		// Another project cannot take the name.
		other, _ := alice.createProject("other")
		alice.jobFails("name taken", http.MethodPost, "/projects/"+other.String()+"/push", `{"server_name":"demo-team"}`, api.CodeServerNameTaken)

		// Bob gets the project and pushes; Alice's own version then needs
		// a rebase.
		shareWith(t, srv, serverID, "bob", core.RoleEdit)
		bid := bob.importFrom(serverID, "demo")
		b2 := bob.createVersion(bid, "demo", "seaborn >=0.13")
		bob.jobOK("bob's push", http.MethodPost, "/projects/"+bid.String()+"/push", "{}")
		a2 := alice.createVersion(id, "demo", "numpy >=2")
		if got := alice.projectState(id); got != api.StateAhead {
			t.Fatalf("before the refresh, state %s", got)
		}
		ps = alice.refresh(id)
		if ps.State != api.StateDiverged || ps.Unpushed != 1 || !slices.Equal(ids(ps.Missing), []string{b2}) || ps.Missing[0].PushedBy != "bob" || !slices.Equal(ps.Missing[0].Added, []string{"seaborn >=0.13"}) {
			t.Fatalf("after bob's push: %+v", ps)
		}
		list := alice.versions(id)
		if len(list) != 3 || list[0].ID != a2 || list[0].SyncState != api.SyncNeedsRebase || list[1].ID != b2 || list[1].SyncState != api.SyncServerOnly ||
			list[1].PushedBy != "bob" || list[1].PushedAt == nil || !list[1].NewestOnServer || list[1].Origin != "" || list[2].SyncState != api.SyncOnServer {
			t.Fatalf("versions %+v", list)
		}
		// Who pushed it is known by their ID on the server, the user_id of
		// bob's own connection.
		bobConn, err := bob.opts.Server.GetConnection(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if bobConn.UserID == "" || list[1].PushedByID != bobConn.UserID || ps.Missing[0].PushedByID != bobConn.UserID {
			t.Fatalf("pushed_by_id %q and %q, want bob's %q", list[1].PushedByID, ps.Missing[0].PushedByID, bobConn.UserID)
		}

		// A version on the server only is named and read like any other,
		// and the routes that need it here say to pull it.
		var got api.Version
		alice.decode("server-only version", alice.send(http.MethodGet, p+"/versions/"+b2[:8], ""), &got)
		if got.ID != b2 || got.SyncState != api.SyncServerOnly {
			t.Fatalf("server-only version %+v", got)
		}
		if rec := alice.send(http.MethodGet, p+"/versions/"+b2[:8]+"/pixi.toml", ""); rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "seaborn") {
			t.Fatalf("server-only pixi.toml: %d %s", rec.Code, rec.Body)
		}
		for what, rec := range map[string]*httptest.ResponseRecorder{
			"tag":     alice.send(http.MethodPut, p+"/tags/mine", fmt.Sprintf(`{"version_id":%q}`, b2[:8])),
			"install": alice.send(http.MethodPost, p+"/install", fmt.Sprintf(`{"version_id":%q}`, b2)),
			"delete":  alice.send(http.MethodDelete, p+"/versions/"+b2[:8], ""),
			"create":  alice.send(http.MethodPost, p+"/versions", fmt.Sprintf(`{"from_version_id":%q,"description":"copy"}`, b2)),
			"publish": alice.send(http.MethodGet, p+"/versions/"+b2+"/publish-defaults", ""),
			"push":    alice.send(http.MethodPost, p+"/push", fmt.Sprintf(`{"version_id":%q}`, b2[:8])),
		} {
			body := alice.wantError(what, rec, http.StatusConflict, api.CodeVersionServerOnly)
			if body.Details["version_id"] != b2 {
				t.Errorf("%s: details %v", what, body.Details)
			}
		}

		// Alice's push is refused with the version she is missing; her
		// pull with the versions on both sides.
		alice.decode("check behind", alice.send(http.MethodPost, p+"/push/check", "{}"), &check)
		if !slices.Equal(ids(check.Missing), []string{b2}) {
			t.Fatalf("check %+v", check)
		}
		j = alice.jobFails("refused push", http.MethodPost, p+"/push", "{}", api.CodeNotLatest)
		missing, _ := j.ErrorDetails["missing"].([]any)
		if j.ErrorDetails["missing_count"] != float64(1) || j.ErrorDetails["latest_version_id"] != b2 || len(missing) != 1 ||
			missing[0].(map[string]any)["pushed_by"] != "bob" {
			t.Fatalf("not_latest details %v", j.ErrorDetails)
		}
		j = alice.jobFails("diverged pull", http.MethodPost, p+"/pull", "{}", api.CodeDiverged)
		if j.ErrorDetails["unpushed"] != float64(1) || j.ErrorDetails["missing_count"] != float64(1) {
			t.Fatalf("diverged details %v", j.ErrorDetails)
		}

		// The rebase moves her version onto Bob's and says to what.
		j = alice.jobOK("rebase", http.MethodPost, p+"/rebase", "")
		if j.Result == nil || j.Result.Rebase == nil {
			t.Fatalf("rebase result %+v", j.Result)
		}
		moved := j.Result.Rebase.Rebased
		if len(moved) != 1 || moved[0].OldID != a2 || moved[0].NewID == a2 {
			t.Fatalf("rebase result %+v", moved)
		}
		a2 = moved[0].NewID
		alice.jobFails("nothing to rebase", http.MethodPost, p+"/rebase", "", api.CodeNothingToRebase)
		if got := alice.projectState(id); got != api.StateAhead {
			t.Fatalf("after the rebase, state %s", got)
		}
		alice.jobOK("push after the rebase", http.MethodPost, p+"/push", "{}")

		// Bob is behind and pulls.
		if ps := bob.refresh(bid); ps.State != api.StateBehind {
			t.Fatalf("bob %+v", ps)
		}
		bob.jobOK("bob's pull", http.MethodPost, "/projects/"+bid.String()+"/pull", "{}")
		if got := bob.latest(bid); got != a2 {
			t.Fatalf("bob's latest %s, want %s", got, a2)
		}

		// A tag moved on both sides conflicts on push; the check names it,
		// and overwrite_tags settles it.
		alice.setTag(id, "stable", v1)
		if alice.tagConflict(id) {
			t.Fatal("a tag changed here only is a tag conflict")
		}
		alice.jobOK("push a tag", http.MethodPost, p+"/push", "{}")
		bob.jobOK("bob pulls the tag", http.MethodPost, "/projects/"+bid.String()+"/pull", "{}")
		bob.setTag(bid, "stable", a2)
		bob.jobOK("bob moves the tag", http.MethodPost, "/projects/"+bid.String()+"/push", "{}")
		alice.setTag(id, "stable", b2)
		ps = alice.refresh(id)
		if len(ps.Tags) != 1 || ps.Tags[0].Name != "stable" || ps.Tags[0].State != api.TagConflict || !ps.TagsDiverged {
			t.Fatalf("tags %+v", ps.Tags)
		}
		if !alice.tagConflict(id) || alice.projectState(id) != api.StateInSync {
			t.Fatal("a tag in the conflict state is no tag conflict on the project")
		}
		alice.decode("check conflict", alice.send(http.MethodPost, p+"/push/check", "{}"), &check)
		if len(check.TagConflicts) != 1 || check.TagConflicts[0].Name != "stable" {
			t.Fatalf("check %+v", check)
		}
		j = alice.jobFails("tag conflict", http.MethodPost, p+"/push", "{}", api.CodeTagConflict)
		tags, _ := j.ErrorDetails["tags"].([]any)
		if len(tags) != 1 || tags[0].(map[string]any)["name"] != "stable" || tags[0].(map[string]any)["server_version_id"] != a2 {
			t.Fatalf("tag_conflict details %v", j.ErrorDetails)
		}
		alice.jobOK("overwrite", http.MethodPost, p+"/push", `{"overwrite_tags":true}`)
		if alice.tagConflict(id) {
			t.Fatal("the tag conflict stayed after overwrite_tags")
		}

		// A tag changed here is left by a pull and reset with reset_tags.
		bob.jobOK("bob pulls the overwritten tag", http.MethodPost, "/projects/"+bid.String()+"/pull", "{}")
		alice.setTag(id, "stable", a2)
		alice.jobOK("alice moves it again", http.MethodPost, p+"/push", "{}")
		bob.setTag(bid, "stable", v1)
		if ps := bob.refresh(bid); !ps.TagsDiverged {
			t.Fatalf("bob's tags %+v", ps.Tags)
		}
		bob.jobOK("pull leaves the tag", http.MethodPost, "/projects/"+bid.String()+"/pull", "{}")
		if v, _ := bob.opts.Service.ResolveVersion(context.Background(), bid, "stable"); v.ID != v1 {
			t.Fatal("a pull without reset_tags moved a tag changed here")
		}
		bob.jobOK("pull resets the tag", http.MethodPost, "/projects/"+bid.String()+"/pull", `{"reset_tags":true}`)
		if v, _ := bob.opts.Service.ResolveVersion(context.Background(), bid, "stable"); v.ID != a2 {
			t.Fatal("reset_tags did not move the tag")
		}

		// A publication record reaches the server with a push that has no
		// version to send.
		alice.publish(id, a2, "v2")
		if ps := alice.sync(id); ps.PublicationsToSend != 1 || ps.State != api.StateInSync {
			t.Fatalf("publications %+v", ps)
		}
		alice.jobOK("publication push", http.MethodPost, p+"/push", "{}")
		if ps := alice.refresh(id); ps.PublicationsToSend != 0 {
			t.Fatalf("after the publication push: %+v", ps)
		}
		if list := bob.versions(bid); len(list[0].ServerPublications) != 0 {
			t.Fatalf("bob saw the record before a refresh: %+v", list[0])
		}
		bob.refresh(bid)
		if list := bob.versions(bid); list[0].ID != a2 || len(list[0].ServerPublications) != 1 || list[0].ServerPublications[0].ReportedBy != "alice" {
			t.Fatalf("bob's versions %+v", list[0])
		}

		// Deleting a version: one on the server is refused, an unpushed
		// published one needs forget_publications, an installed one is
		// refused.
		body := alice.wantError("delete on server", alice.send(http.MethodDelete, p+"/versions/"+a2, ""), http.StatusConflict, api.CodeVersionOnServer)
		if !strings.Contains(body.Message, "server") {
			t.Errorf("message %q", body.Message)
		}
		a3 := alice.createVersion(id, "demo", "numpy >=2", "pandas >=2")
		alice.publish(id, a3, "v3")
		body = alice.wantError("delete published", alice.send(http.MethodDelete, p+"/versions/latest", ""), http.StatusConflict, api.CodeVersionPublished)
		pubs, _ := body.Details["publications"].([]any)
		if body.Details["version_id"] != a3 || len(pubs) != 1 || pubs[0].(map[string]any)["tag"] != "v3" {
			t.Fatalf("version_published details %v", body.Details)
		}
		alice.wantError("bad flag", alice.send(http.MethodDelete, p+"/versions/latest?forget_publications=maybe", ""), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
		alice.wantError("delete not head", alice.send(http.MethodDelete, p+"/versions/"+v1, ""), http.StatusConflict, api.CodeVersionNotHead)
		alice.jobOK("install a3", http.MethodPost, p+"/install", fmt.Sprintf(`{"version_id":%q}`, a3))
		alice.wantError("delete installed", alice.send(http.MethodDelete, p+"/versions/latest?forget_publications=true", ""), http.StatusConflict, api.CodeVersionInstalled)

		// Bob pushes, so Alice diverges again; her reset refuses the
		// installed version, then the published one, then discards it.
		b4 := bob.createVersion(bid, "demo", "polars >=1")
		bob.jobOK("bob pushes again", http.MethodPost, "/projects/"+bid.String()+"/push", "{}")
		agreed := fmt.Sprintf(`{"unpushed_version_ids":[%q]}`, a3)
		alice.jobFails("reset installed", http.MethodPost, p+"/reset-to-server", agreed, api.CodeVersionInstalled)
		alice.jobOK("uninstall", http.MethodPost, p+"/uninstall", "")
		// A reset deletes only the unpushed versions the client sent.
		alice.jobFails("reset none agreed", http.MethodPost, p+"/reset-to-server", "{}", api.CodeConcurrentChange)
		alice.jobFails("reset another agreed", http.MethodPost, p+"/reset-to-server", fmt.Sprintf(`{"unpushed_version_ids":[%q]}`, a2), api.CodeConcurrentChange)
		j = alice.jobFails("reset published", http.MethodPost, p+"/reset-to-server", agreed, api.CodeVersionPublished)
		if j.ErrorDetails["version_id"] != a3 {
			t.Fatalf("reset published details %v", j.ErrorDetails)
		}
		j = alice.jobOK("reset", http.MethodPost, p+"/reset-to-server", fmt.Sprintf(`{"unpushed_version_ids":[%q],"forget_publications":true}`, a3))
		if r := j.Result; r == nil || r.ResetToServer == nil || !slices.Equal(r.ResetToServer.Deleted, []string{a3}) || !slices.Equal(r.ResetToServer.Pulled, []string{b4}) {
			t.Fatalf("reset result %+v", j.Result)
		}
		if got := alice.latest(id); got != b4 {
			t.Fatalf("after the reset, latest %s, want bob's %s", got, b4)
		}
		if got := alice.projectState(id); got != api.StateInSync {
			t.Fatalf("after the reset, state %s", got)
		}

		// A job of the project holds the sync routes off.
		started, release := make(chan struct{}), make(chan struct{})
		held, err := alice.opts.Jobs.Submit(context.Background(), id, jobs.TypePull, func(ctx context.Context, _ io.Writer) error {
			close(started)
			select {
			case <-release:
			case <-ctx.Done():
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		<-started
		body = alice.wantError("busy", alice.send(http.MethodPost, p+"/push", "{}"), http.StatusConflict, api.CodeProjectBusy)
		if jobIDs, _ := body.Details["job_ids"].([]any); len(jobIDs) != 1 || jobIDs[0] != held.ID.String() {
			t.Errorf("busy details %v", body.Details)
		}
		close(release)
		alice.wait(held)

		// A viewer's push is refused by the server; a project no longer
		// shared is denied, and a deleted one gone.
		carol := newMachine(t, srv, "carol")
		shareWith(t, srv, serverID, "carol", core.RoleView)
		cid := carol.importFrom(serverID, "demo")
		carol.createVersion(cid, "demo", "scipy >=1")
		carol.jobFails("viewer push", http.MethodPost, "/projects/"+cid.String()+"/push", "{}", api.CodeServerDenied)
		unshare(t, srv, "carol")
		carol.wantError("denied", carol.send(http.MethodPost, "/projects/"+cid.String()+"/sync/refresh", ""), http.StatusConflict, api.CodeServerDenied)
		if got := carol.projectState(cid); got != api.StateDenied {
			t.Fatalf("carol's state %s", got)
		}
		deleteServerProject(t, srv, serverID, "alice")
		alice.wantError("gone", alice.send(http.MethodPost, p+"/sync/refresh", ""), http.StatusConflict, api.CodeServerProjectGone)
		if got := alice.projectState(id); got != api.StateGone {
			t.Fatalf("alice's state %s", got)
		}
	})
}

// deleteServerProject deletes the server project as username, its owner.
func deleteServerProject(t *testing.T, srv *servertest.Server, serverProjectID, username string) {
	t.Helper()
	req, err := http.NewRequest(http.MethodDelete, srv.BaseURL+"/projects/"+serverProjectID, bytes.NewReader(nil))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Authorization", "Bearer "+srv.Token(username))
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent && resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("deleting the server project: %d %s", resp.StatusCode, body)
	}
}

// TestVersionRefsResolveOverBothSets: a route that takes a version
// reference resolves it among the versions here and on the server, as
// GET /projects/{id}/versions/{version} does, before it refuses one on the
// server only: a prefix of a version here and of one on the server only is
// ambiguous, never the one here.
func TestVersionRefsResolveOverBothSets(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startSyncServer(t, d)
		alice := newMachine(t, srv, "alice")
		bob := newMachine(t, srv, "bob")
		id, _ := alice.createProject("demo")
		p := "/projects/" + id.String()
		alice.jobOK("first push", http.MethodPost, p+"/push", `{"server_name":"demo"}`)
		serverID := alice.sync(id).Link.ServerProjectID

		shareWith(t, srv, serverID, "bob", core.RoleEdit)
		bid := bob.importFrom(serverID, "demo")
		b2 := bob.createVersion(bid, "demo", "seaborn >=0.13")
		bob.jobOK("bob's push", http.MethodPost, "/projects/"+bid.String()+"/push", "{}")
		a2 := alice.createVersion(id, "demo", "numpy >=2")
		ps := alice.refresh(id)

		// The copy of bob's version gets an ID that starts as a2's: two
		// real IDs are unlikely to share a prefix.
		twin := a2[:8] + strings.Repeat("0", len(a2)-8)
		if err := alice.db.Model(&sdkserver.ServerVersion{}).Where("link_id = ? AND id = ?", ps.Link.ID, b2).Update("id", twin).Error; err != nil {
			t.Fatal(err)
		}

		for what, rec := range map[string]*httptest.ResponseRecorder{
			"version":  alice.send(http.MethodGet, p+"/versions/"+a2[:8], ""),
			"delete":   alice.send(http.MethodDelete, p+"/versions/"+a2[:8]+"?forget_publications=true", ""),
			"check":    alice.send(http.MethodPost, p+"/push/check", fmt.Sprintf(`{"version_id":%q}`, a2[:8])),
			"push":     alice.send(http.MethodPost, p+"/push", fmt.Sprintf(`{"version_id":%q}`, a2[:8])),
			"defaults": alice.send(http.MethodGet, p+"/versions/"+a2[:8]+"/publish-defaults", ""),
		} {
			alice.wantError(what, rec, http.StatusConflict, api.CodeAmbiguousVersion)
		}
		if list := alice.versions(id); list[0].ID != a2 {
			t.Fatalf("a2 was deleted: %+v", list)
		}

		// The full ID names the version here.
		if rec := alice.send(http.MethodDelete, p+"/versions/"+a2, ""); rec.Code != http.StatusNoContent {
			t.Fatalf("delete by ID: %d %s", rec.Code, rec.Body)
		}
	})
}
