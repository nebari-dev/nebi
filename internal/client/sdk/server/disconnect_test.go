package server

import (
	"database/sql"
	"sync/atomic"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// TestGetConnectionMakesNoNetworkCall: GetConnection reads the database
// only, also when the server is down and the token has expired.
func TestGetConnectionMakesNoNetworkCall(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)

	h.net.forbid.Store(true)
	_, err := h.svc.GetConnection(ctx)
	mustErr(t, err, ErrNotConnected)
	h.net.forbid.Store(false)

	ts := newTestServer(t, apigen.AuthTypeOIDC)
	conn := h.signIn(ts)
	ts.down.Store(true)
	h.clock.Advance(time.Hour)

	h.net.forbid.Store(true)
	for _, svc := range []*Service{h.svc, h.newService()} {
		got, err := svc.GetConnection(ctx)
		if err != nil {
			t.Fatal(err)
		}
		if got.ID != conn.ID || got.URL != ts.URL() || got.Auth != AuthSignIn || got.SignedInAs() != "alice@example.com" {
			t.Errorf("GetConnection = %s", describe(got))
		}
	}
}

func TestDisconnect(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)

	h.net.forbid.Store(true)
	mustErr(t, h.svc.Disconnect(ctx), ErrNotConnected)
	h.net.forbid.Store(false)

	conn := h.signIn(ts)
	if h.store.Len() != 2 {
		t.Fatalf("%d secrets stored", h.store.Len())
	}
	var emptied atomic.Int32
	h.svc.emptyProjects = func(tx *gorm.DB) error {
		if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok {
			t.Error("the copy of the server project list is emptied outside the transaction")
		}
		emptied.Add(1)
		return nil
	}

	// A store that cannot delete the tokens keeps the connection.
	h.store.FailDelete(errStoreBroken)
	h.net.forbid.Store(true)
	mustErr(t, h.svc.Disconnect(ctx), secrets.ErrSecretStore)
	if h.row().ID != conn.ID || emptied.Load() != 0 {
		t.Fatal("a failed disconnect removed the connection or emptied the copy")
	}
	h.store.FailDelete(nil)

	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	h.assertNothingStored()
	if emptied.Load() != 1 {
		t.Errorf("the copy was emptied %d times, want 1", emptied.Load())
	}
	_, err := h.svc.GetConnection(ctx)
	mustErr(t, err, ErrNotConnected)
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrNotConnected)
	mustErr(t, h.svc.Disconnect(ctx), ErrNotConnected)
	h.net.forbid.Store(false)

	// A connection with no tokens disconnects too.
	none := newTestServer(t, apigen.AuthTypeDummy)
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: none.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	h.net.forbid.Store(true)
	if err := h.svc.Disconnect(ctx); err != nil {
		t.Fatal(err)
	}
	h.assertNothingStored()
}
