package local

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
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
