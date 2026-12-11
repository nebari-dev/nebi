package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// resolvedVersion records the project's files with a comment appended to
// pixi.toml as a new version with tags, and returns its ID.
func (e jobEnv) resolvedVersion(t *testing.T, p *local.Project, comment string, tags ...string) string {
	t.Helper()

	path := filepath.Join(p.Path, artifact.ManifestFile)
	manifest, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, append(manifest, []byte("# "+comment+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	res, err := e.opts.Service.CreateResolvedVersion(context.Background(), p.ID, comment, tags)
	if err != nil {
		t.Fatal(err)
	}

	return res.Version.ID
}

func versionURL(projectID uuid.UUID, ref string) string {
	return api.Prefix + "/projects/" + projectID.String() + "/versions/" + ref
}

// GET /projects/{id}/versions/{version} names a version by its full ID, a
// unique prefix, a tag or latest.
func TestGetVersion(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "versions")
	first := *e.listedProjectLatest(t, p.ID)
	second := e.resolvedVersion(t, p, "second", "v2")

	for _, tt := range []struct {
		ref, want string
		tags      []string
	}{
		{first, first, []string{}},
		{first[:7], first, []string{}},
		{"v2", second, []string{"latest", "v2"}},
		{local.LatestTag, second, []string{"latest", "v2"}},
	} {
		got := decodeResponse[api.Version](t, do(e.h, http.MethodGet, versionURL(p.ID, tt.ref)), http.StatusOK)
		if got.ID != tt.want || got.ProjectID != p.ID.String() || !slices.Equal(got.Tags, tt.tags) || got.Installed {
			t.Errorf("version %q = %+v, want %s with tags %v, not installed", tt.ref, got, tt.want, tt.tags)
		}
	}

	raw := decodeResponse[map[string]json.RawMessage](t, do(e.h, http.MethodGet, versionURL(p.ID, first)), http.StatusOK)
	wantNull(t, "first version", raw, "base_version_id")

	got := decodeResponse[api.Version](t, do(e.h, http.MethodGet, versionURL(p.ID, second)), http.StatusOK)
	if got.BaseVersionID == nil || *got.BaseVersionID != first || got.Origin != string(local.OriginResolved) ||
		got.Description != "second" || got.ContentHash == "" || got.CreatedAt.IsZero() {
		t.Errorf("second version %+v, want it based on %s, resolved, with its description", got, first)
	}

	// An installed version says so.
	j, err := e.opts.Service.InstallVersion(context.Background(), local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}

	if j := e.wait(t, j.ID); j.Status != jobs.StatusCompleted {
		t.Fatalf("install job %+v", j)
	}

	if got := decodeResponse[api.Version](t, do(e.h, http.MethodGet, versionURL(p.ID, "latest")), http.StatusOK); !got.Installed {
		t.Errorf("installed version %+v, want installed", got)
	}
}

func TestGetVersion_Errors(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "versions")

	for _, tt := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"unknown version", versionURL(p.ID, "nosuch"), http.StatusNotFound, api.CodeNotFound},
		{"unknown prefix", versionURL(p.ID, "0000000"), http.StatusNotFound, api.CodeNotFound},
		{"unknown project", versionURL(uuid.New(), "latest"), http.StatusNotFound, api.CodeNotFound},
		{"project ID not a UUID", api.Prefix + "/projects/nope/versions/latest", http.StatusNotFound, api.CodeNotFound},
		{"prefix too short", versionURL(p.ID, "abc"), http.StatusUnprocessableEntity, api.CodeInvalidRequest},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodGet, tt.path), tt.status, tt.code)
		})
	}
}

// listedProjectLatest returns the project's latest version ID from the
// project route.
func (e jobEnv) listedProjectLatest(t *testing.T, id uuid.UUID) *string {
	t.Helper()

	d := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+id.String()), http.StatusOK)
	if d.LatestVersionID == nil {
		t.Fatalf("project %+v has no versions", d)
	}

	return d.LatestVersionID
}
