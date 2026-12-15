package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The version, tag and publication operations through the generated
// client internal/client/sdk/server/serverapi, so the client and the
// server are tested against each other: each response decodes into the
// client's type for its status, and each refusal's details into the
// client's *Details type.

// clientFor is a generated client that sends the token.
func clientFor(t *testing.T, srv *servertest.Server, token string) *serverapi.ClientWithResponses {
	t.Helper()
	c, err := serverapi.NewClientWithResponses(srv.BaseURL, serverapi.WithHTTPClient(srv.Client()),
		serverapi.WithRequestEditorFn(func(_ context.Context, req *http.Request) error {
			req.Header.Set("Authorization", "Bearer "+token)
			return nil
		}))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// clientVersion is the request that pushes v.
func clientVersion(v core.PushedVersion) serverapi.PushVersionRequest {
	r := serverapi.PushVersionRequest{
		ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
		Description: v.Description, CreatedAt: v.CreatedAt, Manifest: v.Manifest, Lock: v.Lock,
	}
	for _, p := range v.Publications {
		r.Publications = append(r.Publications, serverapi.PublicationReference{Host: p.Host, Repository: p.Repository, Tag: p.Tag, Digest: p.Digest})
	}
	return r
}

// clientDetails decodes the details of an error response into v.
func clientDetails(t *testing.T, what string, e *serverapi.ErrorResponse, v any) {
	t.Helper()
	if e == nil {
		t.Fatalf("%s: no error body", what)
	}
	b, err := json.Marshal(e.Error.Details)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, v); err != nil {
		t.Fatalf("%s: details %s: %v", what, b, err)
	}
}

func TestRoundTripThroughTheGeneratedClient(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		ctx := context.Background()
		ada := clientFor(t, srv, srv.Token("ada"))
		bob := clientFor(t, srv, srv.Token("bob"))

		// The first push, and the same first push sent again.
		first := coretest.VersionOn(nil, 0)
		first.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "org/demo", Tag: "v0"}, Digest: "sha256:0"}}
		created, err := ada.CreateProjectWithResponse(ctx, serverapi.CreateProjectRequest{Name: "demo", Version: clientVersion(first)})
		if err != nil || created.JSON201 == nil {
			t.Fatalf("first push: %v, %d %s", err, created.StatusCode(), created.Body)
		}
		p := created.JSON201
		if p.Name != "demo" || p.Role != serverapi.RoleOwner || p.VersionCount != 1 || p.LatestVersion.ID != first.ID || len(p.Owners) != 1 || p.Owners[0].Name != "ada" || p.Owners[0].Kind != serverapi.SubjectKindUser {
			t.Errorf("project %+v", p)
		}
		again, err := ada.CreateProjectWithResponse(ctx, serverapi.CreateProjectRequest{Name: "demo", Version: clientVersion(first)})
		if err != nil || again.JSON200 == nil || again.JSON200.ID != p.ID {
			t.Fatalf("first push sent again: %v, %d %s", err, again.StatusCode(), again.Body)
		}
		taken, err := bob.CreateProjectWithResponse(ctx, serverapi.CreateProjectRequest{Name: "demo", Version: clientVersion(first)})
		if err != nil || taken.JSON409 == nil || taken.JSON409.Error.Code != serverapi.ErrorCodeNameTaken {
			t.Fatalf("name taken: %v, %d %s", err, taken.StatusCode(), taken.Body)
		}

		// Pushes, one sent again, and one refused.
		second := coretest.VersionOn(&first.ID, 1)
		pushed, err := ada.PushVersionWithResponse(ctx, p.ID, clientVersion(second))
		if err != nil || pushed.JSON201 == nil || pushed.JSON201.ID != second.ID || pushed.JSON201.PushedBy.Username != "ada" {
			t.Fatalf("push: %v, %d %s", err, pushed.StatusCode(), pushed.Body)
		}
		repeat, err := ada.PushVersionWithResponse(ctx, p.ID, clientVersion(second))
		if err != nil || repeat.JSON200 == nil || !repeat.JSON200.PushedAt.Equal(pushed.JSON201.PushedAt) {
			t.Fatalf("push sent again: %v, %d %s", err, repeat.StatusCode(), repeat.Body)
		}
		refused, err := ada.PushVersionWithResponse(ctx, p.ID, clientVersion(coretest.VersionOn(&first.ID, 2)))
		if err != nil || refused.JSON409 == nil || refused.JSON409.Error.Code != serverapi.ErrorCodeNotLatest {
			t.Fatalf("not latest: %v, %d %s", err, refused.StatusCode(), refused.Body)
		}
		var nl serverapi.NotLatestDetails
		clientDetails(t, "not_latest", refused.JSON409, &nl)
		if nl.LatestVersionID != second.ID || !nl.BaseInLine || nl.MissingCount != 1 || len(nl.Missing) != 1 || nl.Missing[0].ID != second.ID || nl.Missing[0].PushedBy.Username != "ada" {
			t.Errorf("not_latest details %+v", nl)
		}
		forbidden, err := bob.PushVersionWithResponse(ctx, p.ID, clientVersion(coretest.VersionOn(&second.ID, 3)))
		if err != nil || forbidden.JSON403 == nil {
			t.Fatalf("a push without a role: %v, %d %s", err, forbidden.StatusCode(), forbidden.Body)
		}

		// The line, page by page, and after a version.
		limit := 1
		page1, err := ada.ListVersionsWithResponse(ctx, p.ID, &serverapi.ListVersionsParams{Limit: &limit})
		if err != nil || page1.JSON200 == nil || len(page1.JSON200.Versions) != 1 || page1.JSON200.Versions[0].ID != first.ID || page1.JSON200.NextCursor == "" {
			t.Fatalf("page 1: %v, %d %s", err, page1.StatusCode(), page1.Body)
		}
		page2, err := ada.ListVersionsWithResponse(ctx, p.ID, &serverapi.ListVersionsParams{Limit: &limit, Cursor: &page1.JSON200.NextCursor})
		if err != nil || page2.JSON200 == nil || len(page2.JSON200.Versions) != 1 || page2.JSON200.Versions[0].ID != second.ID || page2.JSON200.NextCursor != "" {
			t.Fatalf("page 2: %v, %d %s", err, page2.StatusCode(), page2.Body)
		}
		after, err := ada.ListVersionsWithResponse(ctx, p.ID, &serverapi.ListVersionsParams{After: &first.ID})
		if err != nil || after.JSON200 == nil || len(after.JSON200.Versions) != 1 || *after.JSON200.Versions[0].BaseVersionID != first.ID {
			t.Fatalf("after: %v, %d %s", err, after.StatusCode(), after.Body)
		}
		gone := coretest.VersionOn(nil, 9).ID
		afterGone, err := ada.ListVersionsWithResponse(ctx, p.ID, &serverapi.ListVersionsParams{After: &gone})
		if err != nil || afterGone.JSON404 == nil {
			t.Fatalf("after a version not in the line: %v, %d %s", err, afterGone.StatusCode(), afterGone.Body)
		}
		var vnf serverapi.VersionNotFoundDetails
		clientDetails(t, "not_found", afterGone.JSON404, &vnf)
		if vnf.VersionID != gone {
			t.Errorf("not_found details %+v", vnf)
		}

		// One version with its files.
		full, err := ada.GetVersionWithResponse(ctx, p.ID, second.ID)
		if err != nil || full.JSON200 == nil || full.JSON200.Manifest != second.Manifest || full.JSON200.Lock != second.Lock {
			t.Fatalf("get version: %v, %d %s", err, full.StatusCode(), full.Body)
		}

		// Tags: set, conflict, delete.
		set, err := ada.SetTagWithResponse(ctx, p.ID, "stable", serverapi.SetTagRequest{VersionID: first.ID})
		if err != nil || set.JSON200 == nil || !set.JSON200.Changed || set.JSON200.PreviousVersionID != nil {
			t.Fatalf("set tag: %v, %d %s", err, set.StatusCode(), set.Body)
		}
		conflict, err := ada.SetTagWithResponse(ctx, p.ID, "stable", serverapi.SetTagRequest{VersionID: second.ID})
		if err != nil || conflict.JSON409 == nil {
			t.Fatalf("tag conflict: %v, %d %s", err, conflict.StatusCode(), conflict.Body)
		}
		var tc serverapi.TagConflictDetails
		clientDetails(t, "tag_conflict", conflict.JSON409, &tc)
		if tc.Tag == nil || tc.Tag.VersionID != first.ID || tc.Tag.UpdatedBy.Username != "ada" {
			t.Errorf("tag_conflict details %+v", tc.Tag)
		}
		moved, err := ada.SetTagWithResponse(ctx, p.ID, "stable", serverapi.SetTagRequest{VersionID: second.ID, ExpectedVersionID: &first.ID})
		if err != nil || moved.JSON200 == nil || *moved.JSON200.PreviousVersionID != first.ID {
			t.Fatalf("move tag: %v, %d %s", err, moved.StatusCode(), moved.Body)
		}
		tags, err := ada.ListTagsWithResponse(ctx, p.ID, &serverapi.ListTagsParams{})
		if err != nil || tags.JSON200 == nil || len(tags.JSON200.Tags) != 1 || tags.JSON200.Tags[0].VersionID != second.ID {
			t.Fatalf("list tags: %v, %d %s", err, tags.StatusCode(), tags.Body)
		}
		deleted, err := ada.DeleteTagWithResponse(ctx, p.ID, "stable", &serverapi.DeleteTagParams{ExpectedVersionID: &second.ID})
		if err != nil || deleted.StatusCode() != http.StatusNoContent {
			t.Fatalf("delete tag: %v, %d %s", err, deleted.StatusCode(), deleted.Body)
		}

		// Publication records: the one the first push carried, set, list,
		// delete.
		pub, err := ada.SetPublicationWithResponse(ctx, p.ID, serverapi.SetPublicationRequest{VersionID: second.ID, Host: "ghcr.io", Repository: "org/demo", Tag: "v1", Digest: "sha256:1"})
		if err != nil || pub.JSON200 == nil || pub.JSON200.VersionID != second.ID || pub.JSON200.ReportedBy.Username != "ada" {
			t.Fatalf("set publication: %v, %d %s", err, pub.StatusCode(), pub.Body)
		}
		pubs, err := ada.ListPublicationsWithResponse(ctx, p.ID, &serverapi.ListPublicationsParams{})
		if err != nil || pubs.JSON200 == nil || len(pubs.JSON200.Publications) != 2 || pubs.JSON200.Publications[0].Tag != "v0" || pubs.JSON200.Publications[0].VersionID != first.ID {
			t.Fatalf("list publications: %v, %d %s", err, pubs.StatusCode(), pubs.Body)
		}
		missing, err := ada.SetPublicationWithResponse(ctx, p.ID, serverapi.SetPublicationRequest{VersionID: gone, Host: "h", Repository: "r", Tag: "t", Digest: "d"})
		if err != nil || missing.JSON404 == nil {
			t.Fatalf("a record of a version not in the line: %v, %d %s", err, missing.StatusCode(), missing.Body)
		}
		removed, err := ada.DeletePublicationWithResponse(ctx, p.ID, &serverapi.DeletePublicationParams{Host: "ghcr.io", Repository: "org/demo", Tag: "v1"})
		if err != nil || removed.StatusCode() != http.StatusNoContent {
			t.Fatalf("delete publication: %v, %d %s", err, removed.StatusCode(), removed.Body)
		}
	})
}
