package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

const specBody = `{"platforms": ["linux-64"], "channels": ["conda-forge"], "packages": [{"name": "numpy", "operator": ">=", "constraint": "1.26"}]}`

// createAtPath is the body of POST /projects for a project at path.
func createAtPath(t *testing.T, name, path string) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{"name": name, "path": path, "spec": json.RawMessage(specBody)})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// createThroughAPI creates a project with POST /projects and waits for its
// create job.
func (e jobEnv) createThroughAPI(t *testing.T, body string) api.CreatedProject {
	t.Helper()
	out := decodeResponse[api.CreatedProject](t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(body)), http.StatusAccepted)

	uid, err := uuid.Parse(out.Job.ID)
	if err != nil {
		t.Fatalf("failed to parse job ID %q to UUID", out.Job.ID)
	}

	e.wait(t, uid)
	return out
}

func TestCreateProject(t *testing.T) {
	e := newJobEnv(t)
	rec := do(e.h, http.MethodPost, api.Prefix+"/projects",
		withBody(`{"name": "data-science", "description": "Analysis", "tags": ["first"], "spec": `+specBody+`}`))
	out := decodeResponse[api.CreatedProject](t, rec, http.StatusAccepted)

	if out.Project.ID == "" || out.Project.Name != "data-science" || filepath.Base(out.Project.Path) != "data-science" {
		t.Fatalf("project %+v", out.Project)
	}
	if !out.Project.ManagedDir {
		t.Error("a project at the default path is not managed")
	}
	if out.Job.Type != string(jobs.TypeCreate) || out.Job.ProjectID != out.Project.ID || out.Job.ProjectName != "data-science" {
		t.Fatalf("job %+v", out.Job)
	}

	uid, err := uuid.Parse(out.Job.ID)
	if err != nil {
		t.Fatalf("failed to parse job ID %q to UUID", out.Job.ID)
	}

	if j := e.wait(t, uid); j.Status != jobs.StatusCompleted {
		t.Fatalf("create job %+v", j)
	}
	manifest, err := os.ReadFile(filepath.Join(out.Project.Path, artifact.ManifestFile))
	if err != nil || !strings.Contains(string(manifest), "numpy") || !strings.Contains(string(manifest), "Analysis") {
		t.Fatalf("pixi.toml %q, %v", manifest, err)
	}

	detail := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+out.Project.ID), http.StatusOK)
	if detail.State != string(local.StateNotInstalled) || detail.VersionCount != 1 || detail.LatestVersion == nil || *detail.LatestVersion != 1 {
		t.Fatalf("project after create %+v", detail)
	}
}

func TestCreateProjectFromManifestAtPath(t *testing.T) {
	e := newJobEnv(t)
	dir := filepath.Join(t.TempDir(), "elsewhere")
	manifest := "[workspace]\nname = \"x\"\nchannels = [\"conda-forge\"]\nplatforms = [\"osx-arm64\"]\n"
	body, _ := json.Marshal(map[string]any{"name": "from-toml", "path": dir, "manifest": manifest})
	out := e.createThroughAPI(t, string(body))
	if out.Project.Path != dir {
		t.Fatalf("path %s, want %s", out.Project.Path, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, artifact.ManifestFile)); err != nil {
		t.Fatal(err)
	}
}

func TestCreateProjectErrors(t *testing.T) {
	e := newJobEnv(t)
	taken := e.createThroughAPI(t, `{"name": "taken", "spec": `+specBody+`}`)
	withToml := t.TempDir()
	if err := os.WriteFile(filepath.Join(withToml, artifact.ManifestFile), []byte("[workspace]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"invalid name", `{"name": "Bad Name", "spec": ` + specBody + `}`, http.StatusUnprocessableEntity, "invalid_name"},
		{"no platform", `{"name": "p", "spec": {"channels": ["conda-forge"]}}`, http.StatusUnprocessableEntity, "no_platform"},
		{"spec and manifest", `{"name": "p", "manifest": "[workspace]", "spec": ` + specBody + `}`, http.StatusUnprocessableEntity, "invalid_manifest"},
		{"bad manifest", `{"name": "p", "manifest": "not toml ["}`, http.StatusUnprocessableEntity, "invalid_manifest"},
		{"reserved tag", `{"name": "p", "tags": ["latest"], "spec": ` + specBody + `}`, http.StatusUnprocessableEntity, "invalid_tag"},
		{"name taken", `{"name": "taken", "spec": ` + specBody + `}`, http.StatusConflict, "name_taken"},
		{"path taken", createAtPath(t, "other", taken.Project.Path), http.StatusConflict, "path_taken"},
		{"path not empty", createAtPath(t, "other", withToml), http.StatusConflict, "path_not_empty"},
		{"malformed JSON", `{"name": `, http.StatusBadRequest, api.CodeInvalidBody},
		{"unknown field", `{"name": "p", "plaforms": ["linux-64"]}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"two values", `{"name": "p"} {}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"no body", ``, http.StatusBadRequest, api.CodeInvalidBody},
		{"too large", `{"name": "p", "manifest": "` + strings.Repeat("#", maxRequestBody) + `"}`, http.StatusRequestEntityTooLarge, api.CodeBodyTooLarge},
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

func TestListProjects(t *testing.T) {
	e := newJobEnv(t)
	rec := do(e.h, http.MethodGet, api.Prefix+"/projects")
	if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"projects":[]}` {
		t.Fatalf("empty list: %d %s", rec.Code, rec.Body)
	}
	e.createThroughAPI(t, `{"name": "zeta", "spec": `+specBody+`}`)
	e.createThroughAPI(t, `{"name": "alpha", "spec": `+specBody+`}`)

	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	var names []string
	for _, p := range list.Projects {
		names = append(names, p.Name)
		if p.State != string(local.StateNotInstalled) || p.Remotes == nil {
			t.Errorf("project %+v", p)
		}
	}
	if !slices.Equal(names, []string{"alpha", "zeta"}) {
		t.Fatalf("names %v, want ordered by name", names)
	}
}

func TestGetProjectNotFound(t *testing.T) {
	e := newJobEnv(t)
	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		wantError(t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+id), http.StatusNotFound, api.CodeNotFound)
	}
}

func TestRenameProject(t *testing.T) {
	e := newJobEnv(t)
	p := e.createThroughAPI(t, `{"name": "before", "spec": `+specBody+`}`).Project
	e.createThroughAPI(t, `{"name": "other", "spec": `+specBody+`}`)
	path := api.Prefix + "/projects/" + p.ID

	got := decodeResponse[api.Project](t, do(e.h, http.MethodPatch, path, withBody(`{"name": "after"}`)), http.StatusOK)
	if got.ID != p.ID || got.Name != "after" || got.Path != p.Path {
		t.Fatalf("renamed %+v", got)
	}
	if d := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, path), http.StatusOK); d.Name != "after" {
		t.Fatalf("name after rename %q", d.Name)
	}

	tests := []struct {
		name, path, body string
		status           int
		code             string
	}{
		{"taken", path, `{"name": "other"}`, http.StatusConflict, "name_taken"},
		{"invalid", path, `{"name": "no spaces"}`, http.StatusUnprocessableEntity, "invalid_name"},
		{"unknown project", api.Prefix + "/projects/" + uuid.NewString(), `{"name": "x"}`, http.StatusNotFound, api.CodeNotFound},
		{"unknown field", path, `{"name": "x", "path": "/tmp"}`, http.StatusBadRequest, api.CodeInvalidBody},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodPatch, tt.path, withBody(tt.body)), tt.status, tt.code)
		})
	}
}

func TestDeleteProjectRecordsOnly(t *testing.T) {
	e := newJobEnv(t)
	p := e.createThroughAPI(t, `{"name": "keep-files", "spec": `+specBody+`}`).Project
	path := api.Prefix + "/projects/" + p.ID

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

func TestDeleteProjectWithFiles(t *testing.T) {
	e := newJobEnv(t)
	p := e.createThroughAPI(t, `{"name": "remove-me", "spec": `+specBody+`}`).Project

	out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+p.ID+"?delete_files=true"), http.StatusAccepted)
	if out.Job.Type != string(jobs.TypeDeleteFiles) || out.Job.ProjectID != p.ID {
		t.Fatalf("job %+v", out.Job)
	}

	uid, err := uuid.Parse(out.Job.ID)
	if err != nil {
		t.Fatalf("failed to parse job ID %q to UUID", out.Job.ID)
	}

	if j := e.wait(t, uid); j.Status != jobs.StatusCompleted {
		t.Fatalf("delete job %+v", j)
	}
	if _, err := os.Stat(p.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("project directory still there: %v", err)
	}
}

func TestDeleteProjectErrors(t *testing.T) {
	e := newJobEnv(t)
	unmanaged := e.createThroughAPI(t, createAtPath(t, "unmanaged", t.TempDir())).Project
	path := api.Prefix + "/projects/" + unmanaged.ID

	wantError(t, do(e.h, http.MethodDelete, path+"?delete_files=true"), http.StatusConflict, "files_not_managed")
	body := wantError(t, do(e.h, http.MethodDelete, path+"?delete_files=yes"), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
	if body.Details["parameter"] != "delete_files" || body.Details["value"] != "yes" {
		t.Fatalf("details %v", body.Details)
	}
	wantError(t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+uuid.NewString()), http.StatusNotFound, api.CodeNotFound)
	decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, path), http.StatusOK)
}

func TestDeleteBusyProjectReportsJobs(t *testing.T) {
	e := newJobEnv(t)
	p := e.createThroughAPI(t, `{"name": "busy", "spec": `+specBody+`}`).Project
	h := newHold()
	t.Cleanup(func() { close(h.release) })

	pid, err := uuid.Parse(p.ID)
	if err != nil {
		t.Fatalf("failed to parse job ID %q to UUID", p.ID)
	}

	j := e.submit(t, pid, jobs.TypeInstall, h.body)
	h.waitStarted(t)

	body := wantError(t, do(e.h, http.MethodDelete, api.Prefix+"/projects/"+p.ID), http.StatusConflict, "project_busy")
	ids, ok := body.Details["job_ids"].([]any)
	if !ok || len(ids) != 1 || ids[0] != j.ID.String() || body.Details["project_id"] != p.ID {
		t.Fatalf("details %v, want job_ids [%s] and project_id %s", body.Details, j.ID, p.ID)
	}
}

// heldPixi is a fakePixi whose Lock waits for its hold, so a create job
// stays running.
type heldPixi struct {
	fakePixi
	hold *hold
}

func (p heldPixi) Lock(ctx context.Context, dir string, log io.Writer) error {
	if err := p.hold.body(ctx, log); err != nil {
		return err
	}
	return p.fakePixi.Lock(ctx, dir, log)
}

// A delete while the project's create job runs is refused with the create
// job's ID, and the project is listed as creating, not lock_failed. A CLI
// that does not own the database sends its delete through this API, so
// the owner's runner sees the create job.
func TestDeleteRefusedWhileCreateRuns(t *testing.T) {
	h := newHold()
	opts := testOptionsWithPixi(t, jobs.Options{}, heldPixi{hold: h})
	e := jobEnv{opts: opts, h: newHandler(t, opts)}

	out := decodeResponse[api.CreatedProject](t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(`{"name": "slow", "spec": `+specBody+`}`)), http.StatusAccepted)
	h.waitStarted(t)
	path := api.Prefix + "/projects/" + out.Project.ID

	body := wantError(t, do(e.h, http.MethodDelete, path+"?delete_files=true"), http.StatusConflict, "project_busy")
	if ids, _ := body.Details["job_ids"].([]any); len(ids) != 1 || ids[0] != out.Job.ID {
		t.Fatalf("job_ids %v, want the create job %s", body.Details["job_ids"], out.Job.ID)
	}
	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 1 || list.Projects[0].State != string(local.StateCreating) {
		t.Fatalf("projects during create %+v, want one in state creating", list.Projects)
	}

	close(h.release)

	uid, err := uuid.Parse(out.Job.ID)
	if err != nil {
		t.Fatalf("failed to parse job ID %q to UUID", out.Job.ID)
	}

	if j := e.wait(t, uid); j.Status != jobs.StatusCompleted {
		t.Fatalf("create job %+v", j)
	}
	if rec := do(e.h, http.MethodDelete, path); rec.Code != http.StatusNoContent {
		t.Fatalf("DELETE after create = %d %s", rec.Code, rec.Body)
	}
}

func TestValidateProjectName(t *testing.T) {
	e := newJobEnv(t)
	p := e.createThroughAPI(t, `{"name": "existing", "spec": `+specBody+`}`).Project

	got := decodeResponse[api.ProjectName](t, do(e.h, http.MethodGet, api.Prefix+"/projects/validate-name?name=fresh"), http.StatusOK)
	if got.Name != "fresh" {
		t.Fatalf("body %+v", got)
	}
	decodeResponse[api.ProjectName](t, do(e.h, http.MethodGet, api.Prefix+"/projects/validate-name?name=existing&exclude_id="+p.ID), http.StatusOK)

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

func TestDefaultProjectPath(t *testing.T) {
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
	wantError(t, do(e.h, http.MethodGet, api.Prefix+"/projects/default-path?name=Bad"), http.StatusUnprocessableEntity, "invalid_name")
}
