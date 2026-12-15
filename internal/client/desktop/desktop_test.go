package desktop

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/nebari-dev/nebi/internal/client/ui"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// appOptions is the Wails configuration of an app whose window is served
// by handler, as once the owner has started.
func appOptions(handler http.Handler) *options.App {
	a := newApp(Options{}, nil, func() {})
	a.handler.swap(handler)
	return a.options()
}

// The desktop app exposes no Go methods to TypeScript: its window talks
// only to the client API, in-process. The window starts hidden, and shows
// once there is something to see.
func TestNoWailsBindings(t *testing.T) {
	opts := appOptions(http.NotFoundHandler())
	if len(opts.Bind) != 0 || len(opts.EnumBind) != 0 {
		t.Fatalf("the desktop app binds %v and %v", opts.Bind, opts.EnumBind)
	}
	if opts.AssetServer == nil || opts.AssetServer.Handler == nil {
		t.Fatal("the window does not reach the in-process handler")
	}
	if opts.SingleInstanceLock != nil {
		t.Fatal("Wails' single-instance lock is set; the owner lock decides")
	}
	if !opts.StartHidden {
		t.Fatal("the window does not start hidden")
	}
	if opts.OnStartup == nil || opts.OnBeforeClose == nil || opts.OnShutdown == nil {
		t.Fatal("the app does not start and stop the owner with the window")
	}
}

// wailsKey marks the context a fake Wails passes to OnStartup.
type wailsKey struct{}

// fakeWails replaces the Wails runtime calls of the window. It records them,
// and records "no window" for a call without the context Wails passed to
// OnStartup, where the real runtime would end the process.
type fakeWails struct {
	mu      sync.Mutex
	calls   []string
	dialogs []runtime.MessageDialogOptions
	saves   []runtime.SaveDialogOptions
	// savePath is what the save dialog answers: "" is a cancel.
	savePath string
	// answer is what a message dialog answers; "" means "Ok".
	answer string
	// onDialog, when set, is called with each dialog before it is recorded.
	onDialog func(runtime.MessageDialogOptions)
	quit     chan struct{}
}

func installFakeWails(t *testing.T) (*fakeWails, context.Context) {
	t.Helper()
	f := &fakeWails{quit: make(chan struct{}, 1)}
	orig := wailsRuntime
	t.Cleanup(func() { wailsRuntime = orig })
	wailsRuntime.quit = func(ctx context.Context) {
		f.record(ctx, "quit")
		select {
		case f.quit <- struct{}{}:
		default:
		}
	}
	wailsRuntime.unminimise = func(ctx context.Context) { f.record(ctx, "unminimise") }
	wailsRuntime.show = func(ctx context.Context) { f.record(ctx, "show") }
	wailsRuntime.reloadApp = func(ctx context.Context) { f.record(ctx, "reload") }
	wailsRuntime.openDirectory = func(ctx context.Context, _ runtime.OpenDialogOptions) (string, error) {
		f.record(ctx, "folder dialog")
		return "/home/me/picked", nil
	}
	wailsRuntime.saveFile = func(ctx context.Context, opts runtime.SaveDialogOptions) (string, error) {
		f.record(ctx, "save dialog")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.saves = append(f.saves, opts)
		return f.savePath, nil
	}
	wailsRuntime.messageDialog = func(ctx context.Context, opts runtime.MessageDialogOptions) (string, error) {
		f.mu.Lock()
		onDialog := f.onDialog
		f.mu.Unlock()
		if onDialog != nil {
			onDialog(opts)
		}
		f.record(ctx, "dialog")
		f.mu.Lock()
		defer f.mu.Unlock()
		f.dialogs = append(f.dialogs, opts)
		if f.answer != "" {
			return f.answer, nil
		}
		return "Ok", nil
	}
	return f, context.WithValue(context.Background(), wailsKey{}, true)
}

func (f *fakeWails) record(ctx context.Context, call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if ctx.Value(wailsKey{}) == nil {
		call = "no window: " + call
	}
	f.calls = append(f.calls, call)
}

func (f *fakeWails) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.calls)
}

func (f *fakeWails) shownDialogs() []runtime.MessageDialogOptions {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.dialogs)
}

// While Wails runs the window, the folder picker and the window call the
// Wails runtime. After Wails has returned they answer window_not_ready
// rather than call into a Wails runtime that is not there, which would end
// the process.
func TestWindowBeforeAndAfterWails(t *testing.T) {
	w := newWindow()
	fe, wailsCtx := installFakeWails(t)

	w.setContext(wailsCtx)
	if err := w.Show(context.Background()); err != nil {
		t.Fatalf("Show = %v", err)
	}
	if path, err := w.PickFolder(context.Background()); err != nil || path != "/home/me/picked" {
		t.Fatalf("PickFolder = %q, %v", path, err)
	}
	w.quit()
	if got, want := fe.recorded(), []string{"unminimise", "show", "folder dialog", "quit"}; !slices.Equal(got, want) {
		t.Fatalf("Wails calls %v, want %v", got, want)
	}

	w.closed()
	requireNotReady(t, "PickFolder after Wails returned", func() error { _, err := w.PickFolder(context.Background()); return err })
	requireNotReady(t, "Show after Wails returned", func() error { return w.Show(context.Background()) })
	w.quit() // a no-op once Wails has returned
	if got := fe.recorded(); len(got) != 4 {
		t.Fatalf("the window called Wails after it returned: %v", got)
	}
}

// The save dialog offers the name the request gives, in the Downloads
// folder when there is one, with a filter that keeps the name's extension,
// and answers the chosen path or a cancel. Once Wails has returned it
// answers window_not_ready.
func TestChooseSaveFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	fe, wailsCtx := installFakeWails(t)
	w := newWindow()
	w.setContext(wailsCtx)

	// No Downloads folder: the dialog's own default.
	fe.savePath = "/home/me/Downloads/data-science-4a2e9f1.zip"
	if path, err := w.ChooseSaveFile(context.Background(), "data-science-4a2e9f1.zip"); err != nil || path != fe.savePath {
		t.Fatalf("ChooseSaveFile = %q, %v", path, err)
	}
	downloads := filepath.Join(home, "Downloads")
	if err := os.Mkdir(downloads, 0o755); err != nil {
		t.Fatal(err)
	}
	fe.savePath = "" // cancelled
	if path, err := w.ChooseSaveFile(context.Background(), "data-science-install-8c4f7a52.log"); err != nil || path != "" {
		t.Fatalf("ChooseSaveFile after a cancel = %q, %v", path, err)
	}

	fe.mu.Lock()
	saves := slices.Clone(fe.saves)
	fe.mu.Unlock()
	want := []runtime.SaveDialogOptions{
		{Title: "Save as", DefaultFilename: "data-science-4a2e9f1.zip", CanCreateDirectories: true,
			Filters: []runtime.FileFilter{{DisplayName: "ZIP file (*.zip)", Pattern: "*.zip"}}},
		{Title: "Save as", DefaultDirectory: downloads, DefaultFilename: "data-science-install-8c4f7a52.log", CanCreateDirectories: true,
			Filters: []runtime.FileFilter{{DisplayName: "LOG file (*.log)", Pattern: "*.log"}}},
	}
	if !reflect.DeepEqual(saves, want) {
		t.Fatalf("save dialogs %+v, want %+v", saves, want)
	}

	w.closed()
	requireNotReady(t, "ChooseSaveFile after Wails returned", func() error {
		_, err := w.ChooseSaveFile(context.Background(), "x.zip")
		return err
	})
	if got := fe.recorded(); !slices.Equal(got, []string{"save dialog", "save dialog"}) {
		t.Fatalf("Wails calls %v", got)
	}
}

// requireNotReady fails t unless call answers window_not_ready with 503.
func requireNotReady(t *testing.T, what string, call func() error) {
	t.Helper()
	err := call()
	var apiErr *server.Error
	if !errors.As(err, &apiErr) || apiErr.Status != http.StatusServiceUnavailable || apiErr.Code != api.CodeWindowNotReady {
		t.Fatalf("%s = %v, want 503 %s", what, err, api.CodeWindowNotReady)
	}
}

// A request to raise the window that comes before Wails has opened it
// waits for the window instead of failing, and gives up when the request
// ends or the window closes without opening.
func TestShowWaitsForWindow(t *testing.T) {
	fe, wailsCtx := installFakeWails(t)
	w := newWindow()

	shown := make(chan error, 1)
	go func() { shown <- w.Show(context.Background()) }()
	select {
	case err := <-shown:
		t.Fatalf("Show returned %v before the window opened", err)
	case <-time.After(100 * time.Millisecond):
	}
	w.setContext(wailsCtx)
	select {
	case err := <-shown:
		if err != nil {
			t.Fatalf("Show once the window opened = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Show did not return once the window opened")
	}
	if got, want := fe.recorded(), []string{"unminimise", "show"}; !slices.Equal(got, want) {
		t.Fatalf("Wails calls %v, want %v", got, want)
	}

	// A request that ends first.
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	requireNotReady(t, "Show when the request ends first", func() error { return newWindow().Show(ctx) })
	requireNotReady(t, "PickFolder when the request ends first", func() error { _, err := newWindow().PickFolder(ctx); return err })

	// A window that closes without opening, as when Wails fails to start.
	never := newWindow()
	waiting := make(chan error, 1)
	go func() { waiting <- never.Show(context.Background()) }()
	never.closed()
	select {
	case err := <-waiting:
		requireNotReady(t, "Show when the window closes without opening", func() error { return err })
	case <-time.After(10 * time.Second):
		t.Fatal("Show did not return when the window closed")
	}
}

// A signal can ask the app to quit before Wails has started the window;
// the window then quits as soon as it starts.
func TestQuitBeforeWindowStarts(t *testing.T) {
	fe, wailsCtx := installFakeWails(t)
	w := newWindow()
	w.quit()
	if got := fe.recorded(); len(got) != 0 {
		t.Fatalf("quit before the window started called Wails: %v", got)
	}
	w.setContext(wailsCtx)
	select {
	case <-fe.quit:
	case <-time.After(10 * time.Second):
		t.Fatal("a quit asked before the window started was lost")
	}
	if got := fe.recorded(); !slices.Equal(got, []string{"quit"}) {
		t.Fatalf("Wails calls %v, want [quit]", got)
	}
}

// The window gets the UI only through the in-process handler, so every
// file it loads carries the UI's headers. Wails serves Assets before the
// Handler, and would serve index.html without the Content-Security-Policy.
// TestWindowGetsUIHeaders goes through Wails' asset server, which does not
// build on Linux without GTK; this check runs everywhere.
func TestWindowHasNoAssets(t *testing.T) {
	uiHandler, err := ui.New(ui.Options{Assets: fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head></head><body></body></html>`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	opts := appOptions(uiHandler)
	if opts.AssetServer.Assets != nil {
		t.Fatal("the window has Assets, which Wails serves without the UI's headers")
	}
	rec := httptest.NewRecorder()
	opts.AssetServer.Handler.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "script-src 'self'") {
		t.Fatalf("GET / = %d with headers %v, want the UI's CSP", rec.Code, rec.Header())
	}
}
