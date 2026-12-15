package server

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

var errStoreBroken = errors.New("the keyring is locked")

func TestProbe(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)

	none := newTestServer(t, apigen.AuthTypeDummy)
	info, err := h.svc.Probe(ctx, strings.ToUpper(none.URL())+"/")
	if err != nil {
		t.Fatal(err)
	}
	if info.URL != none.URL() || info.Auth != AuthDummy {
		t.Errorf("Probe = %+v, want %s dummy", info, none.URL())
	}
	oidcServer := newTestServer(t, apigen.AuthTypeOIDC)
	if info, err = h.svc.Probe(ctx, oidcServer.URL()); err != nil || info.Auth != AuthSignIn {
		t.Errorf("Probe = %+v, %v, want oidc", info, err)
	}
	h.assertNothingStored()
}

// TestConnectDummy checks the client half of acceptance criterion Client
// of https://github.com/nebari-dev/nebi/issues/744: a connection to a
// dummy server as a user keeps the username and the groups in its row, no
// secret, and sends an unsigned token for them with each request.
func TestConnectDummy(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	// A server behind a base path, typed with a trailing slash.
	ts := newTestServerAt(t, apigen.AuthTypeDummy, "/team/nebi")
	var emptied, refreshed atomic.Int32
	h.svc.emptyProjects = func(tx *gorm.DB) error {
		if _, ok := tx.Statement.ConnPool.(*sql.Tx); !ok {
			t.Error("the copy of the server project list is emptied outside the transaction")
		}
		emptied.Add(1)
		return nil
	}
	h.svc.refreshProjects = func(ctx context.Context) error {
		if emptied.Load() != 1 {
			t.Error("the list is refreshed before the connection is stored")
		}
		if _, err := h.svc.GetConnection(ctx); err != nil {
			t.Errorf("the list is refreshed with no connection stored: %v", err)
		}
		refreshed.Add(1)
		return errors.New("the refresh failed")
	}

	conn, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL() + "/team/nebi/", Username: " Dev ", Groups: []string{"admin", " ml "}})
	if err != nil {
		t.Fatal(err)
	}
	want := ts.URL() + "/team/nebi"
	if conn.URL != want || conn.Auth != AuthDummy || conn.Username != "dev" || conn.Email != "" || conn.SignedInAs() != "dev" ||
		conn.DummyUser != "dev" || strings.Join(conn.DummyGroups, ",") != "admin,ml" {
		t.Errorf("connection = %s", describe(conn))
	}
	if !conn.ConnectedAt.Equal(h.clock.Now()) || !conn.VerifiedAt.Equal(h.clock.Now()) || conn.TokenExpiry != nil || conn.AuthExpired || conn.UnreachableSince != nil || conn.ProjectsSyncedAt != nil {
		t.Errorf("connection = %s", describe(conn))
	}
	if row := h.row(); row.ID != conn.ID || row.URL != want || row.DummyUser != "dev" || strings.Join(row.DummyGroups, ",") != "admin,ml" {
		t.Errorf("stored %+v", row)
	}
	if h.store.Len() != 0 {
		t.Errorf("%d secrets stored for a dummy server", h.store.Len())
	}
	if emptied.Load() != 1 || refreshed.Load() != 1 {
		t.Errorf("seams: emptied %d, refreshed %d, want 1 and 1", emptied.Load(), refreshed.Load())
	}
	token := "eyJhbGciOiJub25lIiwidHlwIjoiSldUIn0.eyJ1c2VyIjoiZGV2IiwiZ3JvdXBzIjpbImFkbWluIiwibWwiXX0."
	if got := ts.lastAuthorization(); got != "Bearer "+token {
		t.Errorf("Authorization = %q sent to a dummy server, want the unsigned token of dev in admin and ml", got)
	}
	// Each request makes the token again from the row.
	if _, err := h.svc.Verify(ctxT(t)); err != nil || ts.lastAuthorization() != "Bearer "+token {
		t.Errorf("Verify: %v, Authorization %q", err, ts.lastAuthorization())
	}
}

// TestConnectDummyToken checks assumption 19 of
// https://github.com/nebari-dev/nebi/issues/744: a pasted token works on a
// dummy server as on any other, kept in the secret store and sent as it is,
// and a sign-in on a dummy server is ErrAuthNotSupported.
func TestConnectDummyToken(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ts := newTestServer(t, apigen.AuthTypeDummy)
	token := dummyToken("carol", []string{"ml"})

	conn, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if conn.Auth != AuthToken || conn.Username != "carol" || conn.DummyUser != "" || conn.DummyGroups != nil {
		t.Errorf("connection = %s", describe(conn))
	}
	if got, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID)); got != token || h.store.Len() != 1 {
		t.Errorf("stored %d secrets, the access token %t", h.store.Len(), got == token)
	}
	if _, err := h.svc.Verify(ctxT(t)); err != nil || ts.lastAuthorization() != "Bearer "+token {
		t.Errorf("Verify: %v, Authorization %q", err, ts.lastAuthorization())
	}
	_, err = h.svc.StartSignIn(ctxT(t), ts.URL())
	mustErr(t, err, ErrAuthNotSupported)
}

func TestConnectToken(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	token := ts.idp.Token(alice)

	conn, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: token})
	if err != nil {
		t.Fatal(err)
	}
	if conn.Auth != AuthToken || conn.Username != "alice" || conn.Email != "alice@example.com" || conn.SignedInAs() != "alice@example.com" {
		t.Errorf("connection = %s", describe(conn))
	}
	if conn.IssuerURL != "" || conn.ClientID != "" {
		t.Errorf("a token connection keeps identity provider settings: %s", describe(conn))
	}
	// The expiry is read from the token: authtest's tokens live 5 minutes.
	if conn.TokenExpiry == nil || time.Until(*conn.TokenExpiry) < 4*time.Minute || time.Until(*conn.TokenExpiry) > 6*time.Minute {
		t.Errorf("TokenExpiry = %v", conn.TokenExpiry)
	}
	if got, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID)); got != token {
		t.Error("the access token is not stored under the connection's ID")
	}
	if _, ok := h.store.Stored(secrets.ServerRefreshKey(conn.ID)); ok || h.store.Len() != 1 {
		t.Errorf("a token connection stores %d secrets, want the access token only", h.store.Len())
	}
	if got := ts.lastAuthorization(); got != "Bearer "+token {
		t.Errorf("Authorization = %q", got)
	}
	// SignedInAs falls back to the username.
	conn.Email = ""
	if conn.SignedInAs() != "alice" {
		t.Errorf("SignedInAs = %q", conn.SignedInAs())
	}
}

func TestConnectSignIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	var refreshed atomic.Int32
	h.svc.refreshProjects = func(context.Context) error { refreshed.Add(1); return nil }
	conn := h.signIn(ts)
	if refreshed.Load() != 1 {
		t.Errorf("the server project list was refreshed %d times after the sign-in, want 1", refreshed.Load())
	}
	if conn.Auth != AuthSignIn || conn.Username != "alice" || conn.Email != "alice@example.com" {
		t.Errorf("connection = %s", describe(conn))
	}
	if conn.IssuerURL != ts.idp.URL || conn.ClientID != testClientID {
		t.Errorf("identity provider settings = %q %q", conn.IssuerURL, conn.ClientID)
	}
	if want := h.clock.Now().Add(5 * time.Minute); conn.TokenExpiry == nil || !conn.TokenExpiry.Equal(want) {
		t.Errorf("TokenExpiry = %v, want %v by the service's clock", conn.TokenExpiry, want)
	}
	access, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID))
	refresh, _ := h.store.Stored(secrets.ServerRefreshKey(conn.ID))
	if access == "" || refresh == "" || h.store.Len() != 2 {
		t.Errorf("stored %d secrets, access %t, refresh %t", h.store.Len(), access != "", refresh != "")
	}
	if got := ts.lastAuthorization(); got != "Bearer "+access {
		t.Error("the server was not asked with the token the sign-in got")
	}
	if h.row().ID != conn.ID {
		t.Error("the connection is not stored")
	}
}

// TestConnectErrors checks each error of the table for its case, and that
// nothing is stored when it is returned.
func TestConnectErrors(t *testing.T) {
	t.Parallel()
	none := newTestServer(t, apigen.AuthTypeDummy)
	oidcServer := newTestServer(t, apigen.AuthTypeOIDC)

	notNebi := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte("<html>not here</html>"))
	}))
	t.Cleanup(notNebi.Close)
	htmlOK := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte("<html>a web site</html>"))
	}))
	t.Cleanup(htmlOK.Close)
	unknownAuth := newTestServer(t, apigen.AuthTypeDummy)
	unknownAuth.auth.Store(apigen.AuthType("saml"))
	noIssuer := apitest.NewServer(t, &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeOIDC}, nil
		},
	})
	proxyDown := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, "upstream is down", http.StatusBadGateway)
	}))
	t.Cleanup(proxyDown.Close)
	noMe := apitest.NewServer(t, &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeDummy}, nil
		},
	})

	refused := oidcServer.idp.Token(alice)
	oidcServer.revoke(refused)

	for _, tc := range []struct {
		name string
		req  ConnectRequest
		want error
	}{
		{"user info", ConnectRequest{URL: "https://alice:secret@nebi.example.com", Username: "dev"}, ErrInvalidURL},
		{"unreachable", ConnectRequest{URL: closedURL(t), Username: "dev"}, ErrUnreachable},
		{"proxy answers 502", ConnectRequest{URL: proxyDown.URL, Username: "dev"}, ErrUnreachable},
		{"no auth/config", ConnectRequest{URL: notNebi.URL, Username: "dev"}, ErrUnsupportedServer},
		{"a web site", ConnectRequest{URL: htmlOK.URL, Username: "dev"}, ErrUnsupportedServer},
		{"unknown auth type", ConnectRequest{URL: unknownAuth.URL(), Username: "dev"}, ErrUnsupportedServer},
		{"oidc with no issuer", ConnectRequest{URL: noIssuer.URL, Username: "dev"}, ErrUnsupportedServer},
		{"no auth/me", ConnectRequest{URL: noMe.URL, Username: "dev"}, ErrUnsupportedServer},
		{"no token for oidc", ConnectRequest{URL: oidcServer.URL()}, ErrAuthRequired},
		{"a username for oidc", ConnectRequest{URL: oidcServer.URL(), Username: "dev"}, ErrAuthNotSupported},
		{"groups for oidc", ConnectRequest{URL: oidcServer.URL(), Username: "dev", Groups: []string{"admin"}}, ErrAuthNotSupported},
		{"no username for dummy", ConnectRequest{URL: none.URL()}, ErrAuthRequired},
		{"a blank username for dummy", ConnectRequest{URL: none.URL(), Username: "  "}, ErrAuthRequired},
		{"a token with no user claim for dummy", ConnectRequest{URL: none.URL(), Token: "a-token"}, ErrAuthFailed},
		{"a token and a username", ConnectRequest{URL: none.URL(), Token: "a-token", Username: "dev"}, local.ErrInvalidRequest},
		{"groups and no username", ConnectRequest{URL: none.URL(), Groups: []string{"admin"}}, local.ErrInvalidRequest},
		{"a blank group", ConnectRequest{URL: none.URL(), Username: "dev", Groups: []string{" "}}, local.ErrInvalidRequest},
		{"a username that is too long", ConnectRequest{URL: none.URL(), Username: strings.Repeat("a", 256)}, local.ErrInvalidRequest},
		{"token refused", ConnectRequest{URL: oidcServer.URL(), Token: refused}, ErrAuthFailed},
		{"token not a JWT", ConnectRequest{URL: oidcServer.URL(), Token: "not-a-jwt"}, ErrAuthFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t)
			conn, err := h.svc.Connect(ctxT(t), tc.req)
			if !errors.Is(err, tc.want) || conn != nil {
				t.Fatalf("Connect = %s, %v, want %v", describe(conn), err, tc.want)
			}
			h.assertNothingStored()
		})
	}

	t.Run("sign-in to none", func(t *testing.T) {
		h := newHarness(t)
		_, err := h.svc.StartSignIn(ctxT(t), none.URL())
		mustErr(t, err, ErrAuthNotSupported)
		h.assertNothingStored()
	})
	t.Run("sign-in, invalid URL", func(t *testing.T) {
		h := newHarness(t)
		_, err := h.svc.StartSignIn(ctxT(t), "https://nebi.example.com/?x=1")
		mustErr(t, err, ErrInvalidURL)
	})
	t.Run("sign-in, identity provider down", func(t *testing.T) {
		h := newHarness(t)
		down := newTestServer(t, apigen.AuthTypeOIDC)
		down.idp.Close()
		_, err := h.svc.StartSignIn(ctxT(t), down.URL())
		mustErr(t, err, ErrUnreachable)
		if strings.Contains(err.Error(), "identity provider") == false {
			t.Errorf("message %q does not say the identity provider could not be reached", err)
		}
		h.assertNothingStored()
	})
}

// TestConnectReplaces checks that connecting again replaces the connection
// only on success, and deletes the old tokens after the new connection is
// stored.
func TestConnectReplaces(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	first, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
	if err != nil {
		t.Fatal(err)
	}

	// A failed attempt, to the same server and to another, leaves the
	// connection working.
	refused := ts.idp.Token(alice)
	ts.revoke(refused)
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: refused})
	mustErr(t, err, ErrAuthFailed)
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: closedURL(t), Username: "dev"})
	mustErr(t, err, ErrUnreachable)
	if row := h.row(); row.ID != first.ID {
		t.Fatalf("a failed connect replaced the connection: %+v", row)
	}
	if _, ok := h.store.Stored(secrets.ServerAccessKey(first.ID)); !ok {
		t.Fatal("a failed connect deleted the token")
	}
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Fatalf("Verify after a failed connect: %v", err)
	}

	// A token connection replaced by another: the new token is written
	// first, and the old ones are deleted only once the new row is stored.
	// The new connection's list has not been read yet.
	h.db.Model(&Connection{}).Where("id = ?", first.ID).Update("projects_synced_at", h.clock.Now())
	second := ts.idp.Token(alice)
	var order []bool // per write: whether the new connection is stored
	h.store.OnWrite(func() {
		var n int64
		h.db.Model(&Connection{}).Where("id <> ?", first.ID).Count(&n)
		order = append(order, n == 1)
	})
	conn, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: second})
	h.store.OnWrite(nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(order) != 3 || order[0] || !order[1] || !order[2] {
		t.Errorf("writes = %v, want the new token set before the row, then the old tokens deleted after", order)
	}
	if _, ok := h.store.Stored(secrets.ServerAccessKey(first.ID)); ok {
		t.Error("the old token is still stored")
	}
	if conn.ProjectsSyncedAt != nil || h.row().ProjectsSyncedAt != nil {
		t.Error("ProjectsSyncedAt was carried over to the new connection")
	}
	if got, _ := h.store.Stored(secrets.ServerAccessKey(conn.ID)); got != second || h.store.Len() != 1 {
		t.Errorf("stored %d secrets after replacing", h.store.Len())
	}

	// Replaced by a dummy server: no token is left.
	none := newTestServer(t, apigen.AuthTypeDummy)
	var emptied atomic.Int32
	h.svc.emptyProjects = func(*gorm.DB) error { emptied.Add(1); return nil }
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: none.URL(), Username: "dev"}); err != nil {
		t.Fatal(err)
	}
	if row := h.row(); row.URL != none.URL() || row.Auth != AuthDummy {
		t.Errorf("stored %+v", row)
	}
	if h.store.Len() != 0 || emptied.Load() != 1 {
		t.Errorf("after replacing: %d secrets, copy emptied %d times", h.store.Len(), emptied.Load())
	}
}

// TestOldTokensDeletedLater: a replace whose old tokens cannot be deleted
// still succeeds, and the deletion is tried again at the next connect or
// disconnect.
func TestOldTokensDeletedLater(t *testing.T) {
	t.Parallel()
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	none := newTestServer(t, apigen.AuthTypeDummy)

	for _, next := range []string{"disconnect", "connect"} {
		t.Run(next, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			ctx := ctxT(t)
			first, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
			if err != nil {
				t.Fatal(err)
			}
			h.store.FailDelete(errStoreBroken)
			second, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
			if err != nil {
				t.Fatalf("a replace whose old tokens cannot be deleted: %v", err)
			}
			if _, ok := h.store.Stored(secrets.ServerAccessKey(first.ID)); !ok {
				t.Fatal("the store deleted a token while it fails")
			}
			h.store.FailDelete(nil)

			switch next {
			case "disconnect":
				if err := h.svc.Disconnect(ctx); err != nil {
					t.Fatal(err)
				}
				h.assertNothingStored()
			case "connect":
				if _, err := h.svc.Connect(ctx, ConnectRequest{URL: none.URL(), Username: "dev"}); err != nil {
					t.Fatal(err)
				}
				for _, id := range []uuid.UUID{first.ID, second.ID} {
					if _, ok := h.store.Stored(secrets.ServerAccessKey(id)); ok {
						t.Errorf("the token of connection %s is still stored", id)
					}
				}
				if n := h.store.Len(); n != 0 {
					t.Errorf("%d secrets stored after the next connect, want none", n)
				}
			}
		})
	}
}

// TestConnectClearsExpired checks that a successful connect clears
// AuthExpired.
func TestConnectClearsExpired(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	token := ts.idp.Token(alice)
	if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: token}); err != nil {
		t.Fatal(err)
	}
	ts.revoke(token)
	_, err := h.svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	if !h.row().AuthExpired {
		t.Fatal("AuthExpired is not set")
	}
	conn, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
	if err != nil {
		t.Fatal(err)
	}
	if conn.AuthExpired || h.row().AuthExpired {
		t.Error("AuthExpired is still set after a successful connect")
	}
}

// TestConnectHalfFailures checks that tokens are written before the row and
// that each half-failure leaves nothing behind.
func TestConnectHalfFailures(t *testing.T) {
	t.Parallel()
	ts := newTestServer(t, apigen.AuthTypeOIDC)

	t.Run("the token cannot be stored", func(t *testing.T) {
		h := newHarness(t)
		h.store.FailSet(errStoreBroken)
		_, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
		mustErr(t, err, secrets.ErrSecretStore)
		mustErr(t, err, errStoreBroken)
		h.assertNothingStored()
	})
	t.Run("the row cannot be written", func(t *testing.T) {
		h := newHarness(t)
		failRow := errors.New("disk I/O error")
		h.svc.emptyProjects = func(*gorm.DB) error { return failRow }
		_, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
		mustErr(t, err, failRow)
		h.assertNothingStored()
	})
	t.Run("the row cannot be written and the token cannot be deleted", func(t *testing.T) {
		h := newHarness(t)
		failRow := errors.New("disk I/O error")
		h.svc.emptyProjects = func(*gorm.DB) error { return failRow }
		h.store.FailDelete(errStoreBroken)
		_, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
		mustErr(t, err, failRow)
		mustErr(t, err, secrets.ErrSecretStore)
		if n := len(h.rows()); n != 0 {
			t.Errorf("%d rows stored", n)
		}
	})
	t.Run("the refresh token cannot be stored", func(t *testing.T) {
		h := newHarness(t)
		var writes atomic.Int32
		h.store.OnWrite(func() {
			if writes.Add(1) == 2 {
				h.store.FailSet(errStoreBroken)
			}
		})
		ctx := ctxT(t)
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.WaitSignIn(ctx, signIn.ID)
		mustErr(t, err, secrets.ErrSecretStore)
		h.assertNothingStored()
	})
	t.Run("a failed replace keeps the old connection", func(t *testing.T) {
		h := newHarness(t)
		first, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
		if err != nil {
			t.Fatal(err)
		}
		h.svc.emptyProjects = func(*gorm.DB) error { return errors.New("disk I/O error") }
		if _, err := h.svc.Connect(ctxT(t), ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)}); err == nil {
			t.Fatal("Connect succeeded")
		}
		if row := h.row(); row.ID != first.ID {
			t.Errorf("stored %+v", row)
		}
		if _, ok := h.store.Stored(secrets.ServerAccessKey(first.ID)); !ok || h.store.Len() != 1 {
			t.Errorf("the old token is gone, or the new one is left: %d secrets", h.store.Len())
		}
	})
}

// TestNoSecretStore: with no keyring and no key, a dummy server connects
// as a user, and sign-in and a passed token are
// refused with ErrNoSecretStore before anything is stored.
func TestNoSecretStore(t *testing.T) {
	t.Parallel()
	h := newHarnessWithStore(t, secrets.KindNone)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)

	_, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
	mustErr(t, err, secrets.ErrNoSecretStore)
	if !strings.Contains(err.Error(), "NEBI_SECRETS_KEY") {
		t.Errorf("message %q does not name NEBI_SECRETS_KEY", err)
	}
	h.assertNothingStored()

	_, err = h.svc.StartSignIn(ctx, ts.URL())
	mustErr(t, err, secrets.ErrNoSecretStore)
	h.assertNothingStored()
	if n := h.net.count(ts.idpHost(), ""); n != 0 {
		t.Errorf("the identity provider was asked %d times before the store was checked", n)
	}

	none := newTestServer(t, apigen.AuthTypeDummy)
	conn, err := h.svc.Connect(ctx, ConnectRequest{URL: none.URL(), Username: "dev"})
	if err != nil {
		t.Fatal(err)
	}
	if conn.Auth != AuthDummy || h.svc.SecretStoreKind() != secrets.KindNone {
		t.Errorf("connection %s, store %q", describe(conn), h.svc.SecretStoreKind())
	}
	if _, err := h.svc.Verify(ctx); err != nil {
		t.Errorf("Verify of a dummy connection with no store: %v", err)
	}
}

func TestConnectRequestMasksToken(t *testing.T) {
	t.Parallel()
	req := ConnectRequest{URL: "https://alice:url-secret@Nebi.Example.com", Token: "token-secret"}
	for _, s := range formatted(req) {
		if strings.Contains(s, "url-secret") || strings.Contains(s, "token-secret") {
			t.Errorf("printed %q", s)
		}
	}
	req.URL = "Nebi.Example.com/team/"
	if got := req.String(); got != "{URL:https://nebi.example.com/team Token:*** Username: Groups:[]}" {
		t.Errorf("String = %q", got)
	}
	req = ConnectRequest{URL: "nebi.example.com", Username: "alice", Groups: []string{"admin"}}
	if got := req.String(); got != "{URL:https://nebi.example.com Token: Username:alice Groups:[admin]}" {
		t.Errorf("String of a dummy request = %q", got)
	}
	if got := (ConnectRequest{}).String(); got != "{URL: Token: Username: Groups:[]}" {
		t.Errorf("String of an empty request = %q", got)
	}
}
