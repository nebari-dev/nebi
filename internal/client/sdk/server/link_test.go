package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// TestCreateLink: a project has at most one link per server URL, links to
// other servers are kept apart, and an unknown project has none.
func TestCreateLink(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _ := h.createProject("demo")
	create := func(url, serverID string) (*ProjectLink, error) {
		var l *ProjectLink
		err := h.db.Transaction(func(tx *gorm.DB) error {
			var err error
			l, err = createLink(tx, newLink{ProjectID: p.ID, ServerURL: url, ServerProjectID: serverID, ServerProjectName: "demo"}, h.clock.Now())
			return err
		})
		return l, err
	}
	l, err := create("https://a.example.com", "s1")
	if err != nil {
		t.Fatal(err)
	}
	if l.Status != linkOK || l.StatusAt == nil || l.LatestVersionID != nil || l.SyncedAt != nil || l.ServerProjectName != "demo" {
		t.Fatalf("new link: %+v", l)
	}
	_, err = create("https://a.example.com", "s2")
	mustErr(t, err, errLinkExists)
	if _, err := create("https://b.example.com", "s1"); err != nil {
		t.Fatalf("a link to another server: %v", err)
	}
	err = h.db.Transaction(func(tx *gorm.DB) error {
		_, err := createLink(tx, newLink{ProjectID: uuid.New(), ServerURL: "https://a.example.com", ServerProjectID: "s1"}, h.clock.Now())
		return err
	})
	mustErr(t, err, local.ErrNotFound)
}

// TestApplyLine: the copy grows after its last version, a line that does
// not chain is refused, and versions read after a version that is not in
// the copy any more are errCopyChanged.
func TestApplyLine(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _ := h.createProject("demo")
	l := h.linkOnly(p, "s1")
	at := h.clock.Now()
	a := newFakeVersion(nil, "a", "a", "x", "", at)
	b := newFakeVersion(&a.ID, "b", "b", "x", "", at)
	c := newFakeVersion(&b.ID, "c", "c", "x", "", at)
	apply := func(after *string, vs ...fakeVersion) error {
		var rows []ServerVersion
		for _, v := range vs {
			rows = append(rows, ServerVersion{ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author, CreatedAt: v.CreatedAt})
		}
		return h.db.Transaction(func(tx *gorm.DB) error {
			_, err := applyLine(tx, l, after, rows)
			return err
		})
	}
	if err := apply(nil, a, b); err != nil {
		t.Fatal(err)
	}
	if err := apply(&b.ID, c); err != nil {
		t.Fatal(err)
	}
	if got := h.copyIDs(l.ID); !equal(got, []string{a.ID, b.ID, c.ID}) || *l.LatestVersionID != c.ID {
		t.Fatalf("copy: %v", got)
	}
	mustErr(t, apply(&a.ID, c), ErrUnsupportedServer)
	mustErr(t, apply(nil, b), ErrUnsupportedServer)
	missing := "f00d"
	mustErr(t, apply(&missing, c), errCopyChanged)
	if got := h.copyIDs(l.ID); !equal(got, []string{a.ID, b.ID, c.ID}) {
		t.Fatalf("a refused update changed the copy: %v", got)
	}
}

// TestDeleteCheck: a version in the server's line of one of the project's
// links is not deleted, also while that server is not the connected one;
// an unpushed version is; removing the link lifts the rule.
func TestDeleteCheck(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, serverID := h.linkedProject("demo")
	v2 := h.createVersion(p, "numpy >=2")
	h.push(serverID, v2)
	h.refresh(p.ID)
	link := h.sync(p.ID).Link

	err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID})
	mustErr(t, err, local.ErrVersionOnServer)

	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	err = h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID})
	mustErr(t, err, local.ErrVersionOnServer)

	// An unpushed head is deleted, and the version hook keeps the copy.
	v3 := h.createVersion(p, "numpy >=2", "scipy >=1")
	before := h.snapshot(link.ID)
	if err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}); err != nil {
		t.Fatalf("delete of an unpushed version: %v", err)
	}
	if after := h.snapshot(link.ID); after != before {
		t.Fatalf("deleting an unpushed version changed the copy:\n%s\nwas\n%s", after, before)
	}

	if err := h.db.Transaction(func(tx *gorm.DB) error { return deleteLink(tx, link.ID) }); err != nil {
		t.Fatal(err)
	}
	if err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}); err != nil {
		t.Fatalf("delete after the link was removed: %v", err)
	}
}

// TestRebaseCheck: a rebase onto the connected server's line does not
// replace a version that another link's copy of a line holds, also while
// that server is not the connected one: this machine would no longer have
// the version that server has. Nothing changes, here or in any copy.
// Removing that link lifts the rule, and a link whose copy does not hold
// the version does not refuse it.
func TestRebaseCheck(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.createVersion(p, "numpy >=2")
	other := h.otherLink(p.ID, "https://b.example.com", v1, v2)
	v3 := h.fake.commit(serverID, testManifest("demo", "scipy >=1"), "")
	link := h.linkOf(p.ID)
	if ps := h.refresh(p.ID); ps.State != StateDiverged {
		t.Fatalf("before the rebase: %+v", ps)
	}
	rebase := func() ([]local.RebasedVersion, error) {
		sv3 := h.copyRow(link.ID, v3.ID)
		return h.local.RebaseVersions(ctx, local.RebaseRequest{
			ProjectID: p.ID, ServerVersions: []local.PulledVersion{pulledOf(sv3)}, Unpushed: []string{v2.ID}, Onto: v3.ID,
		})
	}
	here, copyA, copyB := h.localState(p.ID), h.snapshot(link.ID), h.snapshot(other.ID)
	_, err := rebase()
	mustErr(t, err, local.ErrVersionOnServer)
	if !strings.Contains(err.Error(), "b.example.com") {
		t.Fatalf("the refusal does not name the other server: %v", err)
	}
	// Dating the version again, with no server version, is refused too.
	_, err = h.local.RebaseVersions(ctx, local.RebaseRequest{ProjectID: p.ID, Unpushed: []string{v2.ID}, Onto: v1.ID})
	mustErr(t, err, local.ErrVersionOnServer)
	if h.localState(p.ID) != here || h.snapshot(link.ID) != copyA || h.snapshot(other.ID) != copyB {
		t.Fatal("a refused rebase changed the versions or a copy")
	}

	// The other server's copy holds only v1: v2 moves, and that copy keeps
	// what it held.
	h.withDB(func(tx *gorm.DB) error {
		l := *other
		_, err := applyLine(tx, &l, nil, []ServerVersion{h.copyRowOther(other.ID, v1.ID)})
		return err
	})
	copyB = h.snapshot(other.ID)
	moved, err := rebase()
	if err != nil {
		t.Fatalf("rebase of a version no link holds: %v", err)
	}
	if moved[0].OldID != v2.ID || h.snapshot(other.ID) != copyB {
		t.Fatalf("moved %+v, and the other copy changed: %v", moved, h.snapshot(other.ID) != copyB)
	}

	// Removing the link lifts the rule.
	v4 := h.createVersion(p, "numpy >=2", "pandas >=2")
	h.otherLink(p.ID, "https://c.example.com", h.version(p.ID, v1.ID), h.version(p.ID, v3.ID), h.version(p.ID, moved[0].NewID), v4)
	_, err = h.local.RebaseVersions(ctx, local.RebaseRequest{ProjectID: p.ID, Unpushed: []string{moved[0].NewID, v4.ID}, Onto: v3.ID})
	mustErr(t, err, local.ErrVersionOnServer)
	h.withDB(func(tx *gorm.DB) error {
		c, err := linkOn(tx, p.ID, "https://c.example.com")
		if err != nil {
			return err
		}
		return deleteLink(tx, c.ID)
	})
	if _, err := h.local.RebaseVersions(ctx, local.RebaseRequest{ProjectID: p.ID, Unpushed: []string{moved[0].NewID, v4.ID}, Onto: v3.ID}); err != nil {
		t.Fatalf("rebase after the link was removed: %v", err)
	}
}

// TestDeleteProjectDeletesItsLinks: deleting a local project deletes its
// links with their copies, through DeleteLinks, and leaves other projects'
// links alone. Nothing is sent to the server.
func TestDeleteProjectDeletesItsLinks(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	a, _, serverID := h.linkedProject("demo")
	h.fake.setTag(serverID, "stable", h.fake.line(serverID)[0])
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}, h.fake.line(serverID)[0])
	h.refresh(a.ID)
	b, _, _ := h.linkedProject("other")
	aLink, bLink := h.sync(a.ID).Link, h.sync(b.ID).Link

	h.net.reset()
	if _, err := h.local.DeleteProject(ctx, a.ID, local.DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	if n := h.net.count(h.ts.host(), ""); n != 0 {
		t.Errorf("the delete sent %d requests", n)
	}
	for _, model := range []any{&ServerVersion{}, &ServerTag{}, &ServerPublication{}} {
		var n int64
		h.db.Model(model).Where("link_id = ?", aLink.ID).Count(&n)
		if n != 0 {
			t.Errorf("%T: %d rows of the deleted project's link left", model, n)
		}
	}
	var links []ProjectLink
	h.db.Find(&links)
	if len(links) != 1 || links[0].ID != bLink.ID {
		t.Fatalf("links after the delete: %+v", links)
	}
	if got := h.copyIDs(bLink.ID); len(got) != 1 {
		t.Fatalf("the other project's copy: %v", got)
	}
	if len(h.fake.line(serverID)) != 1 {
		t.Error("the server project changed")
	}
}

// TestDeleteCheckReadsOnlyTheProjectsLinks: the delete check finds the
// version through the project's links and the copy's primary key: its
// query plan scans no copy of the line.
func TestDeleteCheckReadsOnlyTheProjectsLinks(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, _ := h.linkedProject("demo")
	req := local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v1.ID}
	query := h.db.ToSQL(func(tx *gorm.DB) *gorm.DB {
		var urls []string
		return versionOnServerQuery(tx, req).Pluck("server_url", &urls)
	})
	var plan []struct {
		Detail string
	}
	if err := h.db.Raw("EXPLAIN QUERY PLAN " + query).Scan(&plan).Error; err != nil {
		t.Fatal(err)
	}
	for _, step := range plan {
		if strings.HasPrefix(step.Detail, "SCAN client_server_versions") {
			t.Fatalf("the delete check scans the copies of the line: %+v", plan)
		}
	}
	var urls []string
	if err := versionOnServerQuery(h.db, req).Pluck("server_url", &urls).Error; err != nil || len(urls) != 1 {
		t.Fatalf("server URLs of the version: %v, %v", urls, err)
	}
}

// TestRequireLink: requireLink and claimCopy say "the link is gone" the
// same way, through linkRemoved: ErrNotLinked when only the link was
// removed, local.ErrNotFound when the project was deleted with it.
func TestRequireLink(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	check := func(link *ProjectLink, want error) {
		t.Helper()
		err := h.db.Transaction(func(tx *gorm.DB) error { return requireLink(tx, link.ID, link.ProjectID) })
		if want == nil && err != nil || want != nil && !errors.Is(err, want) {
			t.Fatalf("requireLink = %v, want %v", err, want)
		}
		if want == nil {
			return
		}
		err = h.db.Transaction(func(tx *gorm.DB) error { return claimCopy(tx, link.ID, link.ProjectID, link.Revision) })
		if !errors.Is(err, want) || errors.Is(err, errCopyChanged) {
			t.Fatalf("claimCopy = %v, want %v", err, want)
		}
	}

	p, _, _ := h.linkedProject("removed")
	link := h.linkOf(p.ID)
	check(link, nil)
	if err := h.db.Transaction(func(tx *gorm.DB) error { return deleteLink(tx, link.ID) }); err != nil {
		t.Fatal(err)
	}
	check(link, ErrNotLinked)

	p, _, _ = h.linkedProject("deleted")
	link = h.linkOf(p.ID)
	if _, err := h.local.DeleteProject(ctx, p.ID, local.DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	check(link, local.ErrNotFound)
}
