package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

const fakeSpecBody = `{"platforms": ["linux-64"], "channels": ["conda-forge"], "packages": [{"name": "numpy", "operator": ">=", "constraint": "1.26"}]}`

// createFakeProjectBody is the body of POST /projects for a project with the
// default path for testing only.
func createFakeProjectBody(t *testing.T, name string) string {
	t.Helper()

	return `{"name": "` + name + `", "description": "First version", "spec": ` + fakeSpecBody + `}`
}

// createFakeProjectAtPathBody is the body of POST /projects for a project at path.
func createFakeProjectAtPathBody(t *testing.T, name, path string) string {
	t.Helper()

	b, err := json.Marshal(map[string]any{"name": name, "description": "First version", "path": path, "spec": json.RawMessage(fakeSpecBody)})
	if err != nil {
		t.Fatal(err)
	}

	return string(b)
}

// parseTestID parses a project or job ID from a response.
func parseTestID(t *testing.T, s string) uuid.UUID {
	t.Helper()

	id, err := uuid.Parse(s)
	if err != nil {
		t.Fatalf("parse ID %q: %v", s, err)
	}

	return id
}

// versionIDPattern is a version ID on the wire: the version's hash.
var versionIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// recordedVersion waits for the job and returns the ID of the version it
// recorded, which must be a hash.
func (e jobEnv) recordedVersion(t *testing.T, jobID string) string {
	t.Helper()

	j := e.wait(t, parseTestID(t, jobID))
	if j.Status != jobs.StatusCompleted || j.VersionID == nil {
		t.Fatalf("job %+v, want a completed job that recorded a version", j)
	}

	if !versionIDPattern.MatchString(*j.VersionID) {
		t.Fatalf("version ID %q is not a hash of 64 lowercase hex characters", *j.VersionID)
	}

	return *j.VersionID
}

// listedProject returns the project with the given ID from GET /projects,
// decoded and as raw JSON.
func (e jobEnv) listedProject(t *testing.T, id string) (api.ProjectSummary, map[string]json.RawMessage) {
	t.Helper()

	rec := do(e.h, http.MethodGet, api.Prefix+"/projects")
	list := decodeResponse[api.ProjectList](t, rec, http.StatusOK)
	raw := decodeResponse[map[string][]map[string]json.RawMessage](t, rec, http.StatusOK)

	for i, p := range list.Projects {
		if p.ID == id {
			return p, raw["projects"][i]
		}
	}

	t.Fatalf("project %s is not in the list %+v", id, list.Projects)

	return api.ProjectSummary{}, nil
}

// wantNull checks that each key is in the JSON object with the value null,
// not left out.
func wantNull(t *testing.T, what string, obj map[string]json.RawMessage, keys ...string) {
	t.Helper()

	for _, k := range keys {
		if v, ok := obj[k]; !ok || string(v) != "null" {
			t.Errorf("%s %s = %q (present %t), want null", what, k, v, ok)
		}
	}
}

func TestCreateProject_Spec(t *testing.T) {
	e := newJobEnv(t)
	rec := do(e.h, http.MethodPost, api.Prefix+"/projects",
		withBody(`{"name": "data-science", "description": "Analysis", "tags": ["first"], "spec": `+fakeSpecBody+`}`))
	out := decodeResponse[api.CreatedProject](t, rec, http.StatusAccepted)

	created := decodeResponse[map[string]map[string]json.RawMessage](t, rec, http.StatusAccepted)
	wantNull(t, "created project", created["project"], "installed_version_id", "last_installed_version_id")

	if out.Project.ID == "" || out.Project.Name != "data-science" || filepath.Base(out.Project.Path) != "data-science" {
		t.Fatalf("project %+v", out.Project)
	}

	if out.Job.Type != string(jobs.TypeCreate) || out.Job.ProjectID != out.Project.ID || out.Job.ProjectName != "data-science" || out.Job.Install {
		t.Fatalf("job %+v", out.Job)
	}

	first := e.recordedVersion(t, out.Job.ID)

	// The job route reports the same version ID as the job did.
	if j := decodeResponse[api.Job](t, do(e.h, http.MethodGet, api.Prefix+"/jobs/"+out.Job.ID), http.StatusOK); j.VersionID != first {
		t.Errorf("job version_id %q, want %s", j.VersionID, first)
	}

	manifest, err := os.ReadFile(filepath.Join(out.Project.Path, artifact.ManifestFile))
	if err != nil || !strings.Contains(string(manifest), "numpy") || !strings.Contains(string(manifest), ">=1.26") || strings.Contains(string(manifest), "Analysis") {
		t.Fatalf("pixi.toml %q, %v, want numpy >=1.26 and not the description, which is the first version's", manifest, err)
	}

	rec = do(e.h, http.MethodGet, api.Prefix+"/projects/"+out.Project.ID)
	detail := decodeResponse[api.ProjectDetail](t, rec, http.StatusOK)

	got := decodeResponse[map[string]json.RawMessage](t, rec, http.StatusOK)
	wantNull(t, "project", got, "installed_version_id", "last_installed_version_id", "job_id")

	// The project record, the detail and the list name the version IDs
	// alike, with the _id suffix. The record carries no version object.
	for _, k := range []string{"installed_version", "last_installed_version", "latest_version"} {
		if _, ok := created["project"][k]; ok {
			t.Errorf("created project has %s, want only %s_id", k, k)
		}
	}

	if _, ok := got["last_installed_version"]; ok {
		t.Error("project has last_installed_version, want it named last_installed_version_id")
	}

	if detail.State != string(local.StateNotInstalled) || detail.VersionCount != 1 || detail.LatestVersionID == nil || *detail.LatestVersionID != first {
		t.Fatalf("project after create %+v, want one version, %s, as latest_version_id", detail, first)
	}

	listed, rawListed := e.listedProject(t, out.Project.ID)
	wantNull(t, "listed project", rawListed, "installed_version_id", "last_installed_version_id", "job_id", "installed_version")

	if listed.LatestVersionID == nil || *listed.LatestVersionID != first {
		t.Fatalf("listed project %+v, want latest_version_id %s", listed, first)
	}

	// latest_version is the version latest_version_id names, with its
	// description and tags.
	for what, p := range map[string]api.ProjectSummary{"project": detail.ProjectSummary, "listed project": listed} {
		if v := p.LatestVersion; v == nil || v.ID != first || !slices.Equal(v.Tags, []string{"latest", "first"}) || v.CreatedAt.IsZero() {
			t.Errorf("%s latest_version = %+v, want version %s tagged latest and first", what, v, first)
		}

		if p.OfferInstallLatest {
			t.Errorf("%s offers Install latest with nothing installed", what)
		}
	}
}

// With install, the create job also installs the first version.
func TestCreateProject_Install(t *testing.T) {
	e := newJobEnv(t)
	out := decodeResponse[api.CreatedProject](t, do(e.h, http.MethodPost, api.Prefix+"/projects",
		withBody(`{"name": "with-install", "description": "First version", "install": true, "spec": `+fakeSpecBody+`}`)), http.StatusAccepted)
	if !out.Job.Install {
		t.Errorf("the create job of a create with install = %+v, want install", out.Job)
	}

	first := e.recordedVersion(t, out.Job.ID)
	if job := decodeResponse[api.Job](t, do(e.h, http.MethodGet, api.Prefix+"/jobs/"+out.Job.ID), http.StatusOK); !job.Install {
		t.Errorf("GET /jobs/{id} of the create = %+v, want install", job)
	}

	detail := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+out.Project.ID), http.StatusOK)
	listed, _ := e.listedProject(t, out.Project.ID)

	for what, p := range map[string]api.ProjectSummary{"project": detail.ProjectSummary, "listed project": listed} {
		if p.InstalledVersionID == nil || *p.InstalledVersionID != first ||
			p.LastInstalledVersionID == nil || *p.LastInstalledVersionID != first ||
			p.LatestVersionID == nil || *p.LatestVersionID != first {
			t.Errorf("%s after a create with install %+v, want version %s installed, last installed and latest", what, p, first)
		}
	}
}

func TestCreateProject_ManifestAtPath(t *testing.T) {
	e := newJobEnv(t)
	dir := filepath.Join(t.TempDir(), "elsewhere")
	manifest := "[workspace]\nname = \"x\"\nchannels = [\"conda-forge\"]\nplatforms = [\"osx-arm64\"]\n"
	body, err := json.Marshal(map[string]any{"name": "from-toml", "description": "First version", "path": dir, "manifest": manifest})
	if err != nil {
		t.Fatal(err)
	}

	out := decodeResponse[api.CreatedProject](t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(string(body))), http.StatusAccepted)
	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
		t.Fatalf("create job %+v", j)
	}

	// The project's path has its symlinks resolved, and the temporary
	// directory is behind one on macOS (/var is a link to /private/var).
	parent, err := filepath.EvalSymlinks(filepath.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}

	if want := filepath.Join(parent, "elsewhere"); out.Project.Path != want {
		t.Fatalf("path %s, want %s", out.Project.Path, want)
	}

	if _, err := os.Stat(filepath.Join(dir, artifact.ManifestFile)); err != nil {
		t.Fatal(err)
	}
}

func TestCreateProject_Errors(t *testing.T) {
	e := newJobEnv(t)
	taken := e.createProject(t, "taken")
	withToml := t.TempDir()

	if err := os.WriteFile(filepath.Join(withToml, artifact.ManifestFile), []byte("[workspace]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	aFile := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(aFile, nil, 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"invalid name", createFakeProjectBody(t, "Bad Name"), http.StatusUnprocessableEntity, "invalid_name"},
		{"no platform", `{"name": "p", "description": "d", "spec": {"channels": ["conda-forge"]}}`, http.StatusUnprocessableEntity, "no_platform"},
		{"spec and manifest", `{"name": "p", "description": "d", "manifest": "[workspace]", "spec": ` + fakeSpecBody + `}`, http.StatusUnprocessableEntity, "invalid_manifest"},
		{"bad manifest", `{"name": "p", "description": "d", "manifest": "not toml ["}`, http.StatusUnprocessableEntity, "invalid_manifest"},
		{"reserved tag", `{"name": "p", "description": "d", "tags": ["latest"], "spec": ` + fakeSpecBody + `}`, http.StatusUnprocessableEntity, "invalid_tag"},
		{"no description", `{"name": "p", "spec": ` + fakeSpecBody + `}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"blank description", `{"name": "p", "description": " \n", "spec": ` + fakeSpecBody + `}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"name taken", createFakeProjectBody(t, "taken"), http.StatusConflict, "name_taken"},
		{"path taken", createFakeProjectAtPathBody(t, "other", taken.Path), http.StatusConflict, "path_taken"},
		{"path not empty", createFakeProjectAtPathBody(t, "other", withToml), http.StatusConflict, "path_not_empty"},
		{"path is a file", createFakeProjectAtPathBody(t, "other", aFile), http.StatusUnprocessableEntity, "invalid_path"},
		{"path under a file", createFakeProjectAtPathBody(t, "other", filepath.Join(aFile, "sub")), http.StatusUnprocessableEntity, "invalid_path"},
		{"malformed JSON", `{"name": `, http.StatusBadRequest, api.CodeInvalidBody},
		{"unknown field", `{"name": "p", "plaforms": ["linux-64"]}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"two values", `{"name": "p"} {}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"no body", ``, http.StatusBadRequest, api.CodeInvalidBody},
		{"too large", `{"name": "p", "manifest": "` + strings.Repeat("#", maxRequestBody) + `"}`, http.StatusRequestEntityTooLarge, api.CodeBodyTooLarge},
		{"too large after the object", `{"name": "p"}` + strings.Repeat(" ", maxRequestBody), http.StatusRequestEntityTooLarge, api.CodeBodyTooLarge},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(tt.body)), tt.status, tt.code)
		})
	}

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 1 {
		t.Fatalf("a refused create left a project: %+v", list.Projects)
	}
}

// The API refuses a path that is not absolute: it would be resolved
// against the working directory, or the home directory, of the serving
// process, not of the client that sent it.
func TestCreateProject_PathMustBeAbsolute(t *testing.T) {
	e := newJobEnv(t)
	wd := t.TempDir()
	t.Chdir(wd)

	for _, path := range []string{"rel/dir", "./rel", "rel", "~/rel", "~"} {
		t.Run(path, func(t *testing.T) {
			body := wantError(t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(createFakeProjectAtPathBody(t, "relative", path))),
				http.StatusUnprocessableEntity, "invalid_path")
			if !strings.Contains(body.Message, "must be absolute") {
				t.Errorf("message %q does not say the path must be absolute", body.Message)
			}
		})
	}

	if entries, err := os.ReadDir(wd); err != nil || len(entries) != 0 {
		t.Fatalf("a refused create wrote to the working directory: %v, %v", entries, err)
	}

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 0 {
		t.Fatalf("a refused create left a project: %+v", list.Projects)
	}
}

func TestListProjects_Empty(t *testing.T) {
	e := newJobEnv(t)
	rec := do(e.h, http.MethodGet, api.Prefix+"/projects")

	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"projects":[]}` {
		t.Fatalf("empty list: %d %s", rec.Code, rec.Body)
	}
}

func TestListProjects_SortedByName(t *testing.T) {
	e := newJobEnv(t)
	e.createProject(t, "zeta")
	e.createProject(t, "alpha")

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)

	var names []string

	for _, p := range list.Projects {
		names = append(names, p.Name)

		if p.State != string(local.StateNotInstalled) || p.ServerLinks == nil {
			t.Errorf("project %+v", p)
		}
	}

	if !slices.Equal(names, []string{"alpha", "zeta"}) {
		t.Fatalf("names %v, want ordered by name", names)
	}
}

func TestGetProject_Found(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "found")

	got := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+p.ID.String()), http.StatusOK)
	if got.ID != p.ID.String() || got.Name != "found" || got.Path != p.Path || got.State != string(local.StateNotInstalled) {
		t.Fatalf("project %+v", got)
	}

	job, err := e.opts.Service.InstallVersion(context.Background(), local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}

	if j := e.wait(t, job.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("install job %+v", j)
	}

	after := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+p.ID.String()), http.StatusOK)
	if after.InstalledVersionID == nil || !versionIDPattern.MatchString(*after.InstalledVersionID) ||
		after.LastInstalledVersionID == nil || *after.LastInstalledVersionID != *after.InstalledVersionID ||
		after.LatestVersionID == nil || *after.LatestVersionID != *after.InstalledVersionID {
		t.Fatalf("after install %+v, want installed_version_id, last_installed_version_id and latest_version_id to be the one version's hash", after)
	}
}

// offer_install_latest follows the installs: a newer version is offered,
// an older version installed on purpose takes the offer away, and the
// installed and latest versions come with the list.
func TestListProjects_InstallLatest(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "offered")
	id := p.ID.String()

	// The fake pixi installs nothing: the environment is made here.
	if err := os.MkdirAll(filepath.Join(p.Path, ".pixi", "envs"), 0o755); err != nil {
		t.Fatal(err)
	}

	install := func(versionID string) {
		t.Helper()

		out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodPost, api.Prefix+"/projects/"+id+"/install",
			withBody(`{"version_id": "`+versionID+`"}`)), http.StatusAccepted)
		if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
			t.Fatalf("install job %+v", j)
		}
	}

	first, _ := e.listedProject(t, id)
	install(*first.LatestVersionID)

	copied := decodeResponse[api.CreatedVersion](t, do(e.h, http.MethodPost, api.Prefix+"/projects/"+id+"/versions",
		withBody(`{"from_version_id": "`+*first.LatestVersionID+`", "description": "Added seaborn"}`)), http.StatusCreated)

	listed, _ := e.listedProject(t, id)
	if !listed.OfferInstallLatest || listed.InstalledVersion == nil || listed.InstalledVersion.ID != *first.LatestVersionID ||
		listed.LatestVersion == nil || listed.LatestVersion.ID != copied.Version.ID || listed.LatestVersion.Description != "Added seaborn" {
		t.Fatalf("listed %+v, want Install latest offered for the copy", listed)
	}

	// The older version again, on purpose.
	install(*first.LatestVersionID)

	if listed, _ = e.listedProject(t, id); listed.OfferInstallLatest {
		t.Fatalf("listed %+v, want no Install latest after an older version is installed on purpose", listed)
	}

	detail := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+id), http.StatusOK)
	if detail.OfferInstallLatest || detail.InstalledVersion == nil || !slices.Equal(detail.InstalledVersion.Tags, []string{}) {
		t.Fatalf("project %+v, want the first version installed with no tag and no offer", detail)
	}
}

func TestGetProject_NotFound(t *testing.T) {
	e := newJobEnv(t)

	tests := []struct {
		name, id string
	}{
		{"unknown project", uuid.NewString()},
		{"not a uuid", "not-a-uuid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+tt.id), http.StatusNotFound, api.CodeNotFound)
		})
	}
}

func TestGetProject_AfterUninstall(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "uninstalled")
	path := api.Prefix + "/projects/" + p.ID.String()

	install, err := e.opts.Service.InstallVersion(context.Background(), local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}

	if j := e.wait(t, install.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("install job %+v", j)
	}

	before := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, path), http.StatusOK)
	if before.InstalledVersionID == nil {
		t.Fatalf("project after install %+v, want an installed version", before)
	}

	uninstall, err := e.opts.Service.Uninstall(context.Background(), p.ID)
	if err != nil {
		t.Fatal(err)
	}

	if j := e.wait(t, uninstall.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("uninstall job %+v", j)
	}

	ids := decodeResponse[map[string]json.RawMessage](t, do(e.h, http.MethodGet, path), http.StatusOK)
	wantNull(t, "project after uninstall", ids, "installed_version_id")

	if v := string(ids["last_installed_version_id"]); v != `"`+*before.InstalledVersionID+`"` {
		t.Errorf("last_installed_version_id = %s, want the version installed before, %s", v, *before.InstalledVersionID)
	}

	// The project record that rename returns carries the same two IDs.
	renamed := decodeResponse[api.Project](t, do(e.h, http.MethodPatch, path, withBody(`{"name": "renamed"}`)), http.StatusOK)
	if renamed.InstalledVersionID != nil || renamed.LastInstalledVersionID == nil || *renamed.LastInstalledVersionID != *before.InstalledVersionID {
		t.Errorf("renamed project %+v, want no installed version and last installed %s", renamed, *before.InstalledVersionID)
	}
}

func TestRenameProject_Valid(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "before")
	path := api.Prefix + "/projects/" + p.ID.String()

	got := decodeResponse[api.Project](t, do(e.h, http.MethodPatch, path, withBody(`{"name": "after"}`)), http.StatusOK)
	if got.ID != p.ID.String() || got.Name != "after" || got.Path != p.Path {
		t.Fatalf("renamed %+v", got)
	}

	if d := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, path), http.StatusOK); d.Name != "after" {
		t.Fatalf("name after rename %q", d.Name)
	}
}

func TestRenameProject_Errors(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "before")
	e.createProject(t, "other")
	path := api.Prefix + "/projects/" + p.ID.String()

	tests := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"taken", path, `{"name": "other"}`, http.StatusConflict, "name_taken"},
		{"invalid", path, `{"name": "no spaces"}`, http.StatusUnprocessableEntity, "invalid_name"},
		{"unknown project", api.Prefix + "/projects/" + uuid.NewString(), `{"name": "x"}`, http.StatusNotFound, api.CodeNotFound},
		{"unknown field", path, `{"name": "x", "path": "/tmp"}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"malformed JSON", path, `{"name": `, http.StatusBadRequest, api.CodeInvalidBody},
		{"no body", path, ``, http.StatusBadRequest, api.CodeInvalidBody},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodPatch, tt.path, withBody(tt.body)), tt.status, tt.code)
		})
	}
}

func TestDeleteProject_RecordsOnly(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "keep-files")
	path := api.Prefix + "/projects/" + p.ID.String()

	rec := do(e.h, http.MethodDelete, path)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE = %d %q, want 204 with no body", rec.Code, rec.Body)
	}

	wantError(t, do(e.h, http.MethodGet, path), http.StatusNotFound, api.CodeNotFound)
	if _, err := os.Stat(filepath.Join(p.Path, artifact.ManifestFile)); err != nil {
		t.Fatalf("files removed without delete_files: %v", err)
	}

	wantError(t, do(e.h, http.MethodDelete, path), http.StatusNotFound, api.CodeNotFound)
}

func TestDeleteProject_WithFiles(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "remove-me")

	out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+p.ID.String()+"?delete_files=true"), http.StatusAccepted)
	if out.Job.Type != string(jobs.TypeDeleteFiles) || out.Job.ProjectID != p.ID.String() {
		t.Fatalf("job %+v", out.Job)
	}

	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
		t.Fatalf("delete job %+v", j)
	}

	if _, err := os.Stat(p.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("project directory still there: %v", err)
	}
}

func TestDeleteProject_BusyInstall(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "busy")

	h := newHold()
	t.Cleanup(func() { close(h.release) })

	j := e.submit(t, p.ID, jobs.TypeInstall, h.body)
	h.waitStarted(t)

	body := wantError(t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+p.ID.String()), http.StatusConflict, "project_busy")

	ids, ok := body.Details["job_ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != j.ID.String() || body.Details["project_id"] != p.ID.String() {
		t.Fatalf("details %v, want job_ids [%s] and project_id %s", body.Details, j.ID, p.ID)
	}
}

// fakeHeldPixi is a fakePixi whose Lock waits for its hold, so a create job
// stays running.
type fakeHeldPixi struct {
	fakePixi
	hold *hold
}

func (p fakeHeldPixi) Lock(ctx context.Context, dir string, log io.Writer) error {
	if err := p.hold.body(ctx, log); err != nil {
		return err
	}

	return p.fakePixi.Lock(ctx, dir, log)
}

// A delete while the project's create job runs is refused with the create
// job's ID, and the project is listed as creating, not lock_failed. A CLI
// that does not own the database sends its delete through this API, so
// the owner's runner sees the create job.
func TestDeleteProject_BusyCreate(t *testing.T) {
	h := newHold()
	opts := testOptionsWithPixi(t, jobs.Options{}, fakeHeldPixi{hold: h})
	e := jobEnv{opts: opts, h: newHandler(t, opts)}
	out := decodeResponse[api.CreatedProject](t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(createFakeProjectBody(t, "slow"))), http.StatusAccepted)
	path := api.Prefix + "/projects/" + out.Project.ID

	h.waitStarted(t)

	body := wantError(t, do(e.h, http.MethodDelete, path+"?delete_files=true"), http.StatusConflict, "project_busy")
	if ids, _ := body.Details["job_ids"].([]any); len(ids) != 1 || ids[0] != out.Job.ID {
		t.Fatalf("job_ids %v, want the create job %s", body.Details["job_ids"], out.Job.ID)
	}

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 1 || list.Projects[0].State != string(local.StateCreating) ||
		list.Projects[0].JobID == nil || *list.Projects[0].JobID != out.Job.ID {
		t.Fatalf("projects during create %+v, want one in state creating with the create job's ID", list.Projects)
	}

	close(h.release)

	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
		t.Fatalf("create job %+v", j)
	}

	if rec := do(e.h, http.MethodDelete, path); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE after create = %d %s", rec.Code, rec.Body)
	}
}

// createProjectAt creates a project in dir through the SDK and waits for
// its create job.
func (e jobEnv) createProjectAt(t *testing.T, name, dir string) *local.Project {
	t.Helper()

	p, job, err := e.opts.Service.CreateProject(context.Background(), local.CreateProjectRequest{
		Description: "First version",
		Name:        name,
		Path:        dir,
		Spec:        &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if j := e.wait(t, job.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("create job %+v", j)
	}

	return p
}

// A delete with delete_files removes a directory that existed before the
// project, with the files in it that nebi did not write.
func TestDeleteProject_WithFilesInExistingDirectory(t *testing.T) {
	e := newJobEnv(t)
	dir := filepath.Join(t.TempDir(), "mine")
	if err := os.Mkdir(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("not written by nebi"), 0o644); err != nil {
		t.Fatal(err)
	}

	p := e.createProjectAt(t, "existing-dir", dir)

	out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+p.ID.String()+"?delete_files=true"), http.StatusAccepted)
	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
		t.Fatalf("delete job %+v", j)
	}

	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("project directory still there: %v", err)
	}
}

// A create on a protected directory is refused and changes nothing.
func TestCreateProject_ProtectedPath(t *testing.T) {
	e := newJobEnv(t)
	inProjectsDir, err := e.opts.Service.DefaultProjectPath("any")
	if err != nil {
		t.Fatal(err)
	}

	projectsDir := filepath.Dir(inProjectsDir)

	body := wantError(t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(createFakeProjectAtPathBody(t, "protected", projectsDir))),
		http.StatusConflict, "protected_path")
	if len(body.Details) != 0 {
		t.Errorf("details %v, want none", body.Details)
	}

	if _, err := os.Stat(filepath.Join(projectsDir, artifact.ManifestFile)); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a refused create wrote a pixi.toml: %v", err)
	}

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 0 {
		t.Fatalf("a refused create left a project: %+v", list.Projects)
	}
}

// A delete with delete_files of a project on a protected directory is
// refused and changes nothing; the same delete without delete_files
// deletes the records and leaves the files.
func TestDeleteProject_ProtectedPath(t *testing.T) {
	e := newJobEnv(t)
	dir := t.TempDir()
	p := e.createProjectAt(t, "around-home", dir)
	path := api.Prefix + "/projects/" + p.ID.String()

	// The directory becomes protected once the home directory is inside it.
	home := filepath.Join(dir, "home")
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)

	body := wantError(t, do(e.h, http.MethodDelete, path+"?delete_files=true"), http.StatusConflict, "protected_path")
	if len(body.Details) != 0 {
		t.Errorf("details %v, want none", body.Details)
	}

	decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, path), http.StatusOK)

	if rec := do(e.h, http.MethodDelete, path); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE without delete_files = %d %s, want 204", rec.Code, rec.Body)
	}

	if _, err := os.Stat(filepath.Join(p.Path, artifact.ManifestFile)); err != nil {
		t.Fatalf("files removed without delete_files: %v", err)
	}
}

func TestDeleteProject_Errors(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProjectAt(t, "kept", t.TempDir())
	path := api.Prefix + "/projects/" + p.ID.String()

	body := wantError(t, do(e.h, http.MethodDelete, path+"?delete_files=yes"), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
	if body.Details["parameter"] != "delete_files" || body.Details["value"] != "yes" {
		t.Fatalf("details %v", body.Details)
	}

	wantError(t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+uuid.NewString()), http.StatusNotFound, api.CodeNotFound)
	decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, path), http.StatusOK)
}

func TestValidateProjectName_Valid(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "existing")

	got := decodeResponse[api.ProjectName](t, do(e.h, http.MethodGet, api.Prefix+"/projects/validate-name?name=fresh"), http.StatusOK)
	if got.Name != "fresh" {
		t.Fatalf("body %+v", got)
	}

	got = decodeResponse[api.ProjectName](t, do(e.h, http.MethodGet, api.Prefix+"/projects/validate-name?name=existing&exclude_id="+p.ID.String()), http.StatusOK)
	if got.Name != "existing" {
		t.Fatalf("body with exclude_id %+v", got)
	}
}

func TestValidateProjectName_Errors(t *testing.T) {
	e := newJobEnv(t)
	e.createProject(t, "existing")

	tests := []struct {
		name, query string
		status      int
		code        string
	}{
		{"taken", "name=existing", http.StatusConflict, "name_taken"},
		{"invalid", "name=a%20b", http.StatusUnprocessableEntity, "invalid_name"},
		{"missing", "", http.StatusUnprocessableEntity, "invalid_name"},
		{"bad exclude_id", "name=fresh&exclude_id=x", http.StatusUnprocessableEntity, api.CodeInvalidParameter},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodGet, api.Prefix+"/projects/validate-name?"+tt.query), tt.status, tt.code)
		})
	}

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 1 {
		t.Fatalf("validate-name changed the projects: %+v", list.Projects)
	}
}

func TestDefaultProjectPath_Valid(t *testing.T) {
	e := newJobEnv(t)
	got := decodeResponse[api.ProjectPath](t, do(e.h, http.MethodGet, api.Prefix+"/projects/default-path?name=new-one"), http.StatusOK)

	want, err := e.opts.Service.DefaultProjectPath("new-one")
	if err != nil {
		t.Fatal(err)
	}

	if got.Path != want || filepath.Base(got.Path) != "new-one" {
		t.Fatalf("path %q, want %q", got.Path, want)
	}

	if _, err := os.Stat(got.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("default-path created the directory: %v", err)
	}
}

func TestDefaultProjectPath_Invalid(t *testing.T) {
	e := newJobEnv(t)

	wantError(t, do(e.h, http.MethodGet, api.Prefix+"/projects/default-path?name=Bad"), http.StatusUnprocessableEntity, "invalid_name")
}
