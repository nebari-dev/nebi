package api_test

import (
	"fmt"
	"net/http"
	"net/url"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// setPublication sends PUT /publications.
func (f *lineServer) setPublication(t *testing.T, token string, body any) result {
	t.Helper()
	return postJSON(t, f.srv, token, http.MethodPut, f.path("/publications"), body)
}

// deletePublication sends DELETE /publications with the query.
func (f *lineServer) deletePublication(t *testing.T, token string, q url.Values) result {
	t.Helper()
	return call(t, f.srv, http.MethodDelete, f.path("/publications?"+q.Encode()), token)
}

func refQuery(host, repo, tag string) url.Values {
	return url.Values{"host": {host}, "repository": {repo}, "tag": {tag}}
}

// TestSetPublicationEndpoint checks PUT /publications: set, a write that
// changes nothing, a move to another version and a new digest, with the
// answer and the audit entries, and the refusals.
func TestSetPublicationEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		a, b := f.line[0].ID, f.line[1].ID
		req := apigen.SetPublicationRequest{VersionID: a, Host: "ghcr.io", Repository: "org/demo", Tag: "v1", Digest: "sha256:1"}

		f.tick()
		var p apigen.Publication
		decode(t, "set", f.setPublication(t, f.editor, req), &p)
		if p.VersionID != a || p.Host != "ghcr.io" || p.Repository != "org/demo" || p.Tag != "v1" || p.Digest != "sha256:1" ||
			p.ReportedBy != f.ref("ed") || !p.ReportedAt.Equal(f.srv.Clock.Now()) {
			t.Errorf("set: %+v", p)
		}
		checkEntry := func(what, action string, oldVersion, newVersion, oldDigest, newDigest any) {
			t.Helper()
			e, dt := f.lastEntry(t)
			if e.Action != action || e.TargetID != f.project.ID || dt["host"] != "ghcr.io" || dt["repository"] != "org/demo" || dt["tag"] != "v1" {
				t.Errorf("%s: entry %s %v", what, e.Action, dt)
				return
			}
			if ov, nv := change(t, dt, "version_id"); ov != oldVersion || nv != newVersion {
				t.Errorf("%s: version %v -> %v", what, ov, nv)
			}
			if od, nd := change(t, dt, "digest"); od != oldDigest || nd != newDigest {
				t.Errorf("%s: digest %v -> %v", what, od, nd)
			}
		}
		checkEntry("set", "publication.set", nil, a, nil, "sha256:1")
		setAt := p.ReportedAt

		// The same record again: accepted, and nothing written.
		before := len(f.entries(t))
		f.tick()
		decode(t, "the same", f.setPublication(t, f.groupEditor, req), &p)
		if p.ReportedBy != f.ref("ed") || !p.ReportedAt.Equal(setAt) {
			t.Errorf("the same: %+v", p)
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("a write that changes nothing wrote %d entries", n-before)
		}

		// Moved to another version, with no comparison.
		f.tick()
		req.VersionID = b
		req.Digest = "sha256:2"
		decode(t, "move", f.setPublication(t, f.admin, req), &p)
		if p.VersionID != b || p.Digest != "sha256:2" || p.ReportedBy != f.ref("root") {
			t.Errorf("move: %+v", p)
		}
		checkEntry("move", "publication.set", a, b, "sha256:1", "sha256:2")

		// A new digest on the same version.
		f.tick()
		req.Digest = "sha256:3"
		decode(t, "new digest", f.setPublication(t, f.editor, req), &p)
		checkEntry("new digest", "publication.set", b, b, "sha256:2", "sha256:3")
		if n := countRowsOf(t, f.srv, &core.ProjectPublication{}); n != 1 {
			t.Errorf("%d records for one reference", n)
		}

		before = len(f.entries(t))
		notInLine := coretest.VersionOn(nil, 66).ID
		good := apigen.SetPublicationRequest{VersionID: a, Host: "h", Repository: "r", Tag: "t", Digest: "d"}
		with := func(mut func(*apigen.SetPublicationRequest)) apigen.SetPublicationRequest {
			r := good
			mut(&r)
			return r
		}
		for _, c := range []struct {
			name, token string
			body        any
			status      int
			code        apigen.ErrorCode
			details     map[string]any
		}{
			{"no token", "", good, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, map[string]any{}},
			{"a viewer", f.viewer, good, http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"a stranger", f.stranger, good, http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"a version not in the line", f.editor, with(func(r *apigen.SetPublicationRequest) { r.VersionID = notInLine }), http.StatusNotFound, apigen.ErrorCodeNotFound, map[string]any{"version_id": notInLine}},
			{"no version", f.editor, with(func(r *apigen.SetPublicationRequest) { r.VersionID = "" }), http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "version_id"}},
			{"no host", f.editor, with(func(r *apigen.SetPublicationRequest) { r.Host = "" }), http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "host"}},
			{"no repository", f.editor, with(func(r *apigen.SetPublicationRequest) { r.Repository = "" }), http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "repository"}},
			{"no tag", f.editor, with(func(r *apigen.SetPublicationRequest) { r.Tag = "" }), http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "tag"}},
			{"no digest", f.editor, with(func(r *apigen.SetPublicationRequest) { r.Digest = "" }), http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "digest"}},
			{"not an object", f.editor, []int{1}, http.StatusBadRequest, apigen.ErrorCodeInvalidBody, nil},
		} {
			e := wantError(t, c.name, f.setPublication(t, c.token, c.body), c.status, c.code)
			if c.details != nil && fmt.Sprint(e.Details) != fmt.Sprint(c.details) {
				t.Errorf("%s: details %v, want %v", c.name, e.Details, c.details)
			}
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("refusals wrote %d entries", n-before)
		}
	})
}

// TestDeletePublicationEndpoint checks DELETE /publications: a removal
// with its entry, the removal of a record that is not there, and the
// refusals.
func TestDeletePublicationEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		decode(t, "set", f.setPublication(t, f.owner, apigen.SetPublicationRequest{VersionID: f.line[1].ID, Host: "ghcr.io", Repository: "org/demo", Tag: "v1", Digest: "sha256:1"}), &apigen.Publication{})
		for _, c := range []struct {
			name, token string
			q           url.Values
			status      int
			code        apigen.ErrorCode
			details     map[string]any
		}{
			{"no token", "", refQuery("ghcr.io", "org/demo", "v1"), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, map[string]any{}},
			{"a viewer", f.viewer, refQuery("ghcr.io", "org/demo", "v1"), http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"a stranger", f.stranger, refQuery("ghcr.io", "org/demo", "v1"), http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"no host", f.editor, url.Values{"repository": {"r"}, "tag": {"t"}}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "host", "value": ""}},
			{"an empty host", f.editor, refQuery("", "r", "t"), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "host", "value": ""}},
			{"an empty tag", f.editor, refQuery("h", "r", ""), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "tag", "value": ""}},
		} {
			e := wantError(t, c.name, f.deletePublication(t, c.token, c.q), c.status, c.code)
			if fmt.Sprint(e.Details) != fmt.Sprint(c.details) {
				t.Errorf("%s: details %v, want %v", c.name, e.Details, c.details)
			}
		}

		f.tick()
		if r := f.deletePublication(t, f.editor, refQuery("ghcr.io", "org/demo", "v1")); r.status != http.StatusNoContent || len(r.body) != 0 {
			t.Fatalf("delete: %d %s", r.status, r.body)
		}
		e, dt := f.lastEntry(t)
		if e.Action != "publication.remove" || e.ActorID != f.users["ed"].ID || dt["host"] != "ghcr.io" || dt["repository"] != "org/demo" ||
			dt["tag"] != "v1" || dt["version_id"] != f.line[1].ID || dt["digest"] != "sha256:1" {
			t.Errorf("entry %s %v", e.Action, dt)
		}
		before := len(f.entries(t))
		if r := f.deletePublication(t, f.admin, refQuery("ghcr.io", "org/demo", "v1")); r.status != http.StatusNoContent {
			t.Errorf("delete of no record: %d %s", r.status, r.body)
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("a delete of no record wrote %d entries", n-before)
		}
		if n := countRowsOf(t, f.srv, &core.ProjectPublication{}); n != 0 {
			t.Errorf("%d records are left", n)
		}
	})
}

// TestPublicationsInAPush checks that the records a push carries are
// stored with the version and read back by everyone who can view the
// project, in reference order, page by page.
func TestPublicationsInAPush(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		v := f.next(1)
		refs := [][3]string{{"quay.io", "a", "x"}, {"ghcr.io", "org/demo", "v2"}, {"ghcr.io", "org/demo", "v1"}, {"ghcr.io", "Org/demo", "v1"}}
		for _, r := range refs {
			v.Publications = append(v.Publications, core.ReportedPublication{PublicationRef: core.PublicationRef{Host: r[0], Repository: r[1], Tag: r[2]}, Digest: "sha256:" + r[2]})
		}
		f.tick()
		f.push(t, f.editor, v)
		var sets int
		for _, e := range f.entries(t) {
			if e.Action == "publication.set" {
				sets++
			}
		}
		if sets != len(refs) {
			t.Errorf("%d publication.set entries, want %d", sets, len(refs))
		}
		want := []string{"ghcr.io Org/demo v1", "ghcr.io org/demo v1", "ghcr.io org/demo v2", "quay.io a x"}
		for _, token := range []string{f.viewer, f.admin} {
			var got []string
			cursor := ""
			for range 10 {
				path := f.path("/publications?limit=3")
				if cursor != "" {
					path += "&cursor=" + url.QueryEscape(cursor)
				}
				var page apigen.PublicationList
				decode(t, "list", call(t, f.srv, http.MethodGet, path, token), &page)
				for _, p := range page.Publications {
					got = append(got, p.Host+" "+p.Repository+" "+p.Tag)
					if p.VersionID != v.ID || p.ReportedBy != f.ref("ed") || p.Digest != "sha256:"+p.Tag {
						t.Errorf("record %+v", p)
					}
				}
				if cursor = page.NextCursor; cursor == "" {
					break
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(want) {
				t.Errorf("records %v, want %v", got, want)
			}
		}
		checkReadRefusals(t, f, "/publications")
	})
}
