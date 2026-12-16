package server

import (
	"context"
	"errors"
	"net/http"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// holdGetVersion makes the fake server's answers to getVersion wait, from
// the nth request on, until release is called or the request's context
// ends. reached is closed when the nth request arrives.
func (h *linkHarness) holdGetVersion(n int32) (reached <-chan struct{}, release func()) {
	arrived, gate := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	var arrive, open sync.Once
	h.ts.stub.GetVersionFunc = func(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
		if calls.Add(1) >= n {
			arrive.Do(func() { close(arrived) })
			select {
			case <-gate:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return h.fake.getVersion(ctx, req)
	}
	rel := func() { open.Do(func() { close(gate) }) }
	h.t.Cleanup(rel)
	return arrived, rel
}

// The same server project can be imported again under another name: each
// import is another local project with its own link and its own copy of
// the line, and nothing is refused.
func TestImportServerProjectAgain(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, line := h.demoProject()
	a := h.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "demo"})
	b := h.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "demo-again"})
	la, lb := h.linkOf(a.ID), h.linkOf(b.ID)
	if la.ID == lb.ID || la.ServerProjectID != serverID || lb.ServerProjectID != serverID {
		t.Fatalf("links %+v and %+v", *la, *lb)
	}
	for _, p := range []*local.Project{a, b} {
		h.wantLine(p.ID, line)
		if got := h.copyIDs(h.linkOf(p.ID).ID); !reflect.DeepEqual(got, lineOf(line)) {
			t.Fatalf("copy of %s: %v", p.Name, got)
		}
		if ps := h.sync(p.ID); ps.State != StateInSync {
			t.Fatalf("sync of %s: %+v", p.Name, ps)
		}
	}
	list := h.listed("")
	want := []LocalProjectRef{{ID: a.ID, Name: "demo"}, {ID: b.ID, Name: "demo-again"}}
	if len(list.Projects) != 1 || !reflect.DeepEqual(list.Projects[0].LocalProjects, want) {
		t.Fatalf("server project list %+v", list.Projects)
	}
}

// Two imports of one server project at once each make their project, link
// and copy; two at once under one name make one project, and the other is
// refused with local.ErrNameTaken.
func TestImportServerProjectConcurrently(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, line := h.demoProject()

	// Both jobs reach the server before either goes on.
	var waiting sync.WaitGroup
	waiting.Add(2)
	both := make(chan struct{})
	go func() { waiting.Wait(); close(both) }()
	h.ts.stub.GetVersionFunc = func(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
		if req.Version == line[0].ID {
			waiting.Done()
			<-both
		}
		return h.fake.getVersion(ctx, req)
	}
	var mu sync.Mutex
	var projects []*local.Project
	var jobsStarted []*jobs.Job
	var wg sync.WaitGroup
	for _, name := range []string{"one", "two"} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			p, job, err := h.svc.ImportServerProject(ctxT(t), ImportServerProjectRequest{ServerProjectID: serverID, Name: name})
			if err != nil {
				t.Errorf("ImportServerProject(%s): %v", name, err)
				return
			}
			mu.Lock()
			projects, jobsStarted = append(projects, p), append(jobsStarted, job)
			mu.Unlock()
		}()
	}
	wg.Wait()
	if len(jobsStarted) != 2 {
		t.FailNow()
	}
	for i, job := range jobsStarted {
		if _, err := h.finish(job); err != nil {
			t.Fatalf("import %s: %v", projects[i].Name, err)
		}
	}
	if h.linkOf(projects[0].ID).ID == h.linkOf(projects[1].ID).ID {
		t.Fatal("two imports share a link")
	}
	for _, p := range projects {
		h.wantLine(p.ID, line)
		if ps := h.sync(p.ID); ps.State != StateInSync {
			t.Fatalf("sync of %s: %+v", p.Name, ps)
		}
	}

	h.ts.stub.GetVersionFunc = h.fake.getVersion
	var refused atomic.Int32
	var ok []*jobs.Job
	for range 2 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, job, err := h.svc.ImportServerProject(ctxT(t), ImportServerProjectRequest{ServerProjectID: serverID, Name: "same"})
			switch {
			case errors.Is(err, local.ErrNameTaken):
				refused.Add(1)
			case err != nil:
				t.Errorf("ImportServerProject: %v", err)
			default:
				mu.Lock()
				ok = append(ok, job)
				mu.Unlock()
			}
		}()
	}
	wg.Wait()
	if refused.Load() != 1 || len(ok) != 1 {
		t.Fatalf("%d imports under one name refused, %d accepted; want one of each", refused.Load(), len(ok))
	}
	if _, err := h.finish(ok[0]); err != nil {
		t.Fatal(err)
	}
}

// A version pushed while the import reads the line, between two pages of
// it, is in the line the import records: the line read is a longer prefix
// of the server's, and still one chain. A tag set meanwhile, after the
// tags were read, comes with the next refresh.
func TestImportServerProjectLineGrowsBetweenPages(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, _ := h.demoProject()
	h.fake.setPageSize(2)
	var grown atomic.Bool
	var v4 fakeVersion
	h.ts.stub.ListVersionsFunc = func(ctx context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
		out, err := h.fake.listVersions(ctx, req)
		if req.Params.Cursor == nil && grown.CompareAndSwap(false, true) {
			v4 = h.fake.commit(serverID, testManifest("demo", "polars >=1"), "pushed during the import")
			h.fake.setTag(serverID, "new", v4.ID)
		}
		return out, err
	}
	p := h.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	line := h.fake.fakeLine(serverID)
	if len(line) != 4 || line[3].ID != v4.ID {
		t.Fatalf("the server's line has %d versions", len(line))
	}
	h.wantLine(p.ID, line)
	link := h.linkOf(p.ID)
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, lineOf(line)) || deref(link.LatestVersionID) != v4.ID {
		t.Fatalf("copy %v, latest %s", got, deref(link.LatestVersionID))
	}
	if ps := h.sync(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
		t.Fatalf("sync after the import: %+v", ps)
	}
	if _, ok := h.tagsHere(p.ID)["new"]; ok {
		t.Fatal("a tag set after the tags were read was imported")
	}
	ps := h.refresh(p.ID)
	if ps.State != StateInSync || len(ps.Tags) != 1 || ps.Tags[0].Name != "new" || ps.Tags[0].State != TagChangedOnServer {
		t.Fatalf("refresh after the import: %+v", ps)
	}
}

// A version pushed after the import read the line is not in what it
// records: the import records the line it read, a prefix of the server's,
// and reads as in sync until the next refresh, which finds the project
// behind; a pull then brings the version and the tag that moved with it.
// The refresh of the server project list after the import, which would
// refresh the new link too, is left out, so the test sees what the import
// recorded.
func TestImportServerProjectLineGrowsAfterTheRead(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	h.svc.refreshProjects = func(context.Context) error { return nil }
	serverID, line := h.demoProject()
	var grown atomic.Bool
	var v4 fakeVersion
	h.ts.stub.GetVersionFunc = func(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
		if grown.CompareAndSwap(false, true) {
			v4 = h.fake.commit(serverID, testManifest("demo", "polars >=1"), "pushed during the import")
			h.fake.setTag(serverID, "beta", v4.ID)
		}
		return h.fake.getVersion(ctx, req)
	}
	p := h.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	h.wantLine(p.ID, line)
	wantOnDisk(t, p.Path, line[2])
	link := h.linkOf(p.ID)
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, lineOf(line)) {
		t.Fatalf("copy %v, want the line read", got)
	}
	if got := h.tagsHere(p.ID)["beta"]; got != line[2].ID {
		t.Fatalf("tag beta here is on %s, want where the import read it", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("sync after the import: %+v", ps)
	}

	ps := h.refresh(p.ID)
	if ps.State != StateBehind || len(ps.Missing) != 1 || ps.Missing[0].ID != v4.ID || len(ps.Tags) != 1 || ps.Tags[0].State != TagChangedOnServer {
		t.Fatalf("refresh after the import: %+v", ps)
	}
	h.mustPull(PullRequest{ProjectID: p.ID})
	h.wantLine(p.ID, h.fake.fakeLine(serverID))
	if got := h.tagsHere(p.ID)["beta"]; got != v4.ID {
		t.Fatalf("tag beta here is on %s after the pull", got)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 {
		t.Fatalf("sync after the pull: %+v", ps)
	}
}

// An import cancelled halfway through the line leaves nothing behind, and
// a second import with the same name and path then succeeds.
func TestImportServerProjectCancelled(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, line := h.demoProject()
	reached, release := h.holdGetVersion(2)
	p, job := h.startImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	wait(t, reached, "the second version's request")
	var recorded int64
	h.db.Model(&local.ProjectVersion{}).Where("project_id = ?", p.ID).Count(&recorded)
	if recorded != 1 {
		t.Fatalf("%d versions recorded before the second arrived, want 1", recorded)
	}
	if err := h.runner.Cancel(ctxT(t), job.ID); err != nil {
		t.Fatal(err)
	}
	done, err := h.finish(job)
	if done.Status != jobs.StatusCancelled || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled import ended %s: %v", done.Status, err)
	}
	h.assertNothingLeft(p)
	release()

	h.ts.stub.GetVersionFunc = h.fake.getVersion
	again := h.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine", Path: p.Path})
	h.wantLine(again.ID, line)
	if ps := h.sync(again.ID); ps.State != StateInSync {
		t.Fatalf("sync after the second import: %+v", ps)
	}
}

// An import a crash interrupted halfway through the line is undone at the
// next start (local.RecoverImports): no project, version, link, copy or
// directory is left, the interrupted job cannot bring any back, and the
// next import succeeds. The crash is a second project SDK over the same
// database with a runner of its own, as after a restart.
func TestImportServerProjectCrashed(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, line := h.demoProject()
	reached, release := h.holdGetVersion(3)
	p, job := h.startImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	wait(t, reached, "the third version's request")

	runner := jobs.NewMemory(jobs.Options{})
	t.Cleanup(runner.Close)
	restarted := newLocalService(t, h.harness, runner, fakePixi{}, "alice")
	if err := restarted.RecoverImports(ctxT(t)); err != nil {
		t.Fatalf("RecoverImports: %v", err)
	}
	h.assertNothingLeft(p)

	release()
	if done, err := h.finish(job); done.Status != jobs.StatusFailed || err == nil {
		t.Fatalf("the interrupted import ended %s: %v", done.Status, err)
	}
	h.assertNothingLeft(p)

	svc, err := New(Options{DB: h.db, Local: restarted, Secrets: h.store, HTTPClient: &http.Client{Transport: h.net}, Now: h.clock.Now})
	if err != nil {
		t.Fatal(err)
	}
	again, job2, err := svc.ImportServerProject(ctxT(t), ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	if err != nil {
		t.Fatal(err)
	}
	if done, err := runner.Wait(ctxT(t), job2.ID); err != nil || done.Status != jobs.StatusCompleted {
		t.Fatalf("import after the crash: %+v, %v", done, err)
	}
	h.wantLine(again.ID, line)
	if ps, err := svc.GetSync(ctxT(t), again.ID); err != nil || ps.State != StateInSync {
		t.Fatalf("sync after the import: %+v, %v", ps, err)
	}
}

// An install that fails after the line is recorded keeps the project,
// linked, in sync and in state install_failed.
func TestImportServerProjectInstallFails(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, failingInstall{})
	serverID, line := h.demoProject()
	p, err := h.importNow(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine", Install: true})
	if err == nil {
		t.Fatal("an import whose install fails succeeded")
	}
	d, gerr := h.local.GetProject(ctxT(t), p.ID)
	if gerr != nil || d.State != local.StateInstallFailed {
		t.Fatalf("project %+v, %v", d, gerr)
	}
	h.wantLine(p.ID, line)
	if l := h.linkOf(p.ID); l.ServerProjectID != serverID {
		t.Fatalf("link %+v", *l)
	}
	if ps := h.sync(p.ID); ps.State != StateInSync {
		t.Fatalf("sync %+v", ps)
	}
}

// The job imports only from the server the import was asked for: a
// connection replaced while it runs fails it with ErrNotConnected, and
// leaves nothing behind.
func TestImportServerProjectConnectionReplaced(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, _ := h.demoProject()
	arrived, gate := make(chan struct{}), make(chan struct{})
	var once sync.Once
	h.ts.stub.GetProjectFunc = func(ctx context.Context, req apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
		once.Do(func() { close(arrived); <-gate })
		return h.list.getProject(ctx, req)
	}
	p, job := h.startImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	wait(t, arrived, "the project's request")
	h.connectTo()
	close(gate)
	_, err := h.finish(job)
	mustErr(t, err, ErrNotConnected)
	h.assertNothingLeft(p)
}
