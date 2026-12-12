package server

import (
	"testing"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// A teammate's version that a refresh brought into the copy of the real
// server's line is read from the copy, with the files the teammate pushed,
// and no network call; once pulled, from this machine.
func TestRealServerVersionFiles(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1 := h.createProject("demo", "python >=3.12")
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("first push: %v", err)
		}
		link := h.linkOf(p.ID)
		bob := newRealHarness(t, srv, "bob")
		share(t, srv, link.ServerProjectID, "bob", core.RoleEdit)
		bp := bob.importServer(link.ServerProjectID, "demo")
		b2 := bob.createVersion(bp, "python >=3.12", "numpy >=2")
		bob.setTag(bp, "stable", b2.ID)
		if err := bob.realPush(t, PushRequest{ProjectID: bp.ID}); err != nil {
			t.Fatalf("bob's push: %v", err)
		}

		h.realRefresh(t, p.ID)
		for _, ref := range []string{b2.ID, b2.ID[:6], "stable"} {
			f := h.mustFiles(p.ID, ref)
			if f.VersionID != b2.ID || f.Manifest != b2.Manifest || f.Lock != b2.Lock || !f.CreatedAt.Equal(b2.CreatedAt) || !f.ServerOnly {
				t.Fatalf("%s: %+v, want bob's version from the copy", ref, f)
			}
		}
		wantLocalFiles(t, "latest", h.mustFiles(p.ID, "latest"), v1)

		if err := h.realPull(t, PullRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("pull: %v", err)
		}
		if f := h.mustFiles(p.ID, "stable"); f.ServerOnly || f.VersionID != b2.ID || f.Lock != b2.Lock {
			t.Fatalf("after the pull: %+v", f)
		}
	})
}
