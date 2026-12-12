package server

import (
	"errors"
	"sort"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// realLinked is a project with one version, pushed to the real server by a
// first push, which links it.
func realLinked(h *linkHarness) (*local.Project, string, string) {
	h.t.Helper()
	p, v1 := h.createProject("demo", "python >=3.12")
	if err := h.realPush(h.t, PushRequest{ProjectID: p.ID}); err != nil {
		h.t.Fatalf("first push: %v", err)
	}
	return p, v1.ID, h.linkOf(p.ID).ServerProjectID
}

// realPubRefs returns the real server's records of a project as
// "host/repository:tag".
func realPubRefs(t *testing.T, srv *servertest.Server) func(serverID string) []string {
	return func(serverID string) []string {
		id, err := uuid.Parse(serverID)
		if err != nil {
			t.Fatal(err)
		}
		var rows []core.ProjectPublication
		if err := srv.DB.Where("project_id = ?", id).Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		out := []string{}
		for _, r := range rows {
			out = append(out, r.Host+"/"+r.Repository+":"+r.Tag)
		}
		sort.Strings(out)
		return out
	}
}

// TestPushTakesRecordsItSentBefore against the real server: a record this
// machine sent, whose sending it never recorded, is taken as sent here by
// the next push, and an unpublish here removes it from the server.
func TestRealServerPushTakesRecordsItSentBefore(t *testing.T) {
	for _, tc := range sentBeforeCases(realLinked) {
		t.Run(tc.name, func(t *testing.T) {
			coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
				srv := startServer(t, d)
				h := newRealHarness(t, srv, "alice")
				p, r := tc.setup(h)
				checkSentBeforeIsRemoved(t, h, p, r, func() error { return h.realPush(t, PushRequest{ProjectID: p.ID}) }, realPubRefs(t, srv))
			})
		})
	}
}

// TestPushLeavesTeammatesMatchingRecord against the real server: bob's
// record of a reference that alice publishes here too, on the same version
// with the same digest, is not alice's to set or remove.
func TestRealServerPushLeavesTeammatesMatchingRecord(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1, serverID := realLinked(h)
		bob := h.teammate("bob", srv.Token("bob"))
		share(t, srv, serverID, "bob", core.RoleEdit)
		r := ref(v1, "acme/demo", "one")
		c, err := bob.svc.connected(ctxT(t))
		if err != nil {
			t.Fatal(err)
		}
		resp, err := c.api.SetPublicationWithResponse(ctxT(t), serverID, serverapi.SetPublicationRequest{
			VersionID: r.VersionID, Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest,
		})
		if err := c.check(resp, err); err != nil {
			t.Fatal(err)
		}

		h.setRefs(p.ID, r)
		if ps := h.realRefresh(t, p.ID); ps.PublicationsToSend != 0 {
			t.Fatalf("bob's matching record counts %d to send", ps.PublicationsToSend)
		}
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); !errors.Is(err, ErrNothingToPush) {
			t.Fatalf("push = %v, want ErrNothingToPush", err)
		}
		link := h.linkOf(p.ID)
		if got := h.copyPubs(link.ID); len(got) != 1 || !strings.HasSuffix(got[0], " false") {
			t.Fatalf("copy records %v", got)
		}
		h.setRefs(p.ID)
		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); !errors.Is(err, ErrNothingToPush) {
			t.Fatalf("push after the unpublish = %v, want ErrNothingToPush", err)
		}
		if got := realPubRefs(t, srv)(serverID); len(got) != 1 {
			t.Fatalf("server records %v: bob's record was removed", got)
		}
	})
}

// A first push sent again after the project gained a version is answered
// 200 by the real server with the project as it is now, and is linked once
// the first version of its line is read.
func TestRealServerFirstPushSentAgainAfterAnotherPush(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1 := h.createProject("demo", "python >=3.12")
		c, body := h.sentBody(p.ID, v1.ID, ref(v1.ID, "acme/demo", "one"))
		body.Publications = nil
		h.sendFirstPush("demo", c, body)
		var proj core.Project
		if err := srv.DB.Where("name = ?", "demo").First(&proj).Error; err != nil {
			t.Fatal(err)
		}
		b2 := h.teammatePush(t, proj.ID.String(), v1.ID, "python >=3.12", "numpy >=2")

		if err := h.realPush(t, PushRequest{ProjectID: p.ID}); err != nil {
			t.Fatalf("push: %v", err)
		}
		link := h.linkOf(p.ID)
		if link.ServerProjectID != proj.ID.String() {
			t.Fatalf("link to %s, want %s", link.ServerProjectID, proj.ID)
		}
		if got := h.copyIDs(link.ID); len(got) != 2 || got[0] != v1.ID || got[1] != b2 {
			t.Fatalf("copy %v", got)
		}
	})
}
