package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	serverspec "github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// manyRefs returns n publication references of a version, each under a tag
// of its own that starts with prefix.
func manyRefs(versionID, prefix string, n int) []PublishedRef {
	out := make([]PublishedRef, n)
	for i := range out {
		out[i] = ref(versionID, "acme/demo", fmt.Sprintf("%s%03d", prefix, i))
	}
	return out
}

// copySentHere counts a link's records in the copy, and those sent here.
func (h *linkHarness) copySentHere(linkID uuid.UUID) (all, sent int) {
	h.t.Helper()
	var pubs []ServerPublication
	if err := h.db.Where("link_id = ?", linkID).Find(&pubs).Error; err != nil {
		h.t.Fatal(err)
	}
	for _, p := range pubs {
		if p.SentHere {
			sent++
		}
	}
	return len(pubs), sent
}

// The client's bound on the records of one push is the spec's maxItems.
func TestMaxPublicationsPerPushIsTheSpecs(t *testing.T) {
	t.Parallel()
	doc, err := openapi3.NewLoader().LoadFromData(serverspec.OpenAPISpec)
	if err != nil {
		t.Fatal(err)
	}
	s := doc.Components.Schemas["PushVersionRequest"]
	if s == nil || s.Value == nil {
		t.Fatal("the spec has no PushVersionRequest")
	}
	pubs := s.Value.Properties["publications"]
	if pubs == nil || pubs.Value == nil || pubs.Value.MaxItems == nil {
		t.Fatal("the spec does not bound a pushed version's publications")
	}
	if got := *pubs.Value.MaxItems; got != maxPublicationsPerPush {
		t.Fatalf("the spec allows %d records in a push, the client sends at most %d", got, maxPublicationsPerPush)
	}
}

// A version published under more references than one push carries is
// pushed with the most a push carries, and the others are set one at a
// time: on a first push and on a later one. Every record is then on the
// server and in the copy as sent here, and nothing is left to send.
func TestPushManyPublications(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	first := manyRefs(v1.ID, "a", 150)
	h.setRefs(p.ID, first...)
	h.mustPush(PushRequest{ProjectID: p.ID})
	link := h.linkOf(p.ID)
	serverID := link.ServerProjectID
	if got := len(h.serverPubs(serverID)); got != 150 {
		t.Fatalf("after the first push the server has %d records, want 150", got)
	}
	if got := h.fake.count("setPublication"); got != 50 {
		t.Fatalf("the first push set %d records one at a time, want 50", got)
	}
	if all, sent := h.copySentHere(link.ID); all != 150 || sent != 150 {
		t.Fatalf("the copy has %d records, %d sent here; want 150 and 150", all, sent)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 || ps.State != StateInSync {
		t.Fatalf("after the first push: %+v", ps)
	}

	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	second := manyRefs(v2.ID, "b", 230)
	h.setRefs(p.ID, append(append([]PublishedRef{}, first...), second...)...)
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := len(h.serverPubs(serverID)); got != 380 {
		t.Fatalf("after the push the server has %d records, want 380", got)
	}
	if got := h.fake.count("setPublication"); got != 50+130 {
		t.Fatalf("the pushes set %d records one at a time, want 180", got)
	}
	if all, sent := h.copySentHere(link.ID); all != 380 || sent != 380 {
		t.Fatalf("the copy has %d records, %d sent here; want 380 and 380", all, sent)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 || ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}
}

// A push that stops while it sets the records past those its version
// carried leaves the version and the records it set on the server and in
// the copy; the next push sets the rest.
func TestPushManyPublicationsInterrupted(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	link := h.linkOf(p.ID)
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setRefs(p.ID, manyRefs(v2.ID, "b", 160)...)

	sets := 0
	h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
		if op != "setPublication" {
			return nil
		}
		if sets++; sets > 20 {
			return &refusal{status: http.StatusServiceUnavailable, code: apigen.ErrorCodeDatabaseUnavailable}
		}
		return nil
	})
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("push = %v, want ErrUnreachable", err)
	}
	if got := h.fake.line(serverID); len(got) != 2 || got[1] != v2.ID {
		t.Fatalf("server line %v", got)
	}
	if got := len(h.serverPubs(serverID)); got != 120 {
		t.Fatalf("the server has %d records, want 100 with the version and 20 set", got)
	}
	if all, sent := h.copySentHere(link.ID); all != 120 || sent != 120 {
		t.Fatalf("the copy has %d records, %d sent here; want 120 and 120", all, sent)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 40 || ps.Unpushed != 0 {
		t.Fatalf("after the interrupted push: %+v", ps)
	}

	h.fake.setRefuse(nil)
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := len(h.serverPubs(serverID)); got != 160 {
		t.Fatalf("the server has %d records, want 160", got)
	}
	if all, sent := h.copySentHere(link.ID); all != 160 || sent != 160 {
		t.Fatalf("the copy has %d records, %d sent here; want 160 and 160", all, sent)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 {
		t.Fatalf("after the second push: %+v", ps)
	}
	for _, line := range h.serverPubs(serverID) {
		if !strings.Contains(line, " "+local.ShortID(v2.ID)+" ") {
			t.Fatalf("a record not on v2 (%s): %s", local.ShortID(v1.ID), line)
		}
	}
}

// The same against the real server, which refuses a push with more
// records than its bound: a first push and a later push of versions with
// more records than one push carries put every record on the server.
func TestRealServerPushManyPublications(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		srv := startServer(t, d)
		h := newRealHarness(t, srv, "alice")
		p, v1 := h.createProject("demo", "python >=3.12")
		first := manyRefs(v1.ID, "a", 101)
		h.setRefs(p.ID, first...)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("first push: %v", err)
		}
		v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
		h.setRefs(p.ID, append(append([]PublishedRef{}, first...), manyRefs(v2.ID, "b", 150)...)...)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
			t.Fatalf("push: %v", err)
		}
		link := h.linkOf(p.ID)
		ps, err := h.svc.Refresh(ctxT(t), p.ID)
		if err != nil {
			t.Fatalf("Refresh: %v", err)
		}
		if ps.PublicationsToSend != 0 || ps.State != StateInSync {
			t.Fatalf("after the pushes: %+v", ps)
		}
		if all, sent := h.copySentHere(link.ID); all != 251 || sent != 251 {
			t.Fatalf("the server has %d records, %d of them sent here; want 251 and 251", all, sent)
		}
	})
}
