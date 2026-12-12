package server

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// stallFirst makes the first answer of one list operation of the fake
// server wait, after the server computed it, until release is called.
// reached is closed when that answer is ready. The other answers, and the
// later ones, are not held.
func (h *linkHarness) stallFirst(op string) (reached <-chan struct{}, release func()) {
	ready, gate := make(chan struct{}), make(chan struct{})
	var first atomic.Bool
	var once sync.Once
	hold := func() {
		if first.CompareAndSwap(false, true) {
			close(ready)
			<-gate
		}
	}
	switch op {
	case "listVersions":
		h.ts.stub.ListVersionsFunc = func(ctx context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
			out, err := h.fake.listVersions(ctx, req)
			hold()
			return out, err
		}
	case "listTags":
		h.ts.stub.ListTagsFunc = func(ctx context.Context, req apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
			out, err := h.fake.listTags(ctx, req)
			hold()
			return out, err
		}
	case "listPublications":
		h.ts.stub.ListPublicationsFunc = func(ctx context.Context, req apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
			out, err := h.fake.listPublications(ctx, req)
			hold()
			return out, err
		}
	default:
		h.t.Fatalf("stallFirst: unknown operation %s", op)
	}
	h.t.Cleanup(func() { once.Do(func() { close(gate) }) })
	return ready, func() { once.Do(func() { close(gate) }) }
}

// refreshAsync starts a refresh of the project with svc and returns where
// its error arrives.
func refreshAsync(svc *Service, ctx context.Context, projectID uuid.UUID) <-chan error {
	out := make(chan error, 1)
	go func() {
		_, err := svc.Refresh(ctx, projectID)
		out <- err
	}()
	return out
}

// TestStaleRefreshDoesNotUndoNewerCopy: a refresh that read the server
// before another process recorded newer versions, and commits after it,
// does not move the copy back: it reads again. The version the other
// refresh recorded stays on the server in the copy, and cannot be
// deleted here.
func TestStaleRefreshDoesNotUndoNewerCopy(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, serverID := h.linkedProject("demo")
	h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	link := h.refresh(p.ID).Link
	v2 := h.fake.line(serverID)[1]
	h.pull(p.ID, link.ID, v2)
	v3 := h.fake.commit(serverID, testManifest("demo", "numpy >=3"), "")

	reached, release := h.stallFirst("listVersions")
	errA := refreshAsync(h.svc, ctx, p.ID)
	wait(t, reached, "refresh A to read the versions after v2")

	// Another process records v4 while A waits, and this machine pulls v3
	// and v4.
	v4 := h.fake.commit(serverID, testManifest("demo", "numpy >=4"), "")
	if _, err := h.newService().Refresh(ctx, p.ID); err != nil {
		t.Fatal(err)
	}
	h.pull(p.ID, link.ID, v3.ID)
	h.pull(p.ID, link.ID, v4.ID)
	release()
	if err := wait(t, errA, "refresh A"); err != nil {
		t.Fatalf("refresh A: %v", err)
	}

	if got := h.copyIDs(link.ID); !equal(got, h.fake.line(serverID)) {
		t.Fatalf("copy after the stale refresh: %d versions, want %d", len(got), len(h.fake.line(serverID)))
	}
	ps := h.sync(p.ID)
	if ps.Link.LatestVersionID == nil || *ps.Link.LatestVersionID != v4.ID || ps.State != StateInSync {
		t.Fatalf("after the stale refresh: %+v", ps)
	}
	err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v4.ID})
	mustErr(t, err, local.ErrVersionOnServer)
}

// TestStaleRefreshKeepsPushWrites: a refresh that read the tags and the
// publication records before a push recorded a tag as agreed and a record
// it sent, and commits after it, keeps both: the record keeps SentHere, so
// this machine can still remove it from the server.
func TestStaleRefreshKeepsPushWrites(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, v1, serverID := h.linkedProject("demo")
	link := h.sync(p.ID).Link
	if _, err := h.local.SetTag(ctx, local.SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}

	reached, release := h.stallFirst("listPublications")
	errA := refreshAsync(h.svc, ctx, p.ID)
	wait(t, reached, "the refresh to read the records")

	// A push sets the tag and the record on the server, and records both
	// here, in the transaction a push uses.
	ref := apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}
	h.fake.setTag(serverID, "stable", v1.ID)
	h.fake.setPublication(serverID, ref, v1.ID)
	err := h.db.Transaction(func(tx *gorm.DB) error {
		if err := recordTagAgreed(tx, link.ID, "stable", &v1.ID); err != nil {
			return err
		}
		return putPublication(tx, ServerPublication{LinkID: link.ID, Host: ref.Host, Repository: ref.Repository, Tag: ref.Tag, VersionID: v1.ID, Digest: ref.Digest, SentHere: true})
	})
	if err != nil {
		t.Fatal(err)
	}
	release()
	if err := wait(t, errA, "the refresh"); err != nil {
		t.Fatal(err)
	}

	var pubs []ServerPublication
	h.db.Where("link_id = ?", link.ID).Find(&pubs)
	if len(pubs) != 1 || !pubs[0].SentHere {
		t.Fatalf("records after the stale refresh: %+v", pubs)
	}
	var tags []ServerTag
	h.db.Where("link_id = ?", link.ID).Find(&tags)
	if len(tags) != 1 || deref(tags[0].VersionID) != v1.ID || deref(tags[0].SyncedVersionID) != v1.ID {
		t.Fatalf("tags after the stale refresh: %+v", tags)
	}
	if got := tagsOf(h.sync(p.ID)); len(got) != 0 {
		t.Fatalf("tags not in sync: %v", got)
	}
}

// TestRefreshGivesUpAfterBoundedAttempts: a refresh whose copy another
// writer changes during every read of the server stops after
// maxRefreshAttempts reads with errCopyChanged, and leaves what the other
// writer recorded.
func TestRefreshGivesUpAfterBoundedAttempts(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, _ := h.linkedProject("demo")
	link := h.sync(p.ID).Link
	var reads atomic.Int32
	h.ts.stub.ListPublicationsFunc = func(ctx context.Context, req apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
		reads.Add(1)
		if err := h.db.Transaction(func(tx *gorm.DB) error { return touchCopy(tx, link.ID) }); err != nil {
			t.Error(err)
		}
		return h.fake.listPublications(ctx, req)
	}
	_, err := h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, errCopyChanged)
	if n := reads.Load(); n != maxRefreshAttempts {
		t.Fatalf("%d reads of the server, want %d", n, maxRefreshAttempts)
	}
}

// TestConcurrentRefreshesOfOneProject: refreshes of one project that run
// together, in this process and in another one, all succeed and leave the
// copy the server's line.
func TestConcurrentRefreshesOfOneProject(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, serverID := h.linkedProject("demo")
	for i := 0; i < 3; i++ {
		h.fake.commit(serverID, testManifest("demo", "numpy >="+string(rune('2'+i))), "")
	}
	other := h.newService()
	var errs []<-chan error
	for i := 0; i < 6; i++ {
		errs = append(errs, refreshAsync(h.svc, ctx, p.ID))
	}
	errs = append(errs, refreshAsync(other, ctx, p.ID))
	for _, ch := range errs {
		// The refresh in the other process may lose maxRefreshAttempts
		// times in a row to the refreshes of this one, which is allowed.
		if err := wait(t, ch, "a refresh"); err != nil && !errors.Is(err, errCopyChanged) {
			t.Fatalf("refresh: %v", err)
		}
	}
	h.refresh(p.ID)
	link := h.sync(p.ID).Link
	if got := h.copyIDs(link.ID); !equal(got, h.fake.line(serverID)) {
		t.Fatalf("copy: %d versions, want %d", len(got), len(h.fake.line(serverID)))
	}
	for _, id := range h.fake.line(serverID)[1:] {
		if h.copyRow(link.ID, id).Manifest == "" {
			t.Errorf("no files for version %s", local.ShortID(id))
		}
	}
}

// TestApplyLineAfterKeepsNewerVersions: a push records the version the
// server accepted after its base; when a refresh recorded it, and a later
// one, first, the copy keeps both and its latest.
func TestApplyLineAfterKeepsNewerVersions(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	v3 := h.fake.commit(serverID, testManifest("demo", "numpy >=3"), "")
	link := h.refresh(p.ID).Link
	err := h.db.Transaction(func(tx *gorm.DB) error {
		_, err := applyLine(tx, link, &v1.ID, []ServerVersion{copyRowOf(v2)})
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if got := h.copyIDs(link.ID); !equal(got, []string{v1.ID, v2.ID, v3.ID}) {
		t.Fatalf("copy: %v", got)
	}
	if l := h.sync(p.ID).Link; *l.LatestVersionID != v3.ID {
		t.Fatalf("latest: %s", local.ShortID(*l.LatestVersionID))
	}
	// A version after v1 that is not the one the copy has there is not
	// recorded.
	other := newFakeVersion(&v1.ID, "x", "x", "x", "", h.clock.Now())
	err = h.db.Transaction(func(tx *gorm.DB) error {
		_, err := applyLine(tx, link, &v1.ID, []ServerVersion{copyRowOf(other)})
		return err
	})
	mustErr(t, err, errCopyChanged)
}

// TestRefreshRacingProjectDelete: a project deleted while its refresh
// reads the server is not brought back: the refresh fails with
// local.ErrNotFound and leaves no row of the link behind.
func TestRefreshRacingProjectDelete(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, serverID := h.linkedProject("demo")
	h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	link := h.sync(p.ID).Link
	reached, release := h.stallFirst("listPublications")
	errA := refreshAsync(h.svc, ctx, p.ID)
	wait(t, reached, "the refresh to read the records")
	if _, err := h.local.DeleteProject(ctx, p.ID, local.DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	release()
	mustErr(t, wait(t, errA, "the refresh"), local.ErrNotFound)
	for _, model := range []any{&ProjectLink{}, &ServerVersion{}, &ServerTag{}, &ServerPublication{}} {
		var n int64
		h.db.Model(model).Count(&n)
		if n != 0 {
			t.Errorf("%T: %d rows left after the project was deleted", model, n)
		}
	}
	if got := h.copyIDs(link.ID); len(got) != 0 {
		t.Fatalf("copy left: %v", got)
	}
}

// TestRefreshWaitingForAnotherOfAProjectDeleted: a refresh that waits for
// another refresh of the link while the project is deleted fails with
// local.ErrNotFound, and one whose link alone was removed with
// ErrNotLinked; neither writes a row.
func TestRefreshWaitingForAnotherOfAProjectDeleted(t *testing.T) {
	t.Parallel()
	for _, projectToo := range []bool{true, false} {
		h := newLinkHarness(t)
		ctx := ctxT(t)
		p, _, _ := h.linkedProject("demo")
		link := h.sync(p.ID).Link
		unlock, err := h.svc.lockLink(ctx, link.ID)
		if err != nil {
			t.Fatal(err)
		}
		// The refresh finds the link and waits for its lock, most of the
		// time before the delete below; when the delete comes first, its
		// own check of the project and link answers with the same errors.
		errA := refreshAsync(h.svc, ctx, p.ID)
		if projectToo {
			if _, err := h.local.DeleteProject(ctx, p.ID, local.DeleteProjectOptions{}); err != nil {
				t.Fatal(err)
			}
		} else if err := h.db.Transaction(func(tx *gorm.DB) error { return deleteLink(tx, link.ID) }); err != nil {
			t.Fatal(err)
		}
		unlock()
		err = wait(t, errA, "the refresh")
		if projectToo {
			mustErr(t, err, local.ErrNotFound)
		} else {
			mustErr(t, err, ErrNotLinked)
		}
		var n int64
		h.db.Model(&ServerVersion{}).Count(&n)
		if n != 0 {
			t.Errorf("%d copied versions left", n)
		}
	}
}
