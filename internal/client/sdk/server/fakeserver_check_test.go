package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// fakeAnswer returns the status and code of a call's answer, through the
// client's check: 0 and "" for a success.
func fakeAnswer(t *testing.T, c *apiClient, resp response, err error) (int, string) {
	t.Helper()
	if err := c.check(resp, err); err != nil {
		var se *ServerError
		if !errors.As(err, &se) {
			t.Fatalf("not a server answer: %v", err)
		}
		return se.Status, se.Code
	}
	return 0, ""
}

// TestFakeServerKeepsTheSpecRules: the fake server refuses what the real
// server refuses, so tests against it see the same answers: a write by a
// viewer, a reserved or malformed tag name, a limit out of range, a
// cursor of another list, and an empty publication field.
func TestFakeServerKeepsTheSpecRules(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	h.fake.commit(serverID, testManifest("demo", "numpy >=3"), "")
	c, err := h.svc.connected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	expect := func(what string, wantStatus int, wantCode serverapi.ErrorCode, resp response, err error) {
		t.Helper()
		status, code := fakeAnswer(t, c, resp, err)
		if status != wantStatus || code != string(wantCode) {
			t.Errorf("%s: %d %s, want %d %s", what, status, code, wantStatus, wantCode)
		}
	}
	setTag := func(name, version string) (*serverapi.SetTagResponse, error) {
		return c.api.SetTagWithResponse(ctx, serverID, name, serverapi.SetTagJSONRequestBody{VersionID: version})
	}
	pub := func(host string) (*serverapi.SetPublicationResponse, error) {
		body := serverapi.SetPublicationJSONRequestBody{Host: host, Repository: "acme/demo", Tag: "1", Digest: "sha256:1", VersionID: v1.ID}
		return c.api.SetPublicationWithResponse(ctx, serverID, body)
	}

	for _, name := range []string{"latest", "Latest", "sha-1", ".x", v1.ID} {
		resp, err := setTag(name, v1.ID)
		expect("set tag "+name, http.StatusUnprocessableEntity, serverapi.ErrorCodeInvalidParameter, resp, err)
		dresp, err := c.api.DeleteTagWithResponse(ctx, serverID, name, &serverapi.DeleteTagParams{})
		expect("delete tag "+name, http.StatusUnprocessableEntity, serverapi.ErrorCodeInvalidParameter, dresp, err)
	}
	for _, limit := range []int{0, 501} {
		resp, err := c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{Limit: &limit})
		expect("limit", http.StatusUnprocessableEntity, serverapi.ErrorCodeInvalidParameter, resp, err)
	}
	h.fake.setPageSize(1)
	one := 1
	first, err := c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{After: &v1.ID, Limit: &one})
	if err != nil || first.JSON200 == nil || first.JSON200.NextCursor == "" {
		t.Fatalf("first page after v1: %v", err)
	}
	cursor := first.JSON200.NextCursor
	resp, err := c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{Cursor: &cursor})
	expect("a cursor of another after", http.StatusUnprocessableEntity, serverapi.ErrorCodeInvalidParameter, resp, err)
	resp, err = c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{After: &v2.ID, Cursor: &cursor})
	expect("a cursor of another after", http.StatusUnprocessableEntity, serverapi.ErrorCodeInvalidParameter, resp, err)
	resp, err = c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{After: &v1.ID, Cursor: &cursor})
	expect("the cursor of the same after", 0, "", resp, err)
	h.fake.setPageSize(100)
	presp, err := pub("")
	expect("a record with no host", http.StatusBadRequest, serverapi.ErrorCodeInvalidBody, presp, err)

	// A viewer reads, and every write is refused with 403.
	h.fake.viewOnly(serverID, true)
	if ps := h.refresh(p.ID); ps.Link.Status != linkOK {
		t.Fatalf("a viewer's refresh: %+v", ps)
	}
	tresp, err := setTag("stable", v1.ID)
	expect("a viewer sets a tag", http.StatusForbidden, serverapi.ErrorCodeForbidden, tresp, err)
	presp, err = pub("ghcr.io")
	expect("a viewer sets a record", http.StatusForbidden, serverapi.ErrorCodeForbidden, presp, err)
	dresp, err := c.api.DeleteTagWithResponse(ctx, serverID, "stable", &serverapi.DeleteTagParams{})
	expect("a viewer removes a tag", http.StatusForbidden, serverapi.ErrorCodeForbidden, dresp, err)
	h.fake.viewOnly(serverID, false)
	tresp, err = setTag("stable", v1.ID)
	expect("an editor sets a tag", 0, "", tresp, err)

	// A TagWriteResult: the tag, whether the write changed it, and where it
	// was before, which is the tag's own version when nothing changed.
	if got := tresp.JSON200; got == nil || !got.Changed || got.PreviousVersionID != nil || got.Name != "stable" || got.VersionID != v1.ID {
		t.Errorf("a tag set: %+v", got)
	}
	tresp, err = c.api.SetTagWithResponse(ctx, serverID, "stable", serverapi.SetTagJSONRequestBody{VersionID: v1.ID})
	expect("the same tag write again", 0, "", tresp, err)
	if got := tresp.JSON200; got == nil || got.Changed || got.PreviousVersionID == nil || *got.PreviousVersionID != v1.ID {
		t.Errorf("a tag write that changes nothing: %+v", got)
	}
	tresp, err = c.api.SetTagWithResponse(ctx, serverID, "stable", serverapi.SetTagJSONRequestBody{VersionID: v2.ID, ExpectedVersionID: &v1.ID})
	expect("a tag move", 0, "", tresp, err)
	if got := tresp.JSON200; got == nil || !got.Changed || got.PreviousVersionID == nil || *got.PreviousVersionID != v1.ID || got.VersionID != v2.ID {
		t.Errorf("a tag move: %+v", got)
	}
}

// TestFakeServerAnswersTheContract: the fake server answers in the forms
// of the server's handlers: an after that is not in the line is a 404
// naming the version, a bad body field a 400 naming the field, and a
// not_latest counts the missing versions and lists at most 100.
func TestFakeServerAnswersTheContract(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	_, v1, serverID := h.linkedProject("demo")
	c, err := h.svc.connected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	unknown := strings.Repeat("ab", 32)
	resp, err := c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{After: &unknown})
	se := serverErrorOf(t, c, resp, err)
	if se.Status != http.StatusNotFound || se.Code != "not_found" || se.Details["version_id"] != unknown {
		t.Errorf("unknown after: %+v", se)
	}
	bad := "ABC"
	resp, err = c.api.ListVersionsWithResponse(ctx, serverID, &serverapi.ListVersionsParams{After: &bad})
	if se := serverErrorOf(t, c, resp, err); se.Status != http.StatusUnprocessableEntity || se.Code != "invalid_parameter" {
		t.Errorf("malformed after: %+v", se)
	}
	presp, err := c.api.SetPublicationWithResponse(ctx, serverID, serverapi.SetPublicationJSONRequestBody{Repository: "acme/demo", Tag: "1", Digest: "sha256:1", VersionID: v1.ID})
	if se := serverErrorOf(t, c, presp, err); se.Status != http.StatusBadRequest || se.Code != "invalid_body" || se.Details["field"] != "host" {
		t.Errorf("a record with no host: %+v", se)
	}
	tresp, err := c.api.SetTagWithResponse(ctx, serverID, "stable", serverapi.SetTagJSONRequestBody{})
	if se := serverErrorOf(t, c, tresp, err); se.Status != http.StatusBadRequest || se.Code != "invalid_body" || se.Details["field"] != "version_id" {
		t.Errorf("a tag write with no version: %+v", se)
	}

	for i := 0; i < maxMissing+1; i++ {
		h.fake.commit(serverID, testManifest("demo", fmt.Sprintf("numpy >=%d", i+2)), "")
	}
	r := h.fake.accept(serverID, newFakeVersion(&v1.ID, "m", "l", "x", "", h.clock.Now()))
	if r == nil || r.code != "not_latest" {
		t.Fatalf("push on an old base: %+v", r)
	}
	missing, _ := r.details["missing"].([]apigen.Version)
	if len(missing) != maxMissing || r.details["missing_count"] != maxMissing+1 || r.details["base_in_line"] != true {
		t.Errorf("not_latest details: %d missing, count %v, base in line %v", len(missing), r.details["missing_count"], r.details["base_in_line"])
	}
	other := strings.Repeat("cd", 32)
	r = h.fake.accept(serverID, newFakeVersion(&other, "m", "l", "x", "", h.clock.Now()))
	if r == nil || r.details["base_in_line"] != false || r.details["missing_count"] != maxMissing+2 {
		t.Errorf("not_latest details of a base not in the line: %+v", r)
	}
}

// serverErrorOf returns the *ServerError of a call's answer.
func serverErrorOf(t *testing.T, c *apiClient, resp response, err error) *ServerError {
	t.Helper()
	var se *ServerError
	if !errors.As(c.check(resp, err), &se) {
		t.Fatalf("not a server error: %v", c.check(resp, err))
	}
	return se
}
