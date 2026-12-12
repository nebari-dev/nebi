package server

import (
	"errors"
	"testing"

	"github.com/google/uuid"
)

// TestGetLink: GetLink returns a link of the project as it is stored,
// without a server and when its copy is broken, and ErrLinkNotFound for a
// link of another project or no link.
func TestGetLink(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, _ := h.linkedProject("demo")
	other, _, _ := h.linkedProject("other")
	link, otherLink := h.linkOf(p.ID), h.linkOf(other.ID)

	// A copy that is not one chain: GetLink does not read it.
	if err := h.db.Model(&ServerVersion{}).Where("link_id = ?", link.ID).Update("base_version_id", "nosuch").Error; err != nil {
		t.Fatal(err)
	}

	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	if _, err := h.svc.ListLinks(ctx, p.ID); err == nil {
		t.Fatal("ListLinks read the broken copy")
	}

	got, err := h.svc.GetLink(ctx, p.ID, link.ID)
	if err != nil || got.ID != link.ID || got.ProjectID != p.ID || got.ServerProjectID != link.ServerProjectID {
		t.Fatalf("GetLink = %+v, %v", got, err)
	}
	for _, tc := range []struct {
		name              string
		projectID, linkID uuid.UUID
	}{
		{"a link of another project", p.ID, otherLink.ID},
		{"no link", p.ID, uuid.New()},
		{"no project", uuid.New(), link.ID},
	} {
		if _, err := h.svc.GetLink(ctx, tc.projectID, tc.linkID); !errors.Is(err, ErrLinkNotFound) {
			t.Errorf("%s: %v, want ErrLinkNotFound", tc.name, err)
		}
	}
}
