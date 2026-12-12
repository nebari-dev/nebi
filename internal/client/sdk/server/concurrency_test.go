package server

import (
	"context"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// eventually polls cond until it holds, and fails the test after a while.
func eventually(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// TestDisconnectDuringRefresh: a refresh that is waiting for the identity
// provider when the user disconnects saves nothing afterwards, and the
// disconnect does not wait for it.
func TestDisconnectDuringRefresh(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	h.signIn(ts)
	h.clock.Advance(5 * time.Minute)

	started, release := h.holdRefresh(ts)
	defer release()
	verified := make(chan error, 1)
	go func() {
		_, err := h.svc.Verify(ctx)
		verified <- err
	}()
	wait(t, started, "the refresh to reach the identity provider")

	disconnected := make(chan error, 1)
	go func() { disconnected <- h.svc.Disconnect(ctx) }()
	eventually(t, "the tokens to be deleted", func() bool { return h.store.Len() == 0 })
	select {
	case err := <-disconnected:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Error("Disconnect waits for a refresh at the identity provider")
		release()
		if err := wait(t, disconnected, "Disconnect"); err != nil {
			t.Fatal(err)
		}
	}
	release()
	if err := wait(t, verified, "Verify"); err == nil {
		t.Error("Verify succeeded across a disconnect")
	}
	if n := h.store.Len(); n != 0 {
		t.Errorf("%d secrets stored after a disconnect that succeeded", n)
	}
	h.assertNothingStored()
}

// TestDisconnectDuringRefreshSave: a disconnect while a refresh is saving
// its tokens deletes them after the save.
func TestDisconnectDuringRefreshSave(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	h.signIn(ts)
	h.clock.Advance(5 * time.Minute)

	saving := make(chan struct{})
	gate := make(chan struct{})
	var blocked atomic.Bool
	h.store.OnWrite(func() {
		if blocked.CompareAndSwap(false, true) {
			close(saving)
			<-gate
		}
	})
	verified := make(chan error, 1)
	go func() {
		_, err := h.svc.Verify(ctx)
		verified <- err
	}()
	wait(t, saving, "the refresh to save its tokens")
	disconnected := make(chan error, 1)
	go func() { disconnected <- h.svc.Disconnect(ctx) }()
	time.Sleep(100 * time.Millisecond)
	close(gate)
	if err := wait(t, disconnected, "Disconnect"); err != nil {
		t.Fatal(err)
	}
	wait(t, verified, "Verify")
	h.store.OnWrite(nil)
	h.assertNothingStored()
}

// TestReplaceDuringRefresh: a refresh of the old connection that is in
// flight when the connection is replaced saves nothing afterwards.
func TestReplaceDuringRefresh(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	old := h.signIn(ts)
	h.clock.Advance(5 * time.Minute)

	started, release := h.holdRefresh(ts)
	defer release()
	verified := make(chan error, 1)
	go func() {
		_, err := h.svc.Verify(ctx)
		verified <- err
	}()
	wait(t, started, "the refresh to reach the identity provider")

	token := ts.idp.Token(alice)
	connected := make(chan error, 1)
	go func() {
		_, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: token})
		connected <- err
	}()
	eventually(t, "the old tokens to be deleted", func() bool {
		_, ok := h.store.Stored(secrets.ServerAccessKey(old.ID))
		return !ok
	})
	select {
	case err := <-connected:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Error("Connect waits for a refresh at the identity provider")
		release()
		if err := wait(t, connected, "Connect"); err != nil {
			t.Fatal(err)
		}
	}
	release()
	wait(t, verified, "Verify")
	for _, key := range []string{secrets.ServerAccessKey(old.ID), secrets.ServerRefreshKey(old.ID)} {
		if _, ok := h.store.Stored(key); ok {
			t.Errorf("a token of the replaced connection is stored under %s", key)
		}
	}
	row := h.row()
	if got, _ := h.store.Stored(secrets.ServerAccessKey(row.ID)); got != token || h.store.Len() != 1 {
		t.Errorf("stored %d secrets, want the new connection's token only", h.store.Len())
	}
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Errorf("Verify of the new connection: %v", err)
	}
}

// TestWaitForRefreshRespectsContext: a request that waits for another's
// refresh gives up when its own context ends.
func TestWaitForRefreshRespectsContext(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	h.signIn(ts)
	h.net.reset()
	h.clock.Advance(5 * time.Minute)

	started, release := h.holdRefresh(ts)
	defer release()
	first := make(chan error, 1)
	go func() {
		_, err := h.svc.Verify(ctx)
		first <- err
	}()
	wait(t, started, "the refresh to reach the identity provider")

	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() {
		_, err := h.svc.Verify(short)
		second <- err
	}()
	select {
	case err := <-second:
		mustErr(t, err, context.DeadlineExceeded)
	case <-time.After(3 * time.Second):
		t.Error("a request waiting for a refresh ignores its context")
	}
	release()
	if err := wait(t, first, "the first Verify"); err != nil {
		t.Errorf("the request that started the refresh: %v", err)
	}
	if n := h.net.count(ts.idpHost(), "/token"); n != 1 {
		t.Errorf("%d refreshes, want 1", n)
	}
}
