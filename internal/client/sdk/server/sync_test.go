package server

import (
	"reflect"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// TestSyncStates walks a linked project through every version and project
// state with real sequences: versions created here, pushed, pushed by a
// teammate, pulled and rebased. GetSync and ListVersions make no request
// (the harness forbids the network while they run).
func TestSyncStates(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)

	// A local project that is not linked.
	p, v1 := h.createProject("demo", "python >=3.12")
	if ps := h.sync(p.ID); ps.State != StateNotLinked || ps.Link != nil || ps.Unpushed != 0 {
		t.Fatalf("before the link: %+v", ps)
	}
	if got := h.rows(p.ID); !equal(states(got), want(v1.ID, SyncState(""))) {
		t.Fatalf("rows before the link: %v", states(got))
	}

	// The first push: the server has v1, and the project is in sync.
	serverID := h.fake.addProject("demo")
	h.push(serverID, v1)
	link := h.link(p, serverID)
	ps := h.sync(p.ID)
	if ps.State != StateInSync || ps.Link == nil || ps.Link.ID != link.ID || ps.Link.SyncedAt == nil || ps.Unpushed != 0 || len(ps.Missing) != 0 {
		t.Fatalf("after the first push: %+v", ps)
	}
	rows := h.rows(p.ID)
	if !equal(states(rows), want(v1.ID, SyncOnServer)) || !rows[0].NewestOnServer || rows[0].Server == nil || rows[0].Server.PushedBy != "bob" {
		t.Fatalf("rows after the first push: %v %+v", states(rows), rows[0])
	}

	// A version made here is ready to push: ahead.
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	ps = h.sync(p.ID)
	if ps.State != StateAhead || ps.Unpushed != 1 {
		t.Fatalf("with an unpushed version: %+v", ps)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(v2.ID, SyncReadyToPush, v1.ID, SyncOnServer)) {
		t.Fatalf("rows with an unpushed version: %v", got)
	}

	// It is pushed, and the next refresh finds it there.
	h.push(serverID, v2)
	if ps := h.refresh(p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}

	// A teammate pushes v3: behind, with v3 missing here and what changed.
	v3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2", "seaborn >=0.13"), "plots")
	ps = h.refresh(p.ID)
	if ps.State != StateBehind || ps.Unpushed != 0 || len(ps.Missing) != 1 {
		t.Fatalf("after a teammate's push: %+v", ps)
	}
	m := ps.Missing[0]
	if m.ID != v3.ID || m.PushedBy != "bob" || m.Description != "plots" ||
		!reflect.DeepEqual(m.Added, []string{"seaborn >=0.13"}) || len(m.Removed) != 0 || len(m.Changed) != 0 {
		t.Fatalf("missing version: %+v", m)
	}
	rows = h.rows(p.ID)
	if !equal(states(rows), want(v3.ID, SyncServerOnly, v2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows when behind: %v", states(rows))
	}
	if rows[0].Version != nil || rows[0].Server == nil || !rows[0].NewestOnServer || rows[1].NewestOnServer {
		t.Fatalf("server-only row: %+v", rows[0])
	}
	if rows[1].Version.Tags[0] != local.LatestTag {
		t.Errorf("this machine's latest is not marked: %+v", rows[1].Version.Tags)
	}

	// The pull records v3 from the copy's files and empties them there.
	h.pull(p.ID, link.ID, v3.ID)
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("after the pull: %+v", ps)
	}
	if sv := h.copyRow(link.ID, v3.ID); sv.Manifest != "" || sv.Lock != "" {
		t.Error("the pull left the files in the copy")
	}

	// A teammate pushes v4, and v5 is made here on v3: diverged.
	v4 := h.fake.commit(serverID, testManifest("demo", "python >=3.13", "numpy >=2", "seaborn >=0.13"), "")
	v5 := h.createVersion(p, "python >=3.12", "numpy >=2", "seaborn >=0.13", "scipy >=1")
	ps = h.refresh(p.ID)
	if ps.State != StateDiverged || ps.Unpushed != 1 || len(ps.Missing) != 1 || ps.Missing[0].ID != v4.ID ||
		!reflect.DeepEqual(ps.Missing[0].Changed, []string{"python >=3.12 -> >=3.13"}) {
		t.Fatalf("diverged: %+v", ps)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(v5.ID, SyncNeedsRebase, v4.ID, SyncServerOnly, v3.ID, SyncOnServer, v2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows when diverged: %v", got)
	}

	// A rebase records v4 and moves v5 onto it: ahead again, and the
	// version hook empties v4's files in the copy.
	sv4 := h.copyRow(link.ID, v4.ID)
	moved, err := h.local.RebaseVersions(ctx, local.RebaseRequest{
		ProjectID: p.ID, ServerVersions: []local.PulledVersion{pulledOf(sv4)}, Unpushed: []string{v5.ID}, Onto: v4.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if sv := h.copyRow(link.ID, v4.ID); sv.Manifest != "" {
		t.Error("the rebase left the files of the version it recorded in the copy")
	}
	ps = h.sync(p.ID)
	if ps.State != StateAhead || ps.Unpushed != 1 || len(ps.Missing) != 0 {
		t.Fatalf("after the rebase: %+v", ps)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(moved[0].NewID, SyncReadyToPush, v4.ID, SyncOnServer, v3.ID, SyncOnServer, v2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows after the rebase: %v", got)
	}
}

// TestNotLinkedWithoutTheConnection: a link is active only while its
// server is the connected one. Without a connection, or connected to
// another server, the project reads as not linked and its versions have no
// sync state; connecting to the link's URL again picks the link up.
func TestNotLinkedWithoutTheConnection(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, v1, _ := h.linkedProject("demo")
	v2 := h.createVersion(p, "numpy >=2")

	check := func(when string) {
		t.Helper()
		ps := h.sync(p.ID)
		if ps.State != StateNotLinked || ps.Link != nil || ps.Unpushed != 0 || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
			t.Fatalf("%s: %+v", when, ps)
		}
		rows := h.rows(p.ID)
		if !equal(states(rows), want(v2.ID, SyncState(""), v1.ID, SyncState(""))) || rows[0].ServerTags == nil || rows[0].ServerPublications == nil {
			t.Fatalf("%s: rows %v", when, states(rows))
		}
	}

	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	check("disconnected")
	_, err := h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrNotConnected)

	other := newTestServer(t, apigen.AuthTypeDummy)
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: other.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	check("connected to another server")
	_, err = h.svc.Refresh(ctx, p.ID)
	mustErr(t, err, ErrNotLinked)

	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: h.ts.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	if ps := h.sync(p.ID); ps.State != StateAhead {
		t.Fatalf("connected to the link's server again: %+v", ps)
	}
}

// TestTagStates reaches every tag state through changes on each side and
// on both, and checks what a refresh records as agreed.
func TestTagStates(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	ctx := ctxT(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.createVersion(p, "numpy >=2")
	h.push(serverID, v2)
	h.refresh(p.ID)

	setHere := func(name, versionID string) {
		t.Helper()
		if versionID == "" {
			if err := h.local.DeleteTag(ctx, local.DeleteTagRequest{ProjectID: p.ID, Name: name}); err != nil {
				t.Fatal(err)
			}
			return
		}
		if _, err := h.local.SetTag(ctx, local.SetTagRequest{ProjectID: p.ID, Name: name, VersionID: versionID, Move: true}); err != nil {
			t.Fatal(err)
		}
	}
	expect := func(when string, diverged bool, lines ...string) {
		t.Helper()
		ps := h.sync(p.ID)
		if lines == nil {
			lines = []string{}
		}
		if got := tagsOf(ps); !equal(got, lines) || ps.TagsDiverged != diverged {
			t.Fatalf("%s: tags %v, diverged %v; want %v, %v", when, got, ps.TagsDiverged, lines, diverged)
		}
		if ps.State != StateInSync {
			t.Fatalf("%s: tags changed the project's state: %s", when, ps.State)
		}
		// ProjectStatus says a tag conflicts only in the conflict state,
		// not when a tag was changed here only.
		conflict := false
		for _, l := range lines {
			conflict = conflict || strings.Fields(l)[1] == string(TagConflict)
		}
		if st, err := h.svc.ProjectStatus(ctx, p.ID); err != nil || st.State != StateInSync || st.TagConflict != conflict {
			t.Fatalf("%s: ProjectStatus %+v %v, want in_sync and tag conflict %v", when, st, err, conflict)
		}
	}

	// Set here only: changed here.
	setHere("stable", v1.ID)
	expect("set here", true, tagLine("stable", TagChangedHere, v1.ID, ""))

	// The server gets it on the same version: in sync, and agreed.
	h.fake.setTag(serverID, "stable", v1.ID)
	h.refresh(p.ID)
	expect("agreed", false)

	// Moved on the server: changed on the server.
	h.fake.setTag(serverID, "stable", v2.ID)
	h.refresh(p.ID)
	expect("moved on the server", false, tagLine("stable", TagChangedOnServer, v1.ID, v2.ID))

	// Moved here to the same version: in sync, and agreed on v2.
	setHere("stable", v2.ID)
	h.refresh(p.ID)
	expect("moved here too", false)

	// Moved here, and removed on the server: a conflict.
	setHere("stable", v1.ID)
	expect("moved here", true, tagLine("stable", TagChangedHere, v1.ID, v2.ID))
	h.fake.setTag(serverID, "stable", "")
	h.refresh(p.ID)
	expect("moved here and removed on the server", true, tagLine("stable", TagConflict, v1.ID, ""))

	// Removed here: changed here. Removed on the server: changed on the
	// server.
	setHere("stable", "")
	h.refresh(p.ID)
	for _, name := range []string{"qa", "rc"} {
		setHere(name, v1.ID)
		h.fake.setTag(serverID, name, v1.ID)
	}
	h.refresh(p.ID)
	expect("two agreed tags", false)
	setHere("qa", "")
	h.fake.setTag(serverID, "rc", "")
	h.refresh(p.ID)
	expect("one removed on each side", true,
		tagLine("qa", TagChangedHere, "", v1.ID),
		tagLine("rc", TagChangedOnServer, v1.ID, ""))

	// Removed on both sides: in sync, and agreed on no version, so the
	// server setting it again is a change on the server, not a conflict.
	setHere("rc", "")
	h.fake.setTag(serverID, "qa", "")
	h.refresh(p.ID)
	expect("removed on both sides", false)
	var rows int64
	h.db.Model(&ServerTag{}).Where("name IN ?", []string{"qa", "rc"}).Count(&rows)
	if rows != 0 {
		t.Errorf("%d rows kept for tags neither side has", rows)
	}
	h.fake.setTag(serverID, "qa", v2.ID)
	h.refresh(p.ID)
	expect("set again on the server", false, tagLine("qa", TagChangedOnServer, "", v2.ID))
	setHere("qa", v2.ID)
	h.refresh(p.ID)

	// A tag on an unpushed version is changed here, and a rebase keeps its
	// state on the new ID.
	v3 := h.createVersion(p, "numpy >=2", "scipy >=1")
	setHere("exp", v3.ID)
	expectAhead := func(when, id string) {
		t.Helper()
		ps := h.sync(p.ID)
		if got := tagsOf(ps); !equal(got, []string{tagLine("exp", TagChangedHere, id, "")}) || !ps.TagsDiverged {
			t.Fatalf("%s: %v", when, got)
		}
	}
	expectAhead("tag on an unpushed version", v3.ID)
	moved, err := h.local.RebaseVersions(ctx, local.RebaseRequest{ProjectID: p.ID, Unpushed: []string{v3.ID}, Onto: v2.ID})
	if err != nil {
		t.Fatal(err)
	}
	expectAhead("after a rebase", moved[0].NewID)

	// The server's tags are on their versions' rows.
	for _, r := range h.rows(p.ID) {
		wantTags := []string{}
		if r.id() == v2.ID {
			wantTags = []string{"qa"}
		}
		if !reflect.DeepEqual(r.ServerTags, wantTags) {
			t.Errorf("server tags of %s: %v", local.ShortID(r.id()), r.ServerTags)
		}
	}
}

// TestPublicationsToSend counts what a push would set or remove, from the
// publications on this machine (Options.Publications) and the copy of the
// server's records, and lists the server's records on their versions.
func TestPublicationsToSend(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo")
	v2 := h.createVersion(p, "numpy >=2")
	ref := func(versionID, tag, digest string) PublishedRef {
		return PublishedRef{VersionID: versionID, Host: "ghcr.io", Repository: "acme/demo", Tag: tag, Digest: digest}
	}
	count := func(when string, n int) {
		t.Helper()
		if ps := h.sync(p.ID); ps.PublicationsToSend+ps.PublicationsToRemove != n {
			t.Fatalf("%s: %d publications to send and %d to remove, want %d in all", when, ps.PublicationsToSend, ps.PublicationsToRemove, n)
		}
	}

	count("nothing published", 0)
	// Published here, on a version on the server and on one ready to push:
	// both would be set.
	h.setRefs(p.ID, ref(v1.ID, "v1", "sha256:a"), ref(v2.ID, "v2", "sha256:b"))
	count("two published here", 2)

	// The server has v1's, as this machine sent it.
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "v1", Digest: "sha256:a"}, v1.ID)
	h.refresh(p.ID)
	link := h.sync(p.ID).Link
	if err := h.db.Model(&ServerPublication{}).Where("link_id = ? AND tag = ?", link.ID, "v1").Update("sent_here", true).Error; err != nil {
		t.Fatal(err)
	}
	count("one on the server", 1)

	// Another digest under the same reference is sent again.
	h.setRefs(p.ID, ref(v1.ID, "v1", "sha256:c"), ref(v2.ID, "v2", "sha256:b"))
	count("digest changed", 2)

	// Unpublished here: the record this machine sent is removed. A record
	// another machine sent is never removed.
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "quay.io", Repository: "team/demo", Tag: "x", Digest: "sha256:d"}, v1.ID)
	h.refresh(p.ID)
	h.setRefs(p.ID)
	count("unpublished here", 1)
	if ps := h.sync(p.ID); ps.PublicationsToSend != 0 || ps.PublicationsToRemove != 1 {
		t.Fatalf("unpublished here: %d to send, %d to remove, want 0 and 1", ps.PublicationsToSend, ps.PublicationsToRemove)
	}

	// The refresh kept SentHere on the record still on the same version.
	var sent []ServerPublication
	h.db.Where("link_id = ? AND sent_here", link.ID).Find(&sent)
	if len(sent) != 1 || sent[0].Tag != "v1" {
		t.Fatalf("records sent here after a refresh: %+v", sent)
	}
	// A record moved to another version on the server is no longer this
	// machine's.
	h.push(serverID, v2)
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "v1", Digest: "sha256:a"}, v2.ID)
	h.refresh(p.ID)
	count("record moved by another machine", 0)

	// A publication of a version that needs a rebase would not be sent.
	v3 := h.createVersion(p, "numpy >=2", "scipy >=1")
	h.fake.commit(serverID, testManifest("demo", "pandas >=2"), "")
	h.refresh(p.ID)
	h.setRefs(p.ID, ref(v3.ID, "v3", "sha256:e"))
	count("published version needs a rebase", 0)

	// Rows carry the server's records of their version.
	for _, r := range h.rows(p.ID) {
		n := 0
		if r.id() == v1.ID || r.id() == v2.ID {
			n = 1
		}
		if len(r.ServerPublications) != n {
			t.Errorf("records of %s: %+v", local.ShortID(r.id()), r.ServerPublications)
		}
	}
}
