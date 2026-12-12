package server

import (
	"errors"
	"net/http"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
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
}
