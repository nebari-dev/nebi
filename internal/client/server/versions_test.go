package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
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

// ambiguousPrefix records unchanged copies of the project's latest version
// until two of its versions share their first 4 characters, and returns
// those 4 characters. Version IDs are hashes, so that takes a few hundred
// copies.
func (e jobEnv) ambiguousPrefix(t *testing.T, projectID uuid.UUID) string {
	t.Helper()

	latest := *e.listedProjectLatest(t, projectID)
	seen := map[string]bool{latest[:4]: true}
	for range 5000 {
		res, err := e.opts.Service.CreateVersion(context.Background(), local.CreateVersionRequest{Description: "New version", ProjectID: projectID, FromVersionID: latest})
		if err != nil {
			t.Fatal(err)
		}
		latest = res.Version.ID
		if seen[latest[:4]] {
			return latest[:4]
		}
		seen[latest[:4]] = true
	}
	t.Fatal("no two versions share a 4-character prefix")
	return ""
}

// A prefix that matches several versions is refused with
// ambiguous_version by every route that takes a version.
func TestVersionAmbiguousPrefix(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "ambiguous")
	prefix := e.ambiguousPrefix(t, p.ID)

	for _, path := range []string{versionURL(p.ID, prefix), versionURL(p.ID, prefix) + "/pixi.toml", tagURL(p.ID, prefix),
		versionURL(p.ID, prefix) + "/spec", versionURL(p.ID, prefix) + "/packages", versionURL(p.ID, prefix) + "/archive"} {
		body := wantError(t, do(e.h, http.MethodGet, path), http.StatusConflict, api.CodeAmbiguousVersion)
		if want := `"` + prefix + `" matches more than one version of project ambiguous`; !strings.Contains(body.Message, want) {
			t.Errorf("GET %s: message %q, want %q", path, body.Message, want)
		}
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

func versionsURL(projectID uuid.UUID) string {
	return api.Prefix + "/projects/" + projectID.String() + "/versions"
}

func tagURL(projectID uuid.UUID, name string) string {
	return api.Prefix + "/projects/" + projectID.String() + "/tags/" + name
}

func workingCopyURL(projectID uuid.UUID) string {
	return api.Prefix + "/projects/" + projectID.String() + "/working-copy"
}

func recordURL(projectID uuid.UUID) string {
	return workingCopyURL(projectID) + "/record"
}

// listVersions returns the IDs of GET /projects/{id}/versions, in order.
func (e jobEnv) listVersions(t *testing.T, projectID uuid.UUID) []api.Version {
	t.Helper()

	return decodeResponse[api.VersionList](t, do(e.h, http.MethodGet, versionsURL(projectID)), http.StatusOK).Versions
}

func versionIDs(list []api.Version) []string {
	ids := make([]string, len(list))
	for i, v := range list {
		ids[i] = v.ID
	}

	return ids
}

// GET /projects/{id}/versions lists the chain, newest first, with tags and
// the installed flag, and never the files.
func TestListVersions(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "list-me")
	first := *e.listedProjectLatest(t, p.ID)
	second := e.resolvedVersion(t, p, "second", "v2", "a-tag")
	third := e.resolvedVersion(t, p, "third")

	list := e.listVersions(t, p.ID)
	if got, want := versionIDs(list), []string{third, second, first}; !slices.Equal(got, want) {
		t.Fatalf("versions %v, want %v", got, want)
	}

	for i, tags := range [][]string{{"latest"}, {"a-tag", "v2"}, {}} {
		if !slices.Equal(list[i].Tags, tags) {
			t.Errorf("version %d tags %v, want %v", i, list[i].Tags, tags)
		}
	}

	if list[1].Description != "second" || list[1].Origin != string(local.OriginResolved) || *list[1].BaseVersionID != first {
		t.Errorf("second version %+v", list[1])
	}

	raw := decodeResponse[map[string][]map[string]json.RawMessage](t, do(e.h, http.MethodGet, versionsURL(p.ID)), http.StatusOK)
	for _, v := range raw["versions"] {
		for _, key := range []string{"manifest", "lock"} {
			if _, ok := v[key]; ok {
				t.Errorf("a listed version has %s", key)
			}
		}
	}

	wantError(t, do(e.h, http.MethodGet, versionsURL(uuid.New())), http.StatusNotFound, api.CodeNotFound)
	wantError(t, do(e.h, http.MethodGet, api.Prefix+"/projects/nope/versions"), http.StatusNotFound, api.CodeNotFound)
}

// GET /projects/{id}/versions/{version}/pixi.toml and /pixi.lock serve the
// files as recorded, as plain text, for every form of version.
func TestVersionFiles(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "files")
	first := *e.listedProjectLatest(t, p.ID)
	firstManifest, err := os.ReadFile(filepath.Join(p.Path, artifact.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}

	e.resolvedVersion(t, p, "second", "v2")
	secondManifest, err := os.ReadFile(filepath.Join(p.Path, artifact.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		ref, file, want string
	}{
		{first, "pixi.toml", string(firstManifest)},
		{first[:7], "pixi.toml", string(firstManifest)},
		{"v2", "pixi.toml", string(secondManifest)},
		{"latest", "pixi.toml", string(secondManifest)},
		{"latest", "pixi.lock", "version: 6\n"},
	} {
		rec := do(e.h, http.MethodGet, versionURL(p.ID, tt.ref)+"/"+tt.file)
		if rec.Code != http.StatusOK || rec.Body.String() != tt.want {
			t.Errorf("%s of %s = %d %q, want %q", tt.file, tt.ref, rec.Code, rec.Body, tt.want)
		}

		if ct := rec.Header().Get("Content-Type"); ct != "text/plain; charset=utf-8" {
			t.Errorf("%s of %s: Content-Type %q", tt.file, tt.ref, ct)
		}
	}

	for _, tt := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"unknown version", versionURL(p.ID, "nosuch") + "/pixi.toml", http.StatusNotFound, api.CodeNotFound},
		{"unknown project", versionURL(uuid.New(), "latest") + "/pixi.lock", http.StatusNotFound, api.CodeNotFound},
		{"prefix too short", versionURL(p.ID, "abc") + "/pixi.lock", http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"another file", versionURL(p.ID, "latest") + "/pixi.json", http.StatusNotFound, api.CodeNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodGet, tt.path), tt.status, tt.code)
		})
	}
}

// createVersion sends POST /projects/{id}/versions with body.
func (e jobEnv) createVersion(projectID uuid.UUID, body string) *httptest.ResponseRecorder {
	return do(e.h, http.MethodPost, versionsURL(projectID), withBody(body))
}

// POST /projects/{id}/versions records an unchanged copy at once (201),
// and solves a changed pixi.toml in a job (202). Every new version is
// recorded on the latest version.
func TestCreateVersion(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "create-me")
	first := *e.listedProjectLatest(t, p.ID)
	manifest, err := os.ReadFile(filepath.Join(p.Path, artifact.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}

	// An unchanged copy of the latest version.
	copied := decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, `{"from_version_id": "`+first+`", "description": "copy", "tags": ["copy"]}`), http.StatusCreated)
	if copied.Job != nil || copied.Version == nil || copied.Version.Description != "copy" ||
		!slices.Equal(copied.Version.Tags, []string{"latest", "copy"}) || *copied.Version.BaseVersionID != first {
		t.Fatalf("copy %+v, want the recorded version on %s", copied, first)
	}

	// A changed pixi.toml from the latest version.
	changed := string(manifest) + "# changed\n"
	solving := decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{
		FromVersionID: copied.Version.ID, Manifest: new(changed), Description: "changed", Tags: []string{"v2"},
	})), http.StatusAccepted)
	if solving.Version != nil || solving.Job == nil || solving.Job.Type != string(jobs.TypeCreateVersion) || solving.Job.ProjectName != "create-me" {
		t.Fatalf("create from a changed pixi.toml %+v, want the create_version job", solving)
	}

	second := e.recordedVersion(t, solving.Job.ID)
	got := decodeResponse[api.Version](t, do(e.h, http.MethodGet, versionURL(p.ID, "v2")), http.StatusOK)
	if got.ID != second || got.Description != "changed" || *got.BaseVersionID != copied.Version.ID {
		t.Errorf("solved version %+v, want %s on %s", got, second, copied.Version.ID)
	}

	if rec := do(e.h, http.MethodGet, versionURL(p.ID, second)+"/pixi.toml"); rec.Body.String() != changed {
		t.Errorf("solved pixi.toml %q, want %q", rec.Body, changed)
	}

	// From a spec.
	solving = decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{
		Description:   "New version",
		FromVersionID: second,
		Spec:          &api.ProjectSpec{Platforms: []string{"linux-64", "osx-arm64"}, Channels: []string{"conda-forge"}, Packages: []api.PackageSpec{{Name: "numpy"}}},
	})), http.StatusAccepted)
	third := e.recordedVersion(t, solving.Job.ID)
	if rec := do(e.h, http.MethodGet, versionURL(p.ID, third)+"/pixi.toml"); !strings.Contains(rec.Body.String(), "numpy") || !strings.Contains(rec.Body.String(), "osx-arm64") {
		t.Errorf("pixi.toml from a spec %q, want numpy and osx-arm64", rec.Body)
	}

	// An older version with changes needs allow_older_base; an unchanged
	// copy of it does not.
	wantError(t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: first, Manifest: new(changed + "# older\n")})),
		http.StatusConflict, api.CodeOlderBase)

	older := decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{
		Description:   "New version",
		FromVersionID: first, Manifest: new(changed + "# older\n"), AllowOlderBase: true,
	})), http.StatusAccepted)
	fourth := e.recordedVersion(t, older.Job.ID)

	restored := decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, `{"from_version_id": "`+first+`", "description": "restored"}`), http.StatusCreated)
	if *restored.Version.BaseVersionID != fourth || !slices.Equal(restored.Version.Tags, []string{"latest"}) {
		t.Errorf("copy of the first version %+v, want it on the latest %s", restored.Version, fourth)
	}

	if got, want := versionIDs(e.listVersions(t, p.ID)), []string{restored.Version.ID, fourth, third, second, copied.Version.ID, first}; !slices.Equal(got, want) {
		t.Errorf("versions %v, want %v", got, want)
	}
}

// POST /projects/{id}/versions with install installs the new version: in
// an install job after a copy, and in the create_version job after a
// solve.
func TestCreateVersionInstall(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "install-new")
	first := *e.listedProjectLatest(t, p.ID)

	copied := decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, `{"from_version_id": "`+first+`", "description": "installed", "install": true}`), http.StatusAccepted)
	if copied.Version == nil || copied.Job == nil || copied.Job.Type != string(jobs.TypeInstall) {
		t.Fatalf("copy with install %+v, want the version and its install job", copied)
	}

	if j := e.wait(t, parseTestID(t, copied.Job.ID)); j.Status != jobs.StatusCompleted {
		t.Fatalf("install job %+v", j)
	}

	if got := e.installedVersion(t, p.ID); got == nil || *got != copied.Version.ID {
		t.Errorf("installed %v, want %s", got, copied.Version.ID)
	}

	manifest, err := os.ReadFile(filepath.Join(p.Path, artifact.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}

	solving := decodeResponse[api.CreatedVersion](t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{
		Description:   "New version",
		FromVersionID: copied.Version.ID, Manifest: new(string(manifest) + "# new\n"), Install: true,
	})), http.StatusAccepted)
	second := e.recordedVersion(t, solving.Job.ID)

	if got := e.installedVersion(t, p.ID); got == nil || *got != second {
		t.Errorf("installed %v, want %s", got, second)
	}
}

func TestCreateVersion_Errors(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "create-errors")
	first := *e.listedProjectLatest(t, p.ID)
	second := e.resolvedVersion(t, p, "second", "v2")
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)
	manifest, err := os.ReadFile(manifestPath)
	if err != nil {
		t.Fatal(err)
	}

	changed := string(manifest) + "# changed\n"
	spec := &api.ProjectSpec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}}

	for _, tt := range []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"no from version", `{"description": "d"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"no description", `{"from_version_id": "` + second + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"blank description", `{"from_version_id": "` + second + `", "description": "\t"}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"unknown from version", `{"from_version_id": "` + strings.Repeat("0", 64) + `", "description": "d"}`, http.StatusNotFound, api.CodeNotFound},
		{"from version as a tag", `{"from_version_id": "v2", "description": "d"}`, http.StatusNotFound, api.CodeNotFound},
		{"older base", mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: first, Manifest: new(changed)}), http.StatusConflict, api.CodeOlderBase},
		{"tag on another version", mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Tags: []string{"v2"}}), http.StatusConflict, api.CodeTagExists},
		{"reserved tag", mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Tags: []string{"latest"}}), http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"invalid tag", mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Tags: []string{"-x"}}), http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"invalid manifest", `{"from_version_id": "` + second + `", "description": "d", "manifest": "[workspace"}`, http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		// A manifest that is given and blank is not the absent one of an
		// unchanged copy.
		{"empty manifest", `{"from_version_id": "` + second + `", "description": "d", "manifest": ""}`, http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{"blank manifest", `{"from_version_id": "` + second + `", "description": "d", "manifest": " \n\t"}`, http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{"spec and manifest", mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Manifest: new(changed), Spec: spec}), http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{"spec without platform", mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Spec: &api.ProjectSpec{Channels: []string{"conda-forge"}}}), http.StatusUnprocessableEntity, api.CodeNoPlatform},
		{"unknown field", `{"base_version_id": "` + second + `"}`, http.StatusBadRequest, api.CodeInvalidBody},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, e.createVersion(p.ID, tt.body), tt.status, tt.code)
		})
	}

	t.Run("unknown project", func(t *testing.T) {
		wantError(t, do(e.h, http.MethodPost, versionsURL(uuid.New()), withBody(`{"from_version_id": "`+second+`", "description": "d"}`)), http.StatusNotFound, api.CodeNotFound)
	})

	// The solve would overwrite changes on disk that are in no version.
	t.Run("working copy modified", func(t *testing.T) {
		if err := os.WriteFile(manifestPath, []byte(changed+"# by hand\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.WriteFile(manifestPath, manifest, 0o644) })

		wantError(t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Manifest: new(changed)})),
			http.StatusConflict, api.CodeWorkingCopyModified)

		body := wantError(t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Install: true})),
			http.StatusConflict, api.CodeWorkingCopyModified)
		if files, _ := body.Details["files"].([]any); len(files) != 1 || files[0] != artifact.ManifestFile {
			t.Errorf("details %v, want the files", body.Details)
		}
	})

	t.Run("working copy missing", func(t *testing.T) {
		if err := os.RemoveAll(p.Path); err != nil {
			t.Fatal(err)
		}

		wantError(t, e.createVersion(p.ID, mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: second, Install: true})),
			http.StatusConflict, api.CodeWorkingCopyMissing)
	})
}

// POST /projects/{id}/working-copy/record records the files in the
// project directory as a resolved version on the latest version.
func TestRecordWorkingCopy(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "record-me")
	first := *e.listedProjectLatest(t, p.ID)
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)
	appendTo(t, manifestPath, "# by hand\n")

	got := decodeResponse[api.CreatedVersion](t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "by hand", "tags": ["hand"]}`)), http.StatusCreated)
	if got.Job != nil || got.Version == nil || got.Version.Origin != string(local.OriginResolved) || got.Version.Description != "by hand" ||
		!slices.Equal(got.Version.Tags, []string{"latest", "hand"}) || *got.Version.BaseVersionID != first || got.Version.Installed {
		t.Fatalf("recorded %+v, want a resolved version on %s", got, first)
	}

	// Recorded again with no change: still a new version.
	again := decodeResponse[api.CreatedVersion](t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "again"}`)), http.StatusCreated)
	if *again.Version.BaseVersionID != got.Version.ID {
		t.Errorf("second record %+v, want it on %s", again.Version, got.Version.ID)
	}
}

func TestRecordWorkingCopy_Errors(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "record-errors")
	lockPath := filepath.Join(p.Path, artifact.LockFile)

	for _, tt := range []struct {
		name   string
		body   string
		status int
		code   string
	}{
		{"no description", `{}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"blank description", `{"description": "  "}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"tag on another version", `{"description": "d", "tags": ["v1"]}`, http.StatusConflict, api.CodeTagExists},
		{"reserved tag", `{"description": "d", "tags": ["sha-1"]}`, http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"unknown field", `{"from_version_id": "x"}`, http.StatusBadRequest, api.CodeInvalidBody},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if tt.code == api.CodeTagExists {
				e.resolvedVersion(t, p, "tagged", "v1")
			}
			wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(tt.body)), tt.status, tt.code)
		})
	}

	t.Run("unknown project", func(t *testing.T) {
		wantError(t, do(e.h, http.MethodPost, recordURL(uuid.New()), withBody(`{"description": "d"}`)), http.StatusNotFound, api.CodeNotFound)
	})

	t.Run("busy", func(t *testing.T) {
		h := newHold()
		j := e.submit(t, p.ID, jobs.TypeInstall, h.body)
		h.waitStarted(t)
		body := wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusConflict, api.CodeProjectBusy)
		close(h.release)
		e.wait(t, j.ID)
		if ids, _ := body.Details["job_ids"].([]any); len(ids) != 1 || ids[0] != j.ID.String() {
			t.Errorf("details %v, want job %s", body.Details, j.ID)
		}
	})

	t.Run("lock missing", func(t *testing.T) {
		if err := os.Remove(lockPath); err != nil {
			t.Fatal(err)
		}
		wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusConflict, api.CodeLockStale)
	})

	t.Run("invalid manifest", func(t *testing.T) {
		if err := os.WriteFile(lockPath, []byte("version: 6\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte("[workspace"), 0o644); err != nil {
			t.Fatal(err)
		}
		wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusUnprocessableEntity, api.CodeInvalidManifest)
	})

	t.Run("working copy missing", func(t *testing.T) {
		if err := os.Remove(filepath.Join(p.Path, artifact.ManifestFile)); err != nil {
			t.Fatal(err)
		}
		wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusConflict, api.CodeWorkingCopyMissing)
	})
}

// checkPixi is fakePixi whose CheckLock runs check, when it is set.
type checkPixi struct {
	fakePixi
	check *func(dir string) error
}

func (p checkPixi) CheckLock(_ context.Context, dir string, _ io.Writer) error {
	if *p.check == nil {
		return nil
	}
	return (*p.check)(dir)
}

// POST /projects/{id}/working-copy/record reports a check of pixi.lock
// that fails for another reason than a stale lock, and files that change
// while they are checked, with their own codes and the SDK's message, not
// as an internal error.
func TestRecordWorkingCopy_CheckErrors(t *testing.T) {
	var check func(dir string) error
	opts := testOptionsWithPixi(t, jobs.Options{}, checkPixi{check: &check})
	e := jobEnv{opts: opts, h: newHandler(t, opts)}
	p := e.createProject(t, "record-check")

	check = func(string) error { return errors.New("pixi broke") }
	body := wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusInternalServerError, api.CodeLockCheckFailed)
	if want := "unable to check pixi.lock: pixi broke"; body.Message != want {
		t.Errorf("message %q, want %q", body.Message, want)
	}

	check = func(dir string) error {
		appendTo(t, filepath.Join(dir, artifact.ManifestFile), "# changed during the check\n")
		return nil
	}
	body = wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusConflict, api.CodeWorkingCopyChanged)
	if want := "pixi.toml or pixi.lock changed while being checked; try again"; body.Message != want {
		t.Errorf("message %q, want %q", body.Message, want)
	}
}

// A job the runner refuses, for a project being deleted or a runner that
// is shutting down, is reported with its own code by every route that
// submits one, not as an internal error.
func TestSubmitRefusals(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "refused")
	first := *e.listedProjectLatest(t, p.ID)
	manifest, err := os.ReadFile(filepath.Join(p.Path, artifact.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	solve := mustJSON(t, api.CreateVersionRequest{Description: "New version", FromVersionID: first, Manifest: new(string(manifest) + "# changed\n")})

	if active, err := e.opts.Jobs.RetireProject(context.Background(), p.ID); err != nil || len(active) > 0 {
		t.Fatalf("retire: %v, %v", active, err)
	}
	wantError(t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{}`)), http.StatusConflict, api.CodeProjectRetired)
	wantError(t, e.createVersion(p.ID, solve), http.StatusConflict, api.CodeProjectRetired)

	if err := e.opts.Jobs.RestoreProject(context.Background(), p.ID); err != nil {
		t.Fatal(err)
	}
	e.opts.Jobs.Close()
	wantError(t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{}`)), http.StatusServiceUnavailable, api.CodeRunnerClosed)
	wantError(t, e.createVersion(p.ID, solve), http.StatusServiceUnavailable, api.CodeRunnerClosed)
}

// GET /projects/{id}/working-copy compares the project directory with the
// installed version.
func TestWorkingCopyStatus(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "status")

	status := func() string {
		t.Helper()
		return decodeResponse[api.WorkingCopy](t, do(e.h, http.MethodGet, workingCopyURL(p.ID)), http.StatusOK).Status
	}

	if got := status(); got != string(local.WorkingCopyNoBase) {
		t.Errorf("before an install: %s, want no_base", got)
	}

	out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{}`)), http.StatusAccepted)
	e.wait(t, parseTestID(t, out.Job.ID))

	if got := status(); got != string(local.WorkingCopyClean) {
		t.Errorf("after an install: %s, want clean", got)
	}

	appendTo(t, filepath.Join(p.Path, artifact.ManifestFile), "# edit\n")
	if got := status(); got != string(local.WorkingCopyModified) {
		t.Errorf("after an edit: %s, want modified", got)
	}

	if err := os.RemoveAll(p.Path); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != string(local.WorkingCopyMissing) {
		t.Errorf("without the directory: %s, want missing", got)
	}

	// A project path that has become a regular file is missing too, and
	// recording it is refused as such, not as an internal error.
	if err := os.WriteFile(p.Path, []byte("not a directory\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := status(); got != string(local.WorkingCopyMissing) {
		t.Errorf("project path is a file: %s, want missing", got)
	}
	wantError(t, do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": "d"}`)), http.StatusConflict, api.CodeWorkingCopyMissing)

	wantError(t, do(e.h, http.MethodGet, workingCopyURL(uuid.New())), http.StatusNotFound, api.CodeNotFound)
}

// The tag routes read, put, move and delete a tag, and refuse what the
// SDK refuses.
func TestTags(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "tags")
	first := *e.listedProjectLatest(t, p.ID)
	second := e.resolvedVersion(t, p, "second", "v2")

	put := func(name, body string) *httptest.ResponseRecorder {
		return do(e.h, http.MethodPut, tagURL(p.ID, name), withBody(body))
	}

	got := decodeResponse[api.ProjectTag](t, put("stable", `{"version_id": "`+first+`"}`), http.StatusOK)
	if got != (api.ProjectTag{Name: "stable", VersionID: first}) {
		t.Errorf("put = %+v", got)
	}

	// Again on the same version: nothing changes.
	decodeResponse[api.ProjectTag](t, put("stable", `{"version_id": "`+first+`"}`), http.StatusOK)

	for _, tt := range []struct {
		name, want string
	}{{"stable", first}, {"v2", second}, {"latest", second}} {
		if got := decodeResponse[api.ProjectTag](t, do(e.h, http.MethodGet, tagURL(p.ID, tt.name)), http.StatusOK); got.Name != tt.name || got.VersionID != tt.want {
			t.Errorf("get %s = %+v, want %s", tt.name, got, tt.want)
		}
	}

	wantError(t, put("stable", `{"version_id": "`+second+`"}`), http.StatusConflict, api.CodeTagExists)

	moved := decodeResponse[api.ProjectTag](t, put("stable", `{"version_id": "`+second+`", "move": true}`), http.StatusOK)
	if moved.VersionID != second {
		t.Errorf("moved = %+v, want it on %s", moved, second)
	}

	// A delete with version_id refuses, and keeps the tag, when the tag is
	// on another version.
	body := wantError(t, do(e.h, http.MethodDelete, tagURL(p.ID, "stable")+"?version_id="+first), http.StatusNotFound, api.CodeNotFound)
	if want := `tag "stable" is not on version ` + local.ShortID(first) + " of project tags"; !strings.Contains(body.Message, want) {
		t.Errorf("message %q, want %q", body.Message, want)
	}

	if got := decodeResponse[api.ProjectTag](t, do(e.h, http.MethodGet, tagURL(p.ID, "stable")), http.StatusOK); got.VersionID != second {
		t.Fatalf("a refused delete moved or removed the tag: %+v", got)
	}

	if rec := do(e.h, http.MethodDelete, tagURL(p.ID, "stable")+"?version_id="+second); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete with version_id = %d %s", rec.Code, rec.Body)
	}

	decodeResponse[api.ProjectTag](t, put("stable", `{"version_id": "`+second+`"}`), http.StatusOK)

	if rec := do(e.h, http.MethodDelete, tagURL(p.ID, "stable")); rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}

	wantError(t, do(e.h, http.MethodGet, tagURL(p.ID, "stable")), http.StatusNotFound, api.CodeNotFound)
	if got := decodeResponse[api.Version](t, do(e.h, http.MethodGet, versionURL(p.ID, second)), http.StatusOK); !slices.Equal(got.Tags, []string{"latest", "v2"}) {
		t.Errorf("tags after the delete %v", got.Tags)
	}

	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"get unknown tag", http.MethodGet, tagURL(p.ID, "nosuch"), "", http.StatusNotFound, api.CodeNotFound},
		{"get short prefix", http.MethodGet, tagURL(p.ID, "abc"), "", http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"get unknown project", http.MethodGet, tagURL(uuid.New(), "latest"), "", http.StatusNotFound, api.CodeNotFound},
		{"put latest", http.MethodPut, tagURL(p.ID, "latest"), `{"version_id": "` + first + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"put sha-", http.MethodPut, tagURL(p.ID, "sha-1"), `{"version_id": "` + first + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"put invalid", http.MethodPut, tagURL(p.ID, "-x"), `{"version_id": "` + first + `"}`, http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"put no version", http.MethodPut, tagURL(p.ID, "ok"), `{}`, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"put unknown version", http.MethodPut, tagURL(p.ID, "ok"), `{"version_id": "` + strings.Repeat("0", 64) + `"}`, http.StatusNotFound, api.CodeNotFound},
		{"put unknown project", http.MethodPut, tagURL(uuid.New(), "ok"), `{"version_id": "` + first + `"}`, http.StatusNotFound, api.CodeNotFound},
		{"put unknown field", http.MethodPut, tagURL(p.ID, "ok"), `{"version": "` + first + `"}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"delete unknown tag", http.MethodDelete, tagURL(p.ID, "nosuch"), "", http.StatusNotFound, api.CodeNotFound},
		{"delete latest", http.MethodDelete, tagURL(p.ID, "latest"), "", http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{"delete unknown project", http.MethodDelete, tagURL(uuid.New(), "v2"), "", http.StatusNotFound, api.CodeNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var edit []func(*http.Request)
			if tt.body != "" {
				edit = append(edit, withBody(tt.body))
			}
			wantError(t, do(e.h, tt.method, tt.path, edit...), tt.status, tt.code)
		})
	}
}

// Every error of the version and tag routes maps to its status and code,
// also the ones no route test reaches, such as a prefix that matches two
// versions.
func TestVersionErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{local.ErrNotFound, http.StatusNotFound, api.CodeNotFound},
		{local.ErrAmbiguousVersion, http.StatusConflict, api.CodeAmbiguousVersion},
		{local.ErrInvalidRequest, http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{local.ErrInvalidTag, http.StatusUnprocessableEntity, api.CodeInvalidTag},
		{local.ErrInvalidManifest, http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{local.ErrNoPlatform, http.StatusUnprocessableEntity, api.CodeNoPlatform},
		{local.ErrOlderBase, http.StatusConflict, api.CodeOlderBase},
		{local.ErrTagExists, http.StatusConflict, api.CodeTagExists},
		{local.ErrLockStale, http.StatusConflict, api.CodeLockStale},
		{local.ErrWorkingCopyMissing, http.StatusConflict, api.CodeWorkingCopyMissing},
		{local.ErrWorkingCopyModified, http.StatusConflict, api.CodeWorkingCopyModified},
		{local.ErrProjectBusy, http.StatusConflict, api.CodeProjectBusy},
		{local.ErrLockCheckFailed, http.StatusInternalServerError, api.CodeLockCheckFailed},
		{local.ErrWorkingCopyChanged, http.StatusConflict, api.CodeWorkingCopyChanged},
		{jobs.ErrProjectRetired, http.StatusConflict, api.CodeProjectRetired},
		{jobs.ErrClosed, http.StatusServiceUnavailable, api.CodeRunnerClosed},
	} {
		wrapped := fmt.Errorf("doing something: %w", tt.err)
		if status, body := m.resolve(wrapped); status != tt.status || body.Code != tt.code || body.Message != wrapped.Error() {
			t.Errorf("resolve(%v) = %d %+v, want %d %s", wrapped, status, body, tt.status, tt.code)
		}
	}
}

// appendTo appends text to the file at path.
func appendTo(t *testing.T, path, text string) {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(path, append(data, text...), 0o644); err != nil {
		t.Fatal(err)
	}
}

// A new version needs a description
// (https://github.com/nebari-dev/nebi/issues/740 backend change 2): a
// project's first version, a new version and a recorded working copy are
// each refused with invalid_request and details.field "description".
func TestANewVersionNeedsADescription(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "described")
	first := *e.listedProjectLatest(t, p.ID)

	for what, rec := range map[string]*httptest.ResponseRecorder{
		"first version": do(e.h, http.MethodPost, api.Prefix+"/projects", withBody(`{"name": "undescribed", "description": "  ", "spec": `+fakeSpecBody+`}`)),
		"new version":   e.createVersion(p.ID, `{"from_version_id": "`+first+`"}`),
		"working copy":  do(e.h, http.MethodPost, recordURL(p.ID), withBody(`{"description": ""}`)),
	} {
		body := wantError(t, rec, http.StatusUnprocessableEntity, api.CodeInvalidRequest)
		if body.Details["field"] != "description" {
			t.Errorf("%s: details %v, want field description", what, body.Details)
		}
	}
}
