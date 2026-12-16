package server

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

const jobTimeout = 10 * time.Second

// jobEnv is a handler with its runner, for tests that submit their own
// jobs.
type jobEnv struct {
	opts Options
	h    http.Handler
}

func newJobEnv(t *testing.T) jobEnv {
	t.Helper()
	return newJobEnvWith(t, jobs.Options{})
}

// newJobEnvWith is newJobEnv with a runner built from runnerOpts.
func newJobEnvWith(t *testing.T, runnerOpts jobs.Options) jobEnv {
	t.Helper()
	opts := testOptionsWith(t, runnerOpts)
	return jobEnv{opts: opts, h: newHandler(t, opts)}
}

// submit submits run straight to the runner, with the project's name as
// the SDK records it (jobs.WithProjectName); a project that does not exist
// gives none.
func (e jobEnv) submit(t *testing.T, projectID uuid.UUID, typ jobs.Type, run jobs.Func) jobs.Job {
	t.Helper()
	names, err := e.opts.Service.ProjectNames(context.Background(), []uuid.UUID{projectID})
	if err != nil {
		t.Fatal(err)
	}
	j, err := e.opts.Jobs.Submit(context.Background(), projectID, typ, run, jobs.WithProjectName(names[projectID]))
	if err != nil {
		t.Fatal(err)
	}
	return *j
}

func (e jobEnv) wait(t *testing.T, id uuid.UUID) jobs.Job {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), jobTimeout)
	defer cancel()
	j, err := e.opts.Jobs.Wait(ctx, id)
	if err != nil {
		t.Fatal(err)
	}
	return j
}

// createProject creates a project through the SDK and waits for its create
// job.
func (e jobEnv) createProject(t *testing.T, name string) *local.Project {
	t.Helper()
	p, j, err := e.opts.Service.CreateProject(context.Background(), local.CreateProjectRequest{
		Description: "First version",
		Name:        name,
		Spec:        &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, j.ID)
	return p
}

// stepBody is a job body that writes each string sent on steps, and
// completes when steps is closed. It stops when cancelled, so a failing
// test does not hang the runner's Close.
func stepBody(steps <-chan string) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		for {
			select {
			case s, ok := <-steps:
				if !ok {
					return nil
				}
				io.WriteString(log, s)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// hold is a job body that runs until released or cancelled.
type hold struct {
	started, release chan struct{}
}

func newHold() *hold { return &hold{started: make(chan struct{}), release: make(chan struct{})} }

func (h *hold) body(ctx context.Context, _ io.Writer) error {
	close(h.started)
	select {
	case <-h.release:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (h *hold) waitStarted(t *testing.T) {
	t.Helper()
	select {
	case <-h.started:
	case <-time.After(jobTimeout):
		t.Fatal("job did not start")
	}
}

func decodeJob(t *testing.T, rec *httptest.ResponseRecorder) api.Job {
	t.Helper()
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
	var j api.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	return j
}

func TestListJobs(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "listed")
	create := e.opts.Jobs.List(jobs.ListFilter{ProjectID: p.ID})[0]

	failed := e.submit(t, p.ID, jobs.TypeInstall, func(context.Context, io.Writer) error { return errors.New("boom") })
	e.wait(t, failed.ID)
	other := uuid.New() // a project that does not exist
	h := newHold()
	running := e.submit(t, other, jobs.TypeUninstall, h.body)
	t.Cleanup(func() { close(h.release) })
	h.waitStarted(t)

	tests := []struct {
		query string
		want  []uuid.UUID
	}{
		{"", []uuid.UUID{running.ID, failed.ID, create.ID}},
		{"?status=failed", []uuid.UUID{failed.ID}},
		{"?status=running,completed", []uuid.UUID{running.ID, create.ID}},
		{"?type=install", []uuid.UUID{failed.ID}},
		{"?type=create,%20uninstall", []uuid.UUID{running.ID, create.ID}},
		{"?status=running&status=completed", []uuid.UUID{running.ID, create.ID}},
		{"?type=create&type=uninstall", []uuid.UUID{running.ID, create.ID}},
		{"?project_id=" + p.ID.String(), []uuid.UUID{failed.ID, create.ID}},
		{"?project_id=" + p.ID.String() + "&status=completed&type=create", []uuid.UUID{create.ID}},
		{"?limit=2", []uuid.UUID{running.ID, failed.ID}},
		{"?status=", []uuid.UUID{running.ID, failed.ID, create.ID}},
		{"?project_id=" + uuid.NewString(), []uuid.UUID{}},
	}
	for _, tt := range tests {
		t.Run(tt.query, func(t *testing.T) {
			rec := do(e.h, http.MethodGet, api.Prefix+"/jobs"+tt.query)
			if rec.Code != http.StatusOK {
				t.Fatalf("status %d, body %s", rec.Code, rec.Body)
			}
			var body struct {
				Jobs []api.Job `json:"jobs"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
				t.Fatal(err)
			}
			if body.Jobs == nil {
				t.Fatalf("jobs is not an array: %s", rec.Body)
			}
			got := make([]uuid.UUID, len(body.Jobs))
			for i, j := range body.Jobs {
				got[i] = uuid.MustParse(j.ID)
			}
			if !slices.Equal(got, tt.want) {
				t.Fatalf("got %v, want %v", got, tt.want)
			}
		})
	}

	// The payload carries the project's name when the project exists.
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs")
	var body api.JobList
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	for _, j := range body.Jobs {
		want := ""
		if j.ProjectID == p.ID.String() {
			want = "listed"
		}
		if j.ProjectName != want {
			t.Errorf("job %s project_name %q, want %q", j.ID, j.ProjectName, want)
		}
	}
	if strings.Contains(rec.Body.String(), `"project_name":""`) {
		t.Errorf("an unknown project's name is sent empty instead of left out: %s", rec.Body)
	}
}

func TestListJobsRefusesUnknownFilters(t *testing.T) {
	e := newJobEnv(t)
	for _, tt := range []struct{ query, param, value string }{
		{"?status=done", "status", "done"},
		{"?status=running,done", "status", "done"},
		{"?type=rollback", "type", "rollback"},
		{"?project_id=nope", "project_id", "nope"},
		{"?project_id=" + uuid.Nil.String(), "project_id", uuid.Nil.String()},
		{"?limit=0", "limit", "0"},
		{"?limit=ten", "limit", "ten"},
		{"?limit=1&limit=2", "limit", "1,2"},
		{"?project_id=a&project_id=b", "project_id", "a,b"},
	} {
		t.Run(tt.query, func(t *testing.T) {
			rec := do(e.h, http.MethodGet, api.Prefix+"/jobs"+tt.query)
			if rec.Code != http.StatusUnprocessableEntity {
				t.Fatalf("status %d, want 422", rec.Code)
			}
			body := decodeError(t, rec)
			if body.Code != api.CodeInvalidParameter || body.Details["parameter"] != tt.param || body.Details["value"] != tt.value {
				t.Fatalf("error %+v", body)
			}
		})
	}
}

func TestGetJob(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "detail")
	j := e.submit(t, p.ID, jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		jobs.ReportStage(ctx, "install")
		return nil
	})
	e.wait(t, j.ID)

	got := decodeJob(t, do(e.h, http.MethodGet, api.Prefix+"/jobs/"+j.ID.String()))
	if got.ID != j.ID.String() || got.ProjectID != p.ID.String() || got.ProjectName != "detail" || got.Type != string(jobs.TypeInstall) ||
		got.Status != string(jobs.StatusCompleted) || got.Stage != "install" || got.StartedAt == nil || got.FinishedAt == nil {
		t.Fatalf("job %+v", got)
	}
}

// A job reports the version it recorded by its ID, which is a hash of 64
// hex characters, not a UUID. The API passes it on unchanged.
func TestGetJobCarriesTheVersionID(t *testing.T) {
	e := newJobEnv(t)
	p, created, err := e.opts.Service.CreateProject(context.Background(), local.CreateProjectRequest{
		Description: "First version",
		Name:        "versioned",
		Spec:        &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(t, created.ID)
	latest, err := e.opts.Service.GetVersion(context.Background(), p.ID, local.LatestTag)
	if err != nil {
		t.Fatal(err)
	}
	if len(latest.ID) != 64 {
		t.Fatalf("version ID %q, want a hash of 64 characters", latest.ID)
	}

	got := decodeJob(t, do(e.h, http.MethodGet, api.Prefix+"/jobs/"+created.ID.String()))
	if got.Type != string(jobs.TypeCreate) || got.Status != string(jobs.StatusCompleted) || got.VersionID != latest.ID {
		t.Fatalf("job %+v, want the completed create job with version_id %s", got, latest.ID)
	}

	// A job that recorded no version leaves version_id out.
	plain := e.submit(t, p.ID, jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	e.wait(t, plain.ID)
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+plain.ID.String())
	if strings.Contains(rec.Body.String(), "version_id") {
		t.Fatalf("a job with no version must leave version_id out, got %s", rec.Body)
	}
}

func TestUnknownJobOnEveryRoute(t *testing.T) {
	e := newJobEnv(t)
	routes := []struct{ method, suffix string }{
		{http.MethodGet, ""},
		{http.MethodPost, "/cancel"},
		{http.MethodGet, "/logs"},
		{http.MethodGet, "/logs/stream"},
	}
	for _, id := range []string{uuid.NewString(), "not-a-uuid"} {
		for _, rt := range routes {
			t.Run(rt.method+" "+id+rt.suffix, func(t *testing.T) {
				rec := do(e.h, rt.method, api.Prefix+"/jobs/"+id+rt.suffix)
				if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeUnknownJob {
					t.Fatalf("status %d, body %s", rec.Code, rec.Body)
				}
			})
		}
	}
}

func TestUnknownJobAfterEviction(t *testing.T) {
	e := newJobEnvWith(t, jobs.Options{KeepFinished: 1})
	var first uuid.UUID
	for i := range 2 {
		p := uuid.New()
		j := e.submit(t, p, jobs.TypeDeleteFiles, func(context.Context, io.Writer) error { return nil })
		e.wait(t, j.ID)
		if err := e.opts.Jobs.ProjectDeleted(context.Background(), p); err != nil {
			t.Fatal(err)
		}
		if i == 0 {
			first = j.ID
		}
	}
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+first.String())
	if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeUnknownJob {
		t.Fatalf("evicted job: status %d, body %s", rec.Code, rec.Body)
	}
}

func TestCancelJob(t *testing.T) {
	e := newJobEnv(t)
	cancel := func(t *testing.T, id uuid.UUID) *httptest.ResponseRecorder {
		t.Helper()
		return do(e.h, http.MethodPost, api.Prefix+"/jobs/"+id.String()+"/cancel")
	}

	t.Run("running", func(t *testing.T) {
		h := newHold()
		j := e.submit(t, uuid.New(), jobs.TypeInstall, h.body)
		h.waitStarted(t)
		got := decodeJob(t, cancel(t, j.ID))
		if got.Status != string(jobs.StatusRunning) && got.Status != string(jobs.StatusCancelled) {
			t.Fatalf("status %q right after cancel", got.Status)
		}
		if final := e.wait(t, j.ID); final.Status != jobs.StatusCancelled {
			t.Fatalf("final status %q", final.Status)
		}
	})

	t.Run("pending", func(t *testing.T) {
		p := uuid.New()
		h := newHold()
		e.submit(t, p, jobs.TypeInstall, h.body)
		defer close(h.release)
		h.waitStarted(t)
		// One job per project runs at a time, so this one waits.
		j := e.submit(t, p, jobs.TypeUninstall, func(context.Context, io.Writer) error { return nil })
		got := decodeJob(t, cancel(t, j.ID))
		if got.Status != string(jobs.StatusCancelled) || got.StartedAt != nil || got.FinishedAt == nil {
			t.Fatalf("job %+v", got)
		}
	})

	t.Run("finished", func(t *testing.T) {
		j := e.submit(t, uuid.New(), jobs.TypeInstall, func(context.Context, io.Writer) error { return errors.New("boom") })
		e.wait(t, j.ID)
		got := decodeJob(t, cancel(t, j.ID))
		if got.Status != string(jobs.StatusFailed) || got.Error != "boom" {
			t.Fatalf("job %+v", got)
		}
	})

	t.Run("not cancellable", func(t *testing.T) {
		h := newHold()
		j := e.submit(t, uuid.New(), jobs.TypeDeleteFiles, h.body)
		defer close(h.release)
		h.waitStarted(t)
		rec := cancel(t, j.ID)
		body := decodeError(t, rec)
		if rec.Code != http.StatusConflict || body.Code != api.CodeNotCancellable ||
			body.Details["job_id"] != j.ID.String() || body.Details["type"] != string(jobs.TypeDeleteFiles) {
			t.Fatalf("status %d, error %+v", rec.Code, body)
		}
	})
}

func TestJobLogs(t *testing.T) {
	e := newJobEnv(t)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, func(_ context.Context, log io.Writer) error {
		io.WriteString(log, "solving\rdone\n")
		return nil
	})
	e.wait(t, j.ID)
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+j.ID.String()+"/logs")
	if rec.Code != http.StatusOK || rec.Body.String() != "solving\rdone\n" ||
		!strings.HasPrefix(rec.Header().Get("Content-Type"), "text/plain") {
		t.Fatalf("status %d, type %q, body %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
}

// A job carries the name its project had when it was submitted: a rename
// while it runs renames it on all the project's jobs, the running one and
// the ended ones, and a deleted project's jobs keep the name it had last.
// The name is not read when a job is, so a cancel answered on a done
// context has it too.
func TestJobKeepsItsProjectName(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "named")
	created := decodeResponse[api.JobList](t, do(e.h, http.MethodGet, api.Prefix+"/jobs?project_id="+p.ID.String()), http.StatusOK)
	if len(created.Jobs) != 1 || created.Jobs[0].ProjectName != "named" {
		t.Fatalf("the create job = %+v, want named", created.Jobs)
	}
	h := newHold()
	j := e.submit(t, p.ID, jobs.TypeInstall, h.body)
	h.waitStarted(t)

	// A rename while the install runs: the new name wins on every job of
	// the project, the running one and the create that ended.
	if rec := do(e.h, http.MethodPatch, api.Prefix+"/projects/"+p.ID.String(), withBody(`{"name":"renamed"}`)); rec.Code != http.StatusOK {
		t.Fatalf("rename = %d %s", rec.Code, rec.Body)
	}
	for _, id := range []string{j.ID.String(), created.Jobs[0].ID} {
		if got := decodeJob(t, do(e.h, http.MethodGet, api.Prefix+"/jobs/"+id)); got.ProjectName != "renamed" {
			t.Errorf("job %s %s after the rename = %q, want renamed", got.Type, id, got.ProjectName)
		}
	}
	close(h.release)
	e.wait(t, j.ID)

	// Deleted: the jobs keep the name, in GET /jobs, GET /jobs/{id} and
	// the log's file name.
	if rec := do(e.h, http.MethodDelete, api.Prefix+"/projects/"+p.ID.String()); rec.Code != http.StatusOK && rec.Code != http.StatusNoContent && rec.Code != http.StatusAccepted {
		t.Fatalf("delete = %d %s", rec.Code, rec.Body)
	}
	list := decodeResponse[api.JobList](t, do(e.h, http.MethodGet, api.Prefix+"/jobs?project_id="+p.ID.String()), http.StatusOK)
	if len(list.Jobs) == 0 {
		t.Fatal("the deleted project's jobs are gone from GET /jobs")
	}
	for _, got := range list.Jobs {
		if got.ProjectName != "renamed" {
			t.Errorf("job %s %s of the deleted project = %q, want renamed", got.Type, got.ID, got.ProjectName)
		}
	}
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+j.ID.String()+"/logs")
	if want := "renamed-install-" + j.ID.String()[:8] + ".log"; !strings.Contains(rec.Header().Get("Content-Disposition"), want) {
		t.Errorf("the log of a deleted project's job is named %q, want %s", rec.Header().Get("Content-Disposition"), want)
	}

	// A cancel answered on a done context has the name: nothing is read.
	q := e.createProject(t, "other")
	held := newHold()
	running := e.submit(t, q.ID, jobs.TypeInstall, held.body)
	t.Cleanup(func() { close(held.release) })
	held.waitStarted(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	cancelled := do(e.h, http.MethodPost, api.Prefix+"/jobs/"+running.ID.String()+"/cancel", func(r *http.Request) { *r = *r.WithContext(ctx) })
	if got := decodeJob(t, cancelled); got.ID != running.ID.String() || got.ProjectName != "other" {
		t.Fatalf("cancel returned %+v, want the job with its name", got)
	}
}

type sseEvent struct {
	id, name, data string
}

// readEvents reads server-sent events until the stream ends.
func readEvents(ctx context.Context, t *testing.T, body io.Reader, out chan<- sseEvent) {
	defer close(out)
	sc := bufio.NewScanner(body)
	var ev sseEvent
	for sc.Scan() {
		line := sc.Text()
		switch {
		case line == "":
			select {
			case out <- ev:
			case <-ctx.Done():
				return
			}
			ev = sseEvent{}
		case strings.HasPrefix(line, "id: "):
			ev.id = strings.TrimPrefix(line, "id: ")
		case strings.HasPrefix(line, "event: "):
			ev.name = strings.TrimPrefix(line, "event: ")
		case strings.HasPrefix(line, "data: "):
			ev.data = strings.TrimPrefix(line, "data: ")
		default:
			t.Errorf("unexpected stream line %q", line)
		}
	}
}

type follower struct {
	events chan sseEvent
	text   strings.Builder
	lastID string
}

// follow opens the log stream of job id on srv.
func follow(t *testing.T, srv *httptest.Server, id uuid.UUID, lastEventID string) *follower {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, srv.URL+api.Prefix+"/jobs/"+id.String()+"/logs/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	if lastEventID != "" {
		req.Header.Set("Last-Event-ID", lastEventID)
	}
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { resp.Body.Close() })
	if resp.StatusCode != http.StatusOK || resp.Header.Get("Content-Type") != "text/event-stream" {
		t.Fatalf("status %d, type %q", resp.StatusCode, resp.Header.Get("Content-Type"))
	}
	f := &follower{events: make(chan sseEvent, 64)}
	go readEvents(ctx, t, resp.Body, f.events)
	return f
}

// next returns the next event, failing the test when the stream ends or
// stalls.
func (f *follower) next(t *testing.T) sseEvent {
	t.Helper()
	select {
	case ev, ok := <-f.events:
		if !ok {
			t.Fatal("stream ended")
		}
		if ev.name == "log" {
			var s string
			if err := json.Unmarshal([]byte(ev.data), &s); err != nil {
				t.Fatalf("log data %q is not a JSON string: %v", ev.data, err)
			}
			f.text.WriteString(s)
		}
		if ev.id != "" {
			f.lastID = ev.id
		}
		return ev
	case <-time.After(jobTimeout):
		t.Fatal("no event")
		panic("unreachable")
	}
}

// readUntil reads log events until the follower has text want.
func (f *follower) readUntil(t *testing.T, want string) {
	t.Helper()
	for f.text.String() != want {
		if ev := f.next(t); ev.name != "log" {
			t.Fatalf("event %+v before %q (have %q)", ev, want, f.text.String())
		}
	}
}

// readDone reads to the done event and the end of the stream, and returns
// the final job.
func (f *follower) readDone(t *testing.T) api.Job {
	t.Helper()
	for {
		ev := f.next(t)
		if ev.name != "done" {
			continue
		}
		var j api.Job
		if err := json.Unmarshal([]byte(ev.data), &j); err != nil {
			t.Fatal(err)
		}
		if _, ok := <-f.events; ok {
			t.Fatal("an event follows done")
		}
		return j
	}
}

func TestStreamJobLogs(t *testing.T) {
	e := newJobEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	steps := make(chan string)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, stepBody(steps))
	steps <- "one\n"

	// Two clients follow the job: the kept output first, then live output.
	a := follow(t, srv, j.ID, "")
	b := follow(t, srv, j.ID, "")
	a.readUntil(t, "one\n")
	b.readUntil(t, "one\n")
	steps <- "two\rthree\n"
	a.readUntil(t, "one\ntwo\rthree\n")
	b.readUntil(t, "one\ntwo\rthree\n")
	if want := strconv.Itoa(len("one\ntwo\rthree\n")); a.lastID != want {
		t.Fatalf("event id %q, want the byte offset %s", a.lastID, want)
	}
	close(steps)
	for _, f := range []*follower{a, b} {
		if final := f.readDone(t); final.ID != j.ID.String() || final.Status != string(jobs.StatusCompleted) {
			t.Fatalf("done job %+v", final)
		}
	}

	// Following a finished job sends its kept output, then done.
	late := follow(t, srv, j.ID, "")
	late.readUntil(t, "one\ntwo\rthree\n")
	late.readDone(t)
}

// The done event carries the project's name also when the request's
// context is done. It is at shutdown: the owner cancels its requests once
// its jobs have ended, which is when their streams send done.
func TestStreamDoneKeepsProjectNameAfterContextEnds(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "named")
	j := e.submit(t, p.ID, jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	e.wait(t, j.ID)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+j.ID.String()+"/logs/stream", func(r *http.Request) { *r = *r.WithContext(ctx) })
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(body, "event: done") || !strings.Contains(body, `"project_name":"named"`) {
		t.Fatalf("status %d, stream %q, want done with the project's name", rec.Code, body)
	}
}

func TestStreamResumesWithoutDuplicates(t *testing.T) {
	e := newJobEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	steps := make(chan string)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, stepBody(steps))
	steps <- "one\n"
	first := follow(t, srv, j.ID, "")
	first.readUntil(t, "one\n")

	// The job keeps writing while the client is away and after it is back.
	steps <- "two\n"
	second := follow(t, srv, j.ID, first.lastID)
	steps <- "three\n"
	close(steps)
	second.readDone(t)
	if got := first.text.String() + second.text.String(); got != "one\ntwo\nthree\n" {
		t.Fatalf("resumed output %q", got)
	}
}

func TestStreamKeepsCharactersWhole(t *testing.T) {
	e := newJobEnv(t)
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)

	// "é" is two bytes; the job writes them in two writes.
	steps := make(chan string)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, stepBody(steps))
	f := follow(t, srv, j.ID, "")
	steps <- "caf\xc3"
	f.readUntil(t, "caf")
	if f.lastID != "3" {
		t.Fatalf("event id %q, want 3: the incomplete character is not sent", f.lastID)
	}
	steps <- "\xa9\n"
	f.readUntil(t, "café\n")
	close(steps)
	f.readDone(t)
}

// Bytes held back as the start of a character still go out when the rest
// never arrives: before a skipped event, because the gap follows them, and
// before done. Their event ids stay the byte offsets after them.
func TestEventStreamSendsHeldBytes(t *testing.T) {
	rec := httptest.NewRecorder()
	es := startEventStream(rec)
	// 0xc3 starts a two-byte character.
	if err := es.chunk(jobs.LogChunk{Data: []byte("a\xc3"), Next: 2}); err != nil {
		t.Fatal(err)
	}
	// The reader fell 5 bytes behind: bytes 2 to 6 are gone.
	if err := es.chunk(jobs.LogChunk{Skipped: 5, Data: []byte("b\xc3"), Next: 9}); err != nil {
		t.Fatal(err)
	}
	es.done(api.Job{ID: "job"})

	want := "id: 1\nevent: log\ndata: \"a\"\n\n" +
		"id: 2\nevent: log\ndata: \"\\ufffd\"\n\n" +
		"id: 7\nevent: skipped\ndata: 5\n\n" +
		"id: 8\nevent: log\ndata: \"b\"\n\n" +
		"id: 9\nevent: log\ndata: \"\\ufffd\"\n\n" +
		"event: done\ndata: {\"id\":\"job\""
	if got := rec.Body.String(); !strings.HasPrefix(got, want) {
		t.Fatalf("stream\n%q\nwant it to start with\n%q", got, want)
	}
}

func TestStreamReportsSkippedOutput(t *testing.T) {
	e := newJobEnvWith(t, jobs.Options{LogLimit: 10})
	srv := httptest.NewServer(e.h)
	t.Cleanup(srv.Close)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, func(_ context.Context, log io.Writer) error {
		io.WriteString(log, strings.Repeat("0123456789", 3))
		return nil
	})
	e.wait(t, j.ID)

	f := follow(t, srv, j.ID, "0")
	ev := f.next(t)
	if ev.name != "skipped" || ev.data != "20" || ev.id != "20" {
		t.Fatalf("first event %+v, want 20 bytes skipped", ev)
	}
	f.readUntil(t, "0123456789")
	f.readDone(t)
}

func TestStreamRefusesInvalidLastEventID(t *testing.T) {
	e := newJobEnv(t)
	j := e.submit(t, uuid.New(), jobs.TypeInstall, func(context.Context, io.Writer) error { return nil })
	for _, v := range []string{"abc", "-1"} {
		rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+j.ID.String()+"/logs/stream", func(r *http.Request) {
			r.Header.Set("Last-Event-ID", v)
		})
		if rec.Code != http.StatusUnprocessableEntity {
			t.Fatalf("Last-Event-ID %q: status %d, body %s", v, rec.Code, rec.Body)
		}
		if body := decodeError(t, rec); body.Code != api.CodeInvalidParameter || body.Details["parameter"] != "Last-Event-ID" || body.Details["value"] != v {
			t.Fatalf("Last-Event-ID %q: error %+v", v, body)
		}
	}
}

// An unknown job is 404 on the stream route even with a bad Last-Event-ID.
func TestStreamUnknownJobBeforeLastEventID(t *testing.T) {
	e := newJobEnv(t)
	rec := do(e.h, http.MethodGet, api.Prefix+"/jobs/"+uuid.NewString()+"/logs/stream", func(r *http.Request) {
		r.Header.Set("Last-Event-ID", "abc")
	})
	if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeUnknownJob {
		t.Fatalf("status %d, body %s", rec.Code, rec.Body)
	}
}

func TestWholeRunes(t *testing.T) {
	for _, tt := range []struct {
		in   string
		want int
	}{
		{"", 0},
		{"abc", 3},
		{"caf\xc3\xa9", 5},
		{"caf\xc3", 3},
		{"\xe2\x82", 0},
		{"a\xe2\x82\xac", 4},
		{"a\xf0\x9f\x98", 1},
		{"\x80\x80\x80\x80", 4}, // not UTF-8: sent as it is
	} {
		if got := wholeRunes([]byte(tt.in)); got != tt.want {
			t.Errorf("wholeRunes(%q) = %d, want %d", tt.in, got, tt.want)
		}
	}
}

func TestStreamHeadSendsHeadersOnly(t *testing.T) {
	e := newJobEnv(t)
	h := newHold()
	j := e.submit(t, uuid.New(), jobs.TypeInstall, h.body)
	t.Cleanup(func() { close(h.release) })
	h.waitStarted(t)
	// The job is still running: a HEAD that followed it would not return.
	rec := do(e.h, http.MethodHead, api.Prefix+"/jobs/"+j.ID.String()+"/logs/stream")
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "text/event-stream" || rec.Body.Len() != 0 {
		t.Fatalf("status %d, type %q, body %q", rec.Code, rec.Header().Get("Content-Type"), rec.Body)
	}
}
