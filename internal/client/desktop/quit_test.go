package desktop

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"reflect"
	goruntime "runtime"
	"slices"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/wailsapp/wails/v2/pkg/runtime"
)

// The question names the jobs in the singular or the plural, has Quit and
// Cancel on macOS, and asks a yes-or-no question on Windows and Linux,
// which show Yes and No whatever the labels.
func TestQuitQuestion(t *testing.T) {
	for _, tt := range []struct {
		goos   string
		active int
		want   runtime.MessageDialogOptions
	}{
		{"darwin", 1, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Quit Nebi?",
			Message: "1 job is still running. Quitting cancels it.",
			Buttons: []string{"Quit", "Cancel"}, DefaultButton: "Quit", CancelButton: "Cancel"}},
		{"darwin", 3, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Quit Nebi?",
			Message: "3 jobs are still running. Quitting cancels them.",
			Buttons: []string{"Quit", "Cancel"}, DefaultButton: "Quit", CancelButton: "Cancel"}},
		{"windows", 1, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Quit Nebi?",
			Message: "1 job is still running. Quitting cancels it. Quit anyway?"}},
		{"windows", 2, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Quit Nebi?",
			Message: "2 jobs are still running. Quitting cancels them. Quit anyway?"}},
		{"linux", 2, runtime.MessageDialogOptions{Type: runtime.QuestionDialog, Title: "Quit Nebi?",
			Message: "2 jobs are still running. Quitting cancels them. Quit anyway?"}},
	} {
		if got := quitQuestion(tt.goos, tt.active); !reflect.DeepEqual(got, tt.want) {
			t.Errorf("quitQuestion(%s, %d) = %+v, want %+v", tt.goos, tt.active, got, tt.want)
		}
	}
}

// What each system's dialog can answer, and whether the window closes.
func TestMayClose(t *testing.T) {
	ctx := context.Background()
	for _, tt := range []struct {
		goos, answer string
		want         bool
	}{
		{"darwin", "Quit", true},
		{"darwin", "Cancel", false},
		{"windows", "Yes", true},
		{"windows", "No", false},
		{"windows", "Error", false},
		{"linux", "Yes", true},
		{"linux", "No", false},
		{"linux", "", false}, // closed without an answer
	} {
		var asked []runtime.MessageDialogOptions
		ok, err := mayClose(ctx, tt.goos, 2, func(_ context.Context, opts runtime.MessageDialogOptions) (string, error) {
			asked = append(asked, opts)
			return tt.answer, nil
		})
		if err != nil || ok != tt.want || len(asked) != 1 || !reflect.DeepEqual(asked[0], quitQuestion(tt.goos, 2)) {
			t.Errorf("%s answering %q: close %v (%v) after %v, want %v", tt.goos, tt.answer, ok, err, asked, tt.want)
		}
	}

	// No active job: no question.
	ok, err := mayClose(ctx, "darwin", 0, func(context.Context, runtime.MessageDialogOptions) (string, error) {
		t.Error("asked with no active job")
		return "", nil
	})
	if !ok || err != nil {
		t.Errorf("with no active job: close %v, %v", ok, err)
	}

	// A dialog that fails does not trap the user.
	failed := errors.New("no dialog")
	ok, err = mayClose(ctx, "windows", 1, func(context.Context, runtime.MessageDialogOptions) (string, error) { return "", failed })
	if !ok || !errors.Is(err, failed) {
		t.Errorf("with a failing dialog: close %v, %v", ok, err)
	}
}

// startedApp is an app whose owner has started, with active jobs.
func startedApp(t *testing.T, active int) (*app, *fakeInstance) {
	t.Helper()
	a := newApp(Options{Logger: slog.New(slog.DiscardHandler)}, nil, func() {})
	inst := newFakeInstance()
	inst.active.Store(int32(active))
	a.launch.Do(func() {})
	a.inst = inst
	close(a.booted)
	return a, inst
}

// The answer that quits on this system.
func quitAnswer() string {
	if goruntime.GOOS == "darwin" {
		return quitButton
	}
	return quitYes
}

// OnBeforeClose closes at once with no job running, asks while one is,
// and keeps the window open unless the user chooses to quit. It stops the
// app's start only when the window closes.
func TestBeforeClose(t *testing.T) {
	t.Run("no job", func(t *testing.T) {
		fe, wailsCtx := installFakeWails(t)
		a, _ := startedApp(t, 0)
		if keep := a.beforeClose(wailsCtx); keep {
			t.Fatal("the window stays open with no job running")
		}
		if a.ctx.Err() == nil {
			t.Fatal("closing did not stop the start")
		}
		if d := fe.shownDialogs(); len(d) != 0 {
			t.Fatalf("dialogs %v with no job running", d)
		}
	})

	t.Run("keep open", func(t *testing.T) {
		fe, wailsCtx := installFakeWails(t)
		fe.answer = cancelButton
		if goruntime.GOOS != "darwin" {
			fe.answer = "No"
		}
		a, inst := startedApp(t, 2)
		if keep := a.beforeClose(wailsCtx); !keep {
			t.Fatal("the window closed although the user did not choose to quit")
		}
		if a.ctx.Err() != nil {
			t.Fatal("the app was stopped although the window stays open")
		}
		d := fe.shownDialogs()
		if len(d) != 1 || !reflect.DeepEqual(d[0], quitQuestion(goruntime.GOOS, 2)) {
			t.Fatalf("dialogs %+v, want the question for 2 jobs", d)
		}
		// The jobs finish: the next close asks nothing.
		inst.active.Store(0)
		if keep := a.beforeClose(wailsCtx); keep || len(fe.shownDialogs()) != 1 {
			t.Fatal("a close once the jobs finished asked again or kept the window")
		}
	})

	t.Run("quit", func(t *testing.T) {
		fe, wailsCtx := installFakeWails(t)
		fe.answer = quitAnswer()
		a, _ := startedApp(t, 1)
		if keep := a.beforeClose(wailsCtx); keep {
			t.Fatal("the window stays open although the user chose to quit")
		}
		if a.ctx.Err() == nil || len(fe.shownDialogs()) != 1 {
			t.Fatalf("quit: stopped %v, dialogs %v", a.ctx.Err(), fe.shownDialogs())
		}
	})

	t.Run("question already showing", func(t *testing.T) {
		fe, wailsCtx := installFakeWails(t)
		a, _ := startedApp(t, 1)
		a.asking.Store(true)
		if keep := a.beforeClose(wailsCtx); !keep || len(fe.shownDialogs()) != 0 {
			t.Fatalf("a second close while the question shows: keep %v, dialogs %v", keep, fe.shownDialogs())
		}
	})

	t.Run("app quits itself", func(t *testing.T) {
		fe, wailsCtx := installFakeWails(t)
		a, _ := startedApp(t, 3)
		a.quitSelf()
		if keep := a.beforeClose(wailsCtx); keep || len(fe.shownDialogs()) != 0 {
			t.Fatalf("a quit of the app itself: keep %v, dialogs %v", keep, fe.shownDialogs())
		}
	})

	t.Run("start still running", func(t *testing.T) {
		fe, wailsCtx := installFakeWails(t)
		a := newApp(Options{Logger: slog.New(slog.DiscardHandler)}, nil, func() {})
		if keep := a.beforeClose(wailsCtx); keep || a.ctx.Err() == nil || len(fe.shownDialogs()) != 0 {
			t.Fatalf("a close while starting: keep %v, stopped %v, dialogs %v", keep, a.ctx.Err(), fe.shownDialogs())
		}
	})
}

// A signal quits with no question, even while jobs run: the owner then
// cancels them as it stops.
func TestSignalWithJobsRunningAsksNothing(t *testing.T) {
	inst := newFakeInstance()
	inst.active.Store(2)
	h := startHarness(t, func(context.Context, boot.Options) (instance, error) { return inst, nil })
	eventually(t, "the window shows the UI", func() bool {
		return slices.Contains(h.fe.recorded(), "show")
	})
	h.signals <- os.Interrupt
	if err := h.result(); err != nil {
		t.Fatalf("Run = %v", err)
	}
	if d := h.fe.shownDialogs(); len(d) != 0 {
		t.Fatalf("dialogs %v after a signal, want none", d)
	}
	if n := inst.shutdowns.Load(); n != 1 {
		t.Fatalf("the owner was stopped %d times, want 1", n)
	}
}
