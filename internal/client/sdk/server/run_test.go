package server

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"runtime"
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

// The tests here cover Run, the automatic pull of
// https://github.com/nebari-dev/nebi/issues/733 ("Refresh and automatic
// pull"), against the fake server, with Run's timer in the test's hands:
// no test waits for a minute or depends on how long anything takes. The
// real server's test is in run_realserver_test.go.

// runWait is one wait Run asked its timer for: how long, and the channel
// the test fires to end it.
type runWait struct {
	d    time.Duration
	fire chan time.Time
}

// runTimer stands in for Run's timer. Run asks it for a wait at the end of
// each round, so receiving a wait means a round has ended.
type runTimer struct {
	t     *testing.T
	waits chan runWait
}

// next waits for the end of Run's next round and returns the wait Run
// asked for after it.
func (rt *runTimer) next() runWait {
	rt.t.Helper()
	return wait(rt.t, rt.waits, "a round of Run to end")
}

// tick ends the wait w, and waits for the end of the round that follows.
func (rt *runTimer) tick(w runWait) runWait {
	rt.t.Helper()
	w.fire <- time.Time{}
	return rt.next()
}

// quiet fails the test when Run ends a round within a short while: it is
// waiting, and nothing should wake it.
func (rt *runTimer) quiet() {
	rt.t.Helper()
	select {
	case w := <-rt.waits:
		rt.t.Fatalf("Run ran a round it should not have (it then asked to wait %s)", w.d)
	case <-time.After(50 * time.Millisecond):
	}
}

// startRun starts h.svc.Run with a runTimer, and returns the timer and a
// stop that cancels Run and waits for it to return. The test's cleanup
// stops it too.
func (h *linkHarness) startRun() (*runTimer, func()) {
	h.t.Helper()
	rt := &runTimer{t: h.t, waits: make(chan runWait, 64)}
	h.svc.after = func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		rt.waits <- runWait{d: d, fire: ch}
		return ch
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- h.svc.Run(ctx) }()
	var once sync.Once
	stop := func() {
		once.Do(func() {
			cancel()
			if err := wait(h.t, done, "Run to return"); err != nil {
				h.t.Errorf("Run returned %v", err)
			}
		})
	}
	h.t.Cleanup(stop)
	return rt, stop
}

// jobsOf returns the project's jobs of the type, oldest first.
func (h *linkHarness) jobsOf(projectID uuid.UUID, typ jobs.Type) []jobs.Job {
	h.t.Helper()
	list, err := h.runner.ProjectJobs(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []jobs.Job
	for _, j := range list {
		if j.Type == typ {
			out = append(out, j)
		}
	}
	return out
}

// waitPulls waits for every pull job of the project and fails the test
// unless there are n and each completed.
func (h *linkHarness) waitPulls(projectID uuid.UUID, n int) {
	h.t.Helper()
	pulls := h.jobsOf(projectID, jobs.TypePull)
	if len(pulls) != n {
		h.t.Fatalf("project %s has %d pull jobs, want %d", projectID, len(pulls), n)
	}
	for _, j := range pulls {
		h.wait(&j)
	}
}

// A behind project gets a pull job with no user action, which brings the
// teammate's versions and tag down without touching the project directory;
// the project ends in sync, and the next round submits nothing.
func TestRunPullsBehind(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	dir := dirState(t, h.project(p.ID).Path)
	installed := h.project(p.ID).InstalledVersionID
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "numpy")
	v3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2", "pandas >=2"), "pandas")
	h.fake.setTag(serverID, "stable", v3.ID)

	rt, _ := h.startRun()
	w := rt.next()
	if w.d != time.Minute {
		t.Fatalf("Run waits %s after a round, want a minute", w.d)
	}
	h.waitPulls(p.ID, 1)
	if got := h.chainIDs(p.ID); !reflect.DeepEqual(got, []string{v3.ID, v2.ID, v1.ID}) {
		t.Fatalf("versions here %v", got)
	}
	if got := h.tagsHere(p.ID); got["stable"] != v3.ID {
		t.Fatalf("tags here %v", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
		t.Fatalf("after the automatic pull: %+v", ps)
	}
	if got := dirState(t, h.project(p.ID).Path); got != dir {
		t.Fatalf("the automatic pull touched the project directory:\nbefore\n%s\nafter\n%s", dir, got)
	}
	if pr := h.project(p.ID); !sameID(pr.InstalledVersionID, installed) {
		t.Fatalf("installed version %v, was %v", pr.InstalledVersionID, installed)
	}
	for _, typ := range []jobs.Type{jobs.TypeInstall, jobs.TypeCreateVersion} {
		if got := h.jobsOf(p.ID, typ); len(got) != 0 {
			t.Fatalf("the automatic pull ran %d %s jobs", len(got), typ)
		}
	}

	// Nothing new: a refresh, and no job.
	before := h.fake.count("listTags")
	rt.tick(w)
	if h.fake.count("listTags") == before {
		t.Fatal("the next round did not refresh the project")
	}
	h.waitPulls(p.ID, 1)
}

// A tag that changed on the server only gets a pull job, which sets it
// here; a tag changed here is left as it is, is not sent, and alone gets
// no pull.
func TestRunPullsServerOnlyTagChange(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	h.setTag(p, "mine", v1.ID)

	rt, _ := h.startRun()
	w := rt.next()
	if got := h.jobsOf(p.ID, jobs.TypePull); len(got) != 0 {
		t.Fatalf("a tag changed here got %d pull jobs", len(got))
	}

	h.fake.setTag(serverID, "stable", v1.ID)
	rt.tick(w)
	h.waitPulls(p.ID, 1)
	if got := h.tagsHere(p.ID); got["stable"] != v1.ID || got["mine"] != v1.ID {
		t.Fatalf("tags here %v", got)
	}
	ps := h.sync(p.ID)
	if ps.State != StateInSync || !ps.TagsDiverged || !reflect.DeepEqual(tagsOf(ps), []string{tagLine("mine", TagChangedHere, v1.ID, "")}) {
		t.Fatalf("after the automatic pull: %+v", ps)
	}
	if got := h.serverTags(serverID); !reflect.DeepEqual(got, []string{"stable " + local.ShortID(v1.ID)}) {
		t.Fatalf("server tags %v", got)
	}
}

// A tag changed here and on the server keeps the change made here: the
// automatic pull never resets it.
func TestRunKeepsTagChangedHere(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	h.fake.setTag(serverID, "stable", v1.ID)
	h.refresh(p.ID)
	h.mustPull(PullRequest{ProjectID: p.ID})
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	h.refresh(p.ID)
	h.mustPull(PullRequest{ProjectID: p.ID})
	h.setTag(p, "stable", v2.ID) // changed here
	v3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "pandas >=2"), "")
	h.fake.setTag(serverID, "stable", v3.ID) // and on the server

	rt, _ := h.startRun()
	rt.next()
	h.waitPulls(p.ID, 3)
	if got := h.chainIDs(p.ID); got[0] != v3.ID {
		t.Fatalf("versions here %v", got)
	}
	if got := h.tagsHere(p.ID); got["stable"] != v2.ID {
		t.Fatalf("the automatic pull moved a tag changed here: %v", got)
	}
	ps := h.sync(p.ID)
	if !ps.TagsDiverged || !reflect.DeepEqual(tagsOf(ps), []string{tagLine("stable", TagConflict, v2.ID, v3.ID)}) {
		t.Fatalf("after the automatic pull: %+v", ps)
	}
}

// A diverged project gets no pull job: nothing is recorded, and GetSync
// reports diverged with the missing versions.
func TestRunDivergedGetsNothing(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	h.createVersion(p, "python >=3.12", "scipy >=1")
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "numpy")
	h.fake.setTag(serverID, "stable", v2.ID)
	here := h.localState(p.ID)

	rt, _ := h.startRun()
	w := rt.next()
	rt.tick(w)
	if got := h.jobsOf(p.ID, jobs.TypePull); len(got) != 0 {
		t.Fatalf("a diverged project got %d pull jobs", len(got))
	}
	if h.localState(p.ID) != here {
		t.Fatal("the automatic pull changed a diverged project")
	}
	ps := h.sync(p.ID)
	if ps.State != StateDiverged || len(ps.Missing) != 1 || ps.Missing[0].ID != v2.ID ||
		!reflect.DeepEqual(ps.Missing[0].Added, []string{"numpy >=2"}) || ps.Unpushed != 1 {
		t.Fatalf("GetSync = %+v", ps)
	}
}

// A pull that is pending or running is not doubled: the next rounds submit
// none while it waits behind another job of the project.
func TestRunDoesNotDoublePull(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	release := make(chan struct{})
	blocker, err := h.runner.Submit(ctxT(t), p.ID, jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		select {
		case <-release:
		case <-ctx.Done():
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")

	rt, _ := h.startRun()
	w := rt.next()
	pulls := h.jobsOf(p.ID, jobs.TypePull)
	if len(pulls) != 1 || pulls[0].Status != jobs.StatusPending {
		t.Fatalf("pull jobs %+v, want one pending", pulls)
	}
	w = rt.tick(w)
	rt.tick(w)
	if got := h.jobsOf(p.ID, jobs.TypePull); len(got) != 1 {
		t.Fatalf("%d pull jobs, want 1", len(got))
	}

	// A pull the user asks for is not doubled either.
	if _, err := h.svc.Pull(ctxT(t), PullRequest{ProjectID: p.ID}); !errors.Is(err, local.ErrProjectBusy) {
		t.Fatalf("Pull while the automatic one is pending = %v, want ErrProjectBusy", err)
	}
	close(release)
	h.wait(blocker)
	h.waitPulls(p.ID, 1)
	if got := h.chainIDs(p.ID); got[0] != v2.ID {
		t.Fatalf("versions here %v", got)
	}
}

// A server that cannot be reached changes nothing and doubles the wait,
// up to 16 minutes; the next round that reaches it waits a minute again
// and pulls.
func TestRunUnreachableBacksOff(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	link := h.linkOf(p.ID)
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	copied := h.snapshot(link.ID)
	here := h.localState(p.ID)
	h.ts.down.Store(true)

	rt, _ := h.startRun()
	w := rt.next()
	var waits []time.Duration
	for range 6 {
		waits = append(waits, w.d)
		w = rt.tick(w)
	}
	if want := []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 16 * time.Minute, 16 * time.Minute}; !reflect.DeepEqual(waits, want) {
		t.Fatalf("waits %v, want %v", waits, want)
	}
	if h.snapshot(link.ID) != copied || h.localState(p.ID) != here {
		t.Fatal("a round that could not reach the server changed the copy or the versions")
	}
	if got := h.jobsOf(p.ID, jobs.TypePull); len(got) != 0 {
		t.Fatalf("%d pull jobs while the server was down", len(got))
	}
	if conn := h.row(); conn.UnreachableSince == nil || conn.AuthExpired {
		t.Fatalf("connection %s", describe(&conn))
	}

	h.ts.down.Store(false)
	w = rt.tick(w)
	if w.d != time.Minute {
		t.Fatalf("Run waits %s after the server answered, want a minute", w.d)
	}
	h.waitPulls(p.ID, 1)
	if got := h.chainIDs(p.ID); got[0] != v2.ID {
		t.Fatalf("versions here %v", got)
	}
}

// Expired credentials stop the refreshes: the rounds that follow make no
// call to the server. A new sign-in starts a round at once, which pulls.
func TestRunStopsOnAuthExpired(t *testing.T) {
	t.Parallel()
	h := newPullHarnessAuth(t, apigen.AuthTypeOIDC)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	h.ts.revoke(h.token)
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")

	rt, _ := h.startRun()
	w := rt.next()
	if conn := h.row(); !conn.AuthExpired {
		t.Fatalf("connection %s", describe(&conn))
	}
	h.net.reset()
	for range 3 {
		w = rt.tick(w)
	}
	if n := h.net.count(h.ts.host(), ""); n != 0 {
		t.Fatalf("%d calls to the server while the credentials were expired", n)
	}
	if got := h.jobsOf(p.ID, jobs.TypePull); len(got) != 0 {
		t.Fatalf("%d pull jobs while the credentials were expired", len(got))
	}

	// Signing in again (here with a new token) wakes Run at once.
	h.token = h.ts.idp.Token(alice)
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: h.ts.URL(), Token: h.token}); err != nil {
		t.Fatal(err)
	}
	rt.next()
	h.waitPulls(p.ID, 1)
	if got := h.chainIDs(p.ID); got[0] != v2.ID {
		t.Fatalf("versions here %v", got)
	}
}

// A connection whose credentials expired before Run started makes no call
// to the server.
func TestRunStartsExpired(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	h.linkedProject("demo", "python >=3.12")
	if err := h.db.Model(&Connection{}).Where("1 = 1").Update("auth_expired", true).Error; err != nil {
		t.Fatal(err)
	}
	h.net.reset()
	rt, _ := h.startRun()
	w := rt.next()
	rt.tick(w)
	if n := h.net.count(h.ts.host(), ""); n != 0 {
		t.Fatalf("%d calls to the server with expired credentials", n)
	}
}

// projectCalls counts the fake server's operations by project ID.
type projectCalls struct {
	mu sync.Mutex
	n  map[string]int
}

func (pc *projectCalls) get(id string) int {
	pc.mu.Lock()
	defer pc.mu.Unlock()
	return pc.n[id]
}

// countCalls makes the fake server count its operations by project, and
// refuse what refuse returns (nil for none).
func (h *linkHarness) countCalls(refuse func(op, projectID string) *refusal) *projectCalls {
	pc := &projectCalls{n: map[string]int{}}
	h.fake.setRefuse(func(op, id string, _ *string) *refusal {
		pc.mu.Lock()
		pc.n[id]++
		pc.mu.Unlock()
		if refuse != nil {
			return refuse(op, id)
		}
		return nil
	})
	return pc
}

// A project gone or no longer shared is skipped from the round after the
// one that found it so, until another refresh finds it again; a link
// removed during a round is skipped; the other projects are refreshed and
// pulled.
func TestRunSkipsGoneAndDeniedLinks(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	pa, _, a := h.linkedProject("a", "python >=3.12")
	pb, _, b := h.linkedProject("b", "python >=3.12")
	pc, _, c := h.linkedProject("c", "python >=3.12")
	pd, _, d := h.linkedProject("d", "python >=3.12")
	_ = pc
	calls := h.countCalls(nil)
	h.fake.deny(b, true)
	h.fake.deleteProject(c)

	rt, _ := h.startRun()
	w := rt.next()
	if h.linkOf(pb.ID).Status != linkDenied || h.linkOf(pc.ID).Status != linkGone {
		t.Fatalf("links %+v %+v", *h.linkOf(pb.ID), *h.linkOf(pc.ID))
	}
	if ps := h.sync(pb.ID); ps.State != StateDenied {
		t.Fatalf("b: %+v", ps)
	}
	before := map[string]int{a: calls.get(a), b: calls.get(b), c: calls.get(c)}
	v2 := h.fake.commit(d, testManifest("d", "python >=3.12", "numpy >=2"), "")

	// d's link is removed while the round runs, at its first request to
	// the server: d is skipped (or its refresh, when it came first, records
	// nothing), and the round goes on.
	dLink := h.linkOf(pd.ID).ID
	var unlinked atomic.Bool
	h.net.onRequest(func(r *http.Request) {
		if strings.Contains(r.URL.Path, "/projects/") && unlinked.CompareAndSwap(false, true) {
			if err := h.svc.Unlink(context.Background(), dLink); err != nil {
				t.Errorf("Unlink: %v", err)
			}
		}
	})
	w = rt.tick(w)
	h.net.onRequest(nil)
	if calls.get(a) == before[a] {
		t.Fatal("a was not refreshed")
	}
	if calls.get(b) != before[b] || calls.get(c) != before[c] {
		t.Fatalf("a gone or denied link was refreshed: b %d -> %d, c %d -> %d", before[b], calls.get(b), before[c], calls.get(c))
	}
	if !unlinked.Load() {
		t.Fatal("the round made no request")
	}
	if got := h.jobsOf(pd.ID, jobs.TypePull); len(got) != 0 || h.chainIDs(pd.ID)[0] == v2.ID {
		t.Fatal("a project whose link was removed was pulled")
	}

	// Shared again: a refresh the user asks for sets the link back to ok,
	// and the rounds take it again.
	h.fake.deny(b, false)
	v3 := h.fake.commit(b, testManifest("b", "python >=3.12", "pandas >=2"), "")
	if _, err := h.svc.Refresh(ctxT(t), pb.ID); err != nil {
		t.Fatal(err)
	}
	rt.tick(w)
	h.waitPulls(pb.ID, 1)
	if got := h.chainIDs(pb.ID); got[0] != v3.ID {
		t.Fatalf("b's versions %v", got)
	}
	h.waitPulls(pa.ID, 0)
	h.waitPulls(pc.ID, 0)
}

// With no connection a round makes no call; a connect wakes Run, which
// refreshes and pulls at once.
func TestRunWithoutConnection(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	url := h.row().URL
	if err := h.svc.Disconnect(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	v2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "")
	h.net.reset()

	rt, _ := h.startRun()
	w := rt.next()
	rt.tick(w)
	if n := h.net.count(h.ts.host(), ""); n != 0 {
		t.Fatalf("%d calls with no connection", n)
	}
	rt.quiet()
	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: url, Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	rt.next()
	h.waitPulls(p.ID, 1)
	if got := h.chainIDs(p.ID); got[0] != v2.ID {
		t.Fatalf("versions here %v", got)
	}
}

// A connection replaced while a round runs ends the round: the links of
// the old server that were not refreshed yet are not, and the new
// connection's round starts at once. Connecting to the old server again
// brings its projects back into the rounds.
func TestRunConnectionReplaced(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	pa, _, a := h.linkedProject("a", "python >=3.12")
	pb, _, b := h.linkedProject("b", "python >=3.12")
	if h.linkOf(pa.ID).ID.String() > h.linkOf(pb.ID).ID.String() {
		pa, pb, a, b = pb, pa, b, a // a is refreshed first
	}
	oldURL := h.row().URL
	other := newTestServer(t, apigen.AuthTypeDummy)
	newFakeServer(other, h.clock.Now)
	calls := h.countCalls(nil)
	vb := h.fake.commit(b, testManifest(pb.Name, "python >=3.12", "numpy >=2"), "")

	rt, _ := h.startRun()
	w := rt.next()
	h.waitPulls(pb.ID, 1)
	before := calls.get(b)

	var replaced atomic.Bool
	h.net.onRequest(func(r *http.Request) {
		// Connect's own requests go to the other server.
		if strings.Contains(r.URL.Path, "/projects/"+a+"/") && replaced.CompareAndSwap(false, true) {
			if _, err := h.svc.Connect(context.Background(), ConnectRequest{URL: other.URL(), Username: "dev"}); err != nil {
				t.Errorf("Connect: %v", err)
			}
		}
	})
	vb2 := h.fake.commit(b, testManifest(pb.Name, "python >=3.12", "pandas >=2"), "")
	w.fire <- time.Time{}
	rt.next() // the round that the connect ended
	rt.next() // the round the connect woke, on the other server
	h.net.onRequest(nil)
	if calls.get(b) != before {
		t.Fatal("a link of the old server was refreshed after the connection was replaced")
	}
	if got := h.chainIDs(pb.ID); got[0] != vb.ID {
		t.Fatalf("b's versions %v", got)
	}

	if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: oldURL, Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	rt.next()
	h.waitPulls(pb.ID, 2)
	if got := h.chainIDs(pb.ID); got[0] != vb2.ID {
		t.Fatalf("b's versions %v", got)
	}
}

// Many linked projects: each behind one is pulled, and one whose refresh
// fails does not stop the others.
func TestRunManyProjects(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	type proj struct {
		p        *local.Project
		serverID string
		latest   string
	}
	var ps []proj
	for i := range 6 {
		p, _, serverID := h.linkedProject(fmt.Sprintf("p%d", i), "python >=3.12")
		v := h.fake.commit(serverID, testManifest(p.Name, "python >=3.12", "numpy >=2"), "")
		ps = append(ps, proj{p: p, serverID: serverID, latest: v.ID})
	}
	failing := ps[2].serverID
	h.countCalls(func(op, id string) *refusal {
		if id == failing && op == "listVersions" {
			return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
		}
		return nil
	})

	rt, _ := h.startRun()
	if w := rt.next(); w.d != time.Minute {
		t.Fatalf("Run waits %s, want a minute", w.d)
	}
	for i, pr := range ps {
		if pr.serverID == failing {
			h.waitPulls(pr.p.ID, 0)
			if h.linkOf(pr.p.ID).Status != linkOK {
				t.Fatal("a server error marked the link")
			}
			continue
		}
		h.waitPulls(pr.p.ID, 1)
		if got := h.chainIDs(pr.p.ID); got[0] != pr.latest {
			t.Fatalf("project %d: versions %v", i, got)
		}
	}
}

// Stopping Run while a refresh waits for the server returns promptly,
// cancels the request, and leaves no goroutine of Run behind.
//
// It does not run in parallel: it counts the goroutines of every Run in
// the process.
func TestRunStopsDuringRefresh(t *testing.T) {
	h := newPullHarness(t)
	h.linkedProject("demo", "python >=3.12")
	started := make(chan struct{}, 1)
	var cancelled atomic.Bool
	h.net.onRequest(func(r *http.Request) {
		select {
		case started <- struct{}{}:
		default:
		}
		<-r.Context().Done()
		cancelled.Store(true)
	})
	_, stop := h.startRun()
	wait(t, started, "the refresh to reach the server")
	stopped := make(chan struct{})
	go func() {
		stop()
		close(stopped)
	}()
	wait(t, stopped, "Run to stop")
	if !cancelled.Load() {
		t.Fatal("the request in flight was not cancelled")
	}
	if n := goroutinesIn("server.(*Service).Run", "server.(*Service).runRound"); n != 0 {
		t.Fatalf("%d goroutines of Run are left", n)
	}
}

// goroutinesIn counts the goroutines whose stack holds one of the
// functions.
func goroutinesIn(funcs ...string) int {
	buf := make([]byte, 1<<20)
	buf = buf[:runtime.Stack(buf, true)]
	n := 0
	for _, g := range strings.Split(string(buf), "\n\n") {
		for _, f := range funcs {
			if strings.Contains(g, f+"(") {
				n++
				break
			}
		}
	}
	return n
}

// Run runs once per service: a second call while it runs is refused, and a
// service with no project SDK cannot run it.
func TestRunOnce(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	rt, _ := h.startRun()
	rt.next()
	if err := h.svc.Run(ctxT(t)); !errors.Is(err, errRunning) {
		t.Fatalf("second Run = %v, want errRunning", err)
	}
	bare := newHarness(t)
	if err := bare.svc.Run(ctxT(t)); !errors.Is(err, errNoLocal) {
		t.Fatalf("Run without Local = %v, want errNoLocal", err)
	}
}

// A server that answers and fails slows Run down as an unreachable one
// does: a 500 on everything, and an answer the spec rules out, double the
// wait up to 16 minutes, and the connection is not marked unreachable. The
// next round that refreshes a project waits a minute again, and pulls.
func TestRunFailingServerBacksOff(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		answer http.HandlerFunc
	}{
		{"500 on everything", func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusInternalServerError)
		}},
		{"an answer outside the spec", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`[1, 2, 3]`))
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			h := newPullHarness(t)
			var serverIDs []string
			var ps []*local.Project
			for i := range 3 {
				p, _, serverID := h.linkedProject(fmt.Sprintf("p%d", i), "python >=3.12")
				ps, serverIDs = append(ps, p), append(serverIDs, serverID)
			}
			v2 := h.fake.commit(serverIDs[0], testManifest("p0", "python >=3.12", "numpy >=2"), "")
			h.ts.answer(c.answer)

			rt, _ := h.startRun()
			w := rt.next()
			var waits []time.Duration
			for range 5 {
				waits = append(waits, w.d)
				w = rt.tick(w)
			}
			if want := []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 16 * time.Minute}; !reflect.DeepEqual(waits, want) {
				t.Fatalf("waits %v, want %v", waits, want)
			}
			if conn := h.row(); conn.UnreachableSince != nil {
				t.Fatalf("a failing server marked the connection unreachable: %s", describe(&conn))
			}
			for _, p := range ps {
				if got := h.jobsOf(p.ID, jobs.TypePull); len(got) != 0 || h.linkOf(p.ID).Status != linkOK {
					t.Fatalf("a failing server got %d pull jobs, link %s", len(got), h.linkOf(p.ID).Status)
				}
			}

			h.ts.answer(nil)
			if w = rt.tick(w); w.d != time.Minute {
				t.Fatalf("Run waits %s after the server served the round, want a minute", w.d)
			}
			h.waitPulls(ps[0].ID, 1)
			if got := h.chainIDs(ps[0].ID); got[0] != v2.ID {
				t.Fatalf("versions here %v", got)
			}
		})
	}
}

// A 429 stops the round at once, and the wait before the next is at least
// its Retry-After, in seconds or as a date, up to 16 minutes, and doubles
// as for an unreachable server without one. The round after it that the
// server serves waits a minute again.
func TestRunTooManyRequests(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	var ps []*local.Project
	for i := range 3 {
		p, _, _ := h.linkedProject(fmt.Sprintf("p%d", i), "python >=3.12")
		ps = append(ps, p)
	}
	var retryAfter atomic.Value
	retryAfter.Store("600")
	h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		if v := retryAfter.Load().(string); v != "" {
			w.Header().Set("Retry-After", v)
		}
		w.WriteHeader(http.StatusTooManyRequests)
	})
	h.net.reset()

	rt, _ := h.startRun()
	w := rt.next()
	if w.d != 10*time.Minute {
		t.Fatalf("Run waits %s after Retry-After: 600, want 10 minutes", w.d)
	}
	if n := h.net.count(h.ts.host(), ""); n != 1 {
		t.Fatalf("the round made %d requests after a 429, want 1", n)
	}
	for _, c := range []struct {
		retryAfter string
		want       time.Duration
	}{
		{"", 16 * time.Minute},
		{"7200", 16 * time.Minute},
		{h.clock.Now().Add(5 * time.Minute).UTC().Format(http.TimeFormat), 16 * time.Minute},
	} {
		retryAfter.Store(c.retryAfter)
		if w = rt.tick(w); w.d != c.want {
			t.Fatalf("Run waits %s after Retry-After %q, want %s", w.d, c.retryAfter, c.want)
		}
	}
	if conn := h.row(); conn.UnreachableSince != nil {
		t.Fatalf("a 429 marked the connection unreachable: %s", describe(&conn))
	}

	h.ts.answer(nil)
	if w = rt.tick(w); w.d != time.Minute {
		t.Fatalf("Run waits %s after the server served the round, want a minute", w.d)
	}
	retryAfter.Store(h.clock.Now().Add(5 * time.Minute).UTC().Format(http.TimeFormat))
	h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Retry-After", retryAfter.Load().(string))
		w.WriteHeader(http.StatusTooManyRequests)
	})
	if w = rt.tick(w); w.d != 5*time.Minute {
		t.Fatalf("Run waits %s after a Retry-After date five minutes ahead, want 5 minutes", w.d)
	}
}

// Refreshes that fail for one project each, gone, denied or with a version
// this machine rejects, slow nothing down, even when every refresh of the
// round fails so.
func TestRunProjectFailuresDoNotBackOff(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	_, _, gone := h.linkedProject("gone", "python >=3.12")
	_, _, denied := h.linkedProject("denied", "python >=3.12")
	_, _, rejected := h.linkedProject("rejected", "python >=3.12")
	h.fake.deleteProject(gone)
	h.fake.deny(denied, true)
	h.fake.commit(rejected, testManifest("rejected", "python >=3.12", "numpy >=2"), "")
	h.fake.setTamper(func(v *apigen.VersionWithFiles) { v.Lock += "\n# tampered" })

	rt, _ := h.startRun()
	w := rt.next()
	if w.d != time.Minute {
		t.Fatalf("Run waits %s after a round of project failures, want a minute", w.d)
	}
	if w = rt.tick(w); w.d != time.Minute {
		t.Fatalf("Run waits %s after a round whose one refresh was rejected, want a minute", w.d)
	}
}

// A link that another process marks gone after the round read the links,
// and before the link's turn, is skipped: the round makes no request for
// its project, and the link stays gone.
func TestRunSkipsALinkMarkedDuringTheRound(t *testing.T) {
	t.Parallel()
	h := newPullHarness(t)
	pa, _, a := h.linkedProject("a", "python >=3.12")
	pb, _, b := h.linkedProject("b", "python >=3.12")
	links := map[string]uuid.UUID{a: h.linkOf(pa.ID).ID, b: h.linkOf(pb.ID).ID}
	calls := h.countCalls(nil)

	// At the round's first request, the project of the other link is
	// marked gone, as another process's refresh would.
	var first, other atomic.Value
	h.net.onRequest(func(r *http.Request) {
		for id, mine := range map[string]string{a: b, b: a} {
			if strings.Contains(r.URL.Path, "/projects/"+id) && first.CompareAndSwap(nil, id) {
				other.Store(mine)
				h.withDB(func(tx *gorm.DB) error { return markLink(tx, links[mine], linkGone, h.clock.Now()) })
			}
		}
	})
	rt, _ := h.startRun()
	rt.next()
	h.net.onRequest(nil)
	marked, _ := other.Load().(string)
	if marked == "" {
		t.Fatal("the round made no request")
	}
	if n := calls.get(marked); n != 0 {
		t.Fatalf("the round made %d requests for a link marked gone before its turn", n)
	}
	if got := h.linkOf(map[string]*local.Project{a: pa, b: pb}[marked].ID).Status; got != linkGone {
		t.Fatalf("the marked link is %s", got)
	}
}
