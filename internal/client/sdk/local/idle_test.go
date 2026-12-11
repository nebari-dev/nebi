package local

import (
	"context"
	"errors"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

func TestWhenIdle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()

	t.Run("unknown project", func(t *testing.T) {
		called := false
		err := h.svc.WhenIdle(ctx, uuid.New(), func() error { called = true; return nil })
		if !errors.Is(err, ErrNotFound) || called {
			t.Fatalf("WhenIdle = %v, called %v; want ErrNotFound without a call", err, called)
		}
	})

	gate := make(chan struct{})
	started := make(chan struct{}, 1)
	h.pixi.lockGate, h.pixi.lockStarted = gate, started
	p, job, err := h.svc.CreateProject(ctx, specRequest("idle"))
	if err != nil {
		t.Fatal(err)
	}
	<-started

	t.Run("busy project", func(t *testing.T) {
		called := false
		err := h.svc.WhenIdle(ctx, p.ID, func() error { called = true; return nil })
		var busy *BusyError
		if !errors.As(err, &busy) || !errors.Is(err, ErrProjectBusy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != job.ID || called {
			t.Fatalf("WhenIdle = %#v, called %v; want a BusyError naming %s without a call", err, called, job.ID)
		}
	})

	close(gate)
	h.wait(job)

	t.Run("idle project", func(t *testing.T) {
		want := errors.New("from fn")
		if err := h.svc.WhenIdle(ctx, p.ID, func() error { return want }); err != want {
			t.Fatalf("WhenIdle = %v, want fn's error", err)
		}
	})

	t.Run("holds the lock", func(t *testing.T) {
		// While fn runs, an operation that submits a job waits for it.
		inFn := make(chan struct{})
		release := make(chan struct{})
		done := make(chan error, 1)
		go func() {
			done <- h.svc.WhenIdle(ctx, p.ID, func() error {
				close(inFn)
				<-release
				return nil
			})
		}()
		<-inFn
		installed := make(chan struct{})
		go func() {
			if job, err := h.svc.InstallVersion(ctx, InstallRequest{ProjectID: p.ID}); err == nil {
				h.wait(job)
			}
			close(installed)
		}()
		select {
		case <-installed:
			t.Fatal("InstallVersion ran while WhenIdle's fn held the lock")
		case <-time.After(100 * time.Millisecond):
		}
		close(release)
		if err := <-done; err != nil {
			t.Fatal(err)
		}
		<-installed
	})
}

// SubmitWhenIdle submits the job prepare returns to the runner the busy
// check reads, so the project is busy until it ends. A prepare error
// submits nothing, and a job that cannot be submitted runs its Undo.
func TestSubmitWhenIdle(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, job, err := h.svc.CreateProject(ctx, specRequest("idle"))
	if err != nil {
		t.Fatal(err)
	}
	h.wait(job)

	want := errors.New("from prepare")
	if job, err := h.svc.SubmitWhenIdle(ctx, p.ID, func() (*IdleJob, error) { return nil, want }); err != want || job != nil {
		t.Fatalf("SubmitWhenIdle = %v, %v; want prepare's error and no job", job, err)
	}

	release := make(chan struct{})
	held, err := h.svc.SubmitWhenIdle(ctx, p.ID, func() (*IdleJob, error) {
		return &IdleJob{Type: jobs.TypePublish, Run: func(context.Context, io.Writer) error { <-release; return nil }}, nil
	})
	if err != nil || held == nil || held.Type != jobs.TypePublish {
		t.Fatalf("SubmitWhenIdle = %+v, %v", held, err)
	}
	var busy *BusyError
	if _, err := h.svc.SubmitWhenIdle(ctx, p.ID, func() (*IdleJob, error) { t.Error("prepare ran for a busy project"); return nil, nil }); !errors.As(err, &busy) || busy.JobIDs[0] != held.ID {
		t.Fatalf("SubmitWhenIdle while its job runs = %v, want a BusyError naming %s", err, held.ID)
	}
	close(release)
	h.wait(held)

	h.runner.Close()
	undone := false
	_, err = h.svc.SubmitWhenIdle(ctx, p.ID, func() (*IdleJob, error) {
		return &IdleJob{
			Type: jobs.TypeUnpublish,
			Run:  func(context.Context, io.Writer) error { return nil },
			Undo: func(context.Context) error { undone = true; return errors.New("undo failed") },
		}, nil
	})
	if !errors.Is(err, jobs.ErrClosed) || !strings.Contains(err.Error(), "submitting unpublish job") || !strings.Contains(err.Error(), "undo failed") || !undone {
		t.Fatalf("SubmitWhenIdle on a closed runner = %v, undone %v; want ErrClosed and the undo's error", err, undone)
	}
}

// SubmitUnlessBusy refuses only while a job of the named types is active:
// a job of another type makes the new job wait its turn, and the runner
// starts it once that job has ended.
func TestSubmitUnlessBusy(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, job, err := h.svc.CreateProject(ctx, specRequest("unlessbusy"))
	if err != nil {
		t.Fatal(err)
	}
	h.wait(job)
	busyTypes := []jobs.Type{jobs.TypePush}

	if _, err := h.svc.SubmitUnlessBusy(ctx, uuid.New(), busyTypes, func() (*IdleJob, error) { t.Error("prepare ran for no project"); return nil, nil }); !errors.Is(err, ErrNotFound) {
		t.Fatalf("SubmitUnlessBusy for no project = %v, want ErrNotFound", err)
	}
	want := errors.New("from prepare")
	if job, err := h.svc.SubmitUnlessBusy(ctx, p.ID, busyTypes, func() (*IdleJob, error) { return nil, want }); err != want || job != nil {
		t.Fatalf("SubmitUnlessBusy = %v, %v; want prepare's error and no job", job, err)
	}

	// A running publish job does not refuse a push: the push waits.
	releasePublish := make(chan struct{})
	publish, err := h.svc.SubmitWhenIdle(ctx, p.ID, func() (*IdleJob, error) {
		return &IdleJob{Type: jobs.TypePublish, Run: func(context.Context, io.Writer) error { <-releasePublish; return nil }}, nil
	})
	if err != nil {
		t.Fatal(err)
	}
	pushed := make(chan struct{})
	push, err := h.svc.SubmitUnlessBusy(ctx, p.ID, busyTypes, func() (*IdleJob, error) {
		return &IdleJob{Type: jobs.TypePush, Run: func(context.Context, io.Writer) error { close(pushed); return nil }}, nil
	})
	if err != nil || push.Status != jobs.StatusPending {
		t.Fatalf("SubmitUnlessBusy behind a publish = %+v, %v; want a pending job", push, err)
	}
	// A second push is refused while the first is pending, naming it.
	var busy *BusyError
	if _, err := h.svc.SubmitUnlessBusy(ctx, p.ID, busyTypes, func() (*IdleJob, error) { t.Error("prepare ran for a busy project"); return nil, nil }); !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != push.ID {
		t.Fatalf("SubmitUnlessBusy while a push is pending = %v, want a BusyError naming %s", err, push.ID)
	}
	select {
	case <-pushed:
		t.Fatal("the push ran while the publish job was running")
	default:
	}
	close(releasePublish)
	h.wait(publish)
	h.wait(push)
	<-pushed
}
