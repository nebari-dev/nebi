package server

import (
	"errors"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// setTag puts a tag on a version here, moving it when it is elsewhere.
func (h *linkHarness) setTag(p *local.Project, name, versionID string) {
	h.t.Helper()
	if _, err := h.local.SetTag(ctxT(h.t), local.SetTagRequest{ProjectID: p.ID, Name: name, VersionID: versionID, Move: true}); err != nil {
		h.t.Fatal(err)
	}
}

// deleteTag removes a tag here.
func (h *linkHarness) deleteTag(p *local.Project, name string) {
	h.t.Helper()
	if err := h.local.DeleteTag(ctxT(h.t), local.DeleteTagRequest{ProjectID: p.ID, Name: name}); err != nil {
		h.t.Fatal(err)
	}
}

// A tag set, moved or removed here goes to the server with the next push,
// also when there is no version to push, as a compare and set on where the
// copy has it; it is then in sync. "latest" is never sent.
func TestPushTags(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	link := h.linkOf(p.ID)

	h.setTag(p, "stable", v1.ID)
	if got := tagsOf(h.sync(p.ID)); !reflect.DeepEqual(got, []string{tagLine("stable", TagChangedHere, v1.ID, "")}) {
		t.Fatalf("tags before the push %v", got)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(v1.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	if ps := h.sync(p.ID); len(ps.Tags) != 0 || ps.TagsDiverged {
		t.Fatalf("after setting stable: %+v", ps)
	}

	// Moved here onto a version pushed in the same push.
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setTag(p, "stable", v2.ID)
	check, err := h.svc.CheckPush(ctxT(t), PushRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(check.TagChanges, []TagSync{{Name: "stable", State: TagChangedHere, VersionID: v2.ID, ServerVersionID: v1.ID}}) || len(check.TagConflicts) != 0 {
		t.Fatalf("CheckPush %+v", check)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(v2.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	var row ServerTag
	if err := h.db.Where("link_id = ? AND name = ?", link.ID, "stable").First(&row).Error; err != nil || deref(row.VersionID) != v2.ID || deref(row.SyncedVersionID) != v2.ID {
		t.Fatalf("copy row %+v, %v", row, err)
	}

	// Removed here.
	h.deleteTag(p, "stable")
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverTags(serverID); len(got) != 0 {
		t.Fatalf("server tags %v", got)
	}
	var n int64
	h.db.Model(&ServerTag{}).Where("link_id = ?", link.ID).Count(&n)
	if n != 0 {
		t.Fatalf("%d tag rows after the removal", n)
	}

	// A tag on an unpushed version this push leaves out stays here.
	v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	v4 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1")
	h.setTag(p, "next", v4.ID)
	h.setTag(p, "three", v3.ID)
	h.mustPush(PushRequest{ProjectID: p.ID, VersionID: v3.ID})
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"three " + local.ShortID(v3.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	if got := tagsOf(h.sync(p.ID)); !reflect.DeepEqual(got, []string{tagLine("next", TagChangedHere, v4.ID, "")}) {
		t.Fatalf("tags %v", got)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"next " + local.ShortID(v4.ID), "three " + local.ShortID(v3.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	for _, tag := range h.serverTags(serverID) {
		if strings.HasPrefix(tag, local.LatestTag+" ") {
			t.Fatal("latest was sent")
		}
	}
}

// A tag that changed here and on the server since the two agreed is a
// conflict: a push without OverwriteTags fails before it sends anything,
// and with it the tag is overwritten.
func TestPushTagConflict(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setTag(p, "stable", v2.ID)
	h.mustPush(PushRequest{ProjectID: p.ID})

	// A teammate moves stable back to v1, and it is removed here; a new
	// version waits to be pushed.
	h.fake.setTag(serverID, "stable", v1.ID)
	h.deleteTag(p, "stable")
	v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	before := h.localState(p.ID)
	pushes, deletes := h.fake.count("pushVersion"), h.fake.count("deleteTag")

	check, err := h.svc.CheckPush(ctxT(t), PushRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	conflict := TagSync{Name: "stable", State: TagConflict, ServerVersionID: v1.ID}
	if !reflect.DeepEqual(check.TagConflicts, []TagSync{conflict}) || !reflect.DeepEqual(check.TagChanges, []TagSync{conflict}) {
		t.Fatalf("CheckPush %+v", check)
	}
	err = h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	var tc *TagConflictError
	if !errors.As(err, &tc) || !errors.Is(err, ErrTagConflict) || !reflect.DeepEqual(tc.Tags, []TagSync{conflict}) || !strings.Contains(err.Error(), "stable") {
		t.Fatalf("push = %v, want a TagConflictError naming stable", err)
	}
	if h.fake.count("pushVersion") != pushes || h.fake.count("deleteTag") != deletes {
		t.Fatal("a push refused for a tag conflict sent something")
	}
	if h.localState(p.ID) != before {
		t.Fatal("the refused push changed the versions here")
	}

	h.mustPush(PushRequest{ProjectID: p.ID, OverwriteTags: true})
	if got := h.serverTags(serverID); len(got) != 0 {
		t.Fatalf("server tags %v", got)
	}
	if got := h.fake.line(serverID); got[len(got)-1] != v3.ID {
		t.Fatalf("server line %v", got)
	}
	if ps := h.sync(p.ID); len(ps.Tags) != 0 || ps.State != StateInSync {
		t.Fatalf("after the overwrite: %+v", ps)
	}
}

// A tag a teammate changes between the refresh and the push is refused by
// the server. The versions and the other tags still go; the push fails
// naming the tag, OverwriteTags or not, and the copy shows the conflict.
func TestPushTagChangedDuringThePush(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	h.setTag(p, "stable", v1.ID)
	h.mustPush(PushRequest{ProjectID: p.ID})

	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setTag(p, "stable", v2.ID)
	h.setTag(p, "prod", v2.ID)
	h.onPush(http.MethodPut, "/tags/stable", 1, func(*http.Request) { h.fake.setTag(serverID, "stable", "") })
	err := h.pushNow(PushRequest{ProjectID: p.ID, OverwriteTags: true}, nil)
	h.net.onRequest(nil)
	var tc *TagConflictError
	if !errors.As(err, &tc) || len(tc.Tags) != 1 || tc.Tags[0].Name != "stable" || tc.Tags[0].ServerVersionID != "" || tc.Tags[0].VersionID != v2.ID {
		t.Fatalf("push = %v, want a TagConflictError naming stable", err)
	}
	if got := h.fake.line(serverID); len(got) != 2 || got[1] != v2.ID {
		t.Fatalf("server line %v", got)
	}
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"prod " + local.ShortID(v2.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	if got := tagsOf(h.sync(p.ID)); !reflect.DeepEqual(got, []string{tagLine("stable", TagConflict, v2.ID, "")}) {
		t.Fatalf("tags after the push %v", got)
	}
}

// Publication records: a record of a version already on the server is set
// by the next push, with no version to push; an unpublished one is
// removed; a teammate's record is never removed; a record of a version
// this push leaves out is not sent; and a record the server refuses does
// not stop the rest.
func TestPushPublications(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	link := h.linkOf(p.ID)

	mine := ref(v1.ID, "acme/demo", "one")
	h.setRefs(p.ID, mine)
	if ps := h.sync(p.ID); ps.PublicationsToSend != 1 {
		t.Fatalf("before the push: %+v", ps)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverPubs(serverID); !reflect.DeepEqual(got, []string{"ghcr.io/acme/demo:one " + local.ShortID(v1.ID) + " sha256:oooooooo"}) {
		t.Fatalf("server records %v", got)
	}
	if got := h.copyPubs(link.ID); !reflect.DeepEqual(got, []string{"ghcr.io/acme/demo:one " + local.ShortID(v1.ID) + " sha256:oooooooo true"}) {
		t.Fatalf("copy records %v", got)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 {
		t.Fatalf("after the push: %+v", ps)
	}

	// A teammate's record, and ours unpublished here.
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "quay.io", Repository: "team/demo", Tag: "x", Digest: "sha256:xx"}, v1.ID)
	h.setRefs(p.ID)
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverPubs(serverID); !reflect.DeepEqual(got, []string{"quay.io/team/demo:x " + local.ShortID(v1.ID) + " sha256:xx"}) {
		t.Fatalf("server records %v", got)
	}
	if got := h.copyPubs(link.ID); !reflect.DeepEqual(got, []string{"quay.io/team/demo:x " + local.ShortID(v1.ID) + " sha256:xx false"}) {
		t.Fatalf("copy records %v", got)
	}
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("push with only a teammate's record = %v, want ErrNothingToPush", err)
	}

	// A record of a version that is not pushed now is not sent.
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setRefs(p.ID, ref(v2.ID, "acme/demo", "two"))
	if err := h.pushNow(PushRequest{ProjectID: p.ID, VersionID: v1.ID}, nil); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("push of v1 = %v, want ErrNothingToPush", err)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 1 {
		t.Fatalf("the record of v2 is not counted: %+v", ps)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverPubs(serverID); len(got) != 2 {
		t.Fatalf("server records %v", got)
	}

	// The server refuses a record; the tag and the removal still go, the
	// push fails with the refusal, and the next push sends the record.
	h.setRefs(p.ID, ref(v1.ID, "acme/demo", "again"))
	h.setTag(p, "stable", v2.ID)
	h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
		if op == "setPublication" {
			return &refusal{status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": v1.ID}}
		}
		return nil
	})
	err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	var se *ServerError
	if !errors.As(err, &se) || se.Status != http.StatusNotFound || errors.Is(err, ErrServerProjectGone) {
		t.Fatalf("push = %v, want the server's refusal of the record", err)
	}
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(v2.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	if got := h.serverPubs(serverID); !reflect.DeepEqual(got, []string{"quay.io/team/demo:x " + local.ShortID(v1.ID) + " sha256:xx"}) {
		t.Fatalf("server records %v", got)
	}
	if ps := h.sync(p.ID); ps.PublicationsToSend != 1 || ps.State != StateInSync || h.linkOf(p.ID).Status != linkOK {
		t.Fatalf("after the refused record: %+v", ps)
	}
	h.fake.setRefuse(nil)
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.serverPubs(serverID); len(got) != 2 {
		t.Fatalf("server records %v", got)
	}
}

// Connection and link states: no connection, expired credentials, a user
// who cannot edit the project, a project gone or no longer shared, and a
// server that cannot be reached. Each fails the push and leaves the copy
// and the versions here as they were, with the link marked only when the
// project is gone or cannot be viewed.
func TestPushConnectionAndLinkStates(t *testing.T) {
	t.Parallel()

	t.Run("not connected", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _ := h.createProject("demo", "python >=3.12")
		if err := h.svc.Disconnect(ctxT(t)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.Push(ctxT(t), PushRequest{ProjectID: p.ID}); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("Push = %v", err)
		}
		if _, err := h.svc.CheckPush(ctxT(t), PushRequest{ProjectID: p.ID}); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("CheckPush = %v", err)
		}
	})

	t.Run("auth expired", func(t *testing.T) {
		t.Parallel()
		h := realClock(newLinkHarnessAuth(t, apigen.AuthTypeOIDC))
		p, _, _ := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		link := h.linkOf(p.ID)
		before, here := h.snapshot(link.ID), h.localState(p.ID)
		h.ts.revoke(h.token)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrAuthExpired) {
			t.Fatalf("push = %v, want ErrAuthExpired", err)
		}
		if h.snapshot(link.ID) != before || h.localState(p.ID) != here {
			t.Fatal("the push changed the copy or the versions")
		}
	})

	t.Run("cannot edit", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, v1, serverID := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
			if op == "pushVersion" || op == "setTag" {
				return &refusal{status: http.StatusForbidden, code: apigen.ErrorCodeForbidden}
			}
			return nil
		})
		link := h.linkOf(p.ID)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrForbidden) {
			t.Fatalf("push = %v, want ErrForbidden", err)
		}
		if l := h.linkOf(p.ID); l.Status != linkOK {
			t.Fatalf("a refused write marked the link %s", l.Status)
		}
		if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID}) {
			t.Fatalf("copy %v", got)
		}
		// A tag change alone is refused the same way.
		h.setTag(p, "stable", v1.ID)
		if err := h.pushNow(PushRequest{ProjectID: p.ID, VersionID: v1.ID}, nil); !errors.Is(err, ErrForbidden) {
			t.Fatalf("push of a tag = %v, want ErrForbidden", err)
		}
		if ps := h.sync(p.ID); ps.State != StateAhead || ps.Link.Status != linkOK || len(h.serverTags(serverID)) != 0 {
			t.Fatalf("after the refused tag: %+v", ps)
		}
	})

	t.Run("gone", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, v1, serverID := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		link := h.linkOf(p.ID)
		h.fake.deleteProject(serverID)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrServerProjectGone) {
			t.Fatalf("push = %v, want ErrServerProjectGone", err)
		}
		if ps := h.sync(p.ID); ps.State != StateGone {
			t.Fatalf("after the push: %+v", ps)
		}
		if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID}) {
			t.Fatalf("copy %v", got)
		}
		if ids := h.fakeProjectsNamed("demo"); len(ids) != 0 {
			t.Fatal("a push of a gone project created one")
		}
	})

	t.Run("gone during the push", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) { h.fake.deleteProject(serverID) })
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrServerProjectGone) {
			t.Fatalf("push = %v, want ErrServerProjectGone", err)
		}
		if ps := h.sync(p.ID); ps.State != StateGone {
			t.Fatalf("after the push: %+v", ps)
		}
	})

	t.Run("cannot view", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		h.fake.deny(serverID, true)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrForbidden) {
			t.Fatalf("push = %v, want ErrForbidden", err)
		}
		if ps := h.sync(p.ID); ps.State != StateDenied {
			t.Fatalf("after the push: %+v", ps)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		t.Parallel()
		h := newPushHarness(t)
		p, _, _ := h.linkedProject("demo", "python >=3.12")
		h.createVersion(p, "python >=3.12", "numpy >=2")
		link := h.linkOf(p.ID)
		before := h.snapshot(link.ID)
		h.ts.down.Store(true)
		if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("push = %v, want ErrUnreachable", err)
		}
		if h.snapshot(link.ID) != before {
			t.Fatal("an unreachable server changed the copy")
		}
	})
}

// A user who can view the project and not edit it (the fake server's
// viewOnly) is refused each write of a push with ErrForbidden: a version, a
// tag set, a tag removed, a publication record set and one removed. The
// push's refresh, a read, succeeds; the link is not marked denied, and
// neither the copy nor the server changes.
func TestPushAsViewer(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		change func(h *linkHarness, p *local.Project, v1 *local.ProjectVersion)
	}{
		{"a version", func(h *linkHarness, p *local.Project, _ *local.ProjectVersion) {
			h.createVersion(p, "python >=3.12", "numpy >=2")
		}},
		{"a tag set", func(h *linkHarness, p *local.Project, v1 *local.ProjectVersion) { h.setTag(p, "stable", v1.ID) }},
		{"a tag removed", func(h *linkHarness, p *local.Project, _ *local.ProjectVersion) { h.deleteTag(p, "old") }},
		{"a record set", func(h *linkHarness, p *local.Project, v1 *local.ProjectVersion) {
			h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"), ref(v1.ID, "acme/demo", "two"))
		}},
		{"a record removed", func(h *linkHarness, p *local.Project, _ *local.ProjectVersion) { h.setRefs(p.ID) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1, serverID := h.linkedProject("demo", "python >=3.12")
			link := h.linkOf(p.ID)
			// A tag and a record this machine sent while it could edit.
			h.setTag(p, "old", v1.ID)
			h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))
			h.mustPush(PushRequest{ProjectID: p.ID})
			h.fake.viewOnly(serverID, true)

			c.change(h, p, v1)
			// The push's refresh succeeds for a viewer and records when it
			// read the line: refresh first, so the copy is compared as of
			// now.
			h.refresh(p.ID)
			before := h.snapshot(link.ID)
			line, tags, pubs := h.fake.line(serverID), h.serverTags(serverID), h.serverPubs(serverID)
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			if !errors.Is(err, ErrForbidden) || errors.Is(err, ErrServerProjectGone) {
				t.Fatalf("push as a viewer = %v, want ErrForbidden", err)
			}
			if l := h.linkOf(p.ID); l.Status != linkOK {
				t.Fatalf("the refused push marked the link %s", l.Status)
			}
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the refused push changed the copy:\n%s\nwant\n%s", after, before)
			}
			if !reflect.DeepEqual(h.fake.line(serverID), line) || !reflect.DeepEqual(h.serverTags(serverID), tags) || !reflect.DeepEqual(h.serverPubs(serverID), pubs) {
				t.Fatal("the refused push changed the server")
			}
		})
	}
}

// A 403 on a write whose body is not in the server's error shape, such as a
// proxy's page, is not the server saying the user cannot edit: the push
// fails with the *ServerError, not ErrForbidden, and the link stays ok.
func TestPushProxyForbidden(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, _, _ := h.linkedProject("demo", "python >=3.12")
	h.createVersion(p, "python >=3.12", "numpy >=2")
	h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) {
		h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte("<html><body>proxy says no</body></html>"))
		})
	})
	err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	h.net.onRequest(nil)
	h.ts.answer(nil)
	var se *ServerError
	if !errors.As(err, &se) || se.Status != http.StatusForbidden || errors.Is(err, ErrForbidden) {
		t.Fatalf("push = %v, want the proxy's 403 as a *ServerError", err)
	}
	if l := h.linkOf(p.ID); l.Status != linkOK {
		t.Fatalf("a proxy's 403 marked the link %s", l.Status)
	}
}

// serverTag returns the version the fake server has the tag on, "" for
// none.
func (h *linkHarness) serverTag(serverID, name string) string {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	return h.fake.projects[serverID].tags[name].VersionID
}

// A push that carries the conflicts the user agreed to overwrite
// (OverwriteTagsSeen) overwrites those only, while each is still where it
// was seen: another conflict, or one the server moved after the caller
// asked, fails it with a TagConflictError naming that tag before anything
// is sent.
func TestPushOverwritesOnlyTheTagsSeen(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setTag(p, "stable", v2.ID)
	h.setTag(p, "prod", v2.ID)
	h.mustPush(PushRequest{ProjectID: p.ID})

	// A teammate moves both tags to v1; here they move to v3.
	h.fake.setTag(serverID, "stable", v1.ID)
	h.fake.setTag(serverID, "prod", v1.ID)
	v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	h.setTag(p, "stable", v3.ID)
	h.setTag(p, "prod", v3.ID)
	seen := func(names ...string) []TagSeen {
		t.Helper()
		check, err := h.svc.CheckPush(ctxT(t), PushRequest{ProjectID: p.ID})
		if err != nil {
			t.Fatal(err)
		}
		var out []TagSeen
		for _, c := range check.TagConflicts {
			if slices.Contains(names, c.Name) {
				out = append(out, TagSeen{Name: c.Name, VersionID: c.VersionID, ServerVersionID: c.ServerVersionID})
			}
		}
		if len(out) != len(names) {
			t.Fatalf("conflicts %+v, want %v", check.TagConflicts, names)
		}
		return out
	}
	pushes := h.fake.count("pushVersion")
	refused := func(what string, err error, name, stable, prod string) {
		t.Helper()
		var tc *TagConflictError
		if !errors.As(err, &tc) || len(tc.Tags) != 1 || tc.Tags[0].Name != name {
			t.Fatalf("%s: push = %v, want a TagConflictError naming %s only", what, err, name)
		}
		if h.fake.count("pushVersion") != pushes || h.serverTag(serverID, "stable") != stable || h.serverTag(serverID, "prod") != prod {
			t.Fatalf("%s: the refused push sent something: tags %v", what, h.serverTags(serverID))
		}
	}

	// Only stable was agreed to: prod's conflict refuses the push.
	refused("stable seen", h.pushNow(PushRequest{ProjectID: p.ID, OverwriteTagsSeen: seen("stable")}, nil), "prod", v1.ID, v1.ID)

	// The teammate removes stable after the user saw both.
	both := seen("stable", "prod")
	h.fake.setTag(serverID, "stable", "")
	refused("stable changed after it was seen", h.pushNow(PushRequest{ProjectID: p.ID, OverwriteTagsSeen: both}, nil), "stable", "", v1.ID)

	h.mustPush(PushRequest{ProjectID: p.ID, OverwriteTagsSeen: seen("stable", "prod")})
	if h.serverTag(serverID, "stable") != v3.ID || h.serverTag(serverID, "prod") != v3.ID {
		t.Fatalf("server tags %v", h.serverTags(serverID))
	}
}
