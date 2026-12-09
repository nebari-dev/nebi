package registry

import (
	"context"
	"errors"
	"testing"
)

// Hold makes the next call of a method wait until it is released, or until
// its context ends, and later calls do not wait.
func TestMemoryHold(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryRegistry()
	b := Bundle{Manifest: []byte("m"), Lock: []byte("l")}

	started, release := m.Hold("Put")
	done := make(chan error, 1)
	go func() {
		_, err := m.Put(ctx, "env", "v1", b, nil)
		done <- err
	}()
	<-started
	select {
	case err := <-done:
		t.Fatalf("a held Put returned %v before it was released", err)
	default:
	}
	if _, err := m.Stat(ctx, Ref{Repository: "env", Tag: "v1"}); !errors.Is(err, ErrReferenceNotFound) {
		t.Fatalf("a held Put stored something: %v", err)
	}
	release()
	release()
	if err := <-done; err != nil {
		t.Fatalf("released Put = %v", err)
	}
	if _, err := m.Put(ctx, "env", "v2", b, nil); err != nil {
		t.Fatalf("a second Put waited or failed: %v", err)
	}

	started, release = m.Hold("Delete")
	defer release()
	cctx, cancel := context.WithCancel(ctx)
	go func() { done <- m.Delete(cctx, "env", "mem-1") }()
	<-started
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("a held Delete whose context ended = %v", err)
	}
	if _, err := m.Stat(ctx, Ref{Repository: "env", ID: "mem-1"}); err != nil {
		t.Fatalf("the cancelled Delete deleted: %v", err)
	}

	defer func() {
		if recover() == nil {
			t.Error("Hold of an unknown method did not panic")
		}
	}()
	m.Hold("Push")
}
