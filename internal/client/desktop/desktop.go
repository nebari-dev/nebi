// Package desktop is the composition root of the desktop app: it makes the
// process the owner of the client database, serves the client API and the
// client UI on loopback for the CLI, and opens the Wails window, which
// reaches the same API and UI in-process (issue #680). The startup and
// shutdown are internal/client/boot's, shared with nebi-web.
//
// Wails starts first, with its window hidden, and boot.Start runs from
// OnStartup, so that the window can say which process the app waits for
// while another one holds the owner lock
// (https://github.com/nebari-dev/nebi/issues/698). Wails v2 runs once per
// process, so the order cannot be the other way round.
//
// The window exposes no Go methods to TypeScript: the UI talks only to the
// client API. The native folder dialog reaches the UI through
// POST /api/v1/desktop/pick-folder, and the native save dialog through
// POST /api/v1/desktop/save-file, instead of a Wails binding.
package desktop

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/wailsapp/wails/v2"
	"github.com/wailsapp/wails/v2/pkg/options"
	"github.com/wailsapp/wails/v2/pkg/options/assetserver"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Options configures Run.
type Options struct {
	// DataDir and ProjectsDir come from boot.DataDir and boot.ProjectsDir.
	DataDir     string
	ProjectsDir string
	// Version is the build's version.
	Version server.VersionInfo
	// Assets is the built client UI, frontend.ClientApp().
	Assets fs.FS
	// Logger receives progress and errors. Nil means slog.Default().
	Logger *slog.Logger
}

// Run starts the desktop app and returns when its window is closed.
//
// The window starts hidden, on a "Starting..." page, while boot.Start
// runs. When Start has to wait for another process to release the owner
// lock, the window shows and the page says which process it waits for.
// When Start succeeds, the window loads the client UI and shows. When
// another app already owns the database, Run raises the running desktop
// app's window, or shows a dialog with the URL of the running nebi-web,
// and returns. Any other startup error is shown in a dialog and returned.
// A signal, or closing the window, while Start runs stops it with no
// dialog, and Run returns nil.
func Run(opts Options) error {
	// SIGINT and SIGTERM stop the app as closing the window does, at any
	// time, such as while Start waits for a CLI command to release the
	// lock.
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, os.Interrupt, syscall.SIGTERM)
	stopSignals := func() { signal.Stop(signals) }
	defer stopSignals()
	return newApp(opts, signals, stopSignals).run(wails.Run)
}

// instance is what the app needs of a started *boot.Instance.
type instance interface {
	InProcessHandler() http.Handler
	// ActiveJobs is how many jobs are pending or running: closing the
	// window asks first while there are any.
	ActiveJobs() int
	Shutdown(ctx context.Context) error
}

// startOwner is boot.Start.
func startOwner(ctx context.Context, opts boot.Options) (instance, error) {
	inst, err := boot.Start(ctx, opts)
	if err != nil {
		return nil, err
	}
	return inst, nil
}

// dialogSettle is how long after OnStartup the app waits before it shows
// a dialog: the dialog is modal and takes over the main thread, so Wails
// gets a moment to finish starting first.
const dialogSettle = 100 * time.Millisecond

// app is one run of the desktop app: the Wails window and the start of
// the owner behind it.
type app struct {
	opts Options
	win  *window
	// page is the "Starting..." page and boot.Start's Status writer;
	// handler serves it until the owner has started.
	page    *startingPage
	handler *swapHandler
	// signals receives SIGINT and SIGTERM until stopSignals is called,
	// which restores their default action, ending the process.
	signals     <-chan os.Signal
	stopSignals func()
	// bootStart is startOwner; tests replace it.
	bootStart func(context.Context, boot.Options) (instance, error)

	// ctx is boot.Start's. A signal, or closing the window, cancels it.
	ctx    context.Context
	cancel context.CancelFunc

	// launch runs boot.Start once, from OnStartup, or makes sure it never
	// runs once the app stops first.
	launch    sync.Once
	startedAt time.Time // when OnStartup ran
	// booted is closed once boot.Start has returned, or will never run.
	booted chan struct{}
	inst   instance // set before booted is closed

	stopOnce sync.Once

	// quitting is set when the app quits itself, for a signal or a failed
	// start: closing the window then asks nothing. asking is set while the
	// question before closing shows.
	quitting atomic.Bool
	asking   atomic.Bool

	mu  sync.Mutex
	err error // what Run returns
}

func newApp(opts Options, signals <-chan os.Signal, stopSignals func()) *app {
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	a := &app{
		opts:        opts,
		win:         newWindow(),
		signals:     signals,
		stopSignals: stopSignals,
		bootStart:   startOwner,
		booted:      make(chan struct{}),
	}
	a.ctx, a.cancel = context.WithCancel(context.Background())
	a.page = newStartingPage(a.showWaiting)
	a.handler = newSwapHandler(a.page)
	return a
}

// run runs the Wails app with runWails, wails.Run outside tests, and
// returns what Run returns.
func (a *app) run(runWails func(*options.App) error) error {
	runDone := make(chan struct{})
	go func() {
		select {
		case <-a.signals:
			a.cancel()
			a.quitSelf()
		case <-runDone:
		}
	}()
	err := runWails(a.options())
	close(runDone)
	a.win.closed()
	a.stop()
	if err != nil {
		return err
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.err
}

// options configures the Wails app. It binds no Go methods: the window
// reaches the client API and UI through the handler, in-process.
//
// The handler serves every request, the UI's files included. Given Assets
// too, Wails would serve the files it finds there itself, index.html among
// them, and the window would get none of the UI's headers, such as its
// Content-Security-Policy. Wails still adds its runtime scripts to
// index.html, keeping the handler's headers.
func (a *app) options() *options.App {
	return &options.App{
		Title:  "Nebi - Environment Manager",
		Width:  1440,
		Height: 900,
		// The window shows once there is something to see: a wait, the
		// UI, or nothing at all when another app is running.
		StartHidden: true,
		AssetServer: &assetserver.Options{
			Handler: a.handler,
		},
		BackgroundColour: &options.RGBA{R: 27, G: 38, B: 54, A: 1},
		OnStartup:        a.startup,
		// Closing the window asks first while a job is pending or running,
		// and stops a start that is still running, before the window goes
		// away.
		OnBeforeClose: a.beforeClose,
		// Closing the window stops the owner: running jobs are cancelled
		// and waited for, and the lock is released, before the app exits.
		OnShutdown: func(context.Context) { a.stop() },
	}
}

// startup is OnStartup, which Wails runs in a goroutine of its own.
func (a *app) startup(wailsCtx context.Context) {
	a.win.setContext(wailsCtx)
	a.launch.Do(func() {
		a.startedAt = time.Now()
		go a.start()
	})
}

// start runs boot.Start and acts on what it returns.
func (a *app) start() {
	inst, err := a.bootStart(a.ctx, boot.Options{
		Kind:         jobs.OwnerDesktop,
		DataDir:      a.opts.DataDir,
		ProjectsDir:  a.opts.ProjectsDir,
		Port:         0, // the OS picks: this listener only serves the CLI
		Version:      a.opts.Version,
		Assets:       a.opts.Assets,
		FolderPicker: a.win,
		FileSaver:    a.win,
		Window:       a.win,
		Logger:       a.opts.Logger,
		// The page, and stderr for a start from a terminal.
		Status: io.MultiWriter(a.page, os.Stderr),
	})
	a.inst = inst
	close(a.booted)

	switch {
	case a.ctx.Err() != nil:
		// A signal or the closed window stopped the app, which is quitting
		// already: no dialog. stop shuts down an owner that started anyway.
		return
	case err == nil:
		a.handler.swap(inst.InProcessHandler())
		a.win.reload()
		a.win.show()
		return
	}
	err = a.failed(err)
	a.mu.Lock()
	a.err = err
	a.mu.Unlock()
	a.quitSelf()
}

// failed handles an error from boot.Start: it raises the running desktop
// app's window, or tells the user why this one does not start, and returns
// what Run returns.
func (a *app) failed(err error) error {
	var running *boot.RunningError
	if errors.As(err, &running) {
		return boot.HandleRunning(a.ctx, jobs.OwnerDesktop, running, func(r *boot.RunningError) {
			a.alert(runtime.InfoDialog, "Nebi is already running", fmt.Sprintf(
				"Nebi is already running for %s in %s (process %d). Open it in your browser:\n\n%s",
				r.DataDir, boot.KindName(r.Owner.Kind), r.Owner.PID, r.SignInURL()))
		})
	}
	a.alert(runtime.ErrorDialog, "Nebi cannot start", err.Error())
	return err
}

// alert shows a message in a native dialog and returns when the user
// dismisses it. It first stops catching signals, so that a signal still
// ends the process while the dialog waits.
func (a *app) alert(kind runtime.DialogType, title, message string) {
	a.stopSignals()
	ctx, err := a.win.wailsContext(context.Background())
	if err != nil {
		a.opts.Logger.Error("showing a dialog", "title", title, "error", err)
		return
	}
	if wait := dialogSettle - time.Since(a.startedAt); wait > 0 {
		time.Sleep(wait)
	}
	if _, err := wailsRuntime.messageDialog(ctx, runtime.MessageDialogOptions{
		Type:    kind,
		Title:   title,
		Message: message,
	}); err != nil {
		a.opts.Logger.Error("showing a dialog", "title", title, "error", err)
	}
}

// showWaiting shows the window when boot.Start first says what it waits
// for.
func (a *app) showWaiting() {
	if a.ctx.Err() == nil {
		a.win.show()
	}
}

// stop stops the start if it still runs, and the owner if it started. It
// is OnShutdown, and Run calls it too once Wails has returned, in case
// Wails never called OnShutdown.
func (a *app) stop() {
	a.stopOnce.Do(func() {
		a.cancel()
		a.launch.Do(func() { close(a.booted) })
		<-a.booted
		if a.inst == nil {
			return
		}
		if err := a.inst.Shutdown(context.Background()); err != nil {
			a.opts.Logger.Error("stopping nebi", "error", err)
		}
	})
}

// errNotReady is returned by the window once it has closed, or when a
// request ends before the window has opened.
var errNotReady error = &server.Error{
	Status:  http.StatusServiceUnavailable,
	Code:    api.CodeWindowNotReady,
	Message: "the desktop window is not open",
}

// wailsRuntime holds the Wails runtime calls the window makes. They need
// the context Wails passes to OnStartup, and end the process when called
// without it. Tests replace them.
var wailsRuntime = struct {
	quit          func(ctx context.Context)
	unminimise    func(ctx context.Context)
	show          func(ctx context.Context)
	reloadApp     func(ctx context.Context)
	openDirectory func(ctx context.Context, opts runtime.OpenDialogOptions) (string, error)
	saveFile      func(ctx context.Context, opts runtime.SaveDialogOptions) (string, error)
	messageDialog func(ctx context.Context, opts runtime.MessageDialogOptions) (string, error)
}{
	runtime.Quit, runtime.WindowUnminimise, runtime.WindowShow, runtime.WindowReloadApp,
	runtime.OpenDirectoryDialog, runtime.SaveFileDialog, runtime.MessageDialog,
}

// window is the Wails window. It implements server.FolderPicker,
// server.FileSaver and server.Window; all need the context Wails passes to
// OnStartup.
//
// The window waits for Wails to open it before it makes a runtime call:
// the server.Window, server.FolderPicker and server.FileSaver calls come
// from requests, which may arrive at any time.
type window struct {
	// started is closed when Wails has opened the window (setContext),
	// ended when Wails has returned (closed).
	started chan struct{}
	ended   chan struct{}

	mu  sync.Mutex
	ctx context.Context
	// quitAsked is set when quit is called before the window started.
	quitAsked bool
}

func newWindow() *window {
	return &window{started: make(chan struct{}), ended: make(chan struct{})}
}

func isClosed(ch chan struct{}) bool {
	select {
	case <-ch:
		return true
	default:
		return false
	}
}

func (w *window) setContext(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if isClosed(w.started) {
		return
	}
	w.ctx = ctx
	close(w.started)
	if w.quitAsked {
		go wailsRuntime.quit(ctx)
	}
}

// quit closes the window, which runs OnShutdown, or closes it as soon as
// it has started.
func (w *window) quit() {
	w.mu.Lock()
	defer w.mu.Unlock()
	switch {
	case isClosed(w.ended):
	case w.ctx != nil:
		wailsRuntime.quit(w.ctx)
	default:
		w.quitAsked = true
	}
}

func (w *window) closed() {
	w.mu.Lock()
	defer w.mu.Unlock()
	if !isClosed(w.ended) {
		close(w.ended)
	}
}

// whileOpen calls fn with the context Wails passed to OnStartup, if the
// window has opened and not closed. fn must not wait for the user.
func (w *window) whileOpen(fn func(ctx context.Context)) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.ctx != nil && !isClosed(w.ended) {
		fn(w.ctx)
	}
}

// show brings the window to the front, if it is open.
func (w *window) show() {
	w.whileOpen(func(ctx context.Context) {
		wailsRuntime.unminimise(ctx)
		wailsRuntime.show(ctx)
	})
}

// reload loads / again, from the handler the window has now.
func (w *window) reload() {
	w.whileOpen(wailsRuntime.reloadApp)
}

// wailsContext returns the context Wails passed to OnStartup. It waits for
// the window to open, until ctx ends, and fails once the window has closed.
func (w *window) wailsContext(ctx context.Context) (context.Context, error) {
	select {
	case <-w.started:
	case <-w.ended:
	case <-ctx.Done():
		return nil, errNotReady
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if isClosed(w.ended) {
		return nil, errNotReady
	}
	return w.ctx, nil
}

// PickFolder shows the native folder dialog.
func (w *window) PickFolder(ctx context.Context) (string, error) {
	ctx, err := w.wailsContext(ctx)
	if err != nil {
		return "", err
	}
	return wailsRuntime.openDirectory(ctx, runtime.OpenDialogOptions{
		Title:                "Choose a folder",
		CanCreateDirectories: true,
	})
}

// ChooseSaveFile shows the native save dialog, in the Downloads folder when
// there is one, offering name. Each system's dialog asks before it lets the
// user choose a file that exists. The filter keeps the extension of name,
// which the Windows dialog adds when the user types a name without it.
func (w *window) ChooseSaveFile(ctx context.Context, name string) (string, error) {
	ctx, err := w.wailsContext(ctx)
	if err != nil {
		return "", err
	}
	opts := runtime.SaveDialogOptions{
		Title:                "Save as",
		DefaultDirectory:     downloadsDir(),
		DefaultFilename:      name,
		CanCreateDirectories: true,
	}
	if ext := filepath.Ext(name); ext != "" {
		opts.Filters = []runtime.FileFilter{{DisplayName: strings.ToUpper(ext[1:]) + " file (*" + ext + ")", Pattern: "*" + ext}}
	}
	return wailsRuntime.saveFile(ctx, opts)
}

// downloadsDir is the user's Downloads folder, or "" for the dialog's own
// default when there is none. Wails refuses a default folder that does not
// exist.
func downloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}
	dir := filepath.Join(home, "Downloads")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

// Show brings the window to the front.
func (w *window) Show(ctx context.Context) error {
	ctx, err := w.wailsContext(ctx)
	if err != nil {
		return err
	}
	wailsRuntime.unminimise(ctx)
	wailsRuntime.show(ctx)
	return nil
}
