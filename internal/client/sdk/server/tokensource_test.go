package server

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// tokenSource is an Options.TokenSource the test controls: it gives the
// tokens of next, counts its calls, and fails with err when that is set.
type tokenSource struct {
	mu    sync.Mutex
	next  func() string
	err   error
	calls int
}

func (ts *tokenSource) get(context.Context) (string, error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.calls++
	if ts.err != nil {
		return "", ts.err
	}
	return ts.next(), nil
}

func (ts *tokenSource) count() int {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.calls
}

func (ts *tokenSource) fail(err error) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.err = err
}

// tokenSourceHarness is a harness whose service has a token source that
// gives new tokens of the server's identity provider for alice, connected
// with one such token.
func tokenSourceHarness(t *testing.T) (*harness, *testServer, *tokenSource, *Connection, string) {
	t.Helper()
	h := newHarness(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	source := &tokenSource{next: func() string { return ts.idp.Token(alice) }}
	h.tokenSource = source.get
	h.svc = h.newService()
	token := ts.idp.Token(alice)
	conn, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if conn.Auth != AuthToken {
		t.Fatalf("Auth = %q, want %q", conn.Auth, AuthToken)
	}
	h.net.reset()
	return h, ts, source, conn, token
}

// untilExpiry moves the clock to d before the expiry of the stored token.
// The identity provider of the tests signs with the real clock, so the
// expiry is read from the row and not counted from the test's clock.
func (h *harness) untilExpiry(d time.Duration) {
	h.t.Helper()
	exp := h.row().TokenExpiry
	if exp == nil {
		h.t.Fatal("the connection has no TokenExpiry")
	}
	h.clock.Advance(exp.Add(-d).Sub(h.clock.Now()))
}

// TestTokenSourceRenewsAnExpiringToken: with a token source, a token
// connection gets a new token shortly before its token expires, saves it,
// and never asks the identity provider.
func TestTokenSourceRenewsAnExpiringToken(t *testing.T) {
	t.Parallel()
	h, ts, source, conn, token := tokenSourceHarness(t)
	ctx := ctxT(t)

	// Well before the expiry the token is used as it is.
	h.untilExpiry(2 * time.Minute)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := source.count(); n != 0 {
		t.Fatalf("the token source was asked %d times before the token was expiring", n)
	}
	if got := ts.lastAuthorization(); got != "Bearer "+token {
		t.Fatal("the stored token was not sent")
	}

	// Within the margin before the expiry it is replaced.
	h.untilExpiry(10 * time.Second)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := source.count(); n != 1 {
		t.Fatalf("the token source was asked %d times, want 1", n)
	}
	renewed, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	if renewed == "" || renewed == token {
		t.Fatal("the new token was not saved")
	}
	if got := ts.lastAuthorization(); got != "Bearer "+renewed {
		t.Error("the new token was not sent")
	}
	if _, ok := h.store.Stored(secrets.ServerRefreshKey(conn.ID)); ok {
		t.Error("a refresh token is stored for a token connection")
	}
	if want := jwtExpiry(renewed); !timePtrEqual(h.row().TokenExpiry, want) {
		t.Errorf("TokenExpiry = %v, want %v", h.row().TokenExpiry, want)
	}
	if n := h.net.count(ts.idpHost(), ""); n != 0 {
		t.Errorf("a token connection asked the identity provider %d times", n)
	}
	if row := h.row(); row.ID != conn.ID || row.Auth != AuthToken || row.AuthExpired {
		t.Errorf("the connection changed: %+v", row)
	}

	// The new token is used as it is until it is expiring in turn, also by
	// another process, which reads the saved one.
	h.untilExpiry(2 * time.Minute)
	other := h.newService()
	if _, err := other.Verify(ctx); err != nil {
		t.Fatal(err)
	}
	if n := source.count(); n != 1 {
		t.Errorf("the token source was asked %d times, want 1", n)
	}
}

// TestTokenSourceAfterA401: a token the server refuses is replaced once,
// and the request is sent again with the new one.
func TestTokenSourceAfterA401(t *testing.T) {
	t.Parallel()
	h, ts, source, conn, token := tokenSourceHarness(t)
	ctx := ctxT(t)

	ts.revoke(token)
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatalf("Verify after the server refused the token: %v", err)
	}
	if n := source.count(); n != 1 {
		t.Fatalf("the token source was asked %d times, want 1", n)
	}
	renewed, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	if got := ts.lastAuthorization(); renewed == token || got != "Bearer "+renewed {
		t.Error("the request was not sent again with the new token")
	}
	if h.row().AuthExpired {
		t.Error("AuthExpired is set")
	}

	// A new token the server refuses too sets AuthExpired: one new token
	// for each request.
	source.mu.Lock()
	source.next = func() string {
		refused := ts.idp.Token(alice)
		ts.revoke(refused)
		return refused
	}
	source.mu.Unlock()
	ts.revoke(renewed)
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	if n := source.count(); n != 2 {
		t.Errorf("the token source was asked %d times, want 2", n)
	}
	if !h.row().AuthExpired {
		t.Error("AuthExpired is not set after the server refused the new token")
	}
}

// TestTokenSourceFailure: a token source that gives no token sets
// AuthExpired, is asked again by the next request, and the server's answer
// to the token it then gives clears AuthExpired.
func TestTokenSourceFailure(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		fail func(*tokenSource)
	}{
		{"an error", func(s *tokenSource) { s.fail(errors.New("the hub is restarting")) }},
		{"an empty token", func(s *tokenSource) {
			s.mu.Lock()
			defer s.mu.Unlock()
			s.next = func() string { return "" }
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h, ts, source, _, token := tokenSourceHarness(t)
			ctx := ctxT(t)
			working := source.next
			tc.fail(source)

			ts.revoke(token)
			_, err := h.svc.Verify(ctx)
			mustErr(t, err, ErrAuthExpired)
			if !h.row().AuthExpired {
				t.Fatal("AuthExpired is not set")
			}

			source.mu.Lock()
			source.err, source.next = nil, working
			source.mu.Unlock()
			if _, err := h.svc.Verify(ctx); err != nil {
				t.Fatalf("Verify once the token source works again: %v", err)
			}
			if h.row().AuthExpired {
				t.Error("AuthExpired is still set after the server accepted the new token")
			}
		})
	}
}

// TestParallelRequestsShareOneTokenSourceCall: requests that need a new
// token at once ask the token source once.
func TestParallelRequestsShareOneTokenSourceCall(t *testing.T) {
	t.Parallel()
	h, ts, source, _, _ := tokenSourceHarness(t)
	ctx := ctxT(t)
	h.untilExpiry(10 * time.Second)

	// The new token lasts by the test's clock, which untilExpiry moved to
	// the end of the first token's life: a request that comes after the
	// refresh must find a token it can use, not one that is expiring too.
	release := make(chan struct{})
	source.mu.Lock()
	source.next = func() string {
		<-release
		return ts.idp.TokenWithClaims(alice, map[string]any{"exp": h.clock.Now().Add(time.Hour).Unix()})
	}
	source.mu.Unlock()

	const n = 8
	errs := make(chan error, n)
	for i := 0; i < n; i++ {
		go func() {
			_, err := h.svc.Verify(ctx)
			errs <- err
		}()
	}
	// Let the requests reach the refresh before it ends.
	time.Sleep(50 * time.Millisecond)
	close(release)
	for i := 0; i < n; i++ {
		if err := wait(t, errs, "a request"); err != nil {
			t.Fatal(err)
		}
	}
	if got := source.count(); got != 1 {
		t.Errorf("the token source was asked %d times, want 1", got)
	}
}
