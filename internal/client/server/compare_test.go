package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// compareURL is GET /projects/{id}/compare with base, to and the other
// query parameters as key, value pairs. An empty base or to is left out.
func compareURL(projectID uuid.UUID, base, to string, more ...string) string {
	q := url.Values{}
	if base != "" {
		q.Set("base", base)
	}
	if to != "" {
		q.Set("to", to)
	}
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	return api.Prefix + "/projects/" + projectID.String() + "/compare?" + q.Encode()
}

// decodeAny decodes JSON into maps and slices, for comparing two documents.
func decodeAny(t *testing.T, data []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(data, &v); err != nil {
		t.Fatalf("%s: %v", data, err)
	}
	return v
}

// wantComparisonOf fails the test unless the body of a compare response is
// artifact.Compare of the two sides, field for field: the API's types
// mirror the artifact's, and none is lost on the way.
func wantComparisonOf(t *testing.T, what string, body []byte, base, to artifact.Side) {
	t.Helper()
	c, err := artifact.Compare(base, to)
	if err != nil {
		t.Fatal(err)
	}
	want, err := json.Marshal(c)
	if err != nil {
		t.Fatal(err)
	}
	got := decodeAny(t, body).(map[string]any)
	delete(got, "base_version_id")
	delete(got, "to_version_id")
	if w := decodeAny(t, want); !reflect.DeepEqual(got, w) {
		t.Errorf("%s: the body is not artifact.Compare's comparison:\n got %v\nwant %v", what, got, w)
	}
}

// GET /projects/{id}/compare reports what one version has that another
// does not, for every way of naming either side, and the body is
// artifact.Compare's comparison with the full ID of each side.
func TestVersionCompare(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "compare")
	manifestA, lockA := readFixture(t, "v7-pixi-0.82.1")
	manifestB, lockB := readFixture(t, "v7-pixi-0.86.0-two-envs")
	a := e.recordFiles(t, p, manifestA, lockA, "a")
	b := e.recordFiles(t, p, manifestB, lockB, "b")
	sideA, sideB := artifact.Side{Manifest: manifestA, Lock: lockA}, artifact.Side{Manifest: manifestB, Lock: lockB}

	for _, base := range []string{"a", a.ID, a.ID[:6]} {
		for _, to := range []string{"latest", "b", b.ID, b.ID[:5]} {
			rec := do(e.h, http.MethodGet, compareURL(p.ID, base, to))
			got := decodeResponse[api.VersionComparison](t, rec, http.StatusOK)
			if got.BaseVersionID != a.ID || got.ToVersionID != b.ID {
				t.Fatalf("base %s, to %s: compared %s with %s", base, to, got.BaseVersionID, got.ToVersionID)
			}
			wantComparisonOf(t, base+" to "+to, rec.Body.Bytes(), sideA, sideB)
		}
	}

	// The other way round, by the references that name b for base.
	for _, base := range []string{"latest", "b", b.ID[:7]} {
		rec := do(e.h, http.MethodGet, compareURL(p.ID, base, a.ID[:4]))
		got := decodeResponse[api.VersionComparison](t, rec, http.StatusOK)
		if got.BaseVersionID != b.ID || got.ToVersionID != a.ID {
			t.Fatalf("base %s: compared %s with %s", base, got.BaseVersionID, got.ToVersionID)
		}
		wantComparisonOf(t, base+" to a", rec.Body.Bytes(), sideB, sideA)
	}

	got := decodeResponse[api.VersionComparison](t, do(e.h, http.MethodGet, compareURL(p.ID, "a", "b")), http.StatusOK)
	r := got.Requested
	if r.Counts.Added+r.Counts.Removed+r.Counts.Changed == 0 || !r.OtherChanges {
		t.Errorf("a to b: requested %+v, want changes and other_changes (b adds a feature)", r)
	}
	if got.Resolved.Problems.Base != nil || got.Resolved.Problems.To != nil || len(got.Resolved.Platforms) == 0 {
		t.Errorf("a to b: resolved %+v", got.Resolved)
	}

	// A version with itself: no change.
	rec := do(e.h, http.MethodGet, compareURL(p.ID, "b", "latest"))
	same := decodeResponse[api.VersionComparison](t, rec, http.StatusOK)
	if r := same.Requested; len(r.Added)+len(r.Removed)+len(r.Changed) != 0 || r.OtherChanges || r.Counts.Unchanged == 0 {
		t.Errorf("b with itself: requested %+v", r)
	}
	for _, pc := range same.Resolved.Platforms {
		if pc.Status != api.PlatformBoth || pc.Counts.Added+pc.Counts.Removed+pc.Counts.Changed != 0 || pc.DownloadSizeChange != 0 {
			t.Errorf("b with itself: %+v", pc)
		}
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	wantNonNullLists(t, "requested", raw["requested"], "added", "removed", "changed", "channels_added", "channels_removed", "platforms_added", "platforms_removed")
	wantNonNullLists(t, "resolved", raw["resolved"], "platforms")
}

// platform keeps one platform of the resolved part. A platform that one
// side's lock does not hold is reported as added or removed, and one that
// neither holds leaves no entry: neither is a refusal.
func TestVersionComparePlatform(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "platforms")
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	e.recordFiles(t, p, manifest, lock, "mac")
	// The same lock with osx-arm64 replaced by win-64.
	e.recordFiles(t, p, manifest, strings.ReplaceAll(lock, "osx-arm64", "win-64"), "win")

	all := decodeResponse[api.VersionComparison](t, do(e.h, http.MethodGet, compareURL(p.ID, "mac", "win")), http.StatusOK)
	status := map[string]string{}
	for _, pc := range all.Resolved.Platforms {
		status[pc.Platform] = pc.Status
	}
	if want := map[string]string{"linux-64": "both", "osx-arm64": "removed", "win-64": "added"}; !reflect.DeepEqual(status, want) {
		t.Fatalf("platforms %v, want %v", status, want)
	}

	for _, tt := range []struct {
		platform, status string
	}{
		{"linux-64", api.PlatformBoth},
		{"osx-arm64", api.PlatformRemoved},
		{"win-64", api.PlatformAdded},
	} {
		rec := do(e.h, http.MethodGet, compareURL(p.ID, "mac", "win", "platform", tt.platform))
		got := decodeResponse[api.VersionComparison](t, rec, http.StatusOK)
		if len(got.Resolved.Platforms) != 1 {
			t.Fatalf("%s: %+v", tt.platform, got.Resolved.Platforms)
		}
		pc := got.Resolved.Platforms[0]
		if pc.Platform != tt.platform || pc.Status != tt.status {
			t.Errorf("%s: %s %s", tt.platform, pc.Platform, pc.Status)
		}
		if tt.status != api.PlatformBoth {
			if len(pc.Added)+len(pc.Removed)+len(pc.Changed) != 0 || pc.Counts != (api.ChangeCounts{}) {
				t.Errorf("%s, only on one side, has packages: %+v", tt.platform, pc)
			}
			var raw struct {
				Resolved struct {
					Platforms []json.RawMessage `json:"platforms"`
				} `json:"resolved"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
				t.Fatal(err)
			}
			wantNonNullLists(t, tt.platform, raw.Resolved.Platforms[0], "added", "removed", "changed")
		}
		// The requested part is the same with and without platform.
		if !reflect.DeepEqual(got.Requested, all.Requested) {
			t.Errorf("%s: the requested part changed", tt.platform)
		}
	}

	// A platform neither lock holds: no entry, and a list, not null.
	rec := do(e.h, http.MethodGet, compareURL(p.ID, "mac", "win", "platform", "freebsd-64"))
	if got := decodeResponse[api.VersionComparison](t, rec, http.StatusOK); len(got.Resolved.Platforms) != 0 {
		t.Errorf("freebsd-64: %+v", got.Resolved.Platforms)
	}
	var raw map[string]json.RawMessage
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	wantNonNullLists(t, "freebsd-64", raw["resolved"], "platforms")
	// An empty platform is no filter.
	if got := decodeResponse[api.VersionComparison](t, do(e.h, http.MethodGet, compareURL(p.ID, "mac", "win", "platform", "")), http.StatusOK); len(got.Resolved.Platforms) != 3 {
		t.Errorf("empty platform: %d entries", len(got.Resolved.Platforms))
	}
}

// A pixi.lock that is missing, cannot be read or is in a format nebi does
// not read is not a refusal: the side and the reason are in the body, and
// the requested part is still compared.
func TestVersionCompareUnreadableLock(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "locks")
	// The fake pixi's placeholder lock of the first version has no
	// environments.
	first := *e.listedProjectLatest(t, p.ID)
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	e.recordFiles(t, p, manifest, lock, "good")
	e.recordFiles(t, p, manifest, strings.Replace(lock, "version: 7", "version: 5", 1), "old")
	none := e.recordFiles(t, p, manifest+"\n[tasks]\nhello = \"echo hi\"\n", lock, "none")
	if err := e.db.Model(&local.ProjectVersion{}).Where("id = ?", none.ID).Update("lock", "").Error; err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		base, to          string
		baseCode, toCode  string
		requestedChanges  bool
		otherChangesValue bool
	}{
		// The first version's pixi.toml also has another workspace name.
		{first, "good", api.LockInvalid, "", true, true},
		{"good", "old", "", api.LockUnsupportedVersion, false, false},
		{"good", "none", "", api.LockMissing, false, true},
		{"old", first, api.LockUnsupportedVersion, api.LockInvalid, true, true},
	} {
		what := tt.base + " to " + tt.to
		got := decodeResponse[api.VersionComparison](t, do(e.h, http.MethodGet, compareURL(p.ID, tt.base, tt.to)), http.StatusOK)
		problems := got.Resolved.Problems
		for _, side := range []struct {
			name, code string
			problem    *api.LockProblem
		}{{"base", tt.baseCode, problems.Base}, {"to", tt.toCode, problems.To}} {
			switch {
			case side.code == "" && side.problem != nil:
				t.Errorf("%s: %s has a problem %+v", what, side.name, side.problem)
			case side.code != "" && (side.problem == nil || side.problem.Code != side.code || side.problem.Message == ""):
				t.Errorf("%s: %s problem %+v, want %s", what, side.name, side.problem, side.code)
			}
		}
		if len(got.Resolved.Platforms) != 0 {
			t.Errorf("%s: platforms compared with an unreadable lock: %+v", what, got.Resolved.Platforms)
		}
		r := got.Requested
		if changed := len(r.Added)+len(r.Removed)+len(r.Changed) > 0; changed != tt.requestedChanges || r.OtherChanges != tt.otherChangesValue {
			t.Errorf("%s: requested %+v", what, r)
		}
	}

	got := decodeResponse[api.VersionComparison](t, do(e.h, http.MethodGet, compareURL(p.ID, "good", "old")), http.StatusOK)
	if pr := got.Resolved.Problems.To; pr.LockVersion != 5 || fmt.Sprint(pr.SupportedLockVersions) != "[6 7]" ||
		!strings.Contains(pr.Message, "unsupported pixi.lock version 5") {
		t.Errorf("unsupported lock: %+v", pr)
	}
}

// Every refusal of the comparison, with its status and code.
func TestVersionCompareErrors(t *testing.T) {
	e := newEnvEnv(t)
	p := e.createProject(t, "refusals")
	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	e.recordFiles(t, p, manifest, lock, "good")
	bad := e.recordFiles(t, p, manifest+"\n# bad\n", lock, "bad")
	big := manifest + "# " + strings.Repeat("x", artifact.MaxManifestSize) + "\n"
	if err := e.db.Model(&local.ProjectVersion{}).Where("id = ?", bad.ID).Update("manifest", big).Error; err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		what   string
		path   string
		status int
		code   string
	}{
		{"unknown project", compareURL(uuid.New(), "good", "good"), http.StatusNotFound, api.CodeNotFound},
		{"project not a UUID", strings.Replace(compareURL(p.ID, "good", "good"), p.ID.String(), "not-a-uuid", 1), http.StatusNotFound, api.CodeNotFound},
		{"unknown base", compareURL(p.ID, "nosuch", "good"), http.StatusNotFound, api.CodeNotFound},
		{"unknown to", compareURL(p.ID, "good", "nosuch"), http.StatusNotFound, api.CodeNotFound},
		{"unknown prefix", compareURL(p.ID, "good", "0000000"), http.StatusNotFound, api.CodeNotFound},
		{"short base", compareURL(p.ID, "abc", "good"), http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"short to", compareURL(p.ID, "good", "abc"), http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"no base", compareURL(p.ID, "", "good"), http.StatusUnprocessableEntity, api.CodeInvalidParameter},
		{"no to", compareURL(p.ID, "good", ""), http.StatusUnprocessableEntity, api.CodeInvalidParameter},
		{"empty base", compareURL(p.ID, "", "good", "base", ""), http.StatusUnprocessableEntity, api.CodeInvalidParameter},
		{"neither", compareURL(p.ID, "", ""), http.StatusUnprocessableEntity, api.CodeInvalidParameter},
		{"bad base pixi.toml", compareURL(p.ID, "bad", "good"), http.StatusUnprocessableEntity, api.CodeInvalidManifest},
		{"bad to pixi.toml", compareURL(p.ID, "good", "bad"), http.StatusUnprocessableEntity, api.CodeInvalidManifest},
	} {
		t.Run(tt.what, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodGet, tt.path), tt.status, tt.code)
		})
	}

	body := wantError(t, do(e.h, http.MethodGet, compareURL(p.ID, "good", "")), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
	if body.Details["parameter"] != "to" {
		t.Errorf("details %v", body.Details)
	}
	body = wantError(t, do(e.h, http.MethodGet, compareURL(p.ID, "good", "bad")), http.StatusUnprocessableEntity, api.CodeInvalidManifest)
	if !strings.Contains(body.Message, "to: invalid pixi.toml") || !strings.Contains(body.Message, local.ShortID(bad.ID)) {
		t.Errorf("message %q", body.Message)
	}
	if rec := do(e.h, http.MethodPost, compareURL(p.ID, "good", "good")); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
}

// A version on the server only can be either side: its files are read
// from the copy of the server's line, with no request to the server. One
// whose files no refresh has fetched is files_not_fetched, and a prefix of
// a version here and of one on the server only is ambiguous.
func TestVersionCompareServerOnly(t *testing.T) {
	e := newEnvEnv(t)
	si := newStandIn(t, apigen.AuthTypeDummy)
	p := e.createProject(t, "linked")
	first, err := e.opts.Service.ResolveVersion(context.Background(), p.ID, "latest")
	if err != nil {
		t.Fatal(err)
	}
	manifestA, lockA := readFixture(t, "v7-pixi-0.82.1")
	a := e.recordFiles(t, p, manifestA, lockA, "mine")
	if rec := postJSON(e.h, api.Prefix+"/server/connect", `{"url": "`+si.URL()+`", "username": "dev"}`); rec.Code != http.StatusOK {
		t.Fatalf("connect: %d %s", rec.Code, rec.Body)
	}
	var conn sdkserver.Connection
	if err := e.db.First(&conn).Error; err != nil {
		t.Fatal(err)
	}

	// The copy, as a refresh writes it: the first version, a teammate's
	// version with its files, and one whose files no refresh has fetched,
	// whose ID starts as the version here does.
	manifest, lock := readFixture(t, "v7-pixi-0.86.0-two-envs")
	created := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)
	teammate := artifact.VersionID(artifact.VersionInputs{Base: &first.ID, Manifest: manifest, Lock: lock, Author: "bob", CreatedAt: created})
	later := a.ID[:8] + strings.Repeat("e", 56)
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
	sideA, sideT := artifact.Side{Manifest: manifestA, Lock: lockA}, artifact.Side{Manifest: manifest, Lock: lock}
	for _, ref := range []string{"theirs", teammate, teammate[:6]} {
		rec := do(e.h, http.MethodGet, compareURL(p.ID, "mine", ref))
		got := decodeResponse[api.VersionComparison](t, rec, http.StatusOK)
		if got.BaseVersionID != a.ID || got.ToVersionID != teammate {
			t.Errorf("to %s: compared %s with %s", ref, got.BaseVersionID, got.ToVersionID)
		}
		wantComparisonOf(t, "mine to "+ref, rec.Body.Bytes(), sideA, sideT)

		rec = do(e.h, http.MethodGet, compareURL(p.ID, ref, "latest"))
		got = decodeResponse[api.VersionComparison](t, rec, http.StatusOK)
		if got.BaseVersionID != teammate || got.ToVersionID != a.ID {
			t.Errorf("base %s: compared %s with %s", ref, got.BaseVersionID, got.ToVersionID)
		}
		wantComparisonOf(t, ref+" to latest", rec.Body.Bytes(), sideT, sideA)
	}
	// Both sides on the server only.
	if got := decodeResponse[api.VersionComparison](t, do(e.h, http.MethodGet, compareURL(p.ID, "theirs", teammate)), http.StatusOK); got.BaseVersionID != teammate || got.ToVersionID != teammate {
		t.Errorf("theirs with itself: %s, %s", got.BaseVersionID, got.ToVersionID)
	}

	for _, path := range []string{compareURL(p.ID, later, "mine"), compareURL(p.ID, "mine", later), compareURL(p.ID, "theirs", later[:12])} {
		body := wantError(t, do(e.h, http.MethodGet, path), http.StatusConflict, api.CodeFilesNotFetched)
		if !strings.Contains(body.Message, "refresh the project") {
			t.Errorf("message %q", body.Message)
		}
	}
	for _, path := range []string{compareURL(p.ID, a.ID[:8], "theirs"), compareURL(p.ID, "theirs", a.ID[:8])} {
		wantError(t, do(e.h, http.MethodGet, path), http.StatusConflict, api.CodeAmbiguousVersion)
	}
	if n := si.requests.Load() - before; n != 0 {
		t.Errorf("the comparisons made %d requests to the server", n)
	}

	// Disconnected, the link is inactive: the version on the server only
	// is not found.
	if rec := do(e.h, http.MethodDelete, api.Prefix+"/server"); rec.Code != http.StatusNoContent && rec.Code != http.StatusOK {
		t.Fatalf("disconnect: %d %s", rec.Code, rec.Body)
	}
	wantError(t, do(e.h, http.MethodGet, compareURL(p.ID, "mine", teammate)), http.StatusNotFound, api.CodeNotFound)
}

// The API's codes and statuses of a lock problem and a platform are
// artifact's: a value added there without one here fails.
func TestCompareCodesAreArtifacts(t *testing.T) {
	for got, want := range map[string]string{
		api.LockMissing: artifact.LockMissing, api.LockInvalid: artifact.LockInvalid, api.LockUnsupportedVersion: artifact.LockUnsupportedVersion,
		api.PlatformBoth: string(artifact.PlatformBoth), api.PlatformAdded: string(artifact.PlatformAdded), api.PlatformRemoved: string(artifact.PlatformRemoved),
	} {
		if got != want {
			t.Errorf("api %q, artifact %q", got, want)
		}
	}
}
