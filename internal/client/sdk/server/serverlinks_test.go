package server

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// listLinks is ListLinks, with the network forbidden while it runs.
func (h *linkHarness) listLinks(projectID uuid.UUID) []LinkDetails {
	h.t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	links, err := h.svc.ListLinks(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatalf("ListLinks: %v", err)
	}
	return links
}

// unlink is Unlink, with the network forbidden while it runs.
func (h *linkHarness) unlink(linkID uuid.UUID) error {
	h.t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	return h.svc.Unlink(ctxT(h.t), linkID)
}

// copyRows counts the rows of a link in each table of the copy, and the
// link's own row.
func (h *linkHarness) copyRows(linkID uuid.UUID) string {
	h.t.Helper()
	var out []string
	for _, model := range []any{&ServerVersion{}, &ServerTag{}, &ServerPublication{}} {
		var n int64
		if err := h.db.Model(model).Where("link_id = ?", linkID).Count(&n).Error; err != nil {
			h.t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("%T %d", model, n))
	}
	var n int64
	if err := h.db.Model(&ProjectLink{}).Where("id = ?", linkID).Count(&n).Error; err != nil {
		h.t.Fatal(err)
	}
	return strings.Join(append(out, fmt.Sprintf("link %d", n)), ", ")
}

// noRows is copyRows of a link that is gone with its whole copy.
const noRows = "*server.ServerVersion 0, *server.ServerTag 0, *server.ServerPublication 0, link 0"

// assertGone fails the test unless nothing of the link is left.
func (h *linkHarness) assertGone(linkID uuid.UUID) {
	h.t.Helper()
	if got := h.copyRows(linkID); got != noRows {
		h.t.Fatalf("rows of the removed link: %s", got)
	}
}

// dirBytes is every file under dir with its mode, size, modification time
// and a hash of its content, to show that a directory is unchanged byte for
// byte.
func dirBytes(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		sum := ""
		if info.Mode().IsRegular() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			sum = fmt.Sprintf("%x", sha256.Sum256(b))
		}
		lines = append(lines, fmt.Sprintf("%s %v %d %d %s", path, info.Mode(), info.Size(), info.ModTime().UnixNano(), sum))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// secondMachine is another machine of a teammate: a database and a project
// SDK of its own, connected to h's server, whose versions, tags and
// publication records are h's fake server.
func (h *linkHarness) secondMachine() *linkHarness {
	t := h.t
	t.Helper()
	m := &linkHarness{harness: newHarness(t), runner: jobs.NewMemory(jobs.Options{}), ts: h.ts, fake: h.fake, token: h.token}
	m.newLocal("bob")
	m.svc = m.newService()
	if _, err := m.svc.Connect(ctxT(t), m.connectRequest()); err != nil {
		t.Fatal(err)
	}
	return m
}

// connectTo connects h's service to another server, which replaces the
// connection, and returns the fake server behind it.
func (h *linkHarness) connectTo() (*testServer, *fakeServer) {
	h.t.Helper()
	ts := newTestServer(h.t, apigen.AuthTypeDummy)
	fake := newFakeServer(ts, h.clock.Now)
	if _, err := h.svc.Connect(ctxT(h.t), ConnectRequest{URL: ts.URL(), Username: "dev"}); err != nil {
		h.t.Fatal(err)
	}
	return ts, fake
}

// The details of an active link come from this machine's database: the
// link, its sync state with the counts, and the size of the copy. Nothing in
// them is a token or the user's email, and a project with no link has an
// empty list.
func TestListLinks(t *testing.T) {
	t.Parallel()
	h := newLinkHarnessAuth(t, apigen.AuthTypeOIDC)
	ctx := ctxT(t)

	q, _ := h.createProject("solo")
	if got := h.listLinks(q.ID); got == nil || len(got) != 0 {
		t.Fatalf("ListLinks of a project with no link = %#v, want an empty list", got)
	}
	_, err := h.svc.ListLinks(ctx, uuid.New())
	mustErr(t, err, local.ErrNotFound)

	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "numpy")
	h.refresh(p.ID)
	h.createVersion(p, "python >=3.12", "scipy >=1")

	links := h.listLinks(p.ID)
	if len(links) != 1 {
		t.Fatalf("%d links, want 1", len(links))
	}
	d := links[0]
	l := d.Link
	if !d.Active || l.ServerURL != h.row().URL || l.ServerProjectID != serverID || l.ServerProjectName != "demo" ||
		l.ProjectID != p.ID || l.Status != linkOK || l.StatusAt == nil || l.SyncedAt == nil || deref(l.LatestVersionID) != h.fake.line(serverID)[1] {
		t.Fatalf("link details %+v", d)
	}
	if d.ServerVersions != 2 {
		t.Errorf("ServerVersions = %d, want 2", d.ServerVersions)
	}
	want := h.sync(p.ID)
	if d.Sync == nil || !reflect.DeepEqual(d.Sync, want) {
		t.Fatalf("Sync = %+v, want GetSync's %+v", d.Sync, want)
	}
	if d.Sync.State != StateDiverged || d.Sync.Unpushed != 1 || len(d.Sync.Missing) != 1 {
		t.Fatalf("Sync = %+v, want diverged with one unpushed and one missing version", d.Sync)
	}
	_ = v1

	raw, err := json.Marshal(links)
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{h.token, alice.Email} {
		if strings.Contains(string(raw), secret) {
			t.Fatalf("the details carry %q: %s", secret, raw)
		}
	}
}

// A link to a server other than the connected one is inactive: it keeps
// its URL, the server project's ID and name, when its line was last read
// and how many versions its copy holds, and has no sync state. Connecting
// to its server again makes it active. After a disconnect every link is
// inactive and still listed. None of it uses the network.
func TestListLinksInactive(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	firstURL := h.row().URL
	p, _, serverA := h.linkedProject("demo")
	h.fake.commit(serverA, testManifest("demo", "numpy >=2"), "numpy")
	h.refresh(p.ID)
	before := h.linkOf(p.ID)

	_, fakeB := h.connectTo()
	serverB := fakeB.addProject("demo-b")
	fakeB.accept(serverB, fakeVersionOf(h.version(p.ID, "latest")))
	h.link(p, serverB)
	secondURL := h.row().URL

	links := h.listLinks(p.ID)
	if len(links) != 2 {
		t.Fatalf("%d links, want 2", len(links))
	}
	byURL := map[string]LinkDetails{}
	for _, d := range links {
		byURL[d.Link.ServerURL] = d
	}
	a, b := byURL[firstURL], byURL[secondURL]
	if a.Active || a.Sync != nil || !reflect.DeepEqual(a.Link, *before) || a.ServerVersions != 2 {
		t.Fatalf("inactive link %+v, want %+v with 2 versions and no sync state", a, *before)
	}
	if !b.Active || b.Sync == nil || b.Sync.State != StateInSync || b.Link.ServerProjectID != serverB || b.ServerVersions != 1 {
		t.Fatalf("active link %+v", b)
	}
	if got := []string{links[0].Link.ServerURL, links[1].Link.ServerURL}; !sort.StringsAreSorted(got) {
		t.Fatalf("links not ordered by server URL: %v", got)
	}

	// Back to the first server: its link is the active one.
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: firstURL, Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	for _, d := range h.listLinks(p.ID) {
		if d.Active != (d.Link.ServerURL == firstURL) || (d.Sync != nil) != d.Active {
			t.Fatalf("after connecting to the first server again: %+v", d)
		}
	}

	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	links = h.listLinks(p.ID)
	if len(links) != 2 {
		t.Fatalf("after a disconnect: %d links, want 2", len(links))
	}
	for _, d := range links {
		if d.Active || d.Sync != nil || d.Link.ServerProjectName == "" || d.Link.SyncedAt == nil {
			t.Fatalf("after a disconnect: %+v", d)
		}
	}
}

// A link whose server project is gone or no longer shared says so, with
// since when, and keeps the server project's name and the copy; its sync
// state is gone or denied.
func TestListLinksGoneAndDenied(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	gone, _, goneID := h.linkedProject("gone")
	denied, _, deniedID := h.linkedProject("denied")
	h.clock.Advance(time.Hour)
	h.fake.deleteProject(goneID)
	h.fake.deny(deniedID, true)
	if _, err := h.svc.Refresh(ctx, gone.ID); !errors.Is(err, ErrServerProjectGone) {
		t.Fatalf("Refresh = %v, want ErrServerProjectGone", err)
	}
	if _, err := h.svc.Refresh(ctx, denied.ID); !errors.Is(err, ErrForbidden) {
		t.Fatalf("Refresh = %v, want ErrForbidden", err)
	}
	for _, c := range []struct {
		id     uuid.UUID
		name   string
		status string
		state  ProjectState
	}{
		{gone.ID, "gone", linkGone, StateGone},
		{denied.ID, "denied", linkDenied, StateDenied},
	} {
		links := h.listLinks(c.id)
		if len(links) != 1 {
			t.Fatalf("%s: %d links", c.name, len(links))
		}
		d := links[0]
		if d.Link.Status != c.status || d.Link.StatusAt == nil || !d.Link.StatusAt.Equal(h.clock.Now()) ||
			d.Link.ServerProjectName != c.name || d.ServerVersions != 1 || d.Sync == nil || d.Sync.State != c.state {
			t.Fatalf("%s: %+v (sync %+v)", c.name, d, d.Sync)
		}
	}
}

// Unlink deletes the link with its whole copy (versions, tags and
// publication records, including those this machine sent) in one
// transaction, and nothing else: the versions, tags, files and installed
// environment here and the server project stay as they were. It makes no
// request. The project then reads as not linked, a version that was on the
// server can be deleted again, and the other links are untouched.
func TestUnlink(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, job, err := h.local.CreateProject(ctx, local.CreateProjectRequest{Description: "First version", Name: "demo", Manifest: testManifest("demo", "python >=3.12"), Install: true})
	if err != nil {
		t.Fatal(err)
	}
	h.wait(job)
	v1 := h.version(p.ID, "latest")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	if _, err := h.local.SetTag(ctx, local.SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))
	h.mustPush(PushRequest{ProjectID: p.ID})
	link := h.linkOf(p.ID)
	serverID := link.ServerProjectID
	// A teammate's record and version, and a tag set on the server.
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "quay.io", Repository: "acme/demo", Tag: "two", Digest: "sha256:2"}, v2.ID)
	h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2", "pandas >=2"), "pandas")
	h.fake.setTag(serverID, "edge", v2.ID)
	h.refresh(p.ID)
	if got := h.copyRows(link.ID); got != "*server.ServerVersion 3, *server.ServerTag 2, *server.ServerPublication 2, link 1" {
		t.Fatalf("the copy before Unlink: %s", got)
	}
	if got := h.copyPubs(link.ID); len(got) != 2 || !strings.HasSuffix(got[0], " true") || !strings.HasSuffix(got[1], " false") {
		t.Fatalf("records before Unlink: %v", got)
	}
	other, _, otherServer := h.linkedProject("other")
	otherLink := h.linkOf(other.ID)
	otherCopy := h.snapshot(otherLink.ID)

	localBefore := h.localState(p.ID)
	if !strings.Contains(localBefore, "true") {
		t.Fatalf("no version is installed:\n%s", localBefore)
	}
	dirBefore := dirBytes(t, p.Path)
	if _, err := os.Stat(filepath.Join(p.Path, ".pixi", "envs", "default")); err != nil {
		t.Fatalf("the environment is not installed: %v", err)
	}
	serverBefore := fmt.Sprint(h.fake.line(serverID), h.serverTags(serverID), h.serverPubs(serverID))
	calls := h.net.count(h.ts.host(), "")

	if err := h.unlink(link.ID); err != nil {
		t.Fatalf("Unlink: %v", err)
	}

	h.assertGone(link.ID)
	if n := h.net.count(h.ts.host(), ""); n != calls {
		t.Errorf("Unlink sent %d requests", n-calls)
	}
	if got := h.localState(p.ID); got != localBefore {
		t.Fatalf("Unlink changed the versions or tags here:\n%s\nwant\n%s", got, localBefore)
	}
	if got := dirBytes(t, p.Path); got != dirBefore {
		t.Fatalf("Unlink changed the project directory:\n%s\nwant\n%s", got, dirBefore)
	}
	if got := fmt.Sprint(h.fake.line(serverID), h.serverTags(serverID), h.serverPubs(serverID)); got != serverBefore {
		t.Fatalf("the server project changed: %s, was %s", got, serverBefore)
	}
	if got := h.snapshot(otherLink.ID); got != otherCopy || h.linkCount(other.ID) != 1 {
		t.Fatalf("another project's link changed:\n%s\nwas\n%s", got, otherCopy)
	}
	if len(h.fake.line(otherServer)) != 1 {
		t.Fatal("another server project changed")
	}

	if got := h.listLinks(p.ID); len(got) != 0 {
		t.Fatalf("ListLinks after Unlink = %+v", got)
	}
	ps := h.sync(p.ID)
	if ps.State != StateNotLinked || ps.Link != nil {
		t.Fatalf("GetSync after Unlink = %+v", ps)
	}
	for _, r := range h.rows(p.ID) {
		if r.State != "" || r.Server != nil || r.Version == nil {
			t.Fatalf("a version row after Unlink: %+v", r)
		}
	}
	if _, err := h.svc.Refresh(ctx, p.ID); !errors.Is(err, ErrNotLinked) {
		t.Fatalf("Refresh after Unlink = %v, want ErrNotLinked", err)
	}

	// The version on the server can be deleted here now.
	if err := h.local.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}); err != nil {
		t.Fatalf("deleting a version that was on the server, after Unlink: %v", err)
	}

	// A link is removed once.
	mustErr(t, h.unlink(link.ID), ErrLinkNotFound)
	mustErr(t, h.unlink(uuid.New()), ErrLinkNotFound)
}

// Unlink removes a link whatever its state and whatever the connection:
// connected or not, an active or inactive link, and one the last refresh
// found gone or denied.
func TestUnlinkStates(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		setup func(h *linkHarness, projectID uuid.UUID, serverID string)
	}{
		{"ok", func(*linkHarness, uuid.UUID, string) {}},
		{"disconnected", func(h *linkHarness, _ uuid.UUID, _ string) {
			if err := h.svc.Disconnect(ctxT(h.t)); err != nil {
				h.t.Fatal(err)
			}
		}},
		{"inactive", func(h *linkHarness, _ uuid.UUID, _ string) { h.connectTo() }},
		{"gone", func(h *linkHarness, projectID uuid.UUID, serverID string) {
			h.fake.deleteProject(serverID)
			h.refreshErr(projectID, ErrServerProjectGone)
		}},
		{"denied", func(h *linkHarness, projectID uuid.UUID, serverID string) {
			h.fake.deny(serverID, true)
			h.refreshErr(projectID, ErrForbidden)
		}},
		{"gone while disconnected", func(h *linkHarness, projectID uuid.UUID, serverID string) {
			h.fake.deleteProject(serverID)
			h.refreshErr(projectID, ErrServerProjectGone)
			if err := h.svc.Disconnect(ctxT(h.t)); err != nil {
				h.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, _, serverID := h.linkedProject("demo")
			h.fake.setTag(serverID, "stable", h.fake.line(serverID)[0])
			h.refresh(p.ID)
			link := h.linkOf(p.ID)
			c.setup(h, p.ID, serverID)
			before := h.localState(p.ID)
			if err := h.unlink(link.ID); err != nil {
				t.Fatalf("Unlink: %v", err)
			}
			h.assertGone(link.ID)
			if got := h.localState(p.ID); got != before {
				t.Fatalf("Unlink changed the versions here:\n%s\nwant\n%s", got, before)
			}
		})
	}
}

// refreshErr refreshes the project and fails the test unless the error is
// want.
func (h *linkHarness) refreshErr(projectID uuid.UUID, want error) {
	h.t.Helper()
	_, err := h.svc.Refresh(ctxT(h.t), projectID)
	mustErr(h.t, err, want)
}

// Unlink is refused while a job of the project is pending or running (any
// job, not only a push), and works once the project is idle. A job of
// another project does not stand in the way.
func TestUnlinkBusy(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, _, _ := h.linkedProject("demo", "python >=3.12")
	h.createVersion(p, "python >=3.12", "numpy >=2")
	link := h.linkOf(p.ID)
	other, _ := h.createProject("other")

	release := make(chan struct{})
	held, err := h.local.SubmitWhenIdle(ctx, p.ID, func() (*local.IdleJob, error) {
		return &local.IdleJob{Type: jobs.TypePublish, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	push, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID})
	if err != nil || push.Status != jobs.StatusPending {
		t.Fatalf("Push behind a running job = %+v, %v", push, err)
	}
	otherRelease := make(chan struct{})
	otherJob, err := h.local.SubmitWhenIdle(ctx, other.ID, func() (*local.IdleJob, error) {
		return &local.IdleJob{Type: jobs.TypePublish, Run: func(context.Context, io.Writer) error { <-otherRelease; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var busy *local.BusyError
	err = h.unlink(link.ID)
	if !errors.As(err, &busy) || !errors.Is(err, local.ErrProjectBusy) || len(busy.JobIDs) != 2 {
		t.Fatalf("Unlink with a running job and a pending push = %v, want a BusyError naming both", err)
	}
	if got := h.copyRows(link.ID); got == noRows {
		t.Fatal("a refused Unlink removed the link")
	}

	// The running push holds Unlink off too.
	pushing := make(chan struct{})
	resume := make(chan struct{})
	h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) {
		close(pushing)
		<-resume
	})
	close(release)
	h.wait(held)
	wait(t, pushing, "the push to send its version")
	if err := h.unlink(link.ID); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != push.ID {
		t.Fatalf("Unlink during a push = %v, want a BusyError naming the push", err)
	}
	close(resume)
	h.wait(push)
	h.net.onRequest(nil)

	if err := h.unlink(link.ID); err != nil {
		t.Fatalf("Unlink once the project is idle, with another project's job running: %v", err)
	}
	h.assertGone(link.ID)
	close(otherRelease)
	h.wait(otherJob)
}

// A refresh that read the server while the link was removed fails cleanly
// and brings back no row of it: not the copy of the line, not the files it
// fetches afterwards, and not the status of a project it found gone.
func TestUnlinkDuringRefresh(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		// method and suffix name the request before which the link is
		// removed.
		method, suffix string
		// gone deletes the server project too.
		gone bool
		want error
	}{
		{"before the copy is written", http.MethodGet, "/versions", false, ErrNotLinked},
		{"before the files are fetched", http.MethodGet, "", false, nil},
		{"before a refresh finds the project gone", http.MethodGet, "/tags", true, ErrServerProjectGone},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, _, serverID := h.linkedProject("demo")
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "numpy")
			h.fake.setTag(serverID, "stable", h.fake.line(serverID)[0])
			h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}, h.fake.line(serverID)[0])
			if c.gone {
				h.fake.deleteProject(serverID)
			}
			link := h.linkOf(p.ID)
			suffix := c.suffix
			if suffix == "" {
				// The files of the teammate's version.
				suffix = "/versions/" + h.fake.line(serverID)[1]
			}
			var unlinkErr error
			h.onPush(c.method, suffix, 1, func(*http.Request) {
				unlinkErr = h.svc.Unlink(context.Background(), link.ID)
			})
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			h.net.onRequest(nil)
			if unlinkErr != nil {
				t.Fatalf("Unlink during the refresh: %v", unlinkErr)
			}
			if c.want == nil && err != nil || c.want != nil && !errors.Is(err, c.want) {
				t.Fatalf("Refresh = %v, want %v", err, c.want)
			}
			h.assertGone(link.ID)
			if n := h.linkCount(p.ID); n != 0 {
				t.Fatalf("%d links after the refresh", n)
			}
		})
	}
}

// A push that writes the copy of a link that is removed meanwhile, which
// another process could do since Unlink here waits for the push, fails
// with ErrNotLinked and brings back no row: neither the tag it sent nor
// the publication record. A push that removed a record fails the same way.
func TestPushAfterLinkRemoved(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name           string
		method, suffix string
	}{
		{"tag", http.MethodPut, "/tags/stable"},
		{"publication record", http.MethodPut, "/publications"},
		{"publication record removed", http.MethodDelete, "/publications"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			ctx := ctxT(t)
			p, v1, _ := h.linkedProject("demo")
			link := h.linkOf(p.ID)
			switch c.name {
			case "tag":
				if _, err := h.local.SetTag(ctx, local.SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v1.ID}); err != nil {
					t.Fatal(err)
				}
			case "publication record":
				h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))
			default:
				// A record this machine sent, no longer published here.
				h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))
				h.mustPush(PushRequest{ProjectID: p.ID})
				h.setRefs(p.ID)
			}
			h.onPush(c.method, c.suffix, 1, func(*http.Request) {
				// Another process removes the link, as Unlink does.
				if err := h.db.Transaction(func(tx *gorm.DB) error { return deleteLink(tx, link.ID) }); err != nil {
					t.Error(err)
				}
			})
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			h.net.onRequest(nil)
			mustErr(t, err, ErrNotLinked)
			h.assertGone(link.ID)
		})
	}
}

// Unlink and the delete of the project run one after the other: whichever
// comes second finds the link gone (ErrLinkNotFound) or deletes the project
// with no link. Nothing of the link is left either way.
func TestUnlinkRacesProjectDelete(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	for i := range 8 {
		p, _, _ := h.linkedProject(fmt.Sprintf("demo-%d", i))
		link := h.linkOf(p.ID)
		var wg sync.WaitGroup
		var unlinkErr, deleteErr error
		wg.Add(2)
		go func() {
			defer wg.Done()
			unlinkErr = h.svc.Unlink(ctx, link.ID)
		}()
		go func() {
			defer wg.Done()
			_, deleteErr = h.local.DeleteProject(ctx, p.ID, local.DeleteProjectOptions{})
		}()
		wg.Wait()
		if deleteErr != nil {
			t.Fatalf("DeleteProject: %v", deleteErr)
		}
		if unlinkErr != nil && !errors.Is(unlinkErr, ErrLinkNotFound) {
			t.Fatalf("Unlink: %v, want nil or ErrLinkNotFound", unlinkErr)
		}
		h.assertGone(link.ID)
	}
	// The order that is certain: the project first.
	p, _, _ := h.linkedProject("last")
	link := h.linkOf(p.ID)
	if _, err := h.local.DeleteProject(ctx, p.ID, local.DeleteProjectOptions{}); err != nil {
		t.Fatal(err)
	}
	mustErr(t, h.unlink(link.ID), ErrLinkNotFound)
}

// A push after Unlink takes the first-push path: it creates a new server
// project with the whole chain and links to it, and leaves the old server
// project as it was. Under the old project's name, while the old project
// still exists with the same first version, the server takes the push as a
// first push sent again (its spec answers 200 with that project), so the
// project is linked to the old server project again.
func TestPushAfterUnlink(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	h.mustPush(PushRequest{ProjectID: p.ID})
	old := h.linkOf(p.ID)
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	if err := h.unlink(old.ID); err != nil {
		t.Fatal(err)
	}

	check, err := h.svc.CheckPush(ctx, PushRequest{ProjectID: p.ID, ServerName: "demo-new"})
	if err != nil {
		t.Fatal(err)
	}
	if !check.CreatesProject || !reflect.DeepEqual(check.Versions, []string{v1.ID, v2.ID}) {
		t.Fatalf("CheckPush after Unlink = %+v, want a first push of the whole chain", check)
	}
	created := h.fake.count("createProject")
	h.mustPush(PushRequest{ProjectID: p.ID, ServerName: "demo-new"})
	if n := h.fake.count("createProject"); n != created+1 {
		t.Fatalf("the push after Unlink sent %d first pushes, want 1", n-created)
	}
	link := h.linkOf(p.ID)
	if link.ID == old.ID || link.ServerProjectID == old.ServerProjectID || link.ServerProjectName != "demo-new" {
		t.Fatalf("link after the push %+v, old %+v", *link, *old)
	}
	if got := h.fake.line(link.ServerProjectID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID}) {
		t.Fatalf("new server project's line %v", got)
	}
	if got := h.fake.line(old.ServerProjectID); !reflect.DeepEqual(got, []string{v1.ID}) {
		t.Fatalf("the old server project changed: %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}

	// Under the old name, with the old project still there.
	if err := h.unlink(link.ID); err != nil {
		t.Fatal(err)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	again := h.linkOf(p.ID)
	if again.ServerProjectID != old.ServerProjectID {
		t.Fatalf("pushed under the old name: linked to %s, want the old project %s", again.ServerProjectID, old.ServerProjectID)
	}
	if got := h.fake.line(old.ServerProjectID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID}) {
		t.Fatalf("the old server project's line %v", got)
	}
	if n := len(h.fakeProjectsNamed("demo")); n != 1 {
		t.Fatalf("%d projects named demo", n)
	}
}

// Two machines: a teammate deletes the server project; this machine's
// refresh marks the link gone and the details show it; the user removes
// the link, and a push creates a new server project under the same name.
// The teammate's link still names the deleted project, and their refresh
// finds it gone.
func TestUnlinkAfterProjectDeleted(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	h.mustPush(PushRequest{ProjectID: p.ID})
	old := h.linkOf(p.ID)

	bob := h.secondMachine()
	q, _ := bob.createProject("demo-copy", "python >=3.12")
	bob.link(q, old.ServerProjectID)
	bobLink := bob.linkOf(q.ID)

	// The teammate deletes the project on the server.
	h.fake.deleteProject(old.ServerProjectID)
	h.clock.Advance(time.Minute)
	if _, err := h.svc.Refresh(ctx, p.ID); !errors.Is(err, ErrServerProjectGone) {
		t.Fatalf("Refresh = %v, want ErrServerProjectGone", err)
	}
	links := h.listLinks(p.ID)
	if len(links) != 1 || links[0].Link.Status != linkGone || links[0].Link.StatusAt == nil ||
		links[0].Link.ServerProjectName != "demo" || links[0].Sync == nil || links[0].Sync.State != StateGone {
		t.Fatalf("details after the delete: %+v", links)
	}
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrServerProjectGone) {
		t.Fatalf("push to the gone project = %v, want ErrServerProjectGone", err)
	}
	before := h.localState(p.ID)

	if err := h.unlink(links[0].Link.ID); err != nil {
		t.Fatalf("Unlink: %v", err)
	}
	h.assertGone(old.ID)
	if got := h.localState(p.ID); got != before {
		t.Fatalf("Unlink changed the versions here:\n%s\nwant\n%s", got, before)
	}

	h.mustPush(PushRequest{ProjectID: p.ID})
	link := h.linkOf(p.ID)
	if link.ServerProjectID == old.ServerProjectID || link.ServerProjectName != "demo" || link.Status != linkOK {
		t.Fatalf("link after the push: %+v", *link)
	}
	if got := h.fake.line(link.ServerProjectID); !reflect.DeepEqual(got, []string{v1.ID}) {
		t.Fatalf("the new server project's line %v", got)
	}

	// The teammate's link is where it was.
	if got := bob.linkOf(q.ID); got.ID != bobLink.ID || got.ServerProjectID != old.ServerProjectID {
		t.Fatalf("the teammate's link %+v, want the old project %s", *got, old.ServerProjectID)
	}
	if _, err := bob.svc.Refresh(ctx, q.ID); !errors.Is(err, ErrServerProjectGone) {
		t.Fatalf("the teammate's refresh = %v, want ErrServerProjectGone", err)
	}
}

// CountLinkedProjects counts the local projects linked to a project on a
// server, active links or not, from this machine's database. The URL is
// normalized first.
func TestCountLinkedProjects(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	first := h.row().URL
	count := func(url string) int {
		t.Helper()
		h.net.forbid.Store(true)
		defer h.net.forbid.Store(false)
		n, err := h.svc.CountLinkedProjects(ctx, url)
		if err != nil {
			t.Fatalf("CountLinkedProjects(%s): %v", url, err)
		}
		return n
	}
	if n := count(first); n != 0 {
		t.Fatalf("no link: %d", n)
	}
	a, _, _ := h.linkedProject("a")
	h.linkedProject("b")
	h.createProject("c")
	_, fakeB := h.connectTo()
	second := h.row().URL
	serverB := fakeB.addProject("a")
	fakeB.accept(serverB, fakeVersionOf(h.version(a.ID, "latest")))
	h.link(a, serverB)

	if n := count(first); n != 2 {
		t.Errorf("projects linked to the first server: %d, want 2", n)
	}
	if n := count(strings.ToUpper(first) + "/"); n != 2 {
		t.Errorf("the first server's URL as typed: %d, want 2", n)
	}
	if n := count(second); n != 1 {
		t.Errorf("projects linked to the second server: %d, want 1", n)
	}
	if n := count("https://elsewhere.example.com"); n != 0 {
		t.Errorf("another server: %d", n)
	}
	_, err := h.svc.CountLinkedProjects(ctx, "https://user:secret@example.com")
	mustErr(t, err, ErrInvalidURL)
}

// The details of a link carry the server project as the copy of the
// server project list holds it, with its owners and the user's role, with
// no request to the server. They have none while the copy does not hold
// it, and none for a link that is not active.
func TestListLinksServerProject(t *testing.T) {
	t.Parallel()
	h := newListHarness(t, apigen.AuthTypeDummy)
	ctx := ctxT(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	if d := h.listLinks(p.ID)[0]; d.ServerProject != nil {
		t.Fatalf("server project %+v before the list holds it", *d.ServerProject)
	}
	h.list.setRole(serverID, apigen.RoleEdit)
	h.list.setOwners(serverID, userOwner(apigen.UserRef{ID: uuid.NewString(), Username: "carol"}))
	h.mustRefresh()
	d := h.listLinks(p.ID)[0]
	if sp := d.ServerProject; sp == nil || sp.ID != serverID || sp.Name != "demo" || sp.Role != RoleEdit ||
		!reflect.DeepEqual(ownerNames(sp.Owners), []string{"carol"}) || sp.LatestVersionID != h.fake.line(serverID)[0] {
		t.Fatalf("server project %+v", sp)
	}

	// The project is no longer listed: the details have no server project.
	h.fake.deny(serverID, true)
	h.mustRefresh()
	if d := h.listLinks(p.ID)[0]; d.ServerProject != nil {
		t.Fatalf("server project %+v after the list dropped it", *d.ServerProject)
	}
	h.fake.deny(serverID, false)
	h.mustRefresh()

	// Another server, and no connection: the link is inactive, with no
	// server project.
	h.connectTo()
	if d := h.listLinks(p.ID)[0]; d.Active || d.ServerProject != nil {
		t.Fatalf("inactive link %+v", d)
	}
	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	if d := h.listLinks(p.ID)[0]; d.Active || d.ServerProject != nil {
		t.Fatalf("link after a disconnect %+v", d)
	}
}

// switchConnectionAfterLinksRead changes the stored connection's URL to
// another server's once, after the links of a project were read: at the
// first query that runs outside a transaction after the query of
// client_project_links, so the change is not made under a transaction of
// the reader.
func (h *linkHarness) switchConnectionAfterLinksRead(otherURL string) (switched *atomic.Bool) {
	h.t.Helper()
	var linksRead, done atomic.Bool
	switched = &atomic.Bool{}
	err := h.db.Callback().Query().Before("gorm:query").Register("test:switch_connection", func(db *gorm.DB) {
		if done.Load() {
			return
		}
		if db.Statement.Table == (ProjectLink{}).TableName() {
			linksRead.Store(true)
			return
		}
		if _, inTx := db.Statement.ConnPool.(gorm.TxCommitter); !linksRead.Load() || inTx {
			return
		}
		done.Store(true)
		if err := db.Session(&gorm.Session{NewDB: true}).Exec("UPDATE client_server_connections SET url = ?", otherURL).Error; err != nil {
			h.t.Errorf("switching the connection: %v", err)
			return
		}
		switched.Store(true)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = h.db.Callback().Query().Remove("test:switch_connection") })
	return switched
}

// A connection that changes while ListLinks reads never drops a link from
// the answer: the links are read again, and the link is listed as the
// connection now has it, inactive, with the size of its copy.
func TestListLinksConnectionChangesDuringTheRead(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _, _ := h.linkedProject("demo")
	h.fake.commit(h.linkOf(p.ID).ServerProjectID, testManifest("demo", "numpy >=2"), "numpy")
	h.refresh(p.ID)
	link := h.linkOf(p.ID)

	switched := h.switchConnectionAfterLinksRead("http://elsewhere.example")
	links, err := h.svc.ListLinks(ctxT(t), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !switched.Load() {
		t.Fatal("the connection was not switched during the read")
	}
	if len(links) != 1 {
		t.Fatalf("ListLinks = %+v, want the project's link", links)
	}
	d := links[0]
	if d.Link.ID != link.ID || d.Active || d.Sync != nil || d.ServerProject != nil || d.ServerVersions != 2 {
		t.Fatalf("link read while the connection changed: %+v", d)
	}
}

// afterSyncComputed runs f, times times, while ListLinks runs, each time
// after the sync state of the active link was read: at the first query
// outside a transaction after a query of the copy's publication records,
// which loadView reads in its transaction. f runs outside any transaction
// of the reader. It returns how many times f ran.
func (h *linkHarness) afterSyncComputed(times int32, f func()) (ran *atomic.Int32) {
	h.t.Helper()
	var viewRead, busy atomic.Bool
	ran = &atomic.Int32{}
	err := h.db.Callback().Query().Before("gorm:query").Register("test:after_sync", func(db *gorm.DB) {
		if busy.Load() || ran.Load() >= times {
			return
		}
		if db.Statement.Table == (ServerPublication{}).TableName() {
			viewRead.Store(true)
			return
		}
		if _, inTx := db.Statement.ConnPool.(gorm.TxCommitter); !viewRead.Load() || inTx {
			return
		}
		busy.Store(true)
		viewRead.Store(false)
		f()
		ran.Add(1)
		busy.Store(false)
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { _ = h.db.Callback().Query().Remove("test:after_sync") })
	return ran
}

// A link removed, or removed and made again by a first push, after
// ListLinks computed its sync state is not listed: the links are read
// again, and the answer is the project's links as they are, the new link
// active with its own sync state.
func TestListLinksLinkChangesDuringTheRead(t *testing.T) {
	t.Parallel()
	for _, replaced := range []bool{false, true} {
		name := "removed"
		if replaced {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, _, serverID := h.linkedProject("demo")
			h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "numpy")
			h.refresh(p.ID)
			old := h.linkOf(p.ID)

			var made *ProjectLink
			ran := h.afterSyncComputed(1, func() {
				if err := h.svc.Unlink(context.Background(), old.ID); err != nil {
					t.Errorf("Unlink: %v", err)
					return
				}
				if replaced {
					h.withDB(func(tx *gorm.DB) error {
						var err error
						made, err = createLink(tx, newLink{ProjectID: p.ID, ServerURL: old.ServerURL, ServerProjectID: uuid.NewString(), ServerProjectName: "demo"}, h.clock.Now())
						return err
					})
				}
			})
			links, err := h.svc.ListLinks(ctxT(t), p.ID)
			if err != nil {
				t.Fatal(err)
			}
			if ran.Load() != 1 {
				t.Fatal("the link did not change during the read")
			}
			if !replaced {
				if len(links) != 0 {
					t.Fatalf("ListLinks = %+v, want no link", links)
				}
				return
			}
			if len(links) != 1 {
				t.Fatalf("ListLinks = %+v, want the new link", links)
			}
			d := links[0]
			if d.Link.ID != made.ID || !d.Active || d.Sync == nil || d.Sync.Link == nil || d.Sync.Link.ID != made.ID || d.ServerVersions != 0 {
				t.Fatalf("the new link: %+v", d)
			}
		})
	}
}

// Links that change during every read make ListLinks fail after three
// reads, with an error that says to list them again.
func TestListLinksKeepChanging(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _, _ := h.linkedProject("demo")
	ran := h.afterSyncComputed(3, func() {
		link := h.linkOf(p.ID)
		h.withDB(func(tx *gorm.DB) error {
			if err := deleteLink(tx, link.ID); err != nil {
				return err
			}
			_, err := createLink(tx, newLink{ProjectID: p.ID, ServerURL: link.ServerURL, ServerProjectID: link.ServerProjectID, ServerProjectName: "demo"}, h.clock.Now())
			return err
		})
	})
	if _, err := h.svc.ListLinks(ctxT(t), p.ID); !errors.Is(err, errLinksChanged) || !errors.Is(err, ErrConcurrentChange) || !strings.Contains(err.Error(), "list them again") {
		t.Fatalf("ListLinks = %v, want errLinksChanged, an ErrConcurrentChange", err)
	}
	if ran.Load() != 3 {
		t.Fatalf("the links changed %d times, want 3", ran.Load())
	}
	if links := h.listLinks(p.ID); len(links) != 1 || !links[0].Active {
		t.Fatalf("ListLinks once they stopped changing = %+v", links)
	}
}
