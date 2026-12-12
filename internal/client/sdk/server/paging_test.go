package server

import (
	"context"
	"fmt"
	"sync/atomic"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// TestRefreshEndlessPages: a server whose page cursors never end, by
// coming back to a cursor it sent before or by sending a new one each
// time, fails the refresh with ErrUnsupportedServer after a bounded number
// of pages and entries, and the copy is left as it was.
func TestRefreshEndlessPages(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		perPage int
		cursor  func(i int64) string
		pages   int64 // the pages read, at most
	}{
		// c1, c0, c1: no cursor twice in a row, but a cycle.
		{"a cycle of cursors", 1, func(i int64) string { return fmt.Sprintf("c%d", i%2) }, 3},
		// A new cursor each time, and full pages: the entry bound.
		{"new cursors with entries", 10, func(i int64) string { return fmt.Sprintf("c%d", i) }, 6},
		// A new cursor each time, and empty pages: the page bound.
		{"new cursors with empty pages", 0, func(i int64) string { return fmt.Sprintf("c%d", i) }, 20},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			h.svc.listBounds.pages, h.svc.listBounds.entries = 20, 50
			p, v1, _ := h.linkedProject("demo")
			link := h.sync(p.ID).Link
			before := h.snapshot(link.ID)
			var n atomic.Int64
			h.ts.stub.ListPublicationsFunc = func(context.Context, apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
				i := n.Add(1)
				pubs := []apigen.Publication{}
				for j := 0; j < tc.perPage; j++ {
					pubs = append(pubs, apigen.Publication{Host: "ghcr.io", Repository: "acme/demo", Tag: fmt.Sprintf("t%d-%d", i, j), Digest: "sha256:1", VersionID: v1.ID})
				}
				return apigen.ListPublications200JSONResponse{Publications: pubs, NextCursor: tc.cursor(i)}, nil
			}
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			mustErr(t, err, ErrUnsupportedServer)
			if got := n.Load(); got > tc.pages {
				t.Errorf("%d pages read, want at most %d", got, tc.pages)
			}
			if after := h.snapshot(link.ID); after != before {
				t.Errorf("the copy changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// TestListBounds: the bounds of a real service are maxListPages and
// maxListEntries.
func TestListBounds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	if h.svc.listBounds.pages != maxListPages || h.svc.listBounds.entries != maxListEntries {
		t.Fatalf("bounds: %+v", h.svc.listBounds)
	}
}

// TestRefreshDuplicatesAcrossPages: a server that lists one version, tag
// or publication record on two pages fails the refresh with
// ErrUnsupportedServer, not a database error, and the copy is unchanged.
func TestRefreshDuplicatesAcrossPages(t *testing.T) {
	t.Parallel()
	for _, op := range []string{"listVersions", "listTags", "listPublications"} {
		t.Run(op, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, v1, serverID := h.linkedProject("demo")
			link := h.sync(p.ID).Link
			v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			h.fake.setTag(serverID, "stable", v1.ID)
			ref := apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}
			h.fake.setPublication(serverID, ref, v1.ID)
			before := h.snapshot(link.ID)
			// Each list is one page that names a next page, which repeats it.
			switch op {
			case "listVersions":
				h.ts.stub.ListVersionsFunc = func(_ context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
					next := "again"
					if req.Params.Cursor != nil {
						next = ""
					}
					return apigen.ListVersions200JSONResponse{Versions: []apigen.Version{v2.Version}, NextCursor: next}, nil
				}
			case "listTags":
				h.ts.stub.ListTagsFunc = func(_ context.Context, req apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
					next := "again"
					if req.Params.Cursor != nil {
						next = ""
					}
					return apigen.ListTags200JSONResponse{Tags: []apigen.Tag{{Name: "stable", VersionID: v1.ID}}, NextCursor: next}, nil
				}
			case "listPublications":
				h.ts.stub.ListPublicationsFunc = func(_ context.Context, req apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
					next := "again"
					if req.Params.Cursor != nil {
						next = ""
					}
					pub := apigen.Publication{Host: ref.Host, Repository: ref.Repository, Tag: ref.Tag, Digest: ref.Digest, VersionID: v1.ID}
					return apigen.ListPublications200JSONResponse{Publications: []apigen.Publication{pub}, NextCursor: next}, nil
				}
			}
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			mustErr(t, err, ErrUnsupportedServer)
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the copy changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}
