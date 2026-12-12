package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/server"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

const timeout = 10 * time.Second

const testToken = "test-token"

type fakePixi struct{}

func (fakePixi) Lock(_ context.Context, dir string, _ io.Writer) error {
	return os.WriteFile(filepath.Join(dir, artifact.LockFile), []byte("version: 6\n"), 0o644)
}
func (fakePixi) Install(context.Context, string, io.Writer) error   { return nil }
func (fakePixi) CheckLock(context.Context, string, io.Writer) error { return nil }

// owner is a runner served through the client API, as an owner process
// serves it.
type owner struct {
	runner *jobs.Memory
	srv    *httptest.Server
}

func newOwner(t *testing.T) owner {
	t.Helper()
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "nebi-client.db")), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := local.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := registry.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := sdkserver.Migrate(db); err != nil {
		t.Fatal(err)
	}
	runner := jobs.NewMemory(jobs.Options{})
	t.Cleanup(runner.Close)
	svc, err := local.New(local.Options{DB: db, Jobs: runner, Pixi: fakePixi{}, DataDir: t.TempDir(), ProjectsDir: t.TempDir(),
		DeleteHooks:         []local.DeleteHook{registry.DeletePublications, sdkserver.DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{sdkserver.CheckVersionDelete, registry.CheckVersionDelete},
		VersionHooks:        []local.VersionHook{registry.MovePublications, sdkserver.VersionChanged}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	secretStore, err := secrets.Open(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	regs, err := registry.New(registry.Options{DB: db, Local: svc, Secrets: secretStore})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := sdkserver.New(sdkserver.Options{DB: db, Local: svc, Secrets: secretStore})
	if err != nil {
		t.Fatal(err)
	}
	h, err := server.New(server.Options{Service: svc, Jobs: runner, Registries: regs, Server: conn,
		Version: server.VersionInfo{NebiVersion: "test"}, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(requireToken(t, h))
	t.Cleanup(srv.Close)
	return owner{runner: runner, srv: srv}
}

// requireToken fails the test when a request lacks the session token.
func requireToken(t *testing.T, h http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testToken {
			t.Errorf("request %s has Authorization %q", r.URL.Path, got)
		}
		h.ServeHTTP(w, r)
	})
}

func (o owner) client() *Client { return NewClient(o.srv.URL, testToken, o.srv.Client()) }

// syncBuffer is a writer the test reads while Wait writes to it.
type syncBuffer struct {
	mu      sync.Mutex
	buf     bytes.Buffer
	changed chan struct{} // receives after each write, without blocking it
}

func newSyncBuffer() *syncBuffer { return &syncBuffer{changed: make(chan struct{}, 1)} }

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	select {
	case b.changed <- struct{}{}:
	default:
	}
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func (b *syncBuffer) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(timeout)
	for !strings.Contains(b.String(), want) {
		select {
		case <-b.changed:
		case <-deadline:
			t.Fatalf("output %q lacks %q", b.String(), want)
		}
	}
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

func submit(t *testing.T, m *jobs.Memory, run jobs.Func) uuid.UUID {
	t.Helper()
	j, err := m.Submit(context.Background(), uuid.New(), jobs.TypeInstall, run)
	if err != nil {
		t.Fatal(err)
	}
	return j.ID
}

// sources runs a test against a job in this process's runner and against
// a job in an owner.
func sources(t *testing.T, test func(t *testing.T, m *jobs.Memory, src JobSource)) {
	t.Run("runner", func(t *testing.T) {
		m := jobs.NewMemory(jobs.Options{})
		t.Cleanup(m.Close)
		test(t, m, Runner(m))
	})
	t.Run("owner", func(t *testing.T) {
		o := newOwner(t)
		test(t, o.runner, Owner(o.client()))
	})
}

func waitCtx(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	t.Cleanup(cancel)
	return ctx
}

func TestWaitCompletedAndFailed(t *testing.T) {
	sources(t, func(t *testing.T, m *jobs.Memory, src JobSource) {
		for _, tt := range []struct {
			name       string
			err        error
			wantStatus jobs.Status
			wantExit   int
		}{
			{"completed", nil, jobs.StatusCompleted, ExitCompleted},
			{"failed", errors.New("solve failed"), jobs.StatusFailed, ExitFailed},
		} {
			t.Run(tt.name, func(t *testing.T) {
				id := submit(t, m, func(_ context.Context, log io.Writer) error {
					io.WriteString(log, "solving\rsolved\n")
					return tt.err
				})
				var out bytes.Buffer
				res, err := Wait(waitCtx(t), src, id, &out)
				if err != nil {
					t.Fatal(err)
				}
				if out.String() != "solving\rsolved\n" {
					t.Fatalf("output %q", out.String())
				}
				if res.Job.ID != id || res.Job.Status != tt.wantStatus || res.ExitCode() != tt.wantExit || res.Detached {
					t.Fatalf("result %+v, exit %d", res, res.ExitCode())
				}
				if tt.err != nil && res.Job.Error != tt.err.Error() {
					t.Fatalf("job error %q", res.Job.Error)
				}
			})
		}
	})
}

// streamingJob writes a line, then waits for more until released or
// cancelled.
func streamingJob(release <-chan struct{}) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		io.WriteString(log, "started\n")
		select {
		case <-release:
			io.WriteString(log, "finished\n")
			return nil
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

func TestWaitInterruptCancelsJobInRunner(t *testing.T) {
	m := jobs.NewMemory(jobs.Options{})
	t.Cleanup(m.Close)
	id := submit(t, m, streamingJob(make(chan struct{})))

	ctx, interrupt := context.WithCancel(context.Background())
	out := newSyncBuffer()
	done := make(chan struct{})
	var res Result
	var err error
	go func() {
		res, err = Wait(ctx, Runner(m), id, out)
		close(done)
	}()
	out.waitFor(t, "started\n")
	interrupt()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("Wait did not return")
	}
	if err != nil || res.Detached || res.Job.Status != jobs.StatusCancelled || res.ExitCode() != ExitFailed {
		t.Fatalf("result %+v, %v", res, err)
	}
	if !strings.Contains(out.String(), "Cancelling the job.") {
		t.Errorf("output %q does not say the job is being cancelled", out.String())
	}
}

// Ctrl-C on a job that has just finished in the runner cancels nothing,
// and says nothing about cancelling.
func TestRunnerInterruptFinishedJob(t *testing.T) {
	m := jobs.NewMemory(jobs.Options{})
	t.Cleanup(m.Close)
	id := submit(t, m, func(context.Context, io.Writer) error { return nil })
	if _, err := m.Wait(waitCtx(t), id); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	if Runner(m).interrupt(context.Background(), id, &out) {
		t.Fatal("a runner job detached")
	}
	if out.Len() != 0 {
		t.Fatalf("output %q for a finished job, want none", out.String())
	}
}

// A Runner job writes while Ctrl-C prints that it is cancelling. Both go
// to stderr, which need not be safe for concurrent writes; run with -race.
func TestWaitInterruptWritesSafelyToStderr(t *testing.T) {
	m := jobs.NewMemory(jobs.Options{})
	t.Cleanup(m.Close)
	started := make(chan struct{})
	id := submit(t, m, func(ctx context.Context, log io.Writer) error {
		close(started)
		for ctx.Err() == nil {
			_, _ = io.WriteString(log, "working\n")
		}
		return ctx.Err()
	})
	<-started

	ctx, interrupt := context.WithCancel(context.Background())
	time.AfterFunc(10*time.Millisecond, interrupt)
	var out bytes.Buffer
	res, err := Wait(ctx, Runner(m), id, &out)
	if err != nil || res.Job.Status != jobs.StatusCancelled {
		t.Fatalf("result %+v, %v", res, err)
	}
	if !strings.Contains(out.String(), "Cancelling the job.") {
		t.Errorf("output does not say the job is being cancelled")
	}
}

// finishesOnInterrupt is a source whose job finishes in the moment Wait
// detaches from it: its follow returns the final job once interrupt runs.
type finishesOnInterrupt struct{ interrupted chan struct{} }

func (s finishesOnInterrupt) follow(_ context.Context, id uuid.UUID, _ func(jobs.LogChunk) error) (jobs.Job, error) {
	<-s.interrupted
	return jobs.Job{ID: id, Status: jobs.StatusFailed, Error: "boom"}, nil
}

func (s finishesOnInterrupt) interrupt(context.Context, uuid.UUID, io.Writer) bool {
	close(s.interrupted)
	return true
}

func TestWaitReportsJobThatFinishesAsItDetaches(t *testing.T) {
	ctx, interrupt := context.WithCancel(context.Background())
	interrupt()
	var out bytes.Buffer
	res, err := Wait(ctx, finishesOnInterrupt{make(chan struct{})}, uuid.New(), &out)
	if err != nil || res.Detached || res.Job.Status != jobs.StatusFailed || res.ExitCode() != ExitFailed {
		t.Fatalf("result %+v, %v: want the failed job, not a detach", res, err)
	}
	if strings.Contains(out.String(), "Detached") {
		t.Errorf("output %q says Wait detached from a finished job", out.String())
	}
}

func TestWaitInterruptDetachesFromOwner(t *testing.T) {
	o := newOwner(t)
	release := make(chan struct{})
	id := submit(t, o.runner, streamingJob(release))

	ctx, interrupt := context.WithCancel(context.Background())
	out := newSyncBuffer()
	done := make(chan struct{})
	var res Result
	var err error
	go func() {
		res, err = Wait(ctx, Owner(o.client()), id, out)
		close(done)
	}()
	out.waitFor(t, "started\n")
	interrupt()
	select {
	case <-done:
	case <-time.After(timeout):
		t.Fatal("Wait did not return")
	}
	if err != nil || !res.Detached || res.ExitCode() != ExitDetached {
		t.Fatalf("result %+v, %v", res, err)
	}
	for _, want := range []string{"nebi job logs --follow " + id.String(), "nebi job cancel " + id.String()} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output %q lacks %q", out.String(), want)
		}
	}
	// The job keeps running in the owner.
	j, err := o.runner.Get(id)
	if err != nil || j.Status != jobs.StatusRunning {
		t.Fatalf("job after detaching: %+v, %v", j, err)
	}
	close(release)
}

// lostOwnerSource is an owner whose follow fails once Ctrl-C has been seen,
// as when the owner dies just as the user presses Ctrl-C.
type lostOwnerSource struct{ lost chan struct{} }

func (s lostOwnerSource) follow(context.Context, uuid.UUID, func(jobs.LogChunk) error) (jobs.Job, error) {
	<-s.lost
	return jobs.Job{}, ErrOwnerUnreachable
}

func (s lostOwnerSource) interrupt(context.Context, uuid.UUID, io.Writer) bool {
	close(s.lost)
	return true
}

// A follow that fails for its own reason during Ctrl-C is that error, not
// a detach: the job may not be running anywhere.
func TestWaitInterruptReportsFollowError(t *testing.T) {
	ctx, interrupt := context.WithCancel(context.Background())
	interrupt()
	res, err := Wait(ctx, lostOwnerSource{lost: make(chan struct{})}, uuid.New(), io.Discard)
	if !errors.Is(err, ErrOwnerUnreachable) || res.Detached {
		t.Fatalf("result %+v, %v; want ErrOwnerUnreachable and no detach", res, err)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// Ctrl-C while the follower waits to reconnect to an owner it has lost is
// not a detach: nothing shows that the job is still running.
func TestWaitInterruptWhileReconnecting(t *testing.T) {
	// The owner sends one chunk, then every connection fails.
	var calls atomic.Int32
	failed := make(chan struct{})
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		switch calls.Add(1) {
		case 1:
			return &http.Response{
				StatusCode: http.StatusOK,
				Header:     http.Header{"Content-Type": {"text/event-stream"}},
				Body:       io.NopCloser(strings.NewReader("id: 6\nevent: log\ndata: \"start\\n\"\n\n")),
				Request:    r,
			}, nil
		case 2:
			close(failed)
		}
		return nil, errors.New("connection refused")
	})
	src := Owner(NewClient("http://owner.invalid", testToken, &http.Client{Transport: transport}))

	ctx, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	out := newSyncBuffer()
	type result struct {
		res Result
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := Wait(ctx, src, uuid.New(), out)
		done <- result{res, err}
	}()
	select {
	case <-failed:
	case <-time.After(timeout):
		t.Fatal("the follower did not reconnect")
	}
	// The reconnect has failed, and the follower waits reconnectDelay
	// before the next one.
	time.Sleep(reconnectDelay / 5)
	interrupt()

	var r result
	select {
	case r = <-done:
	case <-time.After(timeout):
		t.Fatal("Wait did not return")
	}
	if !errors.Is(r.err, ErrOwnerUnreachable) || r.res.Detached {
		t.Fatalf("Wait = %+v, %v; want ErrOwnerUnreachable and no detach", r.res, r.err)
	}
	if got := out.String(); got != "start\n" {
		t.Fatalf("output %q, want only the job's output", got)
	}
}

func TestWaitOutputIsTheSameInBothSources(t *testing.T) {
	body := func(_ context.Context, log io.Writer) error {
		io.WriteString(log, "caf\xc3")
		io.WriteString(log, "\xa9 [=>  ] 10%\r[====>] 100%\n")
		return errors.New("install failed")
	}
	outputs := map[string]string{}
	sources(t, func(t *testing.T, m *jobs.Memory, src JobSource) {
		var out bytes.Buffer
		if _, err := Wait(waitCtx(t), src, submit(t, m, body), &out); err != nil {
			t.Fatal(err)
		}
		outputs[t.Name()] = out.String()
	})
	if len(outputs) != 2 {
		t.Fatalf("outputs %v", outputs)
	}
	var first string
	for _, o := range outputs {
		if first == "" {
			first = o
		} else if o != first {
			t.Fatalf("outputs differ: %q", outputs)
		}
	}
	if first != "café [=>  ] 10%\r[====>] 100%\n" {
		t.Fatalf("output %q", first)
	}
}

func TestWaitPrintsSkippedOutput(t *testing.T) {
	// An owner stream that reports a gap: the reader fell 20 bytes behind.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, "id: 20\nevent: skipped\ndata: 20\n\n")
		io.WriteString(w, "id: 30\nevent: log\ndata: \"0123456789\"\n\n")
		io.WriteString(w, "event: done\ndata: {\"id\":\""+uuid.NewString()+"\",\"project_id\":\""+uuid.NewString()+"\",\"status\":\"completed\"}\n\n")
	}))
	t.Cleanup(srv.Close)
	var out bytes.Buffer
	res, err := Wait(waitCtx(t), Owner(NewClient(srv.URL, testToken, srv.Client())), uuid.New(), &out)
	if err != nil {
		t.Fatal(err)
	}
	want := "\n[nebi] 20 bytes of output skipped: this reader fell behind the output the job keeps\n0123456789"
	if out.String() != want || res.ExitCode() != ExitCompleted {
		t.Fatalf("output %q, result %+v", out.String(), res)
	}
}

func TestFollowJobLogsReconnects(t *testing.T) {
	o := newOwner(t)
	steps := make(chan string)
	id := submit(t, o.runner, stepBody(steps))
	steps <- "one\n"

	// The first stream request closes after its first event; the client
	// must resume after it.
	var mu sync.Mutex
	var lastEventIDs []string
	var finish sync.Once
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		lastEventIDs = append(lastEventIDs, r.Header.Get("Last-Event-ID"))
		first := len(lastEventIDs) == 1
		mu.Unlock()
		if first {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "id: 4\nevent: log\ndata: \"one\\n\"\n\n")
			return
		}
		finish.Do(func() { go func() { steps <- "two\n"; close(steps) }() })
		o.srv.Config.Handler.ServeHTTP(w, r)
	}))
	t.Cleanup(proxy.Close)

	var out bytes.Buffer
	res, err := Wait(waitCtx(t), Owner(NewClient(proxy.URL, testToken, proxy.Client())), id, &out)
	if err != nil {
		t.Fatal(err)
	}
	if out.String() != "one\ntwo\n" || res.Job.Status != jobs.StatusCompleted {
		t.Fatalf("output %q, result %+v", out.String(), res)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(lastEventIDs) != 2 || lastEventIDs[0] != "" || lastEventIDs[1] != "4" {
		t.Fatalf("Last-Event-ID per request %q", lastEventIDs)
	}
}

// Reconnects that deliver output do not count towards giving up, however
// many there are.
func TestFollowJobLogsReconnectsWhileOutputArrives(t *testing.T) {
	const connections = 2 * (maxIdleReconnects + 1)
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		n := requests.Add(1)
		w.Header().Set("Content-Type", "text/event-stream")
		if n <= connections {
			// One byte of output, then the connection closes without done.
			fmt.Fprintf(w, "id: %d\nevent: log\ndata: \"x\"\n\n", n)
			return
		}
		fmt.Fprintf(w, "event: done\ndata: {\"id\":%q,\"project_id\":%q,\"status\":\"completed\"}\n\n", uuid.NewString(), uuid.NewString())
	}))
	t.Cleanup(srv.Close)

	var out bytes.Buffer
	final, err := NewClient(srv.URL, testToken, srv.Client()).FollowJobLogs(waitCtx(t), uuid.New(), -1, jobs.LogWriter(&out))
	if err != nil || final.Status != string(jobs.StatusCompleted) {
		t.Fatalf("FollowJobLogs = %+v, %v after %d requests", final, err, requests.Load())
	}
	if want := strings.Repeat("x", connections); out.String() != want {
		t.Fatalf("output %q, want %q", out.String(), want)
	}
}

// The kept output of a job arrives as one event, and each of its bytes can
// take six as JSON: the follower reads an event of that size.
func TestFollowJobLogsLargestEvent(t *testing.T) {
	o := newOwner(t)
	payload := bytes.Repeat([]byte{0x01}, jobs.DefaultLogLimit)
	id := submit(t, o.runner, func(_ context.Context, log io.Writer) error {
		_, _ = log.Write(payload)
		return nil
	})
	if _, err := o.runner.Wait(waitCtx(t), id); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	final, err := o.client().FollowJobLogs(waitCtx(t), id, -1, jobs.LogWriter(&out))
	if err != nil || final.Status != string(jobs.StatusCompleted) {
		t.Fatalf("FollowJobLogs = %+v, %v", final, err)
	}
	if !bytes.Equal(out.Bytes(), payload) {
		t.Fatalf("%d bytes arrived, want the %d the job wrote", out.Len(), len(payload))
	}
}

// The version a job recorded reaches Wait's result from both sources.
func TestWaitReturnsVersionID(t *testing.T) {
	sources(t, func(t *testing.T, m *jobs.Memory, src JobSource) {
		// A version ID is a hash of 64 hex characters, not a UUID.
		version := strings.Repeat("0123456789abcdef", 4)
		id := submit(t, m, func(ctx context.Context, _ io.Writer) error {
			jobs.ReportVersion(ctx, version)
			return nil
		})
		res, err := Wait(waitCtx(t), src, id, io.Discard)
		if err != nil {
			t.Fatal(err)
		}
		if res.Job.VersionID == nil || *res.Job.VersionID != version {
			t.Fatalf("version %v, want %s", res.Job.VersionID, version)
		}
	})
}

// Ctrl-C on a file removal in this process does not stop it: Wait says so
// and follows the job to its end.
func TestWaitInterruptLeavesFileRemovalRunning(t *testing.T) {
	m := jobs.NewMemory(jobs.Options{})
	t.Cleanup(m.Close)
	release := make(chan struct{})
	j, err := m.Submit(context.Background(), uuid.New(), jobs.TypeDeleteFiles, func(_ context.Context, log io.Writer) error {
		io.WriteString(log, "removing\n")
		<-release
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	finish := func() { once.Do(func() { close(release) }) }
	t.Cleanup(finish)

	ctx, interrupt := context.WithCancel(context.Background())
	defer interrupt()
	out := newSyncBuffer()
	type result struct {
		res Result
		err error
	}
	done := make(chan result, 1)
	go func() {
		res, err := Wait(ctx, Runner(m), j.ID, out)
		done <- result{res, err}
	}()
	out.waitFor(t, "removing\n")
	interrupt()
	out.waitFor(t, "cannot be stopped part way")
	select {
	case r := <-done:
		t.Fatalf("Wait returned %+v, %v while the job was running", r.res, r.err)
	default:
	}
	finish()

	select {
	case r := <-done:
		if r.err != nil || r.res.Detached || r.res.Job.Status != jobs.StatusCompleted || r.res.ExitCode() != ExitCompleted {
			t.Fatalf("result %+v, %v", r.res, r.err)
		}
	case <-time.After(timeout):
		t.Fatal("Wait did not return")
	}
}

func TestWaitUnknownJob(t *testing.T) {
	id := uuid.New()
	messages := map[string]string{}
	sources(t, func(t *testing.T, _ *jobs.Memory, src JobSource) {
		_, err := Wait(waitCtx(t), src, id, io.Discard)
		if !errors.Is(err, jobs.ErrUnknownJob) {
			t.Fatalf("Wait = %v, want jobs.ErrUnknownJob", err)
		}
		messages[t.Name()] = err.Error()
	})
	if len(messages) != 2 {
		t.Fatalf("messages %v", messages)
	}
	var first string
	for _, m := range messages {
		if first == "" {
			first = m
		} else if m != first {
			t.Fatalf("the sources give different messages: %q", messages)
		}
	}
}

func TestAPIErrorMatchesRunnerError(t *testing.T) {
	unknown := &APIError{Status: http.StatusNotFound, Code: api.CodeUnknownJob, Message: "unknown job"}
	if !errors.Is(unknown, jobs.ErrUnknownJob) {
		t.Error("unknown_job does not match jobs.ErrUnknownJob")
	}
	if errors.Is(unknown, jobs.ErrNotCancellable) {
		t.Error("unknown_job matches jobs.ErrNotCancellable")
	}
	if !errors.Is(&APIError{Status: http.StatusConflict, Code: api.CodeNotCancellable}, jobs.ErrNotCancellable) {
		t.Error("not_cancellable does not match jobs.ErrNotCancellable")
	}
	if errors.Is(&APIError{Status: http.StatusUnauthorized, Code: api.CodeUnauthorized}, jobs.ErrUnknownJob) {
		t.Error("a code with no runner error matches one")
	}
}

// A reconnect refused its token reaches another owner, started in place of
// the one that ran the job: the job ended with it.
func TestFollowJobLogsUnauthorizedReconnect(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "id: 6\nevent: log\ndata: \"start\\n\"\n\n")
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusUnauthorized)
		io.WriteString(w, `{"error":{"code":"unauthorized","message":"invalid token","details":{}}}`)
	}))
	t.Cleanup(srv.Close)

	_, err := Wait(waitCtx(t), Owner(NewClient(srv.URL, testToken, srv.Client())), uuid.New(), io.Discard)
	if !errors.Is(err, ErrOwnerUnreachable) {
		t.Fatalf("Wait = %v, want ErrOwnerUnreachable", err)
	}

	// Refused on the first request, the token is wrong: no owner was lost.
	_, err = NewClient(srv.URL, testToken, srv.Client()).FollowJobLogs(waitCtx(t), uuid.New(), -1, func(jobs.LogChunk) error { return nil })
	var apiErr *APIError
	if errors.Is(err, ErrOwnerUnreachable) || !errors.As(err, &apiErr) || apiErr.Status != http.StatusUnauthorized {
		t.Fatalf("first request refused: %v, want the 401", err)
	}
}

func TestFollowJobLogsGivesUpWhenOwnerIsGone(t *testing.T) {
	// The owner sends one chunk, then every connection fails, as when the
	// owner process exits.
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if requests.Add(1) == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			io.WriteString(w, "id: 6\nevent: log\ndata: \"start\\n\"\n\n")
			return
		}
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			conn.Close()
		}
	}))
	t.Cleanup(srv.Close)

	var out bytes.Buffer
	_, err := Wait(waitCtx(t), Owner(NewClient(srv.URL, testToken, srv.Client())), uuid.New(), &out)
	if !errors.Is(err, ErrOwnerUnreachable) {
		t.Fatalf("Wait = %v, want ErrOwnerUnreachable", err)
	}
	if out.String() != "start\n" {
		t.Fatalf("output %q", out.String())
	}
	// net/http may retry a failed request on a reused connection itself, so
	// the count is a minimum.
	if got := requests.Load(); got < 1+maxIdleReconnects+1 {
		t.Fatalf("%d requests, want the first and at least %d reconnects", got, maxIdleReconnects+1)
	}
}
