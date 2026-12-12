package server

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// sentBefore is a publication record that went to the server with a
// request whose answer this machine never recorded. setup sends it, and
// returns the project and the record; the project has a link afterwards,
// or will have one after its next push.
type sentBefore struct {
	name  string
	setup func(h *linkHarness) (*local.Project, PublishedRef)
}

// sentBeforeCases are the three ways a record reaches the server without
// this machine recording that it sent it: the answer to the push of its
// version was lost (or the process ended before recordPushed); the first
// push was sent again and answered 200, which writes no record; the
// answer to the record's own write was lost (or the process ended before
// putPublication). Each sends the request with the client's own body, as
// the push did. linked makes a project with one version that is linked to
// a server project, and returns the version's ID and the server project's.
func sentBeforeCases(linked func(h *linkHarness) (*local.Project, string, string)) []sentBefore {
	return []sentBefore{
		{"the answer to the push of its version was lost", func(h *linkHarness) (*local.Project, PublishedRef) {
			p, _, serverID := linked(h)
			a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
			r := ref(a2.ID, "acme/demo", "two")
			c, body := h.sentBody(p.ID, a2.ID, r)
			resp, err := c.api.PushVersionWithResponse(ctxT(h.t), serverID, *body)
			if err := c.check(resp, err); err != nil || resp.JSON201 == nil {
				h.t.Fatalf("pushVersion = %v, %v", resp.Status(), err)
			}
			return p, r
		}},
		{"the first push was answered 200", func(h *linkHarness) (*local.Project, PublishedRef) {
			p, v1 := h.createProject("demo", "python >=3.12")
			r := ref(v1.ID, "acme/demo", "one")
			c, body := h.sentBody(p.ID, v1.ID, r)
			resp, err := c.api.CreateProjectWithResponse(ctxT(h.t), serverapi.CreateProjectRequest{Name: "demo", Version: *body})
			if err := c.check(resp, err); err != nil || resp.JSON201 == nil {
				h.t.Fatalf("createProject = %v, %v", resp.Status(), err)
			}
			return p, r
		}},
		{"the answer to the record's write was lost", func(h *linkHarness) (*local.Project, PublishedRef) {
			p, v1, serverID := linked(h)
			r := ref(v1, "acme/demo", "one")
			c, err := h.svc.connected(ctxT(h.t))
			if err != nil {
				h.t.Fatal(err)
			}
			resp, err := c.api.SetPublicationWithResponse(ctxT(h.t), serverID, serverapi.SetPublicationRequest{
				VersionID: r.VersionID, Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest,
			})
			if err := c.check(resp, err); err != nil {
				h.t.Fatal(err)
			}
			return p, r
		}},
	}
}

// sentBody is the connection and the body of the push of version id of
// the project with the record r, as a push sends it.
func (h *linkHarness) sentBody(projectID uuid.UUID, id string, r PublishedRef) (*apiClient, *serverapi.PushVersionRequest) {
	h.t.Helper()
	c, err := h.svc.connected(ctxT(h.t))
	if err != nil {
		h.t.Fatal(err)
	}
	body, err := h.svc.pushBody(ctxT(h.t), projectID, id, []PublishedRef{r})
	if err != nil {
		h.t.Fatal(err)
	}
	return c, body
}

// checkSentBeforeIsRemoved publishes r here, pushes, and checks that the
// push recorded the server's record as sent here; then unpublishes it,
// pushes, and checks that the server no longer has it. pubs returns the
// server's records as "host/repository:tag".
func checkSentBeforeIsRemoved(t *testing.T, h *linkHarness, p *local.Project, r PublishedRef, push func() error, pubs func(serverID string) []string) {
	t.Helper()
	h.setRefs(p.ID, r)
	if err := push(); err != nil {
		t.Fatalf("the push after the record was sent: %v", err)
	}
	link := h.linkOf(p.ID)
	want := r.Host + "/" + r.Repository + ":" + r.Tag
	if got := pubs(link.ServerProjectID); !reflect.DeepEqual(got, []string{want}) {
		t.Fatalf("server records %v", got)
	}
	if got := h.copyPubs(link.ID); len(got) != 1 || !strings.HasSuffix(got[0], " true") {
		t.Fatalf("copy records %v: the record this machine sent is not marked as sent here", got)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 {
		t.Fatalf("after the push: %d records to send", ps.PublicationsToSend)
	}

	// Unpublished here: the next push removes it from the server.
	h.setRefs(p.ID)
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 || ps.PublicationsToRemove != 1 {
		t.Fatalf("after the unpublish: %d records to send and %d to remove, want 0 and 1", ps.PublicationsToSend, ps.PublicationsToRemove)
	}
	if err := push(); err != nil {
		t.Fatalf("the push after the unpublish: %v", err)
	}
	if got := pubs(link.ServerProjectID); len(got) != 0 {
		t.Fatalf("server records after the unpublish %v, want none", got)
	}
	if got := h.copyPubs(link.ID); len(got) != 0 {
		t.Fatalf("copy records after the unpublish %v", got)
	}
}

// fakeLinked is a project with one version linked to a project of the
// fake server.
func fakeLinked(h *linkHarness) (*local.Project, string, string) {
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	return p, v1.ID, serverID
}

// fakePubRefs returns the fake server's records of a project as
// "host/repository:tag".
func (h *linkHarness) fakePubRefs(serverID string) []string {
	out := []string{}
	for _, line := range h.serverPubs(serverID) {
		out = append(out, strings.Fields(line)[0])
	}
	return out
}

// A record this machine sent, whose sending it never recorded, is taken as
// sent here by the next push, which sets it again (changing nothing on the
// server): an unpublish here then removes it from the server. On a server
// with authentication disabled, and on one where the record is the
// signed-in user's.
func TestPushTakesRecordsItSentBefore(t *testing.T) {
	t.Parallel()
	for _, auth := range []apigen.AuthType{apigen.AuthTypeNone, apigen.AuthTypeOIDC} {
		for _, tc := range sentBeforeCases(fakeLinked) {
			t.Run(string(auth)+": "+tc.name, func(t *testing.T) {
				t.Parallel()
				h := realClock(newLinkHarnessAuth(t, auth))
				if auth == apigen.AuthTypeOIDC {
					// The fake server runs every request as the signed-in
					// user.
					h.fake.mu.Lock()
					h.fake.user = apigen.UserRef{ID: "5f1c0f8e-7a43-4b55-9a51-1d3c1b2b0a01", Username: alice.Username}
					h.fake.mu.Unlock()
				}
				p, r := tc.setup(h)
				checkSentBeforeIsRemoved(t, h, p, r, func() error { return h.pushNow(PushRequest{ProjectID: p.ID}, nil) }, h.fakePubRefs)
			})
		}
	}
}

// A teammate's record of the same reference, version and digest as one
// published here is not taken as sent here: no push sets it, and an
// unpublish here does not remove it (assumption 50 of
// https://github.com/nebari-dev/nebi/issues/733).
func TestPushLeavesTeammatesMatchingRecord(t *testing.T) {
	t.Parallel()
	h := realClock(newLinkHarnessAuth(t, apigen.AuthTypeOIDC))
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	r := ref(v1.ID, "acme/demo", "one")
	// The fake server runs requests as bob; this machine is alice.
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest}, v1.ID)
	h.setRefs(p.ID, r)
	if ps := h.refresh(p.ID); ps.PublicationsToSend != 0 {
		t.Fatalf("a teammate's matching record counts %d to send", ps.PublicationsToSend)
	}
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("push = %v, want ErrNothingToPush", err)
	}
	link := h.linkOf(p.ID)
	if got := h.copyPubs(link.ID); len(got) != 1 || !strings.HasSuffix(got[0], " false") {
		t.Fatalf("copy records %v", got)
	}
	h.setRefs(p.ID)
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("push after the unpublish = %v, want ErrNothingToPush", err)
	}
	if got := h.fakePubRefs(serverID); len(got) != 1 {
		t.Fatalf("server records %v: a teammate's record was removed", got)
	}
}
