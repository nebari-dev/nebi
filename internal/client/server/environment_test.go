package server

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// lockFixtures is the directory of the pixi.lock files real pixi releases
// wrote (see its README).
const lockFixtures = "../../artifact/testdata/locks"

// envEnv is a jobEnv with its database, for the rows no SDK call writes.
type envEnv struct {
	jobEnv
	db *gorm.DB
}

func newEnvEnv(t *testing.T) envEnv {
	t.Helper()
	opts, db := testOptionsDB(t, jobs.Options{}, fakePixi{}, secrets.NewMemoryStore(secrets.KindKeyring), nil)
	return envEnv{jobEnv: jobEnv{opts: opts, h: newHandler(t, opts)}, db: db}
}

// readFixture returns a fixture's pixi.toml and pixi.lock.
func readFixture(t *testing.T, name string) (manifest, lock string) {
	t.Helper()
	m, err := os.ReadFile(filepath.Join(lockFixtures, name, artifact.ManifestFile))
	if err != nil {
		t.Fatal(err)
	}
	l, err := os.ReadFile(filepath.Join(lockFixtures, name, artifact.LockFile))
	if err != nil {
		t.Fatal(err)
	}
	return string(m), string(l)
}

// recordFiles writes pixi.toml and pixi.lock into the project directory and
// records them as a version with tags, as nebi project version create
// does with no --from. It returns the version.
func (e envEnv) recordFiles(t *testing.T, p *local.Project, manifest, lock string, tags ...string) *local.ProjectVersion {
	t.Helper()
	if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
	res, err := e.opts.Service.CreateResolvedVersion(context.Background(), p.ID, "Recorded by hand", tags)
	if err != nil {
		t.Fatal(err)
	}
	v, err := e.opts.Service.ResolveVersion(context.Background(), p.ID, res.Version.ID)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func specURL(projectID uuid.UUID, ref string) string {
	return versionURL(projectID, ref) + "/spec"
}

func packagesURL(projectID uuid.UUID, ref string) string {
	return versionURL(projectID, ref) + "/packages"
}

func archiveURL(projectID uuid.UUID, ref string) string {
	return versionURL(projectID, ref) + "/archive"
}

// wantNonNullLists fails the test unless each key of the JSON object raw is
// a list, never null.
func wantNonNullLists(t *testing.T, what string, raw []byte, keys ...string) {
	t.Helper()
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatal(err)
	}
	for _, k := range keys {
		if v := obj[k]; len(v) == 0 || v[0] != '[' {
			t.Errorf("%s: %s = %s, want a list", what, k, v)
		}
	}
}

// GET .../spec returns what the version's pixi.toml requests, as
// artifact.ParseManifest reads it, for every way of naming the version.
func TestVersionSpec(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "spec")
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	v := e.recordFiles(t, p, manifest+"\n[tasks]\nhello = \"echo hi\"\n", lock, "fixture")

	want, err := artifact.ParseManifest(v.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{"latest", "fixture", v.ID, v.ID[:6]} {
		rec := do(e.h, http.MethodGet, specURL(p.ID, ref))
		got := decodeResponse[api.VersionSpec](t, rec, http.StatusOK)
		if got.VersionID != v.ID || got.Name != want.Name || !slices.Equal(got.Platforms, want.Platforms) ||
			!slices.Equal(got.UnreadTables, []string{"tasks"}) || len(got.Dependencies) != len(want.Dependencies) {
			t.Fatalf("%s: %+v, want %+v", ref, got, want)
		}
		wantNonNullLists(t, ref, rec.Body.Bytes(), "platforms", "channels", "dependencies", "unread_tables")
	}
	got := decodeResponse[api.VersionSpec](t, do(e.h, http.MethodGet, specURL(p.ID, "latest")), http.StatusOK)
	if got.Channels[0].Name != "conda-forge" || got.Channels[0].Priority != nil {
		t.Errorf("channels %+v", got.Channels)
	}
	byName := map[string]api.RequestedPackage{}
	for _, d := range got.Dependencies {
		byName[d.Name] = d
	}
	if py := byName["python"]; py.Kind != "conda" || py.Version != "3.12.*" || py.Channel != "conda-forge" {
		t.Errorf("python %+v", py)
	}
	if idna := byName["idna"]; idna.Kind != "pypi" || idna.Source == nil || idna.Source.Kind != "git" || idna.Source.Tag != "v3.10" {
		t.Errorf("idna %+v", idna)
	}
	if lp := byName["localpkg"]; lp.Source == nil || lp.Source.Kind != "path" || !lp.Source.Editable {
		t.Errorf("localpkg %+v", lp)
	}

	// The first version, made from a spec, requests nothing: empty lists.
	first := decodeResponse[api.VersionSpec](t, do(e.h, http.MethodGet, specURL(p.ID, *v.BaseVersionID)), http.StatusOK)
	if len(first.Dependencies) != 0 || first.Dependencies == nil || first.UnreadTables == nil {
		t.Errorf("first version %+v", first)
	}
}

// GET .../packages returns the resolved packages of every environment and
// platform, or of one platform; a size the lock does not record is null,
// and an environment with one has its download size marked as a lower
// bound.
func TestVersionPackages(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "packages")
	manifest, lock := readFixture(t, "v7-pixi-0.86.0-two-envs")
	v := e.recordFiles(t, p, manifest, lock)
	want, err := artifact.ReadLock(lock, "")
	if err != nil {
		t.Fatal(err)
	}

	rec := do(e.h, http.MethodGet, packagesURL(p.ID, "latest"))
	got := decodeResponse[api.VersionPackages](t, rec, http.StatusOK)
	if got.VersionID != v.ID || got.LockVersion != 7 || !slices.Equal(got.Environments, []string{"default", "test"}) ||
		!slices.Equal(got.Platforms, want.Platforms) || len(got.Packages) != len(want.Packages) {
		t.Fatalf("packages %+v", got)
	}
	for i, pp := range got.Packages {
		w := want.Packages[i]
		if pp.Environment != w.Environment || pp.Platform != w.Platform || len(pp.Packages) != len(w.Packages) ||
			pp.DownloadSize != w.DownloadSize || pp.UnknownSizes != w.UnknownSizes || pp.DownloadSizeIsLowerBound != w.SizeIsLowerBound() {
			t.Errorf("entry %d: %s/%s, %d packages, size %d, %d unknown, lower bound %v", i, pp.Environment, pp.Platform,
				len(pp.Packages), pp.DownloadSize, pp.UnknownSizes, pp.DownloadSizeIsLowerBound)
		}
		for j, rp := range pp.Packages {
			wp := w.Packages[j]
			if rp.Name != wp.Name || rp.Version != wp.Version || rp.Kind != string(wp.Kind) || rp.Channel != wp.Channel ||
				rp.Index != wp.Index || rp.Location != wp.Location || !reflect.DeepEqual(rp.Size, wp.Size) {
				t.Errorf("entry %d package %d: %+v, want %+v", i, j, rp, wp)
			}
		}
	}

	// A PyPI package has no size: null, never 0, and the total is a lower
	// bound.
	var raw struct {
		Packages []struct {
			Packages []map[string]json.RawMessage `json:"packages"`
			Lower    bool                         `json:"download_size_is_lower_bound"`
		} `json:"packages"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	pypi, lower := 0, false
	for _, pp := range raw.Packages {
		for _, rp := range pp.Packages {
			if string(rp["kind"]) == `"pypi"` {
				pypi++
				if string(rp["size"]) != "null" {
					t.Errorf("PyPI package %s has size %s, want null", rp["name"], rp["size"])
				}
			}
		}
		lower = lower || pp.Lower
	}
	if pypi == 0 || !lower {
		t.Errorf("%d PyPI packages, a lower bound %v: the fixture has PyPI packages", pypi, lower)
	}
	wantNonNullLists(t, "packages", rec.Body.Bytes(), "environments", "platforms", "packages")

	// One platform: its entries only, the lists of the whole lock.
	one := decodeResponse[api.VersionPackages](t, do(e.h, http.MethodGet, packagesURL(p.ID, "latest")+"?platform=linux-64"), http.StatusOK)
	if len(one.Packages) != 2 || one.Packages[0].Platform != "linux-64" || one.Packages[1].Platform != "linux-64" ||
		!slices.Equal(one.Platforms, got.Platforms) {
		t.Errorf("linux-64 only: %+v", one)
	}
	// A platform the lock does not hold is not_found, never an empty list.
	body := wantError(t, do(e.h, http.MethodGet, packagesURL(p.ID, "latest")+"?platform=win-64"), http.StatusNotFound, api.CodeNotFound)
	if want := `has no platform "win-64"; it has ` + strings.Join(got.Platforms, ", "); !strings.Contains(body.Message, want) {
		t.Errorf("message %q, want %q", body.Message, want)
	}
	// An empty platform is no filter.
	if all := decodeResponse[api.VersionPackages](t, do(e.h, http.MethodGet, packagesURL(p.ID, "latest")+"?platform="), http.StatusOK); len(all.Packages) != len(got.Packages) {
		t.Errorf("empty platform: %d entries", len(all.Packages))
	}

	// Format 6, the pixi before the pinned one.
	manifest6, lock6 := readFixture(t, "v6-pixi-0.67.2-two-envs")
	e.recordFiles(t, p, manifest6, lock6, "six")
	if six := decodeResponse[api.VersionPackages](t, do(e.h, http.MethodGet, packagesURL(p.ID, "six")), http.StatusOK); six.LockVersion != 6 || len(six.Packages) == 0 {
		t.Errorf("format 6: %+v", six)
	}
}

// Every error a version's specification, packages and archive can answer,
// with its status, code and details.
func TestVersionEnvironmentErrors(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "errors")
	first := *e.listedProjectLatest(t, p.ID)
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	e.recordFiles(t, p, manifest, strings.Replace(lock, "version: 7", "version: 5", 1), "old")
	e.recordFiles(t, p, manifest, lock, "good")

	for _, route := range []func(uuid.UUID, string) string{specURL, packagesURL, archiveURL} {
		path := route(p.ID, "nosuch")
		wantError(t, do(e.h, http.MethodGet, path), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(e.h, http.MethodGet, route(uuid.New(), "latest")), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(e.h, http.MethodGet, strings.Replace(route(p.ID, "latest"), p.ID.String(), "not-a-uuid", 1)), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(e.h, http.MethodGet, route(p.ID, "abc")), http.StatusUnprocessableEntity, api.CodeInvalidRequest)
		if rec := do(e.h, http.MethodPost, route(p.ID, "latest")); rec.Code != http.StatusMethodNotAllowed {
			t.Errorf("POST %s: %d", path, rec.Code)
		}
	}

	// The placeholder lock of the first version has no environments.
	body := wantError(t, do(e.h, http.MethodGet, packagesURL(p.ID, first)), http.StatusUnprocessableEntity, api.CodeInvalidLock)
	if !strings.Contains(body.Message, "pixi.lock of version "+local.ShortID(first)+": invalid pixi.lock") {
		t.Errorf("message %q", body.Message)
	}
	// A format nebi does not read, with the format and the ones it reads.
	body = wantError(t, do(e.h, http.MethodGet, packagesURL(p.ID, "old")), http.StatusUnprocessableEntity, api.CodeUnsupportedLockVersion)
	if v, _ := body.Details["lock_version"].(float64); v != 5 || fmt.Sprint(body.Details["supported_lock_versions"]) != "[6 7]" {
		t.Errorf("details %v", body.Details)
	}
	if !strings.Contains(body.Message, "unsupported pixi.lock version 5: nebi reads versions 6 and 7") {
		t.Errorf("message %q", body.Message)
	}
	// Neither stops the specification or the archive.
	for _, ref := range []string{first, "old"} {
		decodeResponse[api.VersionSpec](t, do(e.h, http.MethodGet, specURL(p.ID, ref)), http.StatusOK)
		if rec := do(e.h, http.MethodGet, archiveURL(p.ID, ref)); rec.Code != http.StatusOK {
			t.Errorf("archive of %s: %d", ref, rec.Code)
		}
	}

	// Stored rows no SDK call writes today: an empty pixi.lock, and a
	// pixi.toml over the parser's bound, from before it.
	good, err := e.opts.Service.ResolveVersion(context.Background(), p.ID, "good")
	if err != nil {
		t.Fatal(err)
	}
	big := manifest + "# " + strings.Repeat("x", artifact.MaxManifestSize) + "\n"
	if err := e.db.Model(&local.ProjectVersion{}).Where("id = ?", good.ID).Updates(map[string]any{"lock": "", "manifest": big}).Error; err != nil {
		t.Fatal(err)
	}
	body = wantError(t, do(e.h, http.MethodGet, packagesURL(p.ID, "good")), http.StatusUnprocessableEntity, api.CodeInvalidLock)
	if !strings.Contains(body.Message, "the file is empty") {
		t.Errorf("empty lock: %q", body.Message)
	}
	body = wantError(t, do(e.h, http.MethodGet, specURL(p.ID, "good")), http.StatusUnprocessableEntity, api.CodeInvalidManifest)
	if !strings.Contains(body.Message, "pixi.toml of version "+local.ShortID(good.ID)+": invalid pixi.toml") {
		t.Errorf("oversized pixi.toml: %q", body.Message)
	}
	// The archive of a version with no pixi.lock holds pixi.toml only.
	rec := do(e.h, http.MethodGet, archiveURL(p.ID, "good"))
	if names := zipNames(t, rec.Body.Bytes()); !slices.Equal(names, []string{artifact.ManifestFile}) {
		t.Errorf("archive of a version with no lock holds %v", names)
	}
}

// zipNames returns the names of the entries of a zip.
func zipNames(t *testing.T, data []byte) []string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatalf("not a zip: %v", err)
	}
	var names []string
	for _, f := range zr.File {
		names = append(names, f.Name)
	}
	return names
}

// zipFile returns one entry of a zip.
func zipFile(t *testing.T, data []byte, name string) string {
	t.Helper()
	zr, err := zip.NewReader(bytes.NewReader(data), int64(len(data)))
	if err != nil {
		t.Fatal(err)
	}
	f, err := zr.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	content, err := io.ReadAll(f)
	if err != nil {
		t.Fatal(err)
	}
	return string(content)
}

// GET .../archive is a zip of the version's pixi.toml and pixi.lock, named
// after the project and the version, with the same bytes on every call.
func TestVersionArchive(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "archive")
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	v := e.recordFiles(t, p, manifest, lock, "v1")

	rec := do(e.h, http.MethodGet, archiveURL(p.ID, "v1"))
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d: %s", rec.Code, rec.Body)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "application/zip" {
		t.Errorf("Content-Type %q", ct)
	}
	disposition, params, err := mime.ParseMediaType(rec.Header().Get("Content-Disposition"))
	if want := "archive-" + v.ID[:7] + ".zip"; err != nil || disposition != "attachment" || params["filename"] != want {
		t.Errorf("Content-Disposition %q (%v), want an attachment named %s", rec.Header().Get("Content-Disposition"), err, want)
	}
	if got := rec.Header().Get(api.HeaderVersionID); got != v.ID {
		t.Errorf("%s %q, want %s", api.HeaderVersionID, got, v.ID)
	}
	data := rec.Body.Bytes()
	if names := zipNames(t, data); !slices.Equal(names, []string{artifact.ManifestFile, artifact.LockFile}) {
		t.Errorf("entries %v", names)
	}
	if zipFile(t, data, artifact.ManifestFile) != manifest || zipFile(t, data, artifact.LockFile) != lock {
		t.Error("the archive's files are not the version's")
	}
	for _, ref := range []string{v.ID, v.ID[:5], "latest"} {
		if again := do(e.h, http.MethodGet, archiveURL(p.ID, ref)).Body.Bytes(); !bytes.Equal(again, data) {
			t.Errorf("the archive of %s differs from the first", ref)
		}
	}
	// HEAD answers the headers.
	if head := do(e.h, http.MethodHead, archiveURL(p.ID, "v1")); head.Code != http.StatusOK || head.Header().Get("Content-Type") != "application/zip" {
		t.Errorf("HEAD: %d %v", head.Code, head.Header())
	}

	unzipTest(t, data)
}

// unzipTest runs unzip -t on the archive, when unzip is installed.
func unzipTest(t *testing.T, data []byte) {
	t.Helper()
	unzip, err := exec.LookPath("unzip")
	if err != nil {
		t.Log("unzip is not installed; the archive is checked with archive/zip only")
		return
	}
	path := filepath.Join(t.TempDir(), "archive.zip")
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(unzip, "-t", path).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "No errors detected") {
		t.Errorf("unzip -t: %v\n%s", err, out)
	}
}

// A version on the server only is read from the copy of the server's line,
// with no request to the server; one whose files no refresh has fetched
// is files_not_fetched. Without a connection, it is not found.
func TestVersionEnvironmentServerOnly(t *testing.T) {
	e := newEnvEnv(t)
	si := newStandIn(t, apigen.AuthTypeDummy)
	p := e.createProject(t, "linked")
	first, err := e.opts.Service.ResolveVersion(context.Background(), p.ID, "latest")
	if err != nil {
		t.Fatal(err)
	}
	if rec := postJSON(e.h, api.Prefix+"/server/connect", `{"url": "`+si.URL()+`", "username": "dev"}`); rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	var conn sdkserver.Connection
	if err := e.db.First(&conn).Error; err != nil {
		t.Fatal(err)
	}

	// The copy, as a refresh writes it: the version here, then a
	// teammate's version with its files, then one whose files no refresh
	// has fetched.
	manifest, lock := readFixture(t, "v7-pixi-0.86.0-two-envs")
	created := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	teammate := artifact.VersionID(artifact.VersionInputs{Base: &first.ID, Manifest: manifest, Lock: lock, Author: "bob", CreatedAt: created})
	later := strings.Repeat("e", 64)
	link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: p.ID, ServerURL: conn.URL, ServerProjectID: uuid.NewString(),
		ServerProjectName: "linked", Status: "ok", LatestVersionID: &later}
	rows := []sdkserver.ServerVersion{
		{LinkID: link.ID, ID: first.ID, ContentHash: first.ContentHash, Author: first.Author, CreatedAt: first.CreatedAt, PushedBy: "alice", PushedAt: created},
		{LinkID: link.ID, ID: teammate, BaseVersionID: &first.ID, ContentHash: "sha-x", Author: "bob", CreatedAt: created, PushedBy: "bob", PushedAt: created, Manifest: manifest, Lock: lock},
		{LinkID: link.ID, ID: later, BaseVersionID: &teammate, ContentHash: "sha-y", Author: "bob", CreatedAt: created.Add(time.Hour), PushedBy: "bob", PushedAt: created},
	}
	if err := e.db.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Create(&rows).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.db.Create(&sdkserver.ServerTag{LinkID: link.ID, Name: "theirs", VersionID: &teammate}).Error; err != nil {
		t.Fatal(err)
	}

	before := si.requests.Load()
	spec := decodeResponse[api.VersionSpec](t, do(e.h, http.MethodGet, specURL(p.ID, "theirs")), http.StatusOK)
	if spec.VersionID != teammate || spec.Name != "lock-fixture" {
		t.Errorf("spec %+v", spec)
	}
	pkgs := decodeResponse[api.VersionPackages](t, do(e.h, http.MethodGet, packagesURL(p.ID, teammate[:8])+"?platform=osx-arm64"), http.StatusOK)
	if pkgs.VersionID != teammate || len(pkgs.Packages) != 2 {
		t.Errorf("packages %+v", pkgs)
	}
	rec := do(e.h, http.MethodGet, archiveURL(p.ID, teammate))
	if rec.Code != http.StatusOK || zipFile(t, rec.Body.Bytes(), artifact.LockFile) != lock {
		t.Errorf("archive: %d", rec.Code)
	}
	if _, params, _ := mime.ParseMediaType(rec.Header().Get("Content-Disposition")); params["filename"] != "linked-"+teammate[:7]+".zip" {
		t.Errorf("archive name %q", params["filename"])
	}
	for _, route := range []func(uuid.UUID, string) string{specURL, packagesURL, archiveURL} {
		body := wantError(t, do(e.h, http.MethodGet, route(p.ID, later)), http.StatusConflict, api.CodeFilesNotFetched)
		if !strings.Contains(body.Message, "refresh the project") {
			t.Errorf("message %q", body.Message)
		}
	}
	// The version here is read from this machine.
	if spec := decodeResponse[api.VersionSpec](t, do(e.h, http.MethodGet, specURL(p.ID, "latest")), http.StatusOK); spec.VersionID != first.ID {
		t.Errorf("latest %s", spec.VersionID)
	}
	if n := si.requests.Load() - before; n != 0 {
		t.Errorf("the reads made %d requests to the server", n)
	}

	// Disconnected, the link is inactive.
	if rec := do(e.h, http.MethodDelete, api.Prefix+"/server"); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body)
	}
	wantError(t, do(e.h, http.MethodGet, specURL(p.ID, teammate)), http.StatusNotFound, api.CodeNotFound)
	decodeResponse[api.VersionSpec](t, do(e.h, http.MethodGet, specURL(p.ID, "latest")), http.StatusOK)
}

// largeLock returns a format 6 pixi.lock with n conda packages on each of
// two platforms, as large as a real lock of a big environment.
func largeLock(n int) string {
	var b strings.Builder
	b.WriteString("version: 6\nenvironments:\n  default:\n    channels:\n    - url: https://conda.anaconda.org/conda-forge/\n    packages:\n")
	for _, platform := range []string{"linux-64", "osx-arm64"} {
		fmt.Fprintf(&b, "      %s:\n", platform)
		for i := range n {
			fmt.Fprintf(&b, "      - conda: https://conda.anaconda.org/conda-forge/%s/pkg%06d-1.%d.0-h%07x_0.conda\n", platform, i, i%50, i)
		}
	}
	b.WriteString("packages:\n")
	for _, platform := range []string{"linux-64", "osx-arm64"} {
		for i := range n {
			fmt.Fprintf(&b, "- conda: https://conda.anaconda.org/conda-forge/%s/pkg%06d-1.%d.0-h%07x_0.conda\n", platform, i, i%50, i)
			fmt.Fprintf(&b, "  sha256: %064x\n  md5: %032x\n  depends:\n  - libzlib >=1.3.1,<2.0a0\n  - python >=3.12\n  license: BSD-3-Clause\n  purls: []\n  size: %d\n  timestamp: 1733000000000\n", i, i, 1000+i)
		}
	}
	return b.String()
}

// A lock of several MiB with tens of thousands of packages is answered in
// one response, in a time a user can wait for.
func TestVersionPackagesLargeLock(t *testing.T) {
	if testing.Short() {
		t.Skip("a large lock")
	}
	e := newEnvEnv(t)
	p := e.createProject(t, "large")
	manifest, _ := readFixture(t, "v7-pixi-0.82.1")
	const n = 10000
	lock := largeLock(n)
	e.recordFiles(t, p, manifest, lock)

	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	start := time.Now()
	rec := do(e.h, http.MethodGet, packagesURL(p.ID, "latest"))
	elapsed := time.Since(start)
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	got := decodeResponse[api.VersionPackages](t, rec, http.StatusOK)
	if len(got.Packages) != 2 || len(got.Packages[0].Packages) != n || len(got.Packages[1].Packages) != n {
		t.Fatalf("%d entries", len(got.Packages))
	}
	t.Logf("a %.1f MiB lock with %d packages: %v, a %.1f MiB response, %.0f MiB allocated",
		float64(len(lock))/(1<<20), 2*n, elapsed, float64(rec.Body.Len())/(1<<20), float64(after.TotalAlloc-before.TotalAlloc)/(1<<20))
	if elapsed > time.Minute {
		t.Errorf("the packages of a large lock took %v", elapsed)
	}
}
