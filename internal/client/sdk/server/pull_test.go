package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// The tests here cover the pull of https://github.com/nebari-dev/nebi/issues/733
// ("Pull", and the tags it brings down) against the fake server. The real
// server's are in pull_realserver_test.go.

// chainIDs returns the IDs of the project's versions on this machine, the
// newest first.
func (h *linkHarness) chainIDs(projectID uuid.UUID) []string {
	h.t.Helper()
	versions, err := h.local.ListVersions(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatal(err)
	}
	out := []string{}
	for _, v := range versions {
		out = append(out, v.ID)
	}
	return out
}

// A teammate's versions, pushed from another machine, are recorded here by
// a pull with their identity and files, oldest first, and emptied in the
// copy. Once the copy is fresh, the pull's only server calls are its
// refresh's reads: recording makes none.
func TestPullTeammatesVersions(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	h.mustPush(PushRequest{ProjectID: p.ID})
	link := h.linkOf(p.ID)

	bob := h.teammate("bob", "")
	bp := bob.importServer(link.ServerProjectID, "demo")
	b2 := bob.createVersion(bp, "python >=3.12", "numpy >=2")
	b3 := bob.createVersion(bp, "python >=3.12", "numpy >=2", "pandas >=2")
	bob.mustPush(PushRequest{ProjectID: bp.ID})

	ps := h.refresh(p.ID)
	if ps.State != StateBehind || len(ps.Missing) != 2 || ps.Missing[0].ID != b2.ID {
		t.Fatalf("before the pull: %+v", ps)
	}
	if h.copyRow(link.ID, b2.ID).Manifest == "" {
		t.Fatal("the refresh fetched no files")
	}
	before := h.project(p.ID)
	dir := before.Path
	files := dirState(t, dir)

	var mu sync.Mutex
	var calls []string
	h.net.onRequest(func(r *http.Request) {
		mu.Lock()
		defer mu.Unlock()
		calls = append(calls, r.Method+" "+r.URL.Path)
	})
	h.mustPull(PullRequest{ProjectID: p.ID})
	h.net.onRequest(nil)
	mu.Lock()
	for _, c := range calls {
		if !strings.HasPrefix(c, http.MethodGet+" ") ||
			!(strings.HasSuffix(c, "/versions") || strings.HasSuffix(c, "/tags") || strings.HasSuffix(c, "/publications")) {
			t.Errorf("the pull called %s: only its refresh's reads are expected", c)
		}
	}
	if len(calls) != 3 {
		t.Errorf("the pull made %d calls, want the refresh's three: %v", len(calls), calls)
	}
	mu.Unlock()

	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{b3.ID, b2.ID, v1.ID}) {
		t.Fatalf("versions here %v", got)
	}
	for _, want := range []*local.ProjectVersion{b2, b3} {
		got := h.version(p.ID, want.ID)
		if got.Origin != local.OriginPulled || got.Author != "bob" || !got.CreatedAt.Equal(want.CreatedAt) ||
			got.Manifest != want.Manifest || got.Lock != want.Lock || !sameID(got.BaseVersionID, want.BaseVersionID) {
			t.Fatalf("pulled version %s is %+v, want it as bob recorded it: %+v", local.ShortID(want.ID), got, want)
		}
		if row := h.copyRow(link.ID, want.ID); row.Manifest != "" || row.Lock != "" {
			t.Fatalf("the copy still holds the files of version %s", local.ShortID(want.ID))
		}
	}
	if ps := h.sync(p.ID); ps.State != StateInSync || len(ps.Missing) != 0 {
		t.Fatalf("after the pull: %+v", ps)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(b3.ID, SyncOnServer, b2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows %v", got)
	}
	if dirState(t, dir) != files {
		t.Fatal("the pull wrote to the project directory")
	}
	after := h.project(p.ID)
	if !sameID(after.InstalledVersionID, before.InstalledVersionID) || !sameID(after.WorkingCopyVersionID, before.WorkingCopyVersionID) ||
		!sameID(after.LastInstalledVersionID, before.LastInstalledVersionID) || !sameID(after.InstallingVersionID, before.InstallingVersionID) {
		t.Fatalf("the pull changed the project's pointers: %+v, was %+v", after, before)
	}

	// A pull with nothing to pull completes and records nothing.
	log := &bytes.Buffer{}
	if err := h.pullNow(PullRequest{ProjectID: p.ID}, log); err != nil {
		t.Fatal(err)
	}
	if got := h.chainIDs(p.ID); len(got) != 3 || !strings.Contains(log.String(), "no version to pull") {
		t.Fatalf("versions %v, log %q", got, log.String())
	}
}

// A named version is pulled with every version before it that is not
// here, and the versions after it stay on the server only. It is named by
// a prefix, by a server tag, or by a whole ID the copy does not hold yet.
// A version that is already here records nothing and still brings the
// tags down.
func TestPullNamedVersion(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "two")
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2", "pandas >=2"), "three")
	s4 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "four")
	h.fake.setTag(serverID, "stable", s3.ID)
	h.refresh(p.ID)
	link := h.linkOf(p.ID)

	h.mustPull(PullRequest{ProjectID: p.ID, VersionID: s2.ID[:8]})
	if got := states(h.rows(p.ID)); !equal(got, want(s4.ID, SyncServerOnly, s3.ID, SyncServerOnly, s2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows after pulling s2 %v", got)
	}
	if h.copyRow(link.ID, s3.ID).Manifest == "" || h.copyRow(link.ID, s4.ID).Manifest == "" {
		t.Fatal("the pull emptied the files of a version it did not pull")
	}
	if got := h.version(p.ID, s2.ID); got.Description != "two" || got.Author != "bob" {
		t.Fatalf("pulled %+v", got)
	}
	// The server's stable is on s3, which is not here: it stays as it is.
	if ps := h.sync(p.ID); ps.State != StateBehind || joined(tagsOf(ps)) != tagLine("stable", TagChangedOnServer, "", s3.ID) {
		t.Fatalf("after pulling s2: %+v %v", ps, tagsOf(ps))
	}
	if len(h.tagsHere(p.ID)) != 0 {
		t.Fatalf("tags here %v", h.tagsHere(p.ID))
	}

	// By the server's tag: s3, which brings stable down with it.
	h.mustPull(PullRequest{ProjectID: p.ID, VersionID: "stable"})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s3.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions here %v", got)
	}
	if got := h.tagsHere(p.ID); got["stable"] != s3.ID {
		t.Fatalf("tags here %v", got)
	}
	if got := h.copyTags(link.ID); joined(got) != "stable "+local.ShortID(s3.ID)+" "+local.ShortID(s3.ID) {
		t.Fatalf("copy tags %v", got)
	}

	// A whole ID the copy does not hold yet: the pull's refresh brings it.
	s5 := h.fake.commit(serverID, testManifest("demo", "polars >=1"), "five")
	h.mustPull(PullRequest{ProjectID: p.ID, VersionID: strings.ToUpper(s5.ID)})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s5.ID, s4.ID, s3.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions here %v", got)
	}

	// A version that is here: nothing is recorded, and the tags come down.
	h.fake.setTag(serverID, "first", v1.ID)
	before := h.chainIDs(p.ID)
	h.mustPull(PullRequest{ProjectID: p.ID, VersionID: v1.ID[:10]})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, before) {
		t.Fatalf("versions here %v", got)
	}
	if got := h.tagsHere(p.ID); got["first"] != v1.ID {
		t.Fatalf("tags here %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
		t.Fatalf("after the pulls: %+v", ps)
	}

	// Names that resolve to nothing after the refresh fail the job, and
	// record nothing.
	for ref, wantErr := range map[string]string{
		"nope":                  `no tag or version "nope"`,
		"abc":                   "too short",
		"ffffffff":              `no tag or version "ffffffff"`,
		strings.Repeat("0", 64): "no tag or version",
		strings.Repeat("a", 65): "no tag or version",
	} {
		done := h.pullJob(PullRequest{ProjectID: p.ID, VersionID: ref})
		if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, wantErr) {
			t.Fatalf("pull of %q: %s %q, want an error with %q", ref, done.Status, done.Error, wantErr)
		}
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, before) {
		t.Fatalf("versions here %v", got)
	}
}

// A version is named as the server has it after the pull's refresh: a
// prefix, or a server tag, of a version the copy did not hold when the
// pull was asked for.
func TestPullNamesTheVersionAfterTheRefresh(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	h.mustPull(PullRequest{ProjectID: p.ID, VersionID: s2.ID[:10]})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s2.ID, v1.ID}) {
		t.Fatalf("versions here %v", got)
	}

	// stable is on s2 in the copy; the server moved it to s4 since.
	h.fake.setTag(serverID, "stable", s2.ID)
	h.refresh(p.ID)
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")
	s4 := h.fake.commit(serverID, testManifest("demo", "polars >=1"), "")
	h.fake.setTag(serverID, "stable", s4.ID)
	h.mustPull(PullRequest{ProjectID: p.ID, VersionID: "stable"})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s4.ID, s3.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions here %v", got)
	}
	if got := h.tagsHere(p.ID); got["stable"] != s4.ID {
		t.Fatalf("tags here %v", got)
	}

	// A prefix that versions of the copy share already is refused before
	// any job: a refresh cannot make it unique.
	q, _ := h.createProject("other", "python >=3.12")
	l := h.linkOnly(q, serverID)
	first, second := "abcd"+strings.Repeat("1", 60), "abcd"+strings.Repeat("2", 60)
	h.withDB(func(tx *gorm.DB) error {
		_, err := applyLine(tx, l, nil, []ServerVersion{{ID: first}, {ID: second, BaseVersionID: &first}})
		return err
	})
	if _, err := h.svc.Pull(ctxT(t), PullRequest{ProjectID: q.ID, VersionID: "abcd"}); !errors.Is(err, local.ErrAmbiguousVersion) {
		t.Fatalf("Pull of an ambiguous prefix = %v, want ErrAmbiguousVersion", err)
	}
	if list, err := h.local.ProjectJobs(ctxT(t), q.ID); err != nil || len(list) != 1 {
		t.Fatalf("jobs %v, %v: want only the create job", list, err)
	}
}

// resolvePullRef names versions here and in the copy alike: a whole ID, a
// tag on the server before a tag here of the same name, and a prefix that
// must be unique across both.
func TestResolvePullRef(t *testing.T) {
	t.Parallel()
	id := func(c string) string { return "abcd" + strings.Repeat(c, 60) }
	here, shared, server := id("1"), id("2"), id("3")
	v := &syncView{
		versions: []local.ProjectVersionSummary{
			{ProjectVersion: local.ProjectVersion{ID: here}, Tags: []string{"wip", "stable"}},
			{ProjectVersion: local.ProjectVersion{ID: shared}, Tags: []string{"old"}},
		},
		line: []ServerVersion{{ID: shared}, {ID: server}},
		tags: []ServerTag{{Name: "stable", VersionID: &server}, {Name: "gone", SyncedVersionID: &shared}},
	}
	v.index()
	for ref, want := range map[string]string{
		here:                    here,
		strings.ToUpper(server): server,
		"stable":                server,
		"wip":                   here,
		"old":                   shared,
		"abcd3":                 server,
		"ABCD2":                 shared,
	} {
		if got, err := resolvePullRef(v, ref); err != nil || got != want {
			t.Errorf("resolvePullRef(%q) = %q, %v; want %q", ref, got, err, want)
		}
	}
	for ref, want := range map[string]error{
		"abcd":                  local.ErrAmbiguousVersion,
		"abc":                   local.ErrInvalidRequest,
		"gone":                  local.ErrNotFound,
		"abce":                  local.ErrNotFound,
		strings.Repeat("e", 64): local.ErrNotFound,
		strings.Repeat("e", 65): local.ErrNotFound,
	} {
		if got, err := resolvePullRef(v, ref); !errors.Is(err, want) {
			t.Errorf("resolvePullRef(%q) = %q, %v; want %v", ref, got, err, want)
		}
	}
}

// A diverged project pulls nothing: the pull fails with a DivergedError
// that names the missing versions and what changed in them, and records no
// version and no tag, also for a named version. That includes a version
// both sides have (v1), whose pull records no version: only the state check
// keeps it from bringing the server's tag down (assumption 26).
func TestPullDiverged(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	h.createVersion(p, "python >=3.12", "numpy >=2")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "seaborn")
	h.fake.setTag(serverID, "stable", v1.ID)
	h.refresh(p.ID)
	link := h.linkOf(p.ID)
	before, here := h.snapshot(link.ID), h.localState(p.ID)

	for _, ref := range []string{"", s2.ID, v1.ID} {
		err := h.pullNow(PullRequest{ProjectID: p.ID, VersionID: ref, ResetTags: true}, nil)
		var de *DivergedError
		if !errors.As(err, &de) || !errors.Is(err, ErrDiverged) || de.Unpushed != 1 || de.LatestVersionID != s2.ID ||
			len(de.Missing) != 1 || de.Missing[0].ID != s2.ID || de.Missing[0].PushedBy != "bob" ||
			!reflect.DeepEqual(de.Missing[0].Added, []string{"seaborn >=0.13"}) {
			t.Fatalf("pull of %q = %v (%+v), want a DivergedError naming s2", ref, err, de)
		}
		if !strings.Contains(err.Error(), "nothing was pulled") {
			t.Fatalf("error %q", err)
		}
		if h.snapshot(link.ID) != before || h.localState(p.ID) != here {
			t.Fatal("a pull of a diverged project changed the copy or the versions here")
		}
	}
	done := h.pullJob(PullRequest{ProjectID: p.ID})
	if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrDiverged.Error()) {
		t.Fatalf("pull job %s %q", done.Status, done.Error)
	}
	if h.localState(p.ID) != here || len(h.tagsHere(p.ID)) != 0 {
		t.Fatal("the pull job recorded something")
	}
	if ps := h.sync(p.ID); ps.State != StateDiverged {
		t.Fatalf("after the pull: %+v", ps)
	}
}

// Step 5 of a pull: a tag that changed on the server only is set, moved or
// removed here and recorded as agreed; one changed here, or on both sides,
// is left as it is, and the log says so.
func TestPullTags(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	for _, name := range []string{"moved", "removed", "mine", "both"} {
		h.setTag(p, name, v1.ID)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	link := h.linkOf(p.ID)

	h.fake.setTag(serverID, "moved", v2.ID)
	h.fake.setTag(serverID, "removed", "")
	h.fake.setTag(serverID, "both", v2.ID)
	h.fake.setTag(serverID, "new", v2.ID)
	h.setTag(p, "mine", v2.ID)
	h.deleteTag(p, "both")

	log := &bytes.Buffer{}
	if err := h.pullNow(PullRequest{ProjectID: p.ID}, log); err != nil {
		t.Fatal(err)
	}
	if got, want := h.tagsHere(p.ID), map[string]string{"moved": v2.ID, "new": v2.ID, "mine": v2.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags here %v, want %v", got, want)
	}
	s1, s2 := local.ShortID(v1.ID), local.ShortID(v2.ID)
	if got := joined(h.copyTags(link.ID)); got != joined([]string{"both " + s2 + " " + s1, "mine " + s1 + " " + s1, "moved " + s2 + " " + s2, "new " + s2 + " " + s2}) {
		t.Fatalf("copy tags %v", got)
	}
	ps := h.sync(p.ID)
	if got := tagsOf(ps); !reflect.DeepEqual(got, []string{tagLine("both", TagConflict, "", v2.ID), tagLine("mine", TagChangedHere, v2.ID, v1.ID)}) || !ps.TagsDiverged {
		t.Fatalf("tags after the pull %v", got)
	}
	for _, line := range []string{"set tag new on version " + s2, "moved tag moved from version " + s1 + " to " + s2, "removed tag removed from version " + s1,
		"tag mine was changed here", "tag both was changed here"} {
		if !strings.Contains(log.String(), line) {
			t.Fatalf("log %q lacks %q", log.String(), line)
		}
	}

	// ResetTags puts both back where the server has them.
	if err := h.pullNow(PullRequest{ProjectID: p.ID, ResetTags: true}, nil); err != nil {
		t.Fatal(err)
	}
	if got, want := h.tagsHere(p.ID), map[string]string{"moved": v2.ID, "new": v2.ID, "mine": v1.ID, "both": v2.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags here after the reset %v, want %v", got, want)
	}
	if got := joined(h.copyTags(link.ID)); got != joined([]string{"both " + s2 + " " + s2, "mine " + s1 + " " + s1, "moved " + s2 + " " + s2, "new " + s2 + " " + s2}) {
		t.Fatalf("copy tags after the reset %v", got)
	}
	if ps := h.sync(p.ID); len(ps.Tags) != 0 || ps.TagsDiverged {
		t.Fatalf("tags after the reset %v", tagsOf(ps))
	}

	// ResetTags removes a tag the server does not have, unless it is on an
	// unpushed version: that one stays and goes up with its version.
	v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	h.setTag(p, "extra", v1.ID)
	h.setTag(p, "wip", v3.ID)
	log.Reset()
	if err := h.pullNow(PullRequest{ProjectID: p.ID, ResetTags: true}, log); err != nil {
		t.Fatal(err)
	}
	if got := h.tagsHere(p.ID); got["extra"] != "" || got["wip"] != v3.ID {
		t.Fatalf("tags here %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateAhead || !reflect.DeepEqual(tagsOf(ps), []string{tagLine("wip", TagChangedHere, v3.ID, "")}) {
		t.Fatalf("after the reset: %+v %v", ps, tagsOf(ps))
	}
	if !strings.Contains(log.String(), "tag wip is on version "+local.ShortID(v3.ID)+", which is not on the server yet") {
		t.Fatalf("log %q", log.String())
	}
}

// A server tag on a version that a partial pull did not bring down stays
// as it is, and the pull that brings the version brings the tag.
func TestPullTagOnVersionNotPulled(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")
	h.fake.setTag(serverID, "stable", s3.ID)
	link := h.linkOf(p.ID)

	log := &bytes.Buffer{}
	if err := h.pullNow(PullRequest{ProjectID: p.ID, VersionID: s2.ID}, log); err != nil {
		t.Fatal(err)
	}
	if len(h.tagsHere(p.ID)) != 0 || joined(h.copyTags(link.ID)) != "stable "+local.ShortID(s3.ID)+" -" {
		t.Fatalf("tags here %v, copy %v", h.tagsHere(p.ID), h.copyTags(link.ID))
	}
	if !strings.Contains(log.String(), "tag stable is on version "+local.ShortID(s3.ID)+" on the server, which is not on this machine") {
		t.Fatalf("log %q", log.String())
	}
	// ResetTags cannot put it there either.
	if err := h.pullNow(PullRequest{ProjectID: p.ID, VersionID: s2.ID, ResetTags: true}, nil); err != nil {
		t.Fatal(err)
	}
	if len(h.tagsHere(p.ID)) != 0 {
		t.Fatalf("tags here %v", h.tagsHere(p.ID))
	}
	if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if h.tagsHere(p.ID)["stable"] != s3.ID || joined(h.copyTags(link.ID)) != "stable "+local.ShortID(s3.ID)+" "+local.ShortID(s3.ID) {
		t.Fatalf("tags here %v, copy %v", h.tagsHere(p.ID), h.copyTags(link.ID))
	}
}

// A pull installs nothing and writes no file: unrecorded edits in the
// project directory stay, an installed older version stays installed, and
// a missing directory stays missing.
func TestPullLeavesTheProjectDirectory(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	job, err := h.local.InstallVersion(ctxT(t), local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	h.wait(job)
	dir := h.project(p.ID).Path
	manifest := filepath.Join(dir, artifact.ManifestFile)
	f, err := os.OpenFile(manifest, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("numpy = \">=2\"\n"); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")

	before, files := h.project(p.ID), dirState(t, dir)
	if before.InstalledVersionID == nil || *before.InstalledVersionID != v1.ID {
		t.Fatalf("installed %v", before.InstalledVersionID)
	}
	status, err := h.local.WorkingCopyStatus(ctxT(t), p.ID)
	if err != nil || status != local.WorkingCopyModified {
		t.Fatalf("working copy %s, %v", status, err)
	}
	h.mustPull(PullRequest{ProjectID: p.ID})
	if len(h.chainIDs(p.ID)) != 3 {
		t.Fatalf("versions %v", h.chainIDs(p.ID))
	}
	after := h.project(p.ID)
	if dirState(t, dir) != files {
		t.Fatal("the pull wrote to the project directory")
	}
	if !sameID(after.InstalledVersionID, before.InstalledVersionID) || !sameID(after.LastInstalledVersionID, before.LastInstalledVersionID) ||
		!sameID(after.WorkingCopyVersionID, before.WorkingCopyVersionID) || !sameID(after.InstallingVersionID, before.InstallingVersionID) {
		t.Fatalf("the pull changed the project's pointers: %+v, was %+v", after, before)
	}
	if status, err := h.local.WorkingCopyStatus(ctxT(t), p.ID); err != nil || status != local.WorkingCopyModified {
		t.Fatalf("working copy %s, %v", status, err)
	}

	// With the directory gone.
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	s4 := h.fake.commit(serverID, testManifest("demo", "polars >=1"), "")
	h.mustPull(PullRequest{ProjectID: p.ID})
	if got := h.chainIDs(p.ID); got[0] != s4.ID {
		t.Fatalf("versions %v", got)
	}
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the pull made the project directory: %v", err)
	}
}

// A pull that fails part way keeps the versions it recorded, each on its
// base, and the next pull records the rest. A version whose files in the
// copy do not match its ID is refused with ErrVersionRejected.
func TestPullFailsPartWay(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")
	h.refresh(p.ID)
	link := h.linkOf(p.ID)
	h.withDB(func(tx *gorm.DB) error {
		return tx.Model(&ServerVersion{}).Where("link_id = ? AND id = ?", link.ID, s3.ID).Update("lock", "tampered").Error
	})

	err := h.pullNow(PullRequest{ProjectID: p.ID}, nil)
	var vr *VersionRejectedError
	if !errors.As(err, &vr) || vr.VersionID != s3.ID || vr.Reason != RejectedIDMismatch || vr.Host != "" {
		t.Fatalf("pull = %v, want a *VersionRejectedError for %s", err, s3.ID)
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s2.ID, v1.ID}) {
		t.Fatalf("versions after the failed pull %v", got)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(s3.ID, SyncServerOnly, s2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows %v", got)
	}

	// The next refresh fetches the files again, and the next pull records
	// the rest.
	h.withDB(func(tx *gorm.DB) error {
		return tx.Model(&ServerVersion{}).Where("link_id = ? AND id = ?", link.ID, s3.ID).Updates(map[string]any{"manifest": "", "lock": ""}).Error
	})
	h.mustPull(PullRequest{ProjectID: p.ID})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s3.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions after the second pull %v", got)
	}
}

// A cancelled pull keeps the versions it recorded, and the next pull
// records the rest.
func TestPullCancelled(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")

	var once sync.Once
	h.svc.pulled = func(ctx context.Context, _ string) {
		once.Do(func() {
			id, _ := jobs.IDFromContext(ctx)
			if err := h.runner.Cancel(context.Background(), id); err != nil {
				t.Error(err)
			}
			<-ctx.Done()
		})
	}
	done := h.pullJob(PullRequest{ProjectID: p.ID})
	if done.Status != jobs.StatusCancelled {
		t.Fatalf("job %s %q", done.Status, done.Error)
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s2.ID, v1.ID}) {
		t.Fatalf("versions after the cancelled pull %v", got)
	}
	h.mustPull(PullRequest{ProjectID: p.ID})
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{s3.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions after the second pull %v", got)
	}
}

// A pull waits its turn behind another job of the project, such as an
// install; a second pull, or a push, is refused while it is pending, and a
// pull while a push is pending.
func TestPullBusy(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	ctx := ctxT(t)

	release := make(chan struct{})
	held, err := h.local.SubmitWhenIdle(ctx, p.ID, func() (*local.IdleJob, error) {
		return &local.IdleJob{Type: jobs.TypeInstall, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pull, err := h.svc.Pull(ctx, PullRequest{ProjectID: p.ID})
	if err != nil || pull.Status != jobs.StatusPending {
		t.Fatalf("Pull behind a running install = %+v, %v", pull, err)
	}
	var busy *local.BusyError
	if _, err := h.svc.Pull(ctx, PullRequest{ProjectID: p.ID}); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != pull.ID {
		t.Fatalf("a second Pull = %v, want a BusyError naming %s", err, pull.ID)
	}
	if _, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID}); !errors.Is(err, local.ErrProjectBusy) {
		t.Fatalf("Push while a pull is pending = %v", err)
	}
	close(release)
	h.wait(held)
	h.wait(pull)
	if got := h.chainIDs(p.ID); got[0] != s2.ID {
		t.Fatalf("versions %v", got)
	}

	// A pull is refused while a push is pending.
	h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	release = make(chan struct{})
	held, err = h.local.SubmitWhenIdle(ctx, p.ID, func() (*local.IdleJob, error) {
		return &local.IdleJob{Type: jobs.TypeInstall, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	push, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.Pull(ctx, PullRequest{ProjectID: p.ID}); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != push.ID {
		t.Fatalf("Pull while a push is pending = %v, want a BusyError naming %s", err, push.ID)
	}
	close(release)
	h.wait(held)
	h.wait(push)
}

// Connection and link states: no connection, expired credentials, no link,
// a project gone or no longer shared, a server that cannot be reached, and
// a refresh that fails. Each fails the pull before it records anything,
// and leaves the versions here as they were.
func TestPullConnectionAndLinkStates(t *testing.T) {
	t.Parallel()

	t.Run("not connected", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, _ := h.linkedProject("demo", "python >=3.12")
		if err := h.svc.Disconnect(ctxT(t)); err != nil {
			t.Fatal(err)
		}
		if _, err := h.svc.Pull(ctxT(t), PullRequest{ProjectID: p.ID}); !errors.Is(err, ErrNotConnected) {
			t.Fatalf("Pull = %v", err)
		}
	})

	t.Run("not linked", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _ := h.createProject("demo", "python >=3.12")
		if _, err := h.svc.Pull(ctxT(t), PullRequest{ProjectID: p.ID}); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("Pull = %v, want ErrNotLinked", err)
		}
		if _, err := h.svc.Pull(ctxT(t), PullRequest{ProjectID: uuid.New()}); !errors.Is(err, local.ErrNotFound) {
			t.Fatalf("Pull of an unknown project = %v, want ErrNotFound", err)
		}
	})

	t.Run("link removed before the job runs", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		ctx := ctxT(t)
		c, err := h.svc.connected(ctx)
		if err != nil {
			t.Fatal(err)
		}
		job, err := h.svc.preparePull(ctx, c, PullRequest{ProjectID: p.ID})
		if err != nil {
			t.Fatal(err)
		}
		here := h.localState(p.ID)
		h.withDB(func(tx *gorm.DB) error { return DeleteLinks(tx, p.ID) })
		if err := h.svc.runPull(ctx, io.Discard, job); !errors.Is(err, ErrNotLinked) {
			t.Fatalf("pull = %v, want ErrNotLinked", err)
		}
		if h.localState(p.ID) != here {
			t.Fatal("the pull recorded something")
		}
	})

	t.Run("auth expired", func(t *testing.T) {
		t.Parallel()
		h := newPullHarnessAuth(t, apigen.AuthTypeOIDC)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		link := h.linkOf(p.ID)
		before, here := h.snapshot(link.ID), h.localState(p.ID)
		h.ts.revoke(h.token)
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrAuthExpired) {
			t.Fatalf("pull = %v, want ErrAuthExpired", err)
		}
		if h.snapshot(link.ID) != before || h.localState(p.ID) != here {
			t.Fatal("the pull changed the copy or the versions")
		}
		// Pull makes no network call; its job fails the same way.
		if done := h.pullJob(PullRequest{ProjectID: p.ID}); done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrAuthExpired.Error()) {
			t.Fatalf("pull job %s %q, want ErrAuthExpired", done.Status, done.Error)
		}
		if h.localState(p.ID) != here {
			t.Fatal("the pull job recorded something")
		}
	})

	t.Run("gone", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		h.refresh(p.ID)
		link := h.linkOf(p.ID)
		here, copyIDs := h.localState(p.ID), h.copyIDs(link.ID)
		h.fake.deleteProject(serverID)
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrServerProjectGone) {
			t.Fatalf("pull = %v, want ErrServerProjectGone", err)
		}
		if ps := h.sync(p.ID); ps.State != StateGone {
			t.Fatalf("after the pull: %+v", ps)
		}
		if h.localState(p.ID) != here || !reflect.DeepEqual(h.copyIDs(link.ID), copyIDs) {
			t.Fatal("the pull changed the copy or the versions")
		}
	})

	t.Run("cannot view", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		h.refresh(p.ID)
		here := h.localState(p.ID)
		h.fake.deny(serverID, true)
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrForbidden) {
			t.Fatalf("pull = %v, want ErrForbidden", err)
		}
		if ps := h.sync(p.ID); ps.State != StateDenied {
			t.Fatalf("after the pull: %+v", ps)
		}
		if h.localState(p.ID) != here {
			t.Fatal("the pull recorded something")
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		h.refresh(p.ID)
		link := h.linkOf(p.ID)
		before, here := h.snapshot(link.ID), h.localState(p.ID)
		h.ts.down.Store(true)
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("pull = %v, want ErrUnreachable", err)
		}
		if h.snapshot(link.ID) != before || h.localState(p.ID) != here {
			t.Fatal("the pull changed the copy or the versions")
		}
	})

	t.Run("refresh fails", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		h.refresh(p.ID)
		link := h.linkOf(p.ID)
		before, here := h.snapshot(link.ID), h.localState(p.ID)
		h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
			if op == "listTags" {
				return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
			}
			return nil
		})
		var se *ServerError
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.As(err, &se) || se.Status != http.StatusInternalServerError {
			t.Fatalf("pull = %v, want the server's 500", err)
		}
		if h.snapshot(link.ID) != before || h.localState(p.ID) != here {
			t.Fatal("the pull changed the copy or the versions")
		}
	})

	t.Run("files do not match", func(t *testing.T) {
		t.Parallel()
		h := newPullHarness(t)
		p, _, serverID := h.linkedProject("demo", "python >=3.12")
		h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
		here := h.localState(p.ID)
		h.fake.setTamper(func(v *apigen.VersionWithFiles) { v.Lock += "# changed\n" })
		if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrVersionRejected) {
			t.Fatalf("pull = %v, want ErrVersionRejected", err)
		}
		if h.localState(p.ID) != here {
			t.Fatal("the pull recorded something")
		}
	})
}

// Each write of a pull re-reads, in its transaction, what it was computed
// from: a version is not recorded once the copy no longer holds it, and a
// tag is not changed once it moved here or its row in the copy changed.
func TestPullWritesCheckTheirInputs(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "numpy >=2"), "")
	h.refresh(p.ID)
	link := h.linkOf(p.ID)
	ctx := ctxT(t)
	c, err := h.svc.connected(ctx)
	if err != nil {
		t.Fatal(err)
	}
	sv := h.copyRow(link.ID, s2.ID)

	// The copy loses s2 inside the transaction that records it: the record
	// is undone.
	const cb = "test:drop-copy-row"
	if err := h.db.Callback().Create().Before("gorm:create").Register(cb, func(db *gorm.DB) {
		if db.Statement.Table == "client_project_versions" {
			db.Session(&gorm.Session{NewDB: true}).Where("link_id = ? AND id = ?", link.ID, s2.ID).Delete(&ServerVersion{})
		}
	}); err != nil {
		t.Fatal(err)
	}
	err = h.svc.recordPull(ctx, c, link, sv)
	if rerr := h.db.Callback().Create().Remove(cb); rerr != nil {
		t.Fatal(rerr)
	}
	if !errors.Is(err, errLineChanged) {
		t.Fatalf("recordPull = %v, want errLineChanged", err)
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{v1.ID}) || h.copyRow(link.ID, s2.ID).Manifest == "" {
		t.Fatalf("versions %v after an undone record", got)
	}
	if err := h.svc.recordPull(ctx, c, link, sv); err != nil {
		t.Fatal(err)
	}

	// A tag moved here after the change was computed.
	h.fake.setTag(serverID, "stable", s2.ID)
	h.refresh(p.ID)
	v, err := h.svc.loadView(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	changes, _ := planTags(v, func(TagSync) bool { return false })
	if len(changes) != 1 || changes[0].to != s2.ID {
		t.Fatalf("changes %+v", changes)
	}
	h.setTag(p, "stable", v1.ID)
	if err := h.svc.changeTag(ctx, link, changes[0]); !errors.Is(err, local.ErrTagChanged) {
		t.Fatalf("changeTag = %v, want ErrTagChanged", err)
	}
	if got := h.tagsHere(p.ID); got["stable"] != v1.ID {
		t.Fatalf("tags here %v", got)
	}
	h.deleteTag(p, "stable")

	// The copy's row of the tag changed after the change was computed.
	h.withDB(func(tx *gorm.DB) error {
		return tx.Model(&ServerTag{}).Where("link_id = ? AND name = ?", link.ID, "stable").Update("version_id", v1.ID).Error
	})
	if err := h.svc.changeTag(ctx, link, changes[0]); !errors.Is(err, errCopyChanged) {
		t.Fatalf("changeTag = %v, want errCopyChanged", err)
	}
	if got := h.tagsHere(p.ID); len(got) != 0 {
		t.Fatalf("tags here %v", got)
	}
	// The pull computes the changes again from what the copy holds.
	if err := h.pullNow(PullRequest{ProjectID: p.ID}, nil); err != nil {
		t.Fatal(err)
	}
	if got := h.tagsHere(p.ID); got["stable"] != s2.ID {
		t.Fatalf("tags here %v", got)
	}
}

// A version recorded here while a pull runs diverges the project: the pull
// stops with a DivergedError, and keeps what it recorded before.
func TestPullVersionRecordedHereDuringThePull(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")

	var mine *local.ProjectVersion
	h.svc.pulled = func(context.Context, string) {
		if mine == nil {
			mine = h.createVersion(p, "python >=3.12", "polars >=1")
		}
	}
	err := h.pullNow(PullRequest{ProjectID: p.ID}, nil)
	var de *DivergedError
	if !errors.As(err, &de) || len(de.Missing) != 1 || de.Missing[0].ID != s3.ID || de.Unpushed != 1 {
		t.Fatalf("pull = %v (%+v), want a DivergedError naming s3", err, de)
	}
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{mine.ID, s2.ID, v1.ID}) {
		t.Fatalf("versions %v", got)
	}
}

// A pull that carries the tags the user agreed to reset (ResetTagsSeen)
// resets those only, while each is still where it was seen here and on
// the server; another tag changed here, or one moved here after the user
// saw it, is left as it is, and the log says so.
func TestPullResetsOnlyTheTagsSeen(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, _ := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	for _, name := range []string{"seen", "unseen", "moved"} {
		h.setTag(p, name, v1.ID)
	}
	h.mustPush(PushRequest{ProjectID: p.ID})
	for _, name := range []string{"seen", "unseen", "moved"} {
		h.setTag(p, name, v2.ID)
	}
	ps := h.refresh(p.ID)
	var seen []TagSeen
	for _, tg := range ps.Tags {
		if tg.Name != "unseen" {
			seen = append(seen, TagSeen{Name: tg.Name, VersionID: tg.VersionID, ServerVersionID: tg.ServerVersionID})
		}
	}
	if len(seen) != 2 {
		t.Fatalf("tags %v", tagsOf(ps))
	}
	// moved moves here after the user saw it.
	h.deleteTag(p, "moved")

	log := &bytes.Buffer{}
	if err := h.pullNow(PullRequest{ProjectID: p.ID, ResetTagsSeen: seen}, log); err != nil {
		t.Fatal(err)
	}
	if got, want := h.tagsHere(p.ID), map[string]string{"seen": v1.ID, "unseen": v2.ID}; !reflect.DeepEqual(got, want) {
		t.Fatalf("tags here %v, want %v", got, want)
	}
	for _, line := range []string{"tag unseen was changed here", "tag moved was changed here"} {
		if !strings.Contains(log.String(), line) {
			t.Fatalf("log %q lacks %q", log.String(), line)
		}
	}
}

// A pull that completes reports the versions it recorded, oldest first,
// and the tag changes it made; one that has nothing to bring reports
// empty lists, not null.
func TestPullReportsWhatItDid(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	h.setTag(p, "old", v1.ID)
	h.mustPush(PushRequest{ProjectID: p.ID})
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "two")
	s3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "three")
	h.fake.setTag(serverID, "stable", s3.ID)
	h.fake.setTag(serverID, "old", "")

	done := h.pullJob(PullRequest{ProjectID: p.ID})
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("pull ended %s: %s", done.Status, done.Error)
	}
	var got PullResult
	if err := json.Unmarshal(done.Result, &got); err != nil {
		t.Fatalf("result %s: %v", done.Result, err)
	}
	want := PullResult{Pulled: []string{s2.ID, s3.ID}, Tags: []PulledTag{{Name: "old"}, {Name: "stable", VersionID: s3.ID}}}
	slices.SortFunc(got.Tags, func(a, b PulledTag) int { return strings.Compare(a.Name, b.Name) })
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("result %+v, want %+v", got, want)
	}

	if done = h.pullJob(PullRequest{ProjectID: p.ID}); done.Status != jobs.StatusCompleted {
		t.Fatalf("second pull ended %s: %s", done.Status, done.Error)
	}
	if string(done.Result) != `{"pulled":[],"tags":[]}` {
		t.Fatalf("second pull's result %s", done.Result)
	}
}
