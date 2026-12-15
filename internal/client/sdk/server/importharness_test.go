package server

import (
	"context"
	"errors"
	"io"
	"os"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// errRunner is a jobs.Memory that keeps the error each job's body
// returned, so a test can match a failed job's error with errors.Is.
type errRunner struct {
	*jobs.Memory
	mu   sync.Mutex
	errs map[uuid.UUID]error
}

func (r *errRunner) Submit(ctx context.Context, projectID uuid.UUID, typ jobs.Type, run jobs.Func, opts ...jobs.SubmitOption) (*jobs.Job, error) {
	return r.Memory.Submit(ctx, projectID, typ, func(ctx context.Context, log io.Writer) error {
		err := run(ctx, log)
		if id, ok := jobs.IDFromContext(ctx); ok {
			r.mu.Lock()
			r.errs[id] = err
			r.mu.Unlock()
		}
		return err
	}, opts...)
}

// err returns the error the job's body returned.
func (r *errRunner) err(id uuid.UUID) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.errs[id]
}

// failingInstall is fakePixi whose install fails.
type failingInstall struct{ fakePixi }

func (failingInstall) Install(context.Context, string, io.Writer) error {
	return errors.New("the solver ran out of patience")
}

// importHarness is a listHarness whose project SDK keeps the errors of its
// jobs, for the import from a server.
type importHarness struct {
	*listHarness
	jobs *errRunner
}

// newImportHarness returns an importHarness connected to a fake server
// whose authentication type is auth, with pixi as the project SDK's pixi.
func newImportHarness(t *testing.T, auth apigen.AuthType, pixi local.PixiRunner) *importHarness {
	t.Helper()
	h := &linkHarness{harness: newHarness(t), runner: jobs.NewMemory(jobs.Options{})}
	runner := &errRunner{Memory: h.runner, errs: map[uuid.UUID]error{}}
	h.newLocalWith(runner, pixi, "alice")
	h.svc = h.newService()
	h.ts = newTestServer(t, auth)
	h.fake = newFakeServer(h.ts, h.clock.Now)
	if auth == apigen.AuthTypeOIDC {
		h.token = h.ts.idp.Token(alice)
	}
	list := installProjectList(h.ts, h.fake)
	if _, err := h.svc.Connect(ctxT(t), h.connectRequest()); err != nil {
		t.Fatal(err)
	}
	return &importHarness{listHarness: &listHarness{linkHarness: h, list: list}, jobs: runner}
}

// startImport asks for an import and fails the test when the call is
// refused.
func (h *importHarness) startImport(req ImportServerProjectRequest) (*local.Project, *jobs.Job) {
	h.t.Helper()
	p, job, err := h.svc.ImportServerProject(ctxT(h.t), req)
	if err != nil {
		h.t.Fatalf("ImportServerProject: %v", err)
	}
	if job.Type != jobs.TypeServerImport || job.ProjectID != p.ID {
		h.t.Fatalf("ImportServerProject returned job %+v for project %s", *job, p.ID)
	}
	return p, job
}

// finish waits for the import job and returns it with the error its body
// returned.
func (h *importHarness) finish(job *jobs.Job) (jobs.Job, error) {
	h.t.Helper()
	done, err := h.runner.Wait(ctxT(h.t), job.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return done, h.jobs.err(job.ID)
}

// importNow imports and waits for the job, and returns the project and the
// job's error.
func (h *importHarness) importNow(req ImportServerProjectRequest) (*local.Project, error) {
	h.t.Helper()
	p, job := h.startImport(req)
	done, err := h.finish(job)
	if (err == nil) != (done.Status == jobs.StatusCompleted) {
		h.t.Fatalf("import job ended %s with error %v", done.Status, err)
	}
	return p, err
}

// mustImport imports and fails the test unless the job completes.
func (h *importHarness) mustImport(req ImportServerProjectRequest) *local.Project {
	h.t.Helper()
	p, err := h.importNow(req)
	if err != nil {
		h.t.Fatalf("import: %v", err)
	}
	return p
}

// assertNothingLeft fails the test unless an import of p left nothing
// behind: no project row, no import record, no version, no tag, no link,
// no row of any copy whose link is gone, and no project directory.
func (h *linkHarness) assertNothingLeft(p *local.Project) {
	h.t.Helper()
	for _, c := range []struct {
		model any
		where string
	}{
		{&local.Project{}, "id = ?"},
		{&local.ProjectVersion{}, "project_id = ?"},
		{&local.ProjectTag{}, "project_id = ?"},
		{&ProjectLink{}, "project_id = ?"},
	} {
		var n int64
		if err := h.db.Model(c.model).Where(c.where, p.ID).Count(&n).Error; err != nil {
			h.t.Fatal(err)
		}
		if n != 0 {
			h.t.Errorf("%T: %d rows left for project %s", c.model, n, p.ID)
		}
	}
	var pending int64
	if err := h.db.Table("client_pending_imports").Where("project_id = ?", p.ID).Count(&pending).Error; err != nil {
		h.t.Fatal(err)
	}
	if pending != 0 {
		h.t.Errorf("the import record of project %s is left", p.ID)
	}
	for _, model := range []any{&ServerVersion{}, &ServerTag{}, &ServerPublication{}} {
		var n int64
		if err := h.db.Model(model).Where("link_id NOT IN (?)", h.db.Model(&ProjectLink{}).Select("id")).Count(&n).Error; err != nil {
			h.t.Fatal(err)
		}
		if n != 0 {
			h.t.Errorf("%T: %d rows left of a link that is gone", model, n)
		}
	}
	if _, err := os.Stat(p.Path); !errors.Is(err, os.ErrNotExist) {
		h.t.Errorf("the project directory %s is left (%v)", p.Path, err)
	}
	if _, err := h.local.GetProject(ctxT(h.t), p.ID); !errors.Is(err, local.ErrNotFound) {
		h.t.Errorf("GetProject after a failed import: %v, want local.ErrNotFound", err)
	}
}

// writes counts the operations of the fake server that write.
func (h *linkHarness) writes() int {
	n := 0
	for _, op := range []string{"createProject", "pushVersion", "setTag", "deleteTag", "setPublication", "deletePublication"} {
		n += h.fake.count(op)
	}
	return n
}
