package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// fakePixi stands in for sdk/exec, so the project SDK runs without a pixi
// binary: Lock writes the pixi.lock fakeLockFor gives, CheckLock accepts
// only that lock, and Install creates .pixi/envs/default.
type fakePixi struct{}

// fakeLockFor is the pixi.lock the fake writes, and accepts, for a
// manifest. The fake server's versions use it too, so a pulled version's
// lock is current.
func fakeLockFor(manifest string) string {
	sum := sha256.Sum256([]byte(manifest))
	return fmt.Sprintf("version: 6\n# fake lock for %x\n", sum[:8])
}

func (fakePixi) Lock(_ context.Context, dir string, _ io.Writer) error {
	manifest, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, artifact.LockFile), []byte(fakeLockFor(string(manifest))), 0o644)
}

type fakeStaleLock struct{}

func (fakeStaleLock) Error() string   { return "lock file is not up to date" }
func (fakeStaleLock) StaleLock() bool { return true }

func (fakePixi) CheckLock(_ context.Context, dir string, _ io.Writer) error {
	manifest, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile))
	if err != nil {
		return err
	}
	lock, err := os.ReadFile(filepath.Join(dir, artifact.LockFile))
	if err != nil || string(lock) != fakeLockFor(string(manifest)) {
		return fakeStaleLock{}
	}
	return nil
}

func (fakePixi) Install(_ context.Context, dir string, _ io.Writer) error {
	return os.MkdirAll(filepath.Join(dir, ".pixi", "envs", "default"), 0o755)
}

// testManifest is a pixi.toml for a project called name that requests
// deps, each "name spec".
func testManifest(name string, deps ...string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[workspace]\nname = %q\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\n", name)
	for _, d := range deps {
		n, spec, _ := strings.Cut(d, " ")
		fmt.Fprintf(&b, "%s = %q\n", n, spec)
	}
	return b.String()
}

// linkHarness is a harness whose service has a project SDK over the same
// database (with this package's hooks in its options, as the composition
// roots wire them), connected to a test server whose versions, tags and
// publication records are a fakeServer.
type linkHarness struct {
	*harness
	runner *jobs.Memory
	ts     *testServer
	fake   *fakeServer
	// token is the access token of a connection to a server with oidc.
	token string

	mu sync.Mutex
	// refs are what Options.Publications returns, by project.
	refs map[uuid.UUID][]PublishedRef
}

// newLinkHarness returns a linkHarness connected to its server, which has
// authentication disabled.
func newLinkHarness(t *testing.T) *linkHarness {
	t.Helper()
	return newLinkHarnessAuth(t, apigen.AuthTypeNone)
}

// newLinkHarnessAuth returns a linkHarness connected to its server, whose
// authentication type is auth. A server with oidc is connected to with a
// token, h.token, which the test can revoke.
func newLinkHarnessAuth(t *testing.T, auth apigen.AuthType) *linkHarness {
	t.Helper()
	h := &linkHarness{harness: newHarness(t), runner: jobs.NewMemory(jobs.Options{}), refs: map[uuid.UUID][]PublishedRef{}}
	svc, err := local.New(local.Options{
		DB:                  h.db,
		Jobs:                h.runner,
		Pixi:                fakePixi{},
		DataDir:             t.TempDir(),
		ProjectsDir:         filepath.Join(t.TempDir(), "projects"),
		Author:              "alice",
		DeleteHooks:         []local.DeleteHook{DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{CheckVersionDelete},
		VersionHooks:        []local.VersionHook{VersionChanged},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		h.runner.Close()
		svc.Close()
	})
	h.local = svc
	h.publications = func(_ context.Context, projectID uuid.UUID) ([]PublishedRef, error) {
		h.mu.Lock()
		defer h.mu.Unlock()
		return append([]PublishedRef(nil), h.refs[projectID]...), nil
	}
	h.svc = h.newService()
	h.ts = newTestServer(t, auth)
	h.fake = newFakeServer(h.ts, h.clock.Now)
	if auth == apigen.AuthTypeOIDC {
		h.token = h.ts.idp.Token(alice)
	}
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: h.ts.URL(), Token: h.token}); err != nil {
		t.Fatal(err)
	}
	return h
}

// setRefs sets what Options.Publications returns for the project.
func (h *linkHarness) setRefs(projectID uuid.UUID, refs ...PublishedRef) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.refs[projectID] = refs
}

// wait waits for a job and fails the test unless it completed.
func (h *linkHarness) wait(job *jobs.Job) {
	h.t.Helper()
	done, err := h.runner.Wait(ctxT(h.t), job.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	if done.Status != jobs.StatusCompleted {
		h.t.Fatalf("job %s ended %s: %s", done.Type, done.Status, done.Error)
	}
}

// createProject creates a local project whose first version requests deps.
func (h *linkHarness) createProject(name string, deps ...string) (*local.Project, *local.ProjectVersion) {
	h.t.Helper()
	p, job, err := h.local.CreateProject(ctxT(h.t), local.CreateProjectRequest{Name: name, Manifest: testManifest(name, deps...)})
	if err != nil {
		h.t.Fatal(err)
	}
	h.wait(job)
	return p, h.version(p.ID, "latest")
}

// createVersion records a new version of the project, on its latest, that
// requests deps, and returns it.
func (h *linkHarness) createVersion(p *local.Project, deps ...string) *local.ProjectVersion {
	h.t.Helper()
	latest := h.version(p.ID, "latest")
	h.clock.Advance(time.Second)
	manifest := testManifest(p.Name, deps...)
	res, err := h.local.CreateVersion(ctxT(h.t), local.CreateVersionRequest{ProjectID: p.ID, FromVersionID: latest.ID, Manifest: &manifest})
	if err != nil {
		h.t.Fatal(err)
	}
	if res.Job != nil {
		h.wait(res.Job)
	}
	v := h.version(p.ID, "latest")
	if v.ID == latest.ID {
		h.t.Fatal("no version was recorded")
	}
	return v
}

// version returns a whole version of the project.
func (h *linkHarness) version(projectID uuid.UUID, ref string) *local.ProjectVersion {
	h.t.Helper()
	v, err := h.local.ResolveVersion(ctxT(h.t), projectID, ref)
	if err != nil {
		h.t.Fatal(err)
	}
	return v
}

// push puts a local version on the fake server's project, as a push does.
func (h *linkHarness) push(serverID string, v *local.ProjectVersion) {
	h.t.Helper()
	if r := h.fake.accept(serverID, fakeVersionOf(v)); r != nil {
		h.t.Fatalf("the fake server refused version %s: %+v", local.ShortID(v.ID), *r)
	}
}

// fakeVersionOf is a local version as the fake server holds it.
func fakeVersionOf(v *local.ProjectVersion) fakeVersion {
	return newFakeVersion(v.BaseVersionID, v.Manifest, v.Lock, v.Author, v.Description, v.CreatedAt)
}

// copyRowOf is a fake server's version as a row of a copy of the line,
// without its link and files.
func copyRowOf(v fakeVersion) ServerVersion {
	return ServerVersion{
		ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
		Description: v.Description, CreatedAt: v.CreatedAt, PushedBy: v.PushedBy.Username, PushedAt: v.PushedAt,
	}
}

// link records a link of the project to the server project, as a first
// push or an import does, and refreshes it.
func (h *linkHarness) link(p *local.Project, serverID string) *ProjectLink {
	h.t.Helper()
	l := h.linkOnly(p, serverID)
	h.refresh(p.ID)
	return l
}

// linkOnly records a link of the project to the server project on the
// connected server, with an empty copy.
func (h *linkHarness) linkOnly(p *local.Project, serverID string) *ProjectLink {
	h.t.Helper()
	conn := h.row()
	var l *ProjectLink
	err := h.db.Transaction(func(tx *gorm.DB) error {
		var err error
		l, err = createLink(tx, newLink{ProjectID: p.ID, ServerURL: conn.URL, ServerProjectID: serverID, ServerProjectName: p.Name}, h.clock.Now())
		return err
	})
	if err != nil {
		h.t.Fatal(err)
	}
	return l
}

// linkedProject creates a local project with one version, pushes it to a
// new server project, and links the two.
func (h *linkHarness) linkedProject(name string, deps ...string) (*local.Project, *local.ProjectVersion, string) {
	h.t.Helper()
	p, v := h.createProject(name, deps...)
	serverID := h.fake.addProject(name)
	h.push(serverID, v)
	h.link(p, serverID)
	return p, v, serverID
}

// refresh refreshes the project and fails the test on an error.
func (h *linkHarness) refresh(projectID uuid.UUID) *ProjectSync {
	h.t.Helper()
	ps, err := h.svc.Refresh(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatalf("Refresh: %v", err)
	}
	return ps
}

// sync is GetSync, with the network forbidden while it runs.
func (h *linkHarness) sync(projectID uuid.UUID) *ProjectSync {
	h.t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	ps, err := h.svc.GetSync(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatalf("GetSync: %v", err)
	}
	return ps
}

// rows is ListVersions, with the network forbidden while it runs.
func (h *linkHarness) rows(projectID uuid.UUID) []VersionSync {
	h.t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	rows, err := h.svc.ListVersions(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatalf("ListVersions: %v", err)
	}
	return rows
}

// pull records the server version as a pull does, from the files in the
// copy, emptying them there in the same transaction.
func (h *linkHarness) pull(projectID uuid.UUID, linkID uuid.UUID, id string) {
	h.t.Helper()
	sv := h.copyRow(linkID, id)
	if sv.Manifest == "" {
		h.t.Fatalf("the copy holds no files of version %s", local.ShortID(id))
	}
	_, err := h.local.RecordPulledVersion(ctxT(h.t), projectID, pulledOf(sv), func(tx *gorm.DB, _ *local.ProjectVersion) error {
		return clearLocalFiles(tx, projectID)
	})
	if err != nil {
		h.t.Fatal(err)
	}
}

// pulledOf is a row of the copy, with its files, as sdk/local records it.
func pulledOf(sv ServerVersion) local.PulledVersion {
	return local.PulledVersion{
		ID: sv.ID, BaseVersionID: sv.BaseVersionID,
		EnvironmentSpecification: local.EnvironmentSpecification{Manifest: sv.Manifest, Lock: sv.Lock},
		ContentHash:              sv.ContentHash, Author: sv.Author, Description: sv.Description, CreatedAt: sv.CreatedAt,
	}
}

// copyRow returns one row of a link's copy of the line, with its files.
func (h *linkHarness) copyRow(linkID uuid.UUID, id string) ServerVersion {
	h.t.Helper()
	var sv ServerVersion
	if err := h.db.Where("link_id = ? AND id = ?", linkID, id).First(&sv).Error; err != nil {
		h.t.Fatalf("copy row %s: %v", local.ShortID(id), err)
	}
	return sv
}

// copyIDs returns the IDs of a link's copy of the line, the first first.
func (h *linkHarness) copyIDs(linkID uuid.UUID) []string {
	h.t.Helper()
	line, err := copyLine(h.db, linkID)
	if err != nil {
		h.t.Fatal(err)
	}
	out := []string{}
	for _, v := range line {
		out = append(out, v.ID)
	}
	return out
}

// snapshot is everything a link's copy holds, to compare before and after
// a refresh that must change nothing.
func (h *linkHarness) snapshot(linkID uuid.UUID) string {
	h.t.Helper()
	var versions []ServerVersion
	var tags []ServerTag
	var pubs []ServerPublication
	var links []ProjectLink
	h.db.Where("link_id = ?", linkID).Order("id").Find(&versions)
	h.db.Where("link_id = ?", linkID).Order("name").Find(&tags)
	h.db.Where("link_id = ?", linkID).Order("host, repository, tag").Find(&pubs)
	h.db.Where("id = ?", linkID).Find(&links)
	var b strings.Builder
	for _, v := range versions {
		fmt.Fprintf(&b, "v %s %s %d\n", v.ID, deref(v.BaseVersionID), len(v.Manifest))
	}
	for _, t := range tags {
		fmt.Fprintf(&b, "t %s %s %s\n", t.Name, deref(t.VersionID), deref(t.SyncedVersionID))
	}
	for _, p := range pubs {
		fmt.Fprintf(&b, "p %s %s %s %s %s %v\n", p.Host, p.Repository, p.Tag, p.VersionID, p.Digest, p.SentHere)
	}
	for _, l := range links {
		fmt.Fprintf(&b, "l %s %v %s %v\n", deref(l.LatestVersionID), l.SyncedAt, l.Status, l.StatusAt)
	}
	return b.String()
}

// states returns the ID and state of each row, in order.
func states(rows []VersionSync) []string {
	out := make([]string, len(rows))
	for i, r := range rows {
		out[i] = local.ShortID(r.id()) + " " + string(r.State)
	}
	return out
}

// want builds the expected states of rows.
func want(pairs ...any) []string {
	out := make([]string, 0, len(pairs)/2)
	for i := 0; i < len(pairs); i += 2 {
		out = append(out, local.ShortID(pairs[i].(string))+" "+string(pairs[i+1].(SyncState)))
	}
	return out
}

func equal(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// tagsOf returns the tag states of a ProjectSync as "name state here server".
func tagsOf(ps *ProjectSync) []string {
	out := []string{}
	for _, t := range ps.Tags {
		out = append(out, fmt.Sprintf("%s %s %s %s", t.Name, t.State, local.ShortID(t.VersionID), local.ShortID(t.ServerVersionID)))
	}
	sort.Strings(out)
	return out
}

func tagLine(name string, state TagState, here, server string) string {
	return fmt.Sprintf("%s %s %s %s", name, state, local.ShortID(here), local.ShortID(server))
}
