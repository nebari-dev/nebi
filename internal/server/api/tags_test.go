package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sync"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// setTag sends PUT /tags/{name}.
func (f *lineServer) setTag(t *testing.T, token, name string, body apigen.SetTagRequest) result {
	t.Helper()
	return postJSON(t, f.srv, token, http.MethodPut, f.path("/tags/"+name), body)
}

// deleteTag sends DELETE /tags/{name} with the query.
func (f *lineServer) deleteTag(t *testing.T, token, name string, q url.Values) result {
	t.Helper()
	path := f.path("/tags/" + name)
	if len(q) > 0 {
		path += "?" + q.Encode()
	}
	return call(t, f.srv, http.MethodDelete, path, token)
}

// lastEntry returns the newest audit entry and its details.
func (f *lineServer) lastEntry(t *testing.T) (core.AuditEntry, map[string]any) {
	t.Helper()
	es := f.entries(t)
	e := es[len(es)-1]
	return e, detailsOfEntry(t, e)
}

// TestSetTagEndpoint checks the compare and set of PUT /tags/{tag}: set,
// move, conflict, overwrite and a write that changes nothing, with the
// answer, the details of a conflict and the audit entries.
func TestSetTagEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 3)
		a, b, c := f.line[0].ID, f.line[1].ID, f.line[2].ID

		// Set: the tag was on no version.
		f.tick()
		var w apigen.TagWriteResult
		decode(t, "set", f.setTag(t, f.editor, "stable", apigen.SetTagRequest{VersionID: a}), &w)
		if !w.Changed || w.PreviousVersionID != nil || w.Name != "stable" || w.VersionID != a || w.UpdatedBy != f.ref("ed") || !w.UpdatedAt.Equal(f.srv.Clock.Now()) {
			t.Errorf("set: %+v", w)
		}
		if e, dt := f.lastEntry(t); e.Action != "tag.set" || e.ActorID != f.users["ed"].ID || e.TargetID != f.project.ID || dt["tag"] != "stable" || dt["version_id"] != a {
			t.Errorf("set: entry %s %v", e.Action, dt)
		}
		setAt := w.UpdatedAt

		// A write that changes nothing is accepted whatever it expects,
		// and writes nothing.
		before := len(f.entries(t))
		f.tick()
		for _, expected := range []*string{nil, &a, &c} {
			decode(t, "the same", f.setTag(t, f.groupEditor, "stable", apigen.SetTagRequest{VersionID: a, ExpectedVersionID: expected}), &w)
			if w.Changed || w.PreviousVersionID == nil || *w.PreviousVersionID != a || w.UpdatedBy != f.ref("ed") || !w.UpdatedAt.Equal(setAt) {
				t.Errorf("the same: %+v", w)
			}
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("writes that change nothing wrote %d entries", n-before)
		}

		// Conflicts: the tag is not where the request expects.
		for _, expected := range []*string{nil, &c, &b} {
			r := f.setTag(t, f.editor, "stable", apigen.SetTagRequest{VersionID: b, ExpectedVersionID: expected})
			e := wantError(t, "a conflict", r, http.StatusConflict, apigen.ErrorCodeTagConflict)
			var dt apigen.TagConflictDetails
			detailsAs(t, "tag_conflict", e, &dt)
			if dt.Tag == nil || dt.Tag.Name != "stable" || dt.Tag.VersionID != a || dt.Tag.UpdatedBy != f.ref("ed") || !dt.Tag.UpdatedAt.Equal(setAt) {
				t.Errorf("a conflict: details %+v", dt.Tag)
			}
		}
		// A tag the server does not have, where the request expects one.
		e := wantError(t, "a conflict on no tag", f.setTag(t, f.editor, "beta", apigen.SetTagRequest{VersionID: b, ExpectedVersionID: &a}),
			http.StatusConflict, apigen.ErrorCodeTagConflict)
		if len(e.Details) != 0 {
			t.Errorf("a conflict on no tag: details %v", e.Details)
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("conflicts wrote %d entries", n-before)
		}

		// Move, where it is expected.
		f.tick()
		decode(t, "move", f.setTag(t, f.editor, "stable", apigen.SetTagRequest{VersionID: b, ExpectedVersionID: &a}), &w)
		if !w.Changed || w.PreviousVersionID == nil || *w.PreviousVersionID != a || w.VersionID != b {
			t.Errorf("move: %+v", w)
		}
		if e, dt := f.lastEntry(t); e.Action != "tag.move" || dt["tag"] != "stable" {
			t.Errorf("move: entry %s %v", e.Action, dt)
		} else if o, n := change(t, dt, "version_id"); o != a || n != b {
			t.Errorf("move: entry %v", dt)
		}

		// Overwrite skips the comparison.
		f.tick()
		decode(t, "overwrite", f.setTag(t, f.admin, "stable", apigen.SetTagRequest{VersionID: c, ExpectedVersionID: &a, Overwrite: true}), &w)
		if !w.Changed || *w.PreviousVersionID != b || w.VersionID != c || w.UpdatedBy != f.ref("root") {
			t.Errorf("overwrite: %+v", w)
		}
		if e, dt := f.lastEntry(t); e.Action != "tag.move" || e.ActorID != f.users["root"].ID {
			t.Errorf("overwrite: entry %s %v", e.Action, dt)
		}

		// Refusals.
		before = len(f.entries(t))
		notInLine := coretest.VersionOn(nil, 77).ID
		for _, rc := range []struct {
			name, token, tag string
			body             any
			status           int
			code             apigen.ErrorCode
			details          map[string]any
		}{
			{"no token", "", "x", apigen.SetTagRequest{VersionID: a}, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, map[string]any{}},
			{"a viewer", f.viewer, "x", apigen.SetTagRequest{VersionID: a}, http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"a stranger", f.stranger, "x", apigen.SetTagRequest{VersionID: a}, http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"a version not in the line", f.editor, "x", apigen.SetTagRequest{VersionID: notInLine}, http.StatusNotFound, apigen.ErrorCodeNotFound, map[string]any{"version_id": notInLine}},
			{"no version", f.editor, "x", map[string]any{}, http.StatusBadRequest, apigen.ErrorCodeInvalidBody, map[string]any{"field": "version_id"}},
			{"latest", f.editor, "latest", apigen.SetTagRequest{VersionID: a}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "tag", "value": "latest"}},
			{"sha-", f.editor, "sha-1", apigen.SetTagRequest{VersionID: a}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "tag", "value": "sha-1"}},
			{"not JSON", f.editor, "x", "{", http.StatusBadRequest, apigen.ErrorCodeInvalidBody, nil},
		} {
			var r result
			if s, ok := rc.body.(string); ok {
				r = sendJSON(t, f.srv, rc.token, http.MethodPut, f.path("/tags/"+rc.tag), bytes.NewReader([]byte(s)))
			} else {
				r = postJSON(t, f.srv, rc.token, http.MethodPut, f.path("/tags/"+rc.tag), rc.body)
			}
			e := wantError(t, rc.name, r, rc.status, rc.code)
			if rc.details != nil && fmt.Sprint(e.Details) != fmt.Sprint(rc.details) {
				t.Errorf("%s: details %v, want %v", rc.name, e.Details, rc.details)
			}
		}
		r := postJSON(t, f.srv, f.admin, http.MethodPut, "/projects/nope/tags/x", apigen.SetTagRequest{VersionID: a})
		wantError(t, "a bad project ID", r, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
		if n := len(f.entries(t)); n != before {
			t.Errorf("refusals wrote %d entries", n-before)
		}
	})
}

// TestDeleteTagEndpoint checks DELETE /tags/{tag}: with and without
// expected_version_id, with overwrite, and of a tag that is not there.
func TestDeleteTagEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		a, b := f.line[0].ID, f.line[1].ID
		for _, name := range []string{"one", "two", "three"} {
			decode(t, "set "+name, f.setTag(t, f.owner, name, apigen.SetTagRequest{VersionID: a}), &apigen.TagWriteResult{})
		}
		before := len(f.entries(t))

		// Conflicts: without expected_version_id, or with another version.
		for _, q := range []url.Values{nil, {"expected_version_id": {b}}, {"overwrite": {"false"}}} {
			e := wantError(t, fmt.Sprintf("delete with %v", q), f.deleteTag(t, f.editor, "one", q), http.StatusConflict, apigen.ErrorCodeTagConflict)
			var dt apigen.TagConflictDetails
			detailsAs(t, "tag_conflict", e, &dt)
			if dt.Tag == nil || dt.Tag.VersionID != a || dt.Tag.UpdatedBy != f.ref("ada") {
				t.Errorf("delete with %v: details %+v", q, dt.Tag)
			}
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("conflicts wrote %d entries", n-before)
		}

		// Where it is expected, and with overwrite.
		for _, c := range []struct {
			name string
			q    url.Values
		}{
			{"one", url.Values{"expected_version_id": {a}}},
			{"two", url.Values{"overwrite": {"true"}}},
			{"three", url.Values{"expected_version_id": {b}, "overwrite": {"true"}}},
		} {
			f.tick()
			if r := f.deleteTag(t, f.editor, c.name, c.q); r.status != http.StatusNoContent || len(r.body) != 0 {
				t.Fatalf("delete %s: %d %s", c.name, r.status, r.body)
			}
			if e, dt := f.lastEntry(t); e.Action != "tag.remove" || e.ActorID != f.users["ed"].ID || dt["tag"] != c.name || dt["version_id"] != a {
				t.Errorf("delete %s: entry %s %v", c.name, e.Action, dt)
			}
		}
		if n := countRowsOf(t, f.srv, &core.ProjectTag{}); n != 0 {
			t.Errorf("%d tags are left", n)
		}

		// A tag that is not there: 204 whatever is expected, and nothing
		// written.
		before = len(f.entries(t))
		for _, q := range []url.Values{nil, {"expected_version_id": {a}}, {"overwrite": {"true"}}} {
			if r := f.deleteTag(t, f.editor, "one", q); r.status != http.StatusNoContent {
				t.Errorf("delete of no tag with %v: %d %s", q, r.status, r.body)
			}
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("deletes of no tag wrote %d entries", n-before)
		}

		for _, c := range []struct {
			name, token, tag string
			q                url.Values
			status           int
			code             apigen.ErrorCode
			details          map[string]any
		}{
			{"no token", "", "one", nil, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, map[string]any{}},
			{"a viewer", f.viewer, "one", nil, http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"a stranger", f.stranger, "one", nil, http.StatusForbidden, apigen.ErrorCodeForbidden, map[string]any{}},
			{"latest", f.editor, "latest", nil, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "tag", "value": "latest"}},
			{"a bad expected version", f.editor, "one", url.Values{"expected_version_id": {"nope"}}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "expected_version_id", "value": "nope"}},
			{"a bad overwrite", f.editor, "one", url.Values{"overwrite": {"maybe"}}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "overwrite", "value": "maybe"}},
		} {
			e := wantError(t, c.name, f.deleteTag(t, c.token, c.tag, c.q), c.status, c.code)
			if fmt.Sprint(e.Details) != fmt.Sprint(c.details) {
				t.Errorf("%s: details %v, want %v", c.name, e.Details, c.details)
			}
		}
	})
}

func TestListTagsEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		names := []string{"B", "a", "beta", "v1.0"} // byte order
		for i, name := range names {
			decode(t, "set "+name, f.setTag(t, f.editor, name, apigen.SetTagRequest{VersionID: f.line[i%2].ID}), &apigen.TagWriteResult{})
		}
		for _, token := range []string{f.viewer, f.admin} {
			var got []string
			cursor := ""
			for range 10 {
				path := f.path("/tags?limit=3")
				if cursor != "" {
					path += "&cursor=" + url.QueryEscape(cursor)
				}
				var page apigen.TagList
				decode(t, "list tags", call(t, f.srv, http.MethodGet, path, token), &page)
				for _, tag := range page.Tags {
					got = append(got, tag.Name)
					if tag.UpdatedBy != f.ref("ed") {
						t.Errorf("tag %+v", tag)
					}
				}
				if cursor = page.NextCursor; cursor == "" {
					break
				}
			}
			if fmt.Sprint(got) != fmt.Sprint(names) {
				t.Errorf("tags %v, want %v", got, names)
			}
		}
		e := wantError(t, "a bad cursor", call(t, f.srv, http.MethodGet, f.path("/tags?cursor=x"), f.viewer), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
		if e.Details["parameter"] != "cursor" {
			t.Errorf("details %v", e.Details)
		}
		checkReadRefusals(t, f, "/tags")
	})
}

// TestTagRace checks the compare and set with concurrent requests: of
// writes that expect the tag where it is, exactly one moves it, and the
// others conflict naming where it went.
func TestTagRace(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 5)
		a := f.line[0].ID
		decode(t, "set", f.setTag(t, f.owner, "stable", apigen.SetTagRequest{VersionID: a}), &apigen.TagWriteResult{})
		results := make([]result, 4)
		var wg sync.WaitGroup
		for i := range results {
			body, err := json.Marshal(apigen.SetTagRequest{VersionID: f.line[i+1].ID, ExpectedVersionID: &a})
			if err != nil {
				t.Fatal(err)
			}
			wg.Go(func() {
				req, err := http.NewRequest(http.MethodPut, f.srv.BaseURL+f.path("/tags/stable"), bytes.NewReader(body))
				if err != nil {
					t.Error(err)
					return
				}
				req.Header.Set("Authorization", "Bearer "+f.editor)
				req.Header.Set("Content-Type", "application/json")
				resp, err := f.srv.Client().Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = resp.Body.Close() }()
				b, _ := io.ReadAll(resp.Body)
				results[i] = result{status: resp.StatusCode, header: resp.Header, body: b}
			})
		}
		wg.Wait()
		var tag core.ProjectTag
		if err := f.srv.DB.Take(&tag, "name = ?", "stable").Error; err != nil {
			t.Fatal(err)
		}
		moved := 0
		for i, r := range results {
			if r.status == http.StatusOK {
				moved++
				if tag.VersionID != f.line[i+1].ID {
					t.Errorf("write %d won, and the tag is on %s", i, tag.VersionID)
				}
				continue
			}
			e := wantError(t, fmt.Sprintf("write %d", i), r, http.StatusConflict, apigen.ErrorCodeTagConflict)
			var dt apigen.TagConflictDetails
			detailsAs(t, "tag_conflict", e, &dt)
			if dt.Tag == nil || dt.Tag.VersionID != tag.VersionID {
				t.Errorf("write %d: a conflict on %+v, the tag is on %s", i, dt.Tag, tag.VersionID)
			}
		}
		if moved != 1 {
			t.Errorf("%d writes moved the tag", moved)
		}
		var n int64
		if err := f.srv.DB.Model(&core.AuditEntry{}).Where("action = ?", "tag.move").Count(&n).Error; err != nil || n != 1 {
			t.Errorf("%d tag.move entries, %v", n, err)
		}
	})
}
