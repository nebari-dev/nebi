package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// importEnv serves the client API with a registry SDK whose stores are
// in-memory registries, one per host, so a saved registry and anonymous
// access to the same host read the same bundles.
type importEnv struct {
	jobEnv
	secrets *secrets.MemoryStore

	mu     sync.Mutex
	stores map[string]*registry.MemoryRegistry
}

func newImportEnv(t *testing.T) *importEnv {
	t.Helper()
	e := &importEnv{secrets: secrets.NewMemoryStore(secrets.KindKeyring), stores: map[string]*registry.MemoryRegistry{}}
	opts := testOptionsFull(t, jobs.Options{}, fakePixi{}, e.secrets, func(cfg registry.RegistryConfig) (registry.Registry, error) {
		return e.store(cfg.Host), nil
	})
	e.jobEnv = jobEnv{opts: opts, h: newHandler(t, opts)}
	return e
}

// store returns the in-memory registry of host.
func (e *importEnv) store(host string) *registry.MemoryRegistry {
	e.mu.Lock()
	defer e.mu.Unlock()
	s, ok := e.stores[host]
	if !ok {
		s = registry.NewMemoryRegistry()
		e.stores[host] = s
	}
	return s
}

// testBundle is a bundle whose pixi.toml describes a workspace called
// name.
func testBundle(name string) registry.Bundle {
	manifest := fmt.Sprintf("[workspace]\nname = %q\ndescription = \"the %s environment\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\", \"osx-arm64\"]\n", name, name)
	return registry.Bundle{Manifest: []byte(manifest), Lock: []byte("version: 6\n")}
}

// seed stores b under host/repository:tag, as a publish would.
func (e *importEnv) seed(t *testing.T, host, repository, tag string, b registry.Bundle) *registry.Object {
	t.Helper()
	obj, err := e.store(host).Put(context.Background(), repository, tag, b, nil)
	if err != nil {
		t.Fatalf("Put %s/%s:%s: %v", host, repository, tag, err)
	}
	return obj
}

func (e *importEnv) get(path string) *httptest.ResponseRecorder {
	return do(e.h, http.MethodGet, api.Prefix+path)
}

func (e *importEnv) post(path, body string) *httptest.ResponseRecorder {
	return do(e.h, http.MethodPost, api.Prefix+path, withBody(body))
}

func (e *importEnv) addRegistry(t *testing.T, body string) api.Registry {
	t.Helper()
	return decodeResponse[api.Registry](t, e.post("/registries", body), http.StatusCreated)
}

// importBody is the body of POST /projects/import-from-registry.
func importBody(t *testing.T, req api.ImportProjectRequest) string {
	t.Helper()
	b, err := json.Marshal(req)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func inspectPath(reference, registryID string) string {
	q := url.Values{"reference": {reference}}
	if registryID != "" {
		q.Set("registry_id", registryID)
	}
	return "/registry-bundles/inspect?" + q.Encode()
}

// projectNames returns the names GET /projects lists.
func (e *importEnv) projectNames(t *testing.T) []string {
	t.Helper()
	list := decodeResponse[api.ProjectList](t, e.get("/projects"), http.StatusOK)
	var names []string
	for _, p := range list.Projects {
		names = append(names, p.Name)
	}
	return names
}

func TestInspectBundle(t *testing.T) {
	e := newImportEnv(t)
	obj := e.seed(t, "ghcr.io", "nebari-dev/my-env", "v1", testBundle("upstream"))
	reg := e.addRegistry(t, `{"name": "ghcr", "url": "ghcr.io/nebari-dev"}`)
	want := api.BundleInfo{Name: "upstream", Description: "the upstream environment", Platforms: []string{"linux-64", "osx-arm64"}, Digest: obj.ID}

	for _, tt := range []struct{ name, reference, registryID string }{
		{"full reference", "ghcr.io/nebari-dev/my-env:v1", ""},
		{"full reference and registry", "ghcr.io/nebari-dev/my-env:v1", reg.ID},
		{"short reference and registry", "my-env:v1", reg.ID},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.get(inspectPath(tt.reference, tt.registryID))
			got := decodeResponse[api.BundleInfo](t, rec, http.StatusOK)
			if got.Name != want.Name || got.Description != want.Description || !slices.Equal(got.Platforms, want.Platforms) || got.Digest != want.Digest {
				t.Fatalf("inspect = %+v, want %+v", got, want)
			}
			raw := decodeResponse[map[string]json.RawMessage](t, rec, http.StatusOK)
			if len(raw) != 4 {
				t.Errorf("inspect body %s, want name, description, platforms and digest only", rec.Body)
			}
		})
	}

	// It creates nothing.
	if names := e.projectNames(t); len(names) != 0 {
		t.Errorf("projects after an inspect: %v", names)
	}
	if list := decodeResponse[api.JobList](t, e.get("/jobs"), http.StatusOK); len(list.Jobs) != 0 {
		t.Errorf("jobs after an inspect: %+v", list.Jobs)
	}

	// A bundle that names no platforms lists none as [], not null.
	e.seed(t, "ghcr.io", "nebari-dev/bare", "v1", registry.Bundle{Manifest: []byte("[workspace]\nname = \"bare\"\nchannels = [\"conda-forge\"]\n"), Lock: []byte("version: 6\n")})
	if rec := e.get(inspectPath("ghcr.io/nebari-dev/bare:v1", "")); !strings.Contains(rec.Body.String(), `"platforms":[]`) {
		t.Errorf("inspect of a bundle with no platforms = %d %s, want platforms []", rec.Code, rec.Body)
	}
}

func TestImportFromRegistry(t *testing.T) {
	e := newImportEnv(t)
	bundle := testBundle("upstream")
	e.seed(t, "ghcr.io", "nebari-dev/my-env", "v1", bundle)
	reg := e.addRegistry(t, `{"name": "ghcr", "url": "ghcr.io/nebari-dev"}`)
	defaultPath, err := e.opts.Service.DefaultProjectPath("alpha")
	if err != nil {
		t.Fatal(err)
	}
	// The SDK records the directory with its symlinks resolved, as
	// /private/var for /var on macOS.
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	given := filepath.Join(tmp, "beta")

	for _, tt := range []struct {
		name     string
		req      api.ImportProjectRequest
		wantPath string
	}{
		{"without registry or path", api.ImportProjectRequest{Reference: "ghcr.io/nebari-dev/my-env:v1", Name: "alpha"}, defaultPath},
		{"with registry, path and install", api.ImportProjectRequest{Reference: "my-env:v1", RegistryID: &reg.ID, Name: "beta", Path: given, Install: true}, given},
	} {
		t.Run(tt.name, func(t *testing.T) {
			rec := e.post("/projects/import-from-registry", importBody(t, tt.req))
			got := decodeResponse[api.CreatedProject](t, rec, http.StatusAccepted)
			if raw := decodeResponse[map[string]json.RawMessage](t, rec, http.StatusAccepted); len(raw) != 2 || raw["project"] == nil || raw["job"] == nil {
				t.Fatalf("body %s, want project and job, as create answers", rec.Body)
			}
			if got.Project.Name != tt.req.Name || got.Project.Path != tt.wantPath {
				t.Fatalf("project %+v, want %s at %s", got.Project, tt.req.Name, tt.wantPath)
			}
			if got.Job.Type != string(jobs.TypeRegistryImport) || got.Job.ProjectID != got.Project.ID || got.Job.ProjectName != tt.req.Name {
				t.Fatalf("job %+v, want the project's registry_import job", got.Job)
			}

			version := e.recordedVersion(t, got.Job.ID)
			data, err := os.ReadFile(filepath.Join(tt.wantPath, artifact.ManifestFile))
			if err != nil || string(data) != string(bundle.Manifest) {
				t.Fatalf("imported pixi.toml %q (%v), want the bundle's", data, err)
			}
			// The fake pixi installs nothing on disk, so the state does not
			// tell; the recorded install does.
			p, _ := e.listedProject(t, got.Project.ID)
			if p.LatestVersionID == nil || *p.LatestVersionID != version || (p.InstalledVersionID != nil) != tt.req.Install {
				t.Fatalf("project %+v, want version %s, installed only with install", p, version)
			}
		})
	}
}

// A fetch that fails in the job is a failed job, not an HTTP error, and
// the failed import leaves no project.
func TestImportFromRegistryJobFails(t *testing.T) {
	e := newImportEnv(t)
	e.seed(t, "ghcr.io", "nebari-dev/my-env", "v1", testBundle("upstream"))
	e.store("ghcr.io").Fail("Get", fmt.Errorf("%w: pixi.lock does not match its digest", registry.ErrBundleCorrupt))

	rec := e.post("/projects/import-from-registry", importBody(t, api.ImportProjectRequest{Reference: "ghcr.io/nebari-dev/my-env:v1", Name: "alpha"}))
	got := decodeResponse[api.CreatedProject](t, rec, http.StatusAccepted)
	j := e.wait(t, parseTestID(t, got.Job.ID))
	if j.Status != jobs.StatusFailed || !strings.Contains(j.Error, "damaged") {
		t.Fatalf("job %+v, want it failed with the registry's error", j)
	}
	wantError(t, e.get("/projects/"+got.Project.ID), http.StatusNotFound, api.CodeNotFound)
	if names := e.projectNames(t); len(names) != 0 {
		t.Fatalf("projects after a failed import: %v", names)
	}
	if _, err := os.Stat(got.Project.Path); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the directory of a failed import: %v, want it removed", err)
	}
}

func TestBrowseRegistry(t *testing.T) {
	e := newImportEnv(t)
	v1 := e.seed(t, "ghcr.io", "nebari-dev/team/env", "v1", testBundle("env"))
	v2 := e.seed(t, "ghcr.io", "nebari-dev/team/env", "v2", testBundle("env"))
	e.seed(t, "ghcr.io", "nebari-dev/solo", "latest", testBundle("solo"))
	e.seed(t, "ghcr.io", "elsewhere/env", "v1", testBundle("elsewhere"))
	reg := e.addRegistry(t, `{"name": "ghcr", "url": "ghcr.io/nebari-dev"}`)
	empty := e.addRegistry(t, `{"name": "empty", "url": "quay.io/nobody"}`)

	repos := decodeResponse[api.RepositoryList](t, e.get("/registries/"+reg.ID+"/repositories"), http.StatusOK)
	want := []api.Repository{{Name: "nebari-dev/solo"}, {Name: "nebari-dev/team/env"}}
	if !slices.Equal(repos.Repositories, want) || repos.Truncated {
		t.Fatalf("repositories %+v, want %+v, not truncated", repos, want)
	}

	// A repository name holds slashes, escaped in the query or not.
	wantTags := []api.Tag{{Name: "v1", Digest: v1.ID}, {Name: "v2", Digest: v2.ID}}
	for _, query := range []string{"repository=nebari-dev/team/env", "repository=nebari-dev%2Fteam%2Fenv"} {
		tags := decodeResponse[api.TagList](t, e.get("/registries/"+reg.ID+"/tags?"+query), http.StatusOK)
		if !slices.Equal(tags.Tags, wantTags) || tags.Truncated {
			t.Fatalf("tags with %s: %+v, want %+v, not truncated", query, tags, wantTags)
		}
	}

	// Nothing listed is [], not null.
	if rec := e.get("/registries/" + empty.ID + "/repositories"); strings.TrimSpace(rec.Body.String()) != `{"repositories":[],"truncated":false}` {
		t.Fatalf("an empty listing = %d %s", rec.Code, rec.Body)
	}
}

// A listing of more than 1,000 entries returns the first 1,000 with
// truncated set, on both endpoints.
func TestBrowseRegistryTruncated(t *testing.T) {
	e := newImportEnv(t)
	reg := e.addRegistry(t, `{"name": "ghcr", "url": "ghcr.io/bulk"}`)
	b := testBundle("bulk")
	for i := range 1001 {
		e.seed(t, "ghcr.io", fmt.Sprintf("bulk/env-%04d", i), "v1", b)
		e.seed(t, "ghcr.io", "bulk/env-0000", fmt.Sprintf("t%04d", i), b)
	}

	repos := decodeResponse[api.RepositoryList](t, e.get("/registries/"+reg.ID+"/repositories"), http.StatusOK)
	if len(repos.Repositories) != 1000 || !repos.Truncated || repos.Repositories[999].Name != "bulk/env-0999" {
		t.Fatalf("%d repositories, truncated %t, want the first 1000 and truncated", len(repos.Repositories), repos.Truncated)
	}
	tags := decodeResponse[api.TagList](t, e.get("/registries/"+reg.ID+"/tags?repository=bulk/env-0000"), http.StatusOK)
	if len(tags.Tags) != 1000 || !tags.Truncated {
		t.Fatalf("%d tags, truncated %t, want 1000 and truncated", len(tags.Tags), tags.Truncated)
	}
}

// Every error of the issue's table comes out with its status and code
// through the endpoints that return it, never as a bare 500, and a failed
// request creates nothing.
func TestImportAndBrowseErrors(t *testing.T) {
	e := newImportEnv(t)
	e.seed(t, "ghcr.io", "nebari-dev/my-env", "v1", testBundle("upstream"))
	e.seed(t, "ghcr.io", "nebari-dev/not-bundle", "v1", registry.Bundle{Manifest: []byte("this is [[[ not toml"), Lock: []byte("version: 6\n")})
	ghcr := e.addRegistry(t, `{"name": "ghcr", "url": "ghcr.io/nebari-dev"}`)
	nsA := e.addRegistry(t, `{"name": "quay a", "url": "quay.io/a"}`)
	nsB := e.addRegistry(t, `{"name": "quay b", "url": "quay.io/b"}`)
	noBrowse := e.addRegistry(t, `{"name": "no browse", "url": "nobrowse.example/team"}`)
	e.store("nobrowse.example").SetCapabilities(registry.Capabilities{Delete: registry.Unknown, Browse: registry.Unsupported})
	pagesBadly := e.addRegistry(t, `{"name": "pages badly", "url": "pagesbadly.example/team"}`)
	e.store("pagesbadly.example").Fail("ListTags", fmt.Errorf("%w: the registry ignores last", registry.ErrBrowseUnsupported))
	for host, err := range map[string]error{
		"auth.example":        fmt.Errorf("%w: 401", registry.ErrAuthFailed),
		"denied.example":      fmt.Errorf("%w: 403 DENIED", registry.ErrDenied),
		"unreachable.example": fmt.Errorf("%w: connection refused", registry.ErrUnreachable),
	} {
		e.store(host).Fail("Stat", err)
	}
	for _, host := range []string{"large.example", "corrupt.example"} {
		e.seed(t, host, "team/env", "v1", testBundle("env"))
	}
	e.store("large.example").Fail("GetManifest", fmt.Errorf("%w: pixi.toml is over 1 MiB", registry.ErrBundleTooLarge))
	e.store("corrupt.example").Fail("GetManifest", fmt.Errorf("%w: pixi.toml does not match its digest", registry.ErrBundleCorrupt))

	existing := e.createProject(t, "existing")
	withManifest := t.TempDir()
	if err := os.WriteFile(filepath.Join(withManifest, artifact.ManifestFile), []byte("[workspace]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	missingID := uuid.NewString()
	ref := "ghcr.io/nebari-dev/my-env:v1"
	imp := func(req api.ImportProjectRequest) string { return importBody(t, req) }

	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"inspect no reference", http.MethodGet, "/registry-bundles/inspect", "", http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"inspect bad reference", http.MethodGet, inspectPath("ghcr.io/Not Valid:v1", ""), "", http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"inspect no tag", http.MethodGet, inspectPath("ghcr.io/nebari-dev/my-env", ""), "", http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"inspect no host and no registry", http.MethodGet, inspectPath("my-env:v1", ""), "", http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"inspect host of another registry", http.MethodGet, inspectPath("quay.io/nebari-dev/my-env:v1", ghcr.ID), "", http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"inspect unknown registry", http.MethodGet, inspectPath(ref, missingID), "", http.StatusNotFound, api.CodeNotFound},
		{"inspect registry ID not a UUID", http.MethodGet, inspectPath(ref, "nope"), "", http.StatusNotFound, api.CodeNotFound},
		{"inspect ambiguous", http.MethodGet, inspectPath("quay.io/c/my-env:v1", ""), "", http.StatusConflict, api.CodeAmbiguousRegistry},
		{"inspect missing tag", http.MethodGet, inspectPath("ghcr.io/nebari-dev/my-env:v9", ""), "", http.StatusNotFound, api.CodeReferenceNotFound},
		{"inspect missing repository", http.MethodGet, inspectPath("ghcr.io/nebari-dev/nosuch:v1", ""), "", http.StatusNotFound, api.CodeReferenceNotFound},
		{"inspect auth failed", http.MethodGet, inspectPath("auth.example/team/env:v1", ""), "", http.StatusConflict, api.CodeRegistryAuthFailed},
		{"inspect denied", http.MethodGet, inspectPath("denied.example/team/env:v1", ""), "", http.StatusConflict, api.CodeRegistryDenied},
		{"inspect unreachable", http.MethodGet, inspectPath("unreachable.example/team/env:v1", ""), "", http.StatusBadGateway, api.CodeRegistryUnreachable},
		{"inspect not a bundle", http.MethodGet, inspectPath("ghcr.io/nebari-dev/not-bundle:v1", ""), "", http.StatusUnprocessableEntity, api.CodeNotNebiBundle},
		{"inspect too large", http.MethodGet, inspectPath("large.example/team/env:v1", ""), "", http.StatusUnprocessableEntity, api.CodeBundleTooLarge},
		{"inspect corrupt", http.MethodGet, inspectPath("corrupt.example/team/env:v1", ""), "", http.StatusBadGateway, api.CodeBundleCorrupt},

		{"import bad reference", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: "nope", Name: "x"}), http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"import unknown registry", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, RegistryID: &missingID, Name: "x"}), http.StatusNotFound, api.CodeNotFound},
		{"import ambiguous", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: "quay.io/c/my-env:v1", Name: "x"}), http.StatusConflict, api.CodeAmbiguousRegistry},
		{"import no name", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref}), http.StatusUnprocessableEntity, api.CodeInvalidName},
		{"import invalid name", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, Name: "bad name!"}), http.StatusUnprocessableEntity, api.CodeInvalidName},
		{"import name taken", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, Name: "existing"}), http.StatusConflict, api.CodeNameTaken},
		{"import relative path", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, Name: "x", Path: "relative/dir"}), http.StatusUnprocessableEntity, api.CodeInvalidPath},
		{"import path taken", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, Name: "x", Path: existing.Path}), http.StatusConflict, api.CodePathTaken},
		{"import path with pixi.toml", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, Name: "x", Path: withManifest}), http.StatusConflict, api.CodePathNotEmpty},
		{"import protected path", http.MethodPost, "/projects/import-from-registry", imp(api.ImportProjectRequest{Reference: ref, Name: "x", Path: string(filepath.Separator)}), http.StatusConflict, api.CodeProtectedPath},
		{"import unknown field", http.MethodPost, "/projects/import-from-registry", `{"reference": "` + ref + `", "name": "x", "force": true}`, http.StatusBadRequest, api.CodeInvalidBody},

		{"repositories unknown registry", http.MethodGet, "/registries/" + missingID + "/repositories", "", http.StatusNotFound, api.CodeNotFound},
		{"repositories registry ID not a UUID", http.MethodGet, "/registries/nope/repositories", "", http.StatusNotFound, api.CodeNotFound},
		{"repositories unsupported", http.MethodGet, "/registries/" + noBrowse.ID + "/repositories", "", http.StatusConflict, api.CodeBrowseUnsupported},
		{"tags unknown registry", http.MethodGet, "/registries/" + missingID + "/tags?repository=nebari-dev/my-env", "", http.StatusNotFound, api.CodeNotFound},
		{"tags no repository", http.MethodGet, "/registries/" + ghcr.ID + "/tags", "", http.StatusUnprocessableEntity, api.CodeInvalidReference},
		{"tags missing repository", http.MethodGet, "/registries/" + ghcr.ID + "/tags?repository=nebari-dev/nosuch", "", http.StatusNotFound, api.CodeReferenceNotFound},
		{"tags unsupported", http.MethodGet, "/registries/" + pagesBadly.ID + "/tags?repository=team/env", "", http.StatusConflict, api.CodeBrowseUnsupported},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var edit []func(*http.Request)
			if tt.body != "" {
				edit = append(edit, withBody(tt.body))
			}
			wantError(t, do(e.h, tt.method, api.Prefix+tt.path, edit...), tt.status, tt.code)
		})
	}

	// The ambiguous_registry details name the registries to pick from.
	body := wantError(t, e.get(inspectPath("quay.io/c/my-env:v1", "")), http.StatusConflict, api.CodeAmbiguousRegistry)
	var details struct {
		Candidates []api.RegistryCandidate `json:"candidates"`
	}
	raw, _ := json.Marshal(body.Details)
	if err := json.Unmarshal(raw, &details); err != nil {
		t.Fatalf("details %s: %v", raw, err)
	}
	wantCandidates := []api.RegistryCandidate{{ID: nsA.ID, Name: "quay a"}, {ID: nsB.ID, Name: "quay b"}}
	if !slices.Equal(details.Candidates, wantCandidates) {
		t.Fatalf("candidates %+v, want %+v", details.Candidates, wantCandidates)
	}

	// None of the failed requests created a project.
	if names := e.projectNames(t); !slices.Equal(names, []string{"existing"}) {
		t.Fatalf("projects after the failed requests: %v, want existing only", names)
	}
}

// The errors of inspect, import and browse map to the status and code of
// the issue's table, wrapped or not.
func TestImportErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	ambiguous := &registry.AmbiguousRegistryError{Host: "quay.io", Candidates: []registry.RegistryCandidate{
		{ID: uuid.MustParse("5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f"), Name: "quay a"},
	}}
	for _, tt := range []struct {
		err     error
		status  int
		code    string
		details map[string]any
	}{
		{registry.ErrInvalidReference, http.StatusUnprocessableEntity, api.CodeInvalidReference, nil},
		{registry.ErrNotFound, http.StatusNotFound, api.CodeNotFound, nil},
		{registry.ErrAmbiguousRegistry, http.StatusConflict, api.CodeAmbiguousRegistry, nil},
		{ambiguous, http.StatusConflict, api.CodeAmbiguousRegistry, map[string]any{"candidates": []api.RegistryCandidate{{ID: "5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f", Name: "quay a"}}}},
		{registry.ErrReferenceNotFound, http.StatusNotFound, api.CodeReferenceNotFound, nil},
		{registry.ErrAuthFailed, http.StatusConflict, api.CodeRegistryAuthFailed, nil},
		{registry.ErrDenied, http.StatusConflict, api.CodeRegistryDenied, nil},
		{registry.ErrUnreachable, http.StatusBadGateway, api.CodeRegistryUnreachable, nil},
		{registry.ErrNotNebiBundle, http.StatusUnprocessableEntity, api.CodeNotNebiBundle, nil},
		{registry.ErrBundleTooLarge, http.StatusUnprocessableEntity, api.CodeBundleTooLarge, nil},
		{registry.ErrBundleCorrupt, http.StatusBadGateway, api.CodeBundleCorrupt, nil},
		{registry.ErrBrowseUnsupported, http.StatusConflict, api.CodeBrowseUnsupported, nil},
		{local.ErrInvalidName, http.StatusUnprocessableEntity, api.CodeInvalidName, nil},
		{local.ErrNameTaken, http.StatusConflict, api.CodeNameTaken, nil},
		{local.ErrPathTaken, http.StatusConflict, api.CodePathTaken, nil},
		{local.ErrPathNotEmpty, http.StatusConflict, api.CodePathNotEmpty, nil},
		{local.ErrProtectedPath, http.StatusConflict, api.CodeProtectedPath, nil},
		{local.ErrInvalidPath, http.StatusUnprocessableEntity, api.CodeInvalidPath, nil},
	} {
		wrapped := fmt.Errorf("doing something: %w", tt.err)
		status, body := m.resolve(wrapped)
		if status != tt.status || body.Code != tt.code || body.Message != wrapped.Error() {
			t.Errorf("resolve(%v) = %d %+v, want %d %s", wrapped, status, body, tt.status, tt.code)
		}
		wantDetails := tt.details
		if wantDetails == nil {
			wantDetails = map[string]any{}
		}
		if got, want := mustJSON(t, body.Details), mustJSON(t, wantDetails); got != want {
			t.Errorf("resolve(%v) details %s, want %s", wrapped, got, want)
		}
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}
