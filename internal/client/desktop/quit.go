package desktop

import (
	"context"
	"fmt"
	goruntime "runtime"

	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// Closing the window stops the app, and the app cancels its running jobs
// and waits for them (OnShutdown). So while a job is pending or running,
// closing the window asks first, in a native dialog, and keeps the window
// open when the user does not choose to quit (assumption 47 of
// https://github.com/nebari-dev/nebi/issues/740). The page cannot ask: the
// window is closed from Go.
//
// Wails v2.12.0 shows a question dialog differently on each system:
//   - macOS shows the buttons given, and returns the label of the one
//     chosen. DefaultButton answers Return and CancelButton Escape.
//   - Windows ignores the labels and shows Yes and No (MB_YESNO), and
//     returns "Yes" or "No". The default is Yes unless DefaultButton is
//     "No".
//   - Linux (GTK) ignores the labels and shows Yes and No, and returns
//     "Yes", "No", or "" when the dialog is closed without an answer.
//
// The message therefore ends with a yes-or-no question on Windows and
// Linux, and the answer that quits is "Quit" or "Yes".

// The wording of the question. The design team was asked for it on
// https://github.com/nebari-dev/nebi/issues/739 and has not answered.
const (
	quitTitle    = "Quit Nebi?"
	quitButton   = "Quit"
	cancelButton = "Cancel"
	// quitYes is the answer that quits on Windows and Linux.
	quitYes = "Yes"
)

// quitQuestion is the dialog for active pending or running jobs, on the
// system goos.
func quitQuestion(goos string, active int) runtime.MessageDialogOptions {
	msg := "1 job is still running. Quitting cancels it."
	if active != 1 {
		msg = fmt.Sprintf("%d jobs are still running. Quitting cancels them.", active)
	}
	opts := runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: quitTitle, Message: msg}
	if goos == "darwin" {
		opts.Buttons = []string{quitButton, cancelButton}
		opts.DefaultButton = quitButton
		opts.CancelButton = cancelButton
		return opts
	}
	// Yes and No answer the message, not the title.
	opts.Message += " Quit anyway?"
	return opts
}

// quitChosen reports whether the answer Wails returned is the choice to
// quit. Every other answer keeps the window open: Cancel (also Escape on
// macOS), No, and "" for a Linux dialog closed without an answer.
func quitChosen(answer string) bool {
	return answer == quitButton || answer == quitYes
}

// mayClose decides whether the window closes: at once when no job is
// active, else when the user chooses to quit in the question ask shows. A
// dialog that fails lets the window close: a window that cannot be closed
// is worse than the jobs it would keep.
func mayClose(ctx context.Context, goos string, active int,
	ask func(context.Context, runtime.MessageDialogOptions) (string, error)) (bool, error) {
	if active <= 0 {
		return true, nil
	}
	answer, err := ask(ctx, quitQuestion(goos, active))
	if err != nil {
		return true, err
	}
	return quitChosen(answer), nil
}

// beforeClose is OnBeforeClose: Wails calls it when the user closes the
// window or quits from the menu, and when the app quits itself
// (runtime.Quit), with the context it passed to OnStartup. It returns true
// to keep the window open. Before the window closes, it stops a start
// that is still running.
//
// It asks only when the user closes the window: a signal or a failed start
// quits with no question. It shows one question at a time, and keeps the
// window open on a second close while the question shows. It does not
// take the window's lock: on Windows, Wails calls it from runtime.Quit in
// the goroutine that called it, which may hold that lock.
func (a *app) beforeClose(ctx context.Context) bool {
	if !a.quitting.Load() {
		if active := a.activeJobs(); active > 0 {
			if !a.asking.CompareAndSwap(false, true) {
				return true
			}
			ok, err := mayClose(ctx, goruntime.GOOS, active, wailsRuntime.messageDialog)
			a.asking.Store(false)
			if err != nil {
				a.opts.Logger.Error("asking before closing the window", "error", err)
			}
			if !ok {
				return true
			}
		}
	}
	a.cancel()
	return false
}

// activeJobs is how many jobs the owner has pending or running, or 0 while
// it has not started.
func (a *app) activeJobs() int {
	select {
	case <-a.booted:
		if a.inst != nil {
			return a.inst.ActiveJobs()
		}
	default:
	}
	return 0
}

// quitSelf quits the app with no question: for a signal, and for a start
// that failed.
func (a *app) quitSelf() {
	a.quitting.Store(true)
	a.win.quit()
}
