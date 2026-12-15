package server

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// The first push of a project that is not linked creates the server
// project with its first version, records the link, and pushes the rest of
// the chain with its tags and publication records. CheckPush reports it
// first. Nothing is written to the project directory.
func TestFirstPush(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	if _, err := h.local.SetTag(ctx, local.SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v2.ID}); err != nil {
		t.Fatal(err)
	}
	h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"), ref(v3.ID, "acme/demo", "three"))
	dir := dirState(t, p.Path)
	before := h.localState(p.ID)

	check, err := h.svc.CheckPush(ctx, PushRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatalf("CheckPush: %v", err)
	}
	wantCheck := &PushCheck{
		CreatesProject:     true,
		Versions:           []string{v1.ID, v2.ID, v3.ID},
		TagChanges:         []TagSync{{Name: "stable", State: TagChangedHere, VersionID: v2.ID}},
		TagConflicts:       []TagSync{},
		PublicationChanges: 2,
		Missing:            []MissingVersion{},
	}
	if !reflect.DeepEqual(check, wantCheck) {
		t.Fatalf("CheckPush = %+v, want %+v", check, wantCheck)
	}
	if n := h.fake.count("createProject") + h.fake.count("pushVersion"); n != 0 {
		t.Fatalf("CheckPush sent %d versions", n)
	}

	h.mustPush(PushRequest{ProjectID: p.ID})

	ids := h.fakeProjectsNamed("demo")
	if len(ids) != 1 {
		t.Fatalf("the server has %d projects named demo", len(ids))
	}
	serverID := ids[0]
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID, v3.ID}) {
		t.Fatalf("server line %v", got)
	}
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(v2.ID)}) {
		t.Fatalf("server tags %v", got)
	}
	wantPubs := []string{
		"ghcr.io/acme/demo:one " + local.ShortID(v1.ID) + " sha256:oooooooo",
		"ghcr.io/acme/demo:three " + local.ShortID(v3.ID) + " sha256:tttttttt",
	}
	if got := h.serverPubs(serverID); !reflect.DeepEqual(got, wantPubs) {
		t.Fatalf("server records %v", got)
	}
	// The records went with their versions, not on their own.
	if n := h.fake.count("setPublication"); n != 0 {
		t.Fatalf("%d records were set on their own", n)
	}

	link := h.linkOf(p.ID)
	if link.ServerProjectID != serverID || link.ServerProjectName != "demo" || link.Status != linkOK || link.SyncedAt == nil {
		t.Fatalf("link %+v", *link)
	}
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID, v3.ID}) {
		t.Fatalf("copy %v", got)
	}
	if got := h.copyPubs(link.ID); !reflect.DeepEqual(got, []string{wantPubs[0] + " true", wantPubs[1] + " true"}) {
		t.Fatalf("copy records %v", got)
	}
	ps := h.sync(p.ID)
	if ps.State != StateInSync || ps.Unpushed != 0 || ps.TagsDiverged || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
		t.Fatalf("after the first push: %+v", ps)
	}
	if after := h.localState(p.ID); after != before {
		t.Fatalf("the push changed the versions here:\n%s\nwant\n%s", after, before)
	}
	if got := dirState(t, p.Path); got != dir {
		t.Fatalf("the push wrote to the project directory:\n%s\nwant\n%s", got, dir)
	}

	// Nothing is left to push.
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("second push = %v, want ErrNothingToPush", err)
	}
	if done := h.pushJob(PushRequest{ProjectID: p.ID}); done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrNothingToPush.Error()) {
		t.Fatalf("second push job = %s %q", done.Status, done.Error)
	}
}

// A first push takes the server name it is given, or the project's, and
// refuses one that breaks the name rule before it submits a job. A name
// the server has already is ErrServerNameTaken, and leaves no link.
func TestFirstPushName(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	ctx := ctxT(t)
	p, v1 := h.createProject("demo", "python >=3.12")

	if _, err := h.svc.Push(ctx, PushRequest{ProjectID: uuid.New()}); !errors.Is(err, local.ErrNotFound) {
		t.Fatalf("Push of an unknown project = %v, want ErrNotFound", err)
	}
	if _, err := h.svc.CheckPush(ctx, PushRequest{ProjectID: uuid.New()}); !errors.Is(err, local.ErrNotFound) {
		t.Fatalf("CheckPush of an unknown project = %v, want ErrNotFound", err)
	}
	if _, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID, ServerName: "Not A Name"}); !errors.Is(err, local.ErrInvalidName) {
		t.Fatalf("Push with an invalid name = %v, want ErrInvalidName", err)
	}
	if _, err := h.svc.CheckPush(ctx, PushRequest{ProjectID: p.ID, ServerName: "-bad"}); !errors.Is(err, local.ErrInvalidName) {
		t.Fatalf("CheckPush with an invalid name = %v, want ErrInvalidName", err)
	}

	// Someone else has a project named demo.
	other := h.fake.addProject("demo")
	h.fake.commit(other, testManifest("demo", "numpy >=2"), "theirs")
	before := h.localState(p.ID)
	err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	if !errors.Is(err, ErrServerNameTaken) {
		t.Fatalf("push of a taken name = %v, want ErrServerNameTaken", err)
	}
	if n := h.linkCount(p.ID); n != 0 {
		t.Fatalf("%d links after a refused first push", n)
	}
	if got := h.fake.line(other); len(got) != 1 {
		t.Fatalf("the other project's line changed: %v", got)
	}
	if h.localState(p.ID) != before {
		t.Fatal("a refused first push changed the versions here")
	}
	if ps := h.sync(p.ID); ps.State != StateNotLinked {
		t.Fatalf("after a refused first push: %+v", ps)
	}

	// Under another name it goes through.
	h.mustPush(PushRequest{ProjectID: p.ID, ServerName: "demo-two"})
	ids := h.fakeProjectsNamed("demo-two")
	if len(ids) != 1 || !reflect.DeepEqual(h.fake.line(ids[0]), []string{v1.ID}) {
		t.Fatalf("projects named demo-two %v", ids)
	}
	link := h.linkOf(p.ID)
	if link.ServerProjectName != "demo-two" || link.ServerProjectID != ids[0] {
		t.Fatalf("link %+v", *link)
	}

	// On a linked project a name is the link's, or nothing.
	if _, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID, ServerName: "demo-three"}); !errors.Is(err, local.ErrInvalidRequest) {
		t.Fatalf("Push of a linked project under another name = %v, want ErrInvalidRequest", err)
	}
	h.createVersion(p, "python >=3.12", "numpy >=2")
	h.mustPush(PushRequest{ProjectID: p.ID, ServerName: "demo-two"})
	if n := len(h.fake.line(ids[0])); n != 2 {
		t.Fatalf("the server line has %d versions, want 2", n)
	}
}

// A first push whose answer was lost, so that the server created the
// project and no link was recorded, is sent again by the next push. The
// server answers it 200 with the project it made: no second project, and
// the link points at the first.
func TestFirstPushSentAgain(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	// The fake server runs every request as the signed-in user, so the
	// record it keeps from the first attempt is this machine's.
	h.fake.mu.Lock()
	h.fake.user = apigen.UserRef{ID: "5f1c0f8e-7a43-4b55-9a51-1d3c1b2b0a01", Username: alice.Username}
	h.fake.mu.Unlock()
	ctx := ctxT(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.setRefs(p.ID, ref(v1.ID, "acme/demo", "one"))

	// The first attempt reached the server and its answer was lost.
	body, err := h.svc.pushBody(ctx, p.ID, v1.ID, []PublishedRef{ref(v1.ID, "acme/demo", "one")})
	if err != nil {
		t.Fatal(err)
	}
	created, err := h.fake.createProject(ctx, apigen.CreateProjectRequestObject{Body: &apigen.CreateProjectRequest{Name: "demo", Version: apiPushBody(*body)}})
	if _, ok := created.(apigen.CreateProject201JSONResponse); err != nil || !ok {
		t.Fatalf("createProject = %+v, %v", created, err)
	}
	serverID := h.fakeProjectsNamed("demo")[0]
	if n := h.linkCount(p.ID); n != 0 {
		t.Fatal("a link before the push")
	}

	var log bytes.Buffer
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, &log); err != nil {
		t.Fatalf("push again: %v\n%s", err, log.String())
	}
	if ids := h.fakeProjectsNamed("demo"); len(ids) != 1 {
		t.Fatalf("the server has %d projects named demo", len(ids))
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID}) {
		t.Fatalf("server line %v", got)
	}
	link := h.linkOf(p.ID)
	if link.ServerProjectID != serverID {
		t.Fatalf("link to %s, want %s", link.ServerProjectID, serverID)
	}
	if !strings.Contains(log.String(), "already has version") {
		t.Fatalf("log does not say the project was there:\n%s", log.String())
	}
	// The record went with the lost first attempt, and the 200 wrote
	// nothing: the push set it again, which changed nothing on the server,
	// and marked it as sent here.
	if got := h.serverPubs(serverID); len(got) != 1 {
		t.Fatalf("server records %v", got)
	}
	if got := h.copyPubs(link.ID); len(got) != 1 || !strings.HasSuffix(got[0], " true") {
		t.Fatalf("copy records %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}
}

// A first push that created the project and recorded the link, and failed
// before it read the new project's line, leaves the link with an empty
// copy. The next push refreshes it and sends the rest: it does not create
// a second project or fail for good.
func TestFirstPushFailsAfterTheLink(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")

	h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
		if op == "listVersions" {
			return &refusal{status: http.StatusServiceUnavailable, code: apigen.ErrorCodeIdentityProviderUnavailable}
		}
		return nil
	})
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("push = %v, want ErrUnreachable", err)
	}
	link := h.linkOf(p.ID)
	serverID := link.ServerProjectID
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID}) {
		t.Fatalf("server line %v", got)
	}
	if got := h.copyIDs(link.ID); len(got) != 0 || link.SyncedAt != nil {
		t.Fatalf("copy %v, synced %v", got, link.SyncedAt)
	}

	h.fake.setRefuse(nil)
	h.mustPush(PushRequest{ProjectID: p.ID})
	if ids := h.fakeProjectsNamed("demo"); len(ids) != 1 {
		t.Fatalf("the server has %d projects named demo", len(ids))
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID}) {
		t.Fatalf("server line %v", got)
	}
	if n := h.fake.count("createProject"); n != 1 {
		t.Fatalf("createProject ran %d times", n)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("after the second push: %+v", ps)
	}
}

// A push of a linked project sends the unpushed chain of the version it
// names, oldest first, and leaves later versions ready to push.
func TestPushChain(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	v3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	v4 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1")
	link := h.linkOf(p.ID)

	check, err := h.svc.CheckPush(ctxT(t), PushRequest{ProjectID: p.ID, VersionID: local.ShortID(v3.ID)})
	if err != nil {
		t.Fatal(err)
	}
	if check.CreatesProject || !reflect.DeepEqual(check.Versions, []string{v2.ID, v3.ID}) || len(check.Missing) != 0 {
		t.Fatalf("CheckPush = %+v", check)
	}

	var log bytes.Buffer
	if err := h.pushNow(PushRequest{ProjectID: p.ID, VersionID: local.ShortID(v3.ID)}, &log); err != nil {
		t.Fatal(err)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID, v3.ID}) {
		t.Fatalf("server line %v", got)
	}
	if !strings.Contains(log.String(), "pushed version "+local.ShortID(v3.ID)+" (2 of 2)") {
		t.Fatalf("log:\n%s", log.String())
	}
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID, v3.ID}) {
		t.Fatalf("copy %v", got)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(v4.ID, SyncReadyToPush, v3.ID, SyncOnServer, v2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows %v", got)
	}
	if l := h.linkOf(p.ID); deref(l.LatestVersionID) != v3.ID {
		t.Fatalf("link latest %s", deref(l.LatestVersionID))
	}

	// With no version named, the newest goes.
	h.mustPush(PushRequest{ProjectID: p.ID})
	if got := h.fake.line(serverID); len(got) != 4 || got[3] != v4.ID {
		t.Fatalf("server line %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("after the push: %+v", ps)
	}
	if _, err := h.svc.Push(ctxT(t), PushRequest{ProjectID: p.ID, VersionID: "nonesuch"}); !errors.Is(err, local.ErrNotFound) {
		t.Fatalf("Push of an unknown version = %v, want ErrNotFound", err)
	}
}

// A push whose versions do not build on the server's latest is refused
// before anything is sent, with the missing versions and what changed in
// each; nothing changes here, and the copy shows what is missing.
func TestPushRefused(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	b2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "plots")
	b3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.14"), "newer plots")
	before := h.localState(p.ID)
	pushes := h.fake.count("pushVersion")

	check, err := h.svc.CheckPush(ctxT(t), PushRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	if len(check.Missing) != 2 || !reflect.DeepEqual(check.Versions, []string{a2.ID}) {
		t.Fatalf("CheckPush = %+v", check)
	}

	err = h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	var nl *NotLatestError
	if !errors.As(err, &nl) || !errors.Is(err, ErrNotLatest) {
		t.Fatalf("push = %v, want a NotLatestError", err)
	}
	if nl.LatestVersionID != b3.ID || len(nl.Missing) != 2 || nl.Missing[0].ID != b2.ID || nl.Missing[1].ID != b3.ID {
		t.Fatalf("NotLatestError %+v", nl)
	}
	m := nl.Missing[0]
	if m.PushedBy != "bob" || m.Description != "plots" || !reflect.DeepEqual(m.Added, []string{"seaborn >=0.13"}) {
		t.Fatalf("missing %+v", m)
	}
	if len(nl.Missing[1].Changed) != 1 || !strings.HasPrefix(nl.Missing[1].Changed[0], "seaborn") {
		t.Fatalf("missing %+v", nl.Missing[1])
	}
	if !strings.Contains(err.Error(), "2 versions") {
		t.Fatalf("message %q", err.Error())
	}
	if n := h.fake.count("pushVersion"); n != pushes {
		t.Fatal("a refused push sent a version")
	}
	if h.localState(p.ID) != before {
		t.Fatal("a refused push changed the versions here")
	}
	ps := h.sync(p.ID)
	if ps.State != StateDiverged || len(ps.Missing) != 2 {
		t.Fatalf("after the refused push: %+v", ps)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, b2.ID, b3.ID}) {
		t.Fatalf("server line %v", got)
	}

	// Through the job, the same refusal fails it with the same message.
	if done := h.pushJob(PushRequest{ProjectID: p.ID}); done.Status != jobs.StatusFailed || !strings.Contains(done.Error, ErrNotLatest.Error()) {
		t.Fatalf("push job %s %q", done.Status, done.Error)
	}
}

// A teammate's push that lands between two versions of one push makes the
// server refuse the second: the first stays on the server and in the copy,
// the second stays here, and the error names the teammate's version.
func TestPushRaceBetweenVersions(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	a3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")

	var b3 fakeVersion
	h.onPush(http.MethodPost, "/versions", 2, func(*http.Request) {
		b3 = h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2", "seaborn >=0.13"), "plots")
	})
	err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	h.net.onRequest(nil)
	var nl *NotLatestError
	if !errors.As(err, &nl) || len(nl.Missing) != 1 || nl.Missing[0].ID != b3.ID || !reflect.DeepEqual(nl.Missing[0].Added, []string{"seaborn >=0.13"}) {
		t.Fatalf("push = %v (%+v), want a NotLatestError naming b3", err, nl)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID, b3.ID}) {
		t.Fatalf("server line %v", got)
	}
	link := h.linkOf(p.ID)
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID, b3.ID}) {
		t.Fatalf("copy %v", got)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(a3.ID, SyncNeedsRebase, b3.ID, SyncServerOnly, a2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateDiverged {
		t.Fatalf("state %+v", ps)
	}
}

// A push that stops halfway keeps what the server accepted: the next push
// sends only the rest. A version whose answer was lost is on the server,
// and the next push finds it there; one that reaches the server between
// the refresh and its request is answered 200 and changes nothing.
func TestPushInterrupted(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	a3 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")
	link := h.linkOf(p.ID)

	// The server goes away before the second version.
	h.onPush(http.MethodPost, "/versions", 2, func(*http.Request) { h.ts.down.Store(true) })
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrUnreachable) {
		t.Fatalf("push = %v, want ErrUnreachable", err)
	}
	h.net.onRequest(nil)
	h.ts.down.Store(false)
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID}) {
		t.Fatalf("copy after the interrupted push %v", got)
	}
	if got := states(h.rows(p.ID)); !equal(got, want(a3.ID, SyncReadyToPush, a2.ID, SyncOnServer, v1.ID, SyncOnServer)) {
		t.Fatalf("rows %v", got)
	}
	pushes := h.fake.count("pushVersion")
	h.mustPush(PushRequest{ProjectID: p.ID})
	if n := h.fake.count("pushVersion") - pushes; n != 1 {
		t.Fatalf("the next push sent %d versions, want 1", n)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID, a3.ID}) {
		t.Fatalf("server line %v", got)
	}

	// A version the server has whose answer was lost.
	a4 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1")
	a5 := h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2", "scipy >=1", "polars >=1")
	h.push(serverID, a4)
	pushes = h.fake.count("pushVersion")
	h.mustPush(PushRequest{ProjectID: p.ID})
	if n := h.fake.count("pushVersion") - pushes; n != 1 {
		t.Fatalf("the push sent %d versions, want only a5", n)
	}

	// A version that reaches the server between the refresh and its push,
	// with a record that then goes on its own.
	a6 := h.createVersion(p, "python >=3.12", "polars >=1")
	h.setRefs(p.ID, ref(a6.ID, "acme/demo", "six"))
	h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) { h.push(serverID, a6) })
	h.mustPush(PushRequest{ProjectID: p.ID})
	h.net.onRequest(nil)
	if got := h.fake.line(serverID); len(got) != 6 || got[4] != a5.ID || got[5] != a6.ID {
		t.Fatalf("server line %v", got)
	}
	if got := h.serverPubs(serverID); len(got) != 1 || !strings.Contains(got[0], local.ShortID(a6.ID)) {
		t.Fatalf("server records %v", got)
	}
	if got := h.copyPubs(link.ID); len(got) != 1 || !strings.HasSuffix(got[0], " true") {
		t.Fatalf("copy records %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync || ps.PublicationsToSend != 0 {
		t.Fatalf("after the pushes: %+v", ps)
	}
}

// Cancelling a push job between two versions keeps the first on the
// server and in the copy, and the job ends cancelled.
func TestPushCancelled(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	h.createVersion(p, "python >=3.12", "numpy >=2", "pandas >=2")

	var jobID atomic.Value
	h.onPush(http.MethodPost, "/versions", 2, func(r *http.Request) {
		id := jobID.Load().(jobs.Job).ID
		if err := h.runner.Cancel(context.Background(), id); err != nil {
			t.Error(err)
		}
		<-r.Context().Done()
	})
	job, err := h.svc.Push(ctxT(t), PushRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	jobID.Store(*job)
	done, err := h.runner.Wait(ctxT(t), job.ID)
	if err != nil {
		t.Fatal(err)
	}
	h.net.onRequest(nil)
	if done.Status != jobs.StatusCancelled {
		t.Fatalf("job %s %q", done.Status, done.Error)
	}
	if latest := h.version(p.ID, "latest"); deref(done.VersionID) != latest.ID {
		t.Fatalf("a cancelled push names version %s, want the newest, %s", deref(done.VersionID), latest.ID)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID}) {
		t.Fatalf("server line %v", got)
	}
	if got := h.copyIDs(h.linkOf(p.ID).ID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID}) {
		t.Fatalf("copy %v", got)
	}
}

// A push waits its turn behind another job of the project, and a second
// push is refused while the first is pending.
func TestPushBusy(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	ctx := ctxT(t)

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
	if deref(push.VersionID) != v2.ID {
		t.Fatalf("a pending push names version %s, want %s", deref(push.VersionID), v2.ID)
	}
	var busy *local.BusyError
	if _, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID}); !errors.As(err, &busy) || !errors.Is(err, local.ErrProjectBusy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != push.ID {
		t.Fatalf("a second Push = %v, want a BusyError naming %s", err, push.ID)
	}
	close(release)
	h.wait(held)
	h.wait(push)
	if got := h.fake.line(serverID); len(got) != 2 || got[1] != v2.ID {
		t.Fatalf("server line %v", got)
	}
}

// A push with no version names the newest version when it is asked for,
// and pushes that one, also when a version is recorded after it was asked
// for and before it runs.
func TestPushPushesTheNewestWhenAsked(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	v2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	ctx := ctxT(t)

	release := make(chan struct{})
	held, err := h.local.SubmitWhenIdle(ctx, p.ID, func() (*local.IdleJob, error) {
		return &local.IdleJob{Type: jobs.TypePublish, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	// A new version whose job waits behind the held one: it is recorded
	// after the push is asked for and before the push runs.
	h.clock.Advance(time.Second)
	manifest := testManifest(p.Name, "python >=3.12", "numpy >=2", "pandas >=2")
	res, err := h.local.CreateVersion(ctx, local.CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, Manifest: &manifest})
	if err != nil || res.Job == nil || res.Job.Status != jobs.StatusPending {
		t.Fatalf("CreateVersion behind a running job = %+v, %v", res, err)
	}
	push, err := h.svc.Push(ctx, PushRequest{ProjectID: p.ID})
	if err != nil || push.Status != jobs.StatusPending || deref(push.VersionID) != v2.ID {
		t.Fatalf("Push = %+v, %v; want a pending push of version %s", push, err, v2.ID)
	}
	close(release)
	h.wait(held)
	h.wait(res.Job)
	if v3 := h.version(p.ID, "latest"); v3.ID == v2.ID {
		t.Fatal("no version was recorded")
	}
	done, err := h.runner.Wait(ctx, push.ID)
	if err != nil {
		t.Fatal(err)
	}
	if done.Status != jobs.StatusCompleted || deref(done.VersionID) != v2.ID {
		t.Fatalf("push %s %q naming %s, want completed naming %s", done.Status, done.Error, deref(done.VersionID), v2.ID)
	}
	if got := h.fake.line(serverID); !reflect.DeepEqual(got, []string{v1.ID, v2.ID}) {
		t.Fatalf("server line %v, want up to version 2", got)
	}
}

// A refresh that runs while a version is pushed, and records it and a
// teammate's version after it before the push records the server's
// answer: the push's write of the version keeps both, and the latest is
// the teammate's (rule 1 of "Writing the copy": a write that records the
// server's answer to a push never removes a version).
func TestPushRecordKeepsLaterVersions(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	a2 := h.createVersion(p, "python >=3.12", "numpy >=2")
	link := h.linkOf(p.ID)
	var b3 fakeVersion
	h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) {
		// Before the push reaches the server: the version gets there
		// first, a teammate pushes after it, and a refresh of this machine
		// records both.
		h.push(serverID, a2)
		b3 = h.fake.commit(serverID, testManifest("demo", "numpy >=2", "scipy >=1"), "from a teammate")
		if _, err := h.svc.Refresh(context.Background(), p.ID); err != nil {
			t.Errorf("the refresh during the push: %v", err)
		}
	})
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); err != nil {
		t.Fatalf("push: %v", err)
	}
	h.net.onRequest(nil)
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, []string{v1.ID, a2.ID, b3.ID}) {
		t.Fatalf("copy %v, want v1, a2 and the teammate's b3", got)
	}
	if l := h.linkOf(p.ID); deref(l.LatestVersionID) != b3.ID {
		t.Fatalf("latest %s, want the teammate's", deref(l.LatestVersionID))
	}
	if ps := h.sync(p.ID); ps.State != StateBehind || len(ps.Missing) != 1 || ps.Missing[0].ID != b3.ID {
		t.Fatalf("after the push: %+v", ps)
	}
}

// More than 100 versions land on the server between a push's refresh and
// its request. When the copy cannot be refreshed after the refusal, the
// NotLatestError carries the 100 versions the refusal listed and counts
// all of them; the next push, whose refresh reads the whole line, carries
// every missing version. Nothing takes the refusal's list for the whole.
func TestPushNotLatestPastTheRefusalsList(t *testing.T) {
	t.Parallel()
	h := newPushHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	h.createVersion(p, "python >=3.12", "numpy >=2")
	link := h.linkOf(p.ID)
	n := maxMissing + 1
	h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) {
		for i := range n {
			h.fake.commit(serverID, testManifest("demo", fmt.Sprintf("scipy >=%d", i+1)), "")
		}
		// The refresh after the refusal fails.
		h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
			if op == "listTags" {
				return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
			}
			return nil
		})
	})
	// The push's refresh records when it read the line: refresh first, so
	// the copy is compared as of then.
	h.refresh(p.ID)
	before := h.snapshot(link.ID)
	err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	h.net.onRequest(nil)
	var nl *NotLatestError
	if !errors.As(err, &nl) || len(nl.Missing) != maxMissing || nl.MissingCount != n {
		t.Fatalf("push = %v (%+v), want a NotLatestError with %d versions listed and %d counted", err, nl, maxMissing, n)
	}
	line := h.fake.line(serverID)
	if nl.LatestVersionID != line[len(line)-1] || nl.Missing[0].ID != line[1] || nl.Missing[maxMissing-1].ID != line[maxMissing] {
		t.Fatalf("NotLatestError %s, first %s, last listed %s", nl.LatestVersionID, nl.Missing[0].ID, nl.Missing[maxMissing-1].ID)
	}
	if !strings.Contains(err.Error(), fmt.Sprintf("%d versions", n)) {
		t.Fatalf("message %q", err.Error())
	}
	if after := h.snapshot(link.ID); after != before {
		t.Fatal("the failed refresh changed the copy")
	}

	h.fake.setRefuse(nil)
	err = h.pushNow(PushRequest{ProjectID: p.ID}, nil)
	if !errors.As(err, &nl) || len(nl.Missing) != n || nl.MissingCount != n || nl.Missing[n-1].ID != line[n] {
		t.Fatalf("the next push = %v (%+v), want every one of the %d missing versions", err, nl, n)
	}
	if ps := h.sync(p.ID); ps.State != StateDiverged || len(ps.Missing) != n {
		t.Fatalf("after the refusal: %+v", ps)
	}
}
