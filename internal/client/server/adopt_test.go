package server

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The tests here cover POST /projects with adopt
// (https://github.com/nebari-dev/nebi/issues/743 part 4).

const adoptManifest = "[workspace]\nname = \"mine\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n"

// adoptableDir is a directory with a pixi.toml and a pixi.lock.
func adoptableDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mine")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{artifact.ManifestFile: adoptManifest, artifact.LockFile: "version: 6\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// adoptBody is the body of POST /projects that adopts dir.
func adoptBody(t *testing.T, name, dir string, extra map[string]any) string {
	t.Helper()
	body := map[string]any{"name": name, "path": dir, "description": "Adopted", "adopt": true}
	for k, v := range extra {
		body[k] = v
	}
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// staleLock is a CheckLock error that reports a stale lock.
type staleLock struct{}

func (staleLock) Error() string   { return "lock file is not up to date" }
func (staleLock) StaleLock() bool { return true }

func TestCreateProject_Adopt(t *testing.T) {
	e := newJobEnv(t)
	dir := adoptableDir(t)
	out := decodeResponse[api.CreatedProject](t, do(e.h, http.MethodPost, api.Prefix+"/projects",
		withBody(adoptBody(t, "mine", dir, map[string]any{"tags": []string{"v1"}}))), http.StatusAccepted)
	if out.Job.Type != string(jobs.TypeCreate) || out.Project.Name != "mine" {
		t.Fatalf("created %+v", out)
	}
	first := e.recordedVersion(t, out.Job.ID)

	versions := decodeResponse[api.VersionList](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+out.Project.ID+"/versions"), http.StatusOK)
	if len(versions.Versions) != 1 || versions.Versions[0].ID != first || versions.Versions[0].Origin != "resolved" ||
		versions.Versions[0].Description != "Adopted" {
		t.Fatalf("versions %+v", versions.Versions)
	}
	if got, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile)); err != nil || string(got) != adoptManifest {
		t.Fatalf("pixi.toml %q, %v: an adopt must not change it", got, err)
	}
	detail := decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+out.Project.ID), http.StatusOK)
	if detail.State != "not_installed" || detail.LatestVersion == nil || detail.LatestVersion.ID != first {
		t.Fatalf("detail %+v", detail)
	}
}

func TestCreateProject_AdoptErrors(t *testing.T) {
	var check func(dir string) error
	opts := testOptionsWithPixi(t, jobs.Options{}, checkPixi{check: &check})
	e := jobEnv{opts: opts, h: newHandler(t, opts)}
	taken := e.createProject(t, "taken")
	noLock := adoptableDir(t)
	if err := os.Remove(filepath.Join(noLock, artifact.LockFile)); err != nil {
		t.Fatal(err)
	}
	projectsDir := filepath.Dir(taken.Path)

	for _, tt := range []struct {
		name   string
		body   string
		check  func(string) error
		status int
		code   string
	}{
		{"spec", adoptBody(t, "a", adoptableDir(t), map[string]any{"spec": json.RawMessage(fakeSpecBody)}), nil, http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{"manifest", adoptBody(t, "a", adoptableDir(t), map[string]any{"manifest": adoptManifest}), nil, http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{"no description", adoptBody(t, "a", adoptableDir(t), map[string]any{"description": " "}), nil, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"no path", adoptBody(t, "a", "", nil), nil, http.StatusUnprocessableEntity, api.CodeInvalidPath},
		{"no pixi.toml", adoptBody(t, "a", t.TempDir(), nil), nil, http.StatusUnprocessableEntity, api.CodeInvalidPath},
		{"no pixi.lock", adoptBody(t, "a", noLock, nil), nil, http.StatusConflict, api.CodeLockStale},
		{"stale lock", adoptBody(t, "a", adoptableDir(t), nil), func(string) error { return staleLock{} }, http.StatusConflict, api.CodeLockStale},
		{"check failed", adoptBody(t, "a", adoptableDir(t), nil), func(string) error { return errors.New("pixi broke") }, http.StatusInternalServerError, api.CodeLockCheckFailed},
		{"already a project", adoptBody(t, "a", taken.Path, nil), nil, http.StatusConflict, api.CodePathTaken},
		{"protected", adoptBody(t, "a", projectsDir, nil), nil, http.StatusConflict, api.CodeProtectedPath},
		{"name taken", adoptBody(t, "taken", adoptableDir(t), nil), nil, http.StatusConflict, api.CodeNameTaken},
	} {
		t.Run(tt.name, func(t *testing.T) {
			check = tt.check
			wantError(t, do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(tt.body)), tt.status, tt.code)
		})
	}
	list := decodeResponse[api.ProjectList](t, do(e.h, http.MethodGet, api.Prefix+"/projects"), http.StatusOK)
	if len(list.Projects) != 1 {
		t.Fatalf("%d projects, want only the one created first", len(list.Projects))
	}
}
