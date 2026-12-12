package api_test

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// rawPush is the JSON body of a push of v with created_at as it is
// written: encoding/json cannot write a time outside the years 0000 to
// 9999, and a client can still send one with an offset. An empty
// createdAt leaves the field out.
func rawPush(t *testing.T, v core.PushedVersion, createdAt string) map[string]any {
	t.Helper()
	b, err := json.Marshal(pushRequest(core.PushedVersion{
		ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
		Description: v.Description, CreatedAt: time.Unix(0, 0), Manifest: v.Manifest, Lock: v.Lock,
		Publications: v.Publications,
	}))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	delete(m, "created_at")
	if createdAt != "" {
		m["created_at"] = createdAt
	}
	return m
}

// TestCreationTimeOutOfRangeEndpoint checks that a push and a first push
// with a creation time the server cannot give back are a 400 invalid_body
// for created_at, with an ID that matches, and that the project and the
// project list still answer to everyone afterwards.
func TestCreationTimeOutOfRangeEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		parse := func(s string) time.Time {
			at, err := time.Parse(time.RFC3339, s)
			if err != nil {
				t.Fatal(err)
			}
			return at
		}
		for _, c := range []struct{ name, createdAt string }{
			{"year -1 in UTC", "0000-01-01T00:00:00+01:00"},
			{"year 10000 in UTC", "9999-12-31T23:30:00-01:00"},
			{"no creation time", ""},
		} {
			at := time.Time{}
			if c.createdAt != "" {
				at = parse(c.createdAt)
			}
			v := coretest.NewVersion(coretest.Ptr(f.latest()), coretest.Manifest("demo", 3), coretest.Lock(3), "ada", at)
			e := wantError(t, "push, "+c.name, postJSON(t, f.srv, f.editor, http.MethodPost, f.path("/versions"), rawPush(t, v, c.createdAt)),
				http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
			if e.Details["field"] != "created_at" {
				t.Errorf("push, %s: details %v", c.name, e.Details)
			}
			first := coretest.NewVersion(nil, coretest.Manifest("other", 3), coretest.Lock(3), "ada", at)
			e = wantError(t, "first push, "+c.name, postJSON(t, f.srv, f.editor, http.MethodPost, "/projects",
				map[string]any{"name": "other", "version": rawPush(t, first, c.createdAt)}),
				http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
			if e.Details["field"] != "version.created_at" {
				t.Errorf("first push, %s: details %v", c.name, e.Details)
			}
		}
		for _, token := range []string{f.viewer, f.admin} {
			for _, path := range []string{f.path("/versions"), f.path(""), "/projects"} {
				if r := call(t, f.srv, http.MethodGet, path, token); r.status != http.StatusOK {
					t.Errorf("GET %s: %d %s", path, r.status, r.body)
				}
			}
		}
	})
}

// TestUnwritableNotLatestDetails checks that a refusal whose details
// cannot be written is a 500, and never the refusal with empty details. A
// version stored before the range check, year -1 in UTC, is in the
// versions a refused push is missing.
func TestUnwritableNotLatestDetails(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		coretest.AddVersions(t, f.srv.DB, f.coreProject(t), f.users["ada"], 1, func(int) time.Time {
			return time.Date(-1, time.December, 31, 23, 0, 0, 0, time.UTC)
		})
		v := coretest.VersionOn(coretest.Ptr(f.line[0].ID), 9)
		wantError(t, "a refused push", postJSON(t, f.srv, f.owner, http.MethodPost, f.path("/versions"), pushRequest(v)),
			http.StatusInternalServerError, apigen.ErrorCodeInternalError)
	})
}

// TestLargeOrNestedManifestEndpoint pushes, as a first push and as a push,
// a pixi.toml over 256 KiB and one with nested arrays, and checks that the
// server answers each without a crash or a 500: it accepts the version or
// refuses it as invalid_version.
func TestLargeOrNestedManifestEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		manifests := map[string]func(name string) string{
			"a pixi.toml over 256 KiB": func(name string) string {
				return coretest.Manifest(name, 1) + "# " + strings.Repeat("x", 300<<10) + "\n"
			},
			// Kept small: deep nesting can exhaust the parser's stack until
			// ParseManifest bounds it.
			"a pixi.toml with nested arrays": func(name string) string {
				return coretest.Manifest(name, 1) + "\n[tool.nested]\nx = " + strings.Repeat("[", 32) + strings.Repeat("]", 32) + "\n"
			},
		}
		i := 0
		for what, manifest := range manifests {
			i++
			name := fmt.Sprintf("large-%d", i)
			first := coretest.NewVersion(nil, manifest(name), coretest.Lock(1), "ada", coretest.VersionTime(1))
			next := coretest.NewVersion(coretest.Ptr(f.line[len(f.line)-1].ID), manifest("demo"), coretest.Lock(2), "ada", coretest.VersionTime(2))
			for push, r := range map[string]result{
				"first push": postJSON(t, f.srv, f.editor, http.MethodPost, "/projects", apigen.CreateProjectRequest{Name: name, Version: pushRequest(first)}),
				"push":       postJSON(t, f.srv, f.editor, http.MethodPost, f.path("/versions"), pushRequest(next)),
			} {
				// TODO(733): once ParseManifest caps a pixi.toml at 256 KiB
				// and bounds its nesting, both must be 422 invalid_version
				// only; deepen the nesting past the bound then.
				if r.status == http.StatusCreated {
					continue
				}
				wantError(t, push+" with "+what, r, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion)
			}
			if r := call(t, f.srv, http.MethodGet, "/health", ""); r.status != http.StatusOK {
				t.Fatalf("after %s: GET /health is %d", what, r.status)
			}
			// The next push is based on the latest version.
			f.line = append(f.line, f.version(t, *f.coreProject(t).LatestVersionID))
		}
	})
}
