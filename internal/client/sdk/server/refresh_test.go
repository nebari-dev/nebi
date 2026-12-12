package server

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// versionRequests returns the query of each version list request the
// service sent, in order.
func (h *linkHarness) versionRequests() []url.Values {
	h.net.mu.Lock()
	defer h.net.mu.Unlock()
	var out []url.Values
	for _, u := range h.net.requests {
		if u.Host == h.ts.host() && strings.HasSuffix(u.Path, "/versions") {
			out = append(out, u.Query())
		}
	}
	return out
}

// TestRefreshPaging: a line, tags and records longer than a page are read
// to the end; a later refresh reads only the versions after the copy's
// last; a failure on a later page leaves the copy as it was; and a server
// line that no longer continues the copy is read whole and replaces it.
func TestRefreshPaging(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	h.fake.setPageSize(2)
	p, v1, serverID := h.linkedProject("demo")
	ids := []string{v1.ID}
	for i := 0; i < 4; i++ {
		ids = append(ids, h.fake.commit(serverID, testManifest("demo", "numpy >="+string(rune('1'+i))), "").ID)
	}
	for _, name := range []string{"a", "b", "c"} {
		h.fake.setTag(serverID, name, v1.ID)
	}
	for _, tag := range []string{"t1", "t2", "t3"} {
		h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: tag, Digest: "sha256:" + tag}, v1.ID)
	}
	link := h.sync(p.ID).Link

	h.net.reset()
	ps := h.refresh(p.ID)
	if got := h.copyIDs(link.ID); !equal(got, ids) {
		t.Fatalf("copy after a paged read: %d versions", len(got))
	}
	if ps.State != StateBehind || len(ps.Missing) != 4 {
		t.Fatalf("after a paged read: %+v", ps)
	}
	// The copy had v1: the versions after it, in two pages.
	reqs := h.versionRequests()
	if len(reqs) != 2 || reqs[0].Get("after") != v1.ID || reqs[0].Get("limit") != "500" || reqs[0].Get("cursor") != "" || reqs[1].Get("cursor") == "" {
		t.Fatalf("version list requests: %v", reqs)
	}
	var tags, pubs int64
	h.db.Model(&ServerTag{}).Where("link_id = ?", link.ID).Count(&tags)
	h.db.Model(&ServerPublication{}).Where("link_id = ?", link.ID).Count(&pubs)
	if tags != 3 || pubs != 3 {
		t.Fatalf("%d tags and %d records in the copy, want 3 and 3", tags, pubs)
	}
	// Each server-only version's files were fetched once.
	if n := h.fake.count("getVersion"); n != 4 {
		t.Errorf("%d files fetched, want 4", n)
	}

	// Incremental: only what is new is read, and no file twice.
	h.fake.commit(serverID, testManifest("demo", "pandas >=2"), "")
	h.net.reset()
	h.refresh(p.ID)
	reqs = h.versionRequests()
	if len(reqs) != 1 || reqs[0].Get("after") != ids[4] {
		t.Fatalf("incremental version list requests: %v", reqs)
	}
	if n := h.fake.count("getVersion"); n != 5 {
		t.Errorf("%d files fetched in all, want 5", n)
	}

	// A failure on a second page leaves the copy as it was.
	h.fake.commit(serverID, testManifest("demo", "pandas >=2", "polars >=1"), "")
	h.fake.setTag(serverID, "a", ids[4])
	before := h.snapshot(link.ID)
	for _, op := range []string{"listTags", "listPublications"} {
		h.fake.setRefuse(func(o, _ string, cursor *string) *refusal {
			if o == op && cursor != nil {
				return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
			}
			return nil
		})
		_, err := h.svc.Refresh(ctx, p.ID)
		var se *ServerError
		if !errors.As(err, &se) || se.Code != "internal_error" {
			t.Fatalf("a failed second page of %s: %v", op, err)
		}
		if after := h.snapshot(link.ID); after != before {
			t.Fatalf("a failed second page of %s changed the copy:\n%s\nwas\n%s", op, after, before)
		}
	}
	h.fake.setRefuse(nil)
	h.fake.setPageSize(1)
	h.fake.commit(serverID, testManifest("demo", "polars >=1"), "")
	h.fake.setRefuse(func(o, _ string, cursor *string) *refusal {
		if o == "listVersions" && cursor != nil {
			return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
		}
		return nil
	})
	if _, err := h.svc.Refresh(ctx, p.ID); err == nil {
		t.Fatal("a failed second page of the line did not fail the refresh")
	}
	if after := h.snapshot(link.ID); after != before {
		t.Fatalf("a failed second page of the line changed the copy:\n%s\nwas\n%s", after, before)
	}
	h.fake.setRefuse(nil)
	h.refresh(p.ID)
	if got := h.copyIDs(link.ID); !equal(got, h.fake.line(serverID)) {
		t.Fatal("the copy is not the server's line after the failure cleared")
	}

	// The server's line no longer continues the copy: it is read whole,
	// and the copy is the new line.
	h.fake.setPageSize(2)
	at := h.clock.Now()
	n1 := newFakeVersion(nil, testManifest("demo"), fakeLockFor(testManifest("demo")), "carol", "", at)
	n2 := newFakeVersion(&n1.ID, testManifest("demo", "r-base >=4"), fakeLockFor(testManifest("demo", "r-base >=4")), "carol", "", at.Add(time.Second))
	n3 := newFakeVersion(&n2.ID, testManifest("demo", "r-base >=4.4"), fakeLockFor(testManifest("demo", "r-base >=4.4")), "carol", "", at.Add(2*time.Second))
	h.fake.replaceLine(serverID, []fakeVersion{n1, n2, n3})
	// Its tags and records were on versions of the old line.
	for _, name := range []string{"a", "b", "c"} {
		h.fake.setTag(serverID, name, "")
	}
	for _, tag := range []string{"t1", "t2", "t3"} {
		h.fake.deletePublication(serverID, "ghcr.io", "acme/demo", tag)
	}
	h.net.reset()
	ps = h.refresh(p.ID)
	if got := h.copyIDs(link.ID); !equal(got, []string{n1.ID, n2.ID, n3.ID}) {
		t.Fatalf("copy after the line was replaced: %v", got)
	}
	reqs = h.versionRequests()
	if len(reqs) != 3 || reqs[0].Get("after") == "" || reqs[1].Get("after") != "" || reqs[2].Get("cursor") == "" {
		t.Fatalf("requests when the line was replaced: %v", reqs)
	}
	// Every version here now needs a rebase onto the new line.
	if ps.State != StateDiverged || len(ps.Missing) != 3 || ps.Link.LatestVersionID == nil || *ps.Link.LatestVersionID != n3.ID {
		t.Fatalf("after the line was replaced: %+v", ps)
	}
	if !equal(ps.Missing[1].Added, []string{"r-base >=4"}) || !equal(ps.Missing[2].Changed, []string{"r-base >=4 -> >=4.4"}) {
		t.Errorf("the new line's diffs: %+v", ps.Missing)
	}
}

// TestRefreshGoneAndDenied: a server project that is no longer shared, or
// deleted, marks the link denied or gone and returns ErrForbidden or
// ErrServerProjectGone; the copy, the versions and their states stay, and
// a refresh that succeeds sets the link back to ok.
func TestRefreshGoneAndDenied(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.createVersion(p, "numpy >=2")
	link := h.sync(p.ID).Link
	before := h.copyIDs(link.ID)

	h.fake.deny(serverID, true)
	_, err := h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrForbidden)
	ps := h.sync(p.ID)
	if ps.State != StateDenied || ps.Link.Status != linkDenied || ps.Link.StatusAt == nil || ps.Unpushed != 1 {
		t.Fatalf("denied: %+v", ps)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(v2.ID, SyncReadyToPush, v1.ID, SyncOnServer)) {
		t.Fatalf("rows when denied: %v", got)
	}
	if got := h.copyIDs(link.ID); !equal(got, before) {
		t.Fatal("denied changed the copy")
	}

	h.fake.deny(serverID, false)
	if ps := h.refresh(p.ID); ps.State != StateAhead || ps.Link.Status != linkOK {
		t.Fatalf("shared again: %+v", ps)
	}

	h.fake.deleteProject(serverID)
	_, err = h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrServerProjectGone)
	ps = h.sync(p.ID)
	if ps.State != StateGone || ps.Link.Status != linkGone {
		t.Fatalf("gone: %+v", ps)
	}
	since := *ps.Link.StatusAt
	h.clock.Advance(time.Hour)
	_, err = h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrServerProjectGone)
	if at := h.sync(p.ID).Link.StatusAt; !at.Equal(since) {
		t.Errorf("a second refresh moved StatusAt from %v to %v", since, at)
	}
	if got := h.copyIDs(link.ID); !equal(got, before) {
		t.Fatal("gone changed the copy")
	}
	// The local project and its versions are untouched.
	if _, err := h.local.ResolveVersion(ctx, p.ID, v2.ID); err != nil {
		t.Fatal(err)
	}
}

// TestRefreshConnectionErrors: with no connection, expired credentials or
// a server that cannot be reached, Refresh returns the connection's error
// and changes nothing in the copy, while GetSync and ListVersions still
// read it with no request; and Refresh names an unknown project and a
// project with no link.
func TestRefreshConnectionErrors(t *testing.T) {
	t.Parallel()
	h := newLinkHarnessAuth(t, apigen.AuthTypeOIDC)
	ctx := ctxT(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	link := h.sync(p.ID).Link
	before := h.snapshot(link.ID)
	reads := func(when string) {
		t.Helper()
		if ps := h.sync(p.ID); ps.State != StateInSync || ps.Link == nil {
			t.Fatalf("%s: %+v", when, ps)
		}
		if got := states(h.rows(p.ID)); !equal(got, want(v1.ID, SyncOnServer)) {
			t.Fatalf("%s: rows %v", when, got)
		}
		if after := h.snapshot(link.ID); after != before {
			t.Fatalf("%s: the copy changed:\n%s\nwas\n%s", when, after, before)
		}
	}

	h.ts.down.Store(true)
	_, err := h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrUnreachable)
	reads("unreachable")
	h.ts.down.Store(false)

	other, _ := h.createProject("other")
	_, err = h.svc.Refresh(ctx, other.ID)
	mustErr(t, err, ErrNotLinked)
	_, err = h.svc.Refresh(ctx, uuid.New())
	mustErr(t, err, local.ErrNotFound)
	_, err = h.svc.GetSync(ctx, uuid.New())
	mustErr(t, err, local.ErrNotFound)

	h.ts.revoke(h.token)
	_, err = h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrAuthExpired)
	reads("auth expired")

	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrNotConnected)

	// Connected again, the refresh brings v2.
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: h.ts.URL(), Token: h.ts.idp.Token(alice)}); err != nil {
		t.Fatal(err)
	}
	if ps := h.refresh(p.ID); ps.State != StateBehind || ps.Missing[0].ID != v2.ID {
		t.Fatalf("after connecting again: %+v", ps)
	}
}

// TestRefreshChecksFiles: the files of a server version are checked
// against its ID before they are stored. A version that does not match
// fails the refresh with ErrVersionRejected; the files stored before it
// stay, and the next refresh fetches the rest.
func TestRefreshChecksFiles(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, _, serverID := h.linkedProject("demo")
	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	v3 := h.fake.commit(serverID, testManifest("demo", "numpy >=2", "scipy >=1"), "")
	link := h.sync(p.ID).Link

	h.fake.setTamper(func(v *apigen.VersionWithFiles) {
		if v.ID == v3.ID {
			v.Lock += "# changed\n"
		}
	})
	_, err := h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrVersionRejected)
	if sv := h.copyRow(link.ID, v2.ID); sv.Manifest == "" {
		t.Error("the files fetched before the rejected version were not kept")
	}
	if sv := h.copyRow(link.ID, v3.ID); sv.Manifest != "" {
		t.Error("the rejected version's files were stored")
	}
	// The line itself was recorded: the project is behind, and the diff of
	// the version with no files yet is empty.
	ps := h.sync(p.ID)
	if ps.State != StateBehind || len(ps.Missing) != 2 || len(ps.Missing[0].Added) != 1 || len(ps.Missing[1].Added) != 0 {
		t.Fatalf("after a rejected version: %+v", ps)
	}

	h.fake.setTamper(nil)
	fetched := h.fake.count("getVersion")
	h.refresh(p.ID)
	if n := h.fake.count("getVersion") - fetched; n != 1 {
		t.Errorf("the next refresh fetched %d files, want 1", n)
	}
	if ps := h.sync(p.ID); !equal(ps.Missing[1].Added, []string{"scipy >=1"}) {
		t.Fatalf("after the files were fetched: %+v", ps.Missing[1])
	}
}

// TestTwoProjectsLinkedToOneServerProject: two local projects linked to
// one server project each have their own copy, state and delete check.
func TestTwoProjectsLinkedToOneServerProject(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	a, v1, serverID := h.linkedProject("demo")
	b, _ := h.createProject("copy")
	bLink := h.linkOnly(b, serverID)
	h.refresh(b.ID)

	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	h.refresh(a.ID)
	if got := h.copyIDs(bLink.ID); !equal(got, []string{v1.ID}) {
		t.Fatalf("refreshing one project changed the other's copy: %v", got)
	}
	if ps := h.sync(a.ID); ps.State != StateBehind {
		t.Fatalf("first project: %+v", ps)
	}
	// The second project's version is not in the line, which it shares
	// no version with.
	if ps := h.sync(b.ID); ps.State != StateDiverged || len(ps.Missing) != 1 {
		t.Fatalf("second project: %+v", ps)
	}
	h.refresh(b.ID)
	if got := h.copyIDs(bLink.ID); !equal(got, []string{v1.ID, v2.ID}) {
		t.Fatalf("second project's copy: %v", got)
	}

	// The delete check reads each project's own links.
	h.pull(a.ID, h.sync(a.ID).Link.ID, v2.ID)
	err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: a.ID, VersionID: v2.ID})
	mustErr(t, err, local.ErrVersionOnServer)
	b2 := h.createVersion(b, "scipy >=1")
	if err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: b.ID, VersionID: b2.ID}); err != nil {
		t.Fatalf("delete of an unpushed version of the second project: %v", err)
	}
}

// TestRefreshProxyErrorsDoNotMarkTheLink: a 404 or a 403 that is not in
// the server's error shape (a proxy's page) fails the refresh with a
// *ServerError and leaves the link ok: it says nothing about the project.
func TestRefreshProxyErrorsDoNotMarkTheLink(t *testing.T) {
	t.Parallel()
	for _, status := range []int{http.StatusNotFound, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, _, _ := h.linkedProject("demo")
			h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html")
				w.WriteHeader(status)
				_, _ = w.Write([]byte("<html><body>proxy says no</body></html>"))
			})
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			h.ts.answer(nil)
			var se *ServerError
			if !errors.As(err, &se) || se.Status != status || errors.Is(err, ErrServerProjectGone) || errors.Is(err, ErrForbidden) {
				t.Fatalf("Refresh: %v", err)
			}
			if ps := h.sync(p.ID); ps.Link.Status != linkOK || ps.State != StateInSync {
				t.Fatalf("after a proxy's %d: %+v", status, ps)
			}
		})
	}
}

// TestRefreshStoresNoFilesOfAVersionHere: a version that a pull records
// while the refresh fetches its files gets no files in the copy: they are
// in its version row.
func TestRefreshStoresNoFilesOfAVersionHere(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _, serverID := h.linkedProject("demo")
	link := h.sync(p.ID).Link
	v2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	var once sync.Once
	h.ts.stub.GetVersionFunc = func(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
		once.Do(func() {
			pv := local.PulledVersion{
				ID: v2.ID, BaseVersionID: v2.BaseVersionID,
				EnvironmentSpecification: local.EnvironmentSpecification{Manifest: v2.manifest, Lock: v2.lock},
				ContentHash:              v2.ContentHash, Author: v2.Author, CreatedAt: v2.CreatedAt,
			}
			if _, err := h.local.RecordPulledVersion(ctx, p.ID, pv, nil); err != nil {
				t.Error(err)
			}
		})
		return h.fake.getVersion(ctx, req)
	}
	h.refresh(p.ID)
	if sv := h.copyRow(link.ID, v2.ID); sv.Manifest != "" || sv.Lock != "" {
		t.Fatal("the copy holds the files of a version that is on this machine")
	}
	if got := states(h.rows(p.ID)); !equal(got, want(v2.ID, SyncOnServer, h.fake.line(serverID)[0], SyncOnServer)) {
		t.Fatalf("rows: %v", got)
	}
}

// TestRefreshWholeReadOnlyForTheUnknownAfter: only a 404 not_found that
// names the after the refresh sent makes it read the whole line. A 422 (the
// form of servers before the contract changed) or a 404 naming another
// version fails the refresh, and the copy is unchanged.
func TestRefreshWholeReadOnlyForTheUnknownAfter(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		r    func(after string) *refusal
	}{
		{"422 invalid_parameter after", func(after string) *refusal { return invalidParameter("after", after) }},
		{"404 naming another version", func(string) *refusal {
			return &refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": strings.Repeat("ab", 32)}}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, _, serverID := h.linkedProject("demo")
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
			link := h.sync(p.ID).Link
			before := h.snapshot(link.ID)
			h.ts.stub.ListVersionsFunc = func(ctx context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
				if req.Params.After != nil {
					r := tc.r(*req.Params.After)
					return apigen.ListVersionsdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
				}
				return h.fake.listVersions(ctx, req)
			}
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			var se *ServerError
			if !errors.As(err, &se) || errors.Is(err, ErrServerProjectGone) {
				t.Fatalf("Refresh: %v", err)
			}
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the copy changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}
