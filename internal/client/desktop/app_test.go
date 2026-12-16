package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

const waitFor = 10 * time.Second

// fakeInstance is an owner that started.
type fakeInstance struct {
	handler   http.Handler
	shutdowns atomic.Int32
	active    atomic.Int32
}

func (f *fakeInstance) InProcessHandler() http.Handler { return f.handler }

func (f *fakeInstance) ActiveJobs() int { return int(f.active.Load()) }

func (f *fakeInstance) Shutdown(context.Context) error {
	f.shutdowns.Add(1)
	return nil
}

func newFakeInstance() *fakeInstance {
	return &fakeInstance{handler: http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = io.WriteString(w, "the client UI")
	})}
}

// harness runs an app under a fake Wails, which runs OnStartup, then waits
// until the app quits or the test closes the window, and then runs
// OnBeforeClose and OnShutdown as Wails does.
type harness struct {
	t        *testing.T
	fe       *fakeWails
	wailsCtx context.Context
	app      *app

	signals        chan os.Signal
	signalsStopped atomic.Bool
	closeWindow    chan struct{}
	wailsOpts      chan *options.App
	done           chan error
}

func startHarness(t *testing.T, bootStart func(context.Context, boot.Options) (instance, error)) *harness {
	t.Helper()
	fe, wailsCtx := installFakeWails(t)
	h := &harness{
		t:           t,
		fe:          fe,
		wailsCtx:    wailsCtx,
		signals:     make(chan os.Signal, 1),
		closeWindow: make(chan struct{}),
		wailsOpts:   make(chan *options.App, 1),
		done:        make(chan error, 1),
	}
	// A dialog waits for the user while a signal is still caught: the user
	// could not stop the app with Ctrl-C.
	fe.onDialog = func(opts runtime.MessageDialogOptions) {
		if !h.signalsStopped.Load() {
			t.Errorf("dialog %q shown while signals are still caught", opts.Title)
		}
	}
	h.app = newApp(Options{
		DataDir: "/data",
		Version: server.VersionInfo{NebiVersion: "1.0.0"},
		Assets:  fstest.MapFS{},
		Logger:  slog.New(slog.DiscardHandler),
	}, h.signals, func() { h.signalsStopped.Store(true) })
	h.app.bootStart = bootStart
	go func() { h.done <- h.app.run(h.runWails) }()
	return h
}

func (h *harness) runWails(opts *options.App) error {
	h.wailsOpts <- opts
	opts.OnStartup(h.wailsCtx)
	select {
	case <-h.fe.quit:
	case <-h.closeWindow:
	}
	opts.OnBeforeClose(h.wailsCtx)
	opts.OnShutdown(h.wailsCtx)
	return nil
}

// handler is the window's AssetServer.Handler.
func (h *harness) handler() http.Handler {
	h.t.Helper()
	select {
	case opts := <-h.wailsOpts:
		h.wailsOpts <- opts
		return opts.AssetServer.Handler
	case <-time.After(waitFor):
		h.t.Fatal("Wails was not started")
		return nil
	}
}

// result is what Run returned.
func (h *harness) result() error {
	h.t.Helper()
	select {
	case err := <-h.done:
		return err
	case <-time.After(waitFor):
		h.t.Fatal("Run did not return")
		return nil
	}
}

// eventually waits until cond holds.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitFor)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting until %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// While boot.Start waits for the owner lock, the window shows and its
// page says which process it waits for. Once Start succeeds, the window
// gets the owner's handler and loads it. Closing the window then stops
// the owner.
func TestWaitThenServeUI(t *testing.T) {
	const msg = "Waiting for process 1234 (a nebi CLI command) to finish with /data..."
	waiting, release := make(chan struct{}), make(chan struct{})
	inst := newFakeInstance()
	var got boot.Options
	h := startHarness(t, func(ctx context.Context, opts boot.Options) (instance, error) {
		got = opts
		fmt.Fprintln(opts.Status, msg)
		close(waiting)
		<-release
		return inst, nil
	})
	handler := h.handler()

	<-waiting
	if calls := h.fe.recorded(); !slices.Equal(calls, []string{"unminimise", "show"}) {
		t.Fatalf("Wails calls while waiting %v, want the window shown", calls)
	}
	if status := statusOf(t, handler); status != msg {
		t.Fatalf("the page shows %q, want %q", status, msg)
	}
	if body := get(t, handler, "/").Body.String(); !strings.Contains(body, "Starting Nebi...") {
		t.Fatalf("GET / while waiting = %s, want the starting page", body)
	}

	close(release)
	eventually(t, "the window loads the UI", func() bool {
		return slices.Contains(h.fe.recorded(), "reload")
	})
	if body := get(t, handler, "/").Body.String(); body != "the client UI" {
		t.Fatalf("GET / once started = %q, want the client UI", body)
	}
	// The page asks for its status from the UI now, which does not answer
	// one: the page then loads the UI itself.
	if rec := get(t, handler, startingStatusPath); rec.Header().Get("Content-Type") == "application/json" {
		t.Fatalf("GET %s once started answered a status", startingStatusPath)
	}
	eventually(t, "the window shows the UI", func() bool {
		return slices.Equal(h.fe.recorded(), []string{"unminimise", "show", "reload", "unminimise", "show"})
	})

	if got.Kind != jobs.OwnerDesktop || got.Port != 0 || got.Status == nil || got.DataDir != "/data" ||
		got.Window != h.app.win || got.FolderPicker != h.app.win || got.FileSaver != h.app.win {
		t.Fatalf("boot.Start got %+v", got)
	}

	close(h.closeWindow)
	if err := h.result(); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if n := inst.shutdowns.Load(); n != 1 {
		t.Fatalf("closing the window stopped the owner %d times, want 1", n)
	}
	if d := h.fe.shownDialogs(); len(d) != 0 {
		t.Fatalf("dialogs %v, want none", d)
	}
}

// A start that does not wait never shows the starting page: the window
// shows once it has the UI.
func TestStartWithoutWait(t *testing.T) {
	h := startHarness(t, func(context.Context, boot.Options) (instance, error) {
		return newFakeInstance(), nil
	})
	eventually(t, "the window shows", func() bool {
		return len(h.fe.recorded()) == 3
	})
	if calls := h.fe.recorded(); !slices.Equal(calls, []string{"reload", "unminimise", "show"}) {
		t.Fatalf("Wails calls %v, want the UI loaded, then the window shown", calls)
	}
	close(h.closeWindow)
	if err := h.result(); err != nil {
		t.Fatalf("Run = %v", err)
	}
}

// blockUntilCancelled is a boot.Start that waits for a CLI command until
// its context ends.
func blockUntilCancelled(waiting chan<- struct{}) func(context.Context, boot.Options) (instance, error) {
	return func(ctx context.Context, opts boot.Options) (instance, error) {
		fmt.Fprintln(opts.Status, "Waiting for process 1234 (a nebi CLI command) to finish with /data...")
		close(waiting)
		<-ctx.Done()
		return nil, fmt.Errorf("waiting for the owner lock on /data: %w", ctx.Err())
	}
}

// Closing the window while boot.Start waits stops it, and the app quits
// with no dialog.
func TestCloseWindowWhileWaiting(t *testing.T) {
	waiting := make(chan struct{})
	h := startHarness(t, blockUntilCancelled(waiting))
	<-waiting
	close(h.closeWindow)
	if err := h.result(); err != nil {
		t.Fatalf("Run = %v, want nil: the user asked it to stop", err)
	}
	if d := h.fe.shownDialogs(); len(d) != 0 {
		t.Fatalf("dialogs %v after closing the window, want none", d)
	}
}

// A signal while boot.Start waits stops it and quits, with no dialog.
func TestSignalWhileWaiting(t *testing.T) {
	waiting := make(chan struct{})
	h := startHarness(t, blockUntilCancelled(waiting))
	<-waiting
	h.signals <- os.Interrupt
	if err := h.result(); err != nil {
		t.Fatalf("Run = %v, want nil: the user asked it to stop", err)
	}
	if calls := h.fe.recorded(); !slices.Contains(calls, "quit") {
		t.Fatalf("Wails calls %v, want quit", calls)
	}
	if d := h.fe.shownDialogs(); len(d) != 0 {
		t.Fatalf("dialogs %v after a signal, want none", d)
	}
}

// An owner that starts as the window closes is stopped, and the window
// does not get it.
func TestStartedAsWindowCloses(t *testing.T) {
	started := make(chan struct{})
	inst := newFakeInstance()
	h := startHarness(t, func(ctx context.Context, _ boot.Options) (instance, error) {
		close(started)
		<-ctx.Done()
		return inst, nil
	})
	<-started
	close(h.closeWindow)
	if err := h.result(); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if n := inst.shutdowns.Load(); n != 1 {
		t.Fatalf("the owner was stopped %d times, want 1", n)
	}
	if slices.Contains(h.fe.recorded(), "reload") {
		t.Fatal("the closing window loaded the UI")
	}
}

// A start that fails shows why in a dialog, quits, and Run returns the
// error.
func TestStartFailedShowsDialog(t *testing.T) {
	startErr := errors.New("pixi is too old")
	h := startHarness(t, func(context.Context, boot.Options) (instance, error) { return nil, startErr })
	if err := h.result(); !errors.Is(err, startErr) {
		t.Fatalf("Run = %v, want the start error", err)
	}
	d := h.fe.shownDialogs()
	if len(d) != 1 || d[0].Title != "Nebi cannot start" || d[0].Type != runtime.ErrorDialog || d[0].Message != startErr.Error() {
		t.Fatalf("dialogs %+v, want one error dialog with the start error", d)
	}
	if calls := h.fe.recorded(); !slices.Equal(calls, []string{"dialog", "quit"}) {
		t.Fatalf("Wails calls %v, want the dialog, then quit", calls)
	}
}

// With nebi-web running, the desktop app shows its URL in a dialog and
// quits.
func TestRunningWebShowsURL(t *testing.T) {
	running := &boot.RunningError{
		Owner:   jobs.OwnerInfo{PID: 42, Kind: jobs.OwnerWeb, Address: "127.0.0.1:8460", Token: "tok"},
		DataDir: "/data",
	}
	h := startHarness(t, func(context.Context, boot.Options) (instance, error) { return nil, running })
	if err := h.result(); err != nil {
		t.Fatalf("Run with nebi-web running = %v", err)
	}
	d := h.fe.shownDialogs()
	if len(d) != 1 || d[0].Title != "Nebi is already running" || !strings.Contains(d[0].Message, "http://127.0.0.1:8460/?token=tok") {
		t.Fatalf("dialogs %+v, want one with the running nebi-web's URL", d)
	}
	if calls := h.fe.recorded(); !slices.Equal(calls, []string{"dialog", "quit"}) {
		t.Fatalf("Wails calls %v, want the dialog, then quit; the window never shows", calls)
	}
}

// With the desktop app running, a second one raises its window and quits
// without showing its own. When the running app cannot be asked, it shows
// the URL instead.
func TestRunningDesktopRaisesItsWindow(t *testing.T) {
	for _, tc := range []struct {
		name       string
		status     int
		wantDialog bool
	}{
		{"raised", http.StatusNoContent, false},
		{"cannot be asked", http.StatusServiceUnavailable, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var asked atomic.Int32
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method == http.MethodPost && r.URL.Path == api.Prefix+"/desktop/show-window" &&
					r.Header.Get("Authorization") == "Bearer tok" {
					asked.Add(1)
				}
				w.WriteHeader(tc.status)
			}))
			defer srv.Close()
			running := &boot.RunningError{
				Owner:   jobs.OwnerInfo{PID: 42, Kind: jobs.OwnerDesktop, Address: strings.TrimPrefix(srv.URL, "http://"), Token: "tok"},
				DataDir: "/data",
			}
			h := startHarness(t, func(context.Context, boot.Options) (instance, error) { return nil, running })
			err := h.result()
			if asked.Load() != 1 {
				t.Fatal("the running desktop app was not asked to raise its window")
			}
			d := h.fe.shownDialogs()
			if tc.wantDialog {
				if err == nil || len(d) != 1 || d[0].Title != "Nebi is already running" {
					t.Fatalf("Run = %v with dialogs %+v, want the error and the URL dialog", err, d)
				}
				return
			}
			if err != nil || len(d) != 0 {
				t.Fatalf("Run = %v with dialogs %+v, want nil and none", err, d)
			}
			if calls := h.fe.recorded(); !slices.Equal(calls, []string{"quit"}) {
				t.Fatalf("Wails calls %v, want only quit; the window never shows", calls)
			}
		})
	}
}

// When Wails fails before it opens the window, boot.Start never runs and
// Run returns Wails' error.
func TestWailsFailsBeforeStartup(t *testing.T) {
	installFakeWails(t)
	a := newApp(Options{Logger: slog.New(slog.DiscardHandler)}, nil, func() {})
	a.bootStart = func(context.Context, boot.Options) (instance, error) {
		t.Error("boot.Start ran without a window")
		return nil, errors.New("unreachable")
	}
	wailsErr := errors.New("no WebView2")
	if err := a.run(func(*options.App) error { return wailsErr }); !errors.Is(err, wailsErr) {
		t.Fatalf("Run = %v, want Wails' error", err)
	}
}
