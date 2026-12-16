package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// connectionKeys are the fields of a connection in a response: exactly
// these, and never a token.
var connectionKeys = []string{
	"auth", "auth_expired", "connected_at", "email", "projects_synced_at", "signed_in_as",
	"token_expiry", "unreachable_since", "url", "user_id", "username", "verified_at",
}

// connectionHandler returns a handler over a fresh database whose server
// SDK keeps its tokens in store.
func connectionHandler(t *testing.T, store secrets.Store) http.Handler {
	t.Helper()
	return newHandler(t, testOptionsFull(t, jobs.Options{}, fakePixi{}, store, nil))
}

func postJSON(h http.Handler, path, body string) *httptest.ResponseRecorder {
	return do(h, http.MethodPost, path, withBody(body))
}

// wantKeys fails the test unless the JSON object raw has exactly keys.
func wantKeys(t *testing.T, raw json.RawMessage, keys []string) {
	t.Helper()
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil {
		t.Fatalf("%s is not an object: %v", raw, err)
	}
	got := slices.Sorted(maps.Keys(obj))
	if !slices.Equal(got, keys) {
		t.Fatalf("keys %v, want %v", got, keys)
	}
}

func getServer(t *testing.T, h http.Handler) api.ServerStatus {
	t.Helper()
	return decodeResponse[api.ServerStatus](t, do(h, http.MethodGet, "/api/v1/server"), http.StatusOK)
}

func TestServerGetWithoutConnection(t *testing.T) {
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindKeyring))
	rec := do(h, http.MethodGet, "/api/v1/server")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /server = %d %s", rec.Code, rec.Body)
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"connection":null,"secret_store":"keyring","linked_projects":0}` {
		t.Fatalf("GET /server = %s", got)
	}
}

func TestServerProbe(t *testing.T) {
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindKeyring))
	none := newStandIn(t, apigen.AuthTypeDummy)
	oidcServer := newStandIn(t, apigen.AuthTypeOIDC)

	for _, tt := range []struct {
		url, auth string
	}{{none.URL() + "/", "dummy"}, {strings.ToUpper(oidcServer.URL()), "oidc"}} {
		info := decodeResponse[api.ServerInfo](t, postJSON(h, "/api/v1/server/probe", fmt.Sprintf(`{"url":%q}`, tt.url)), http.StatusOK)
		if info.Auth != tt.auth || !strings.HasPrefix(info.URL, "http://127.0.0.1:") || strings.HasSuffix(info.URL, "/") {
			t.Errorf("probe %s = %+v", tt.url, info)
		}
	}

	wantError(t, postJSON(h, "/api/v1/server/probe", `{"url":"ftp://example.com"}`), http.StatusUnprocessableEntity, api.CodeInvalidServerURL)
	wantError(t, postJSON(h, "/api/v1/server/probe", fmt.Sprintf(`{"url":%q}`, closedURL(t))), http.StatusBadGateway, api.CodeServerUnreachable)
	wantError(t, postJSON(h, "/api/v1/server/probe", `{"url":"x","extra":1}`), http.StatusBadRequest, api.CodeInvalidBody)

	// Probing stores nothing.
	if st := getServer(t, h); st.Connection != nil {
		t.Fatalf("a probe stored %+v", st.Connection)
	}
}

func TestServerConnectVerifyDisconnect(t *testing.T) {
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindKeyring))
	none := newStandIn(t, apigen.AuthTypeDummy)

	wantError(t, do(h, http.MethodPost, "/api/v1/server/verify"), http.StatusConflict, api.CodeNotConnected)
	wantError(t, do(h, http.MethodDelete, "/api/v1/server"), http.StatusConflict, api.CodeNotConnected)

	// A dummy server: neither a token nor a username is refused, and a
	// username connects as that user, in the groups.
	wantError(t, postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q}`, none.URL())), http.StatusConflict, api.CodeServerAuthRequired)
	wantError(t, postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":"x","username":"alice"}`, none.URL())),
		http.StatusUnprocessableEntity, api.CodeInvalidRequest)
	rec := postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"username":"Alice","groups":["admin"]}`, none.URL()))
	if rec.Code != http.StatusOK {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}
	wantKeys(t, rec.Body.Bytes(), connectionKeys)
	conn := decodeResponse[api.ServerConnection](t, rec, http.StatusOK)
	if conn.URL != none.URL() || conn.Auth != api.ServerAuthDummy || conn.SignedInAs != "alice" || conn.Username != "alice" ||
		conn.AuthExpired || conn.ConnectedAt.IsZero() || conn.TokenExpiry != nil {
		t.Fatalf("connect = %+v", conn)
	}
	// The user's ID is the server's, from /auth/me.
	if id, err := uuid.Parse(conn.UserID); err != nil || id.String() != conn.UserID {
		t.Fatalf("connect user_id = %q, want the server's user ID", conn.UserID)
	}

	// GET /server returns it, and makes no call to the server.
	before := none.requests.Load()
	rec = do(h, http.MethodGet, "/api/v1/server")
	var raw struct {
		Connection json.RawMessage `json:"connection"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
		t.Fatal(err)
	}
	wantKeys(t, raw.Connection, connectionKeys)
	if st := getServer(t, h); st.Connection == nil || st.Connection.URL != none.URL() || st.SecretStore != "keyring" {
		t.Fatalf("GET /server = %+v", st)
	}
	if n := none.requests.Load() - before; n != 0 {
		t.Fatalf("GET /server made %d calls to the server", n)
	}

	// An empty token is no token.
	conn = decodeResponse[api.ServerConnection](t, postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":"","username":"bob"}`, none.URL())), http.StatusOK)
	if conn.Auth != api.ServerAuthDummy || conn.Username != "bob" {
		t.Fatalf("connect with an empty token = %+v", conn)
	}

	before = none.requests.Load()
	conn = decodeResponse[api.ServerConnection](t, do(h, http.MethodPost, "/api/v1/server/verify"), http.StatusOK)
	if conn.URL != none.URL() || none.requests.Load() == before {
		t.Fatalf("verify = %+v, after %d calls", conn, none.requests.Load()-before)
	}

	// The server answers with an error: the SDK takes it for a server it
	// cannot use, and the details name the answer.
	none.fail.Store(true)
	body := wantError(t, do(h, http.MethodPost, "/api/v1/server/verify"), http.StatusBadGateway, api.CodeUnsupportedServer)
	if body.Details["host"] != none.host() || body.Details["status"] != float64(http.StatusInternalServerError) || body.Details["server_code"] != "internal_error" {
		t.Errorf("unsupported_server details %v", body.Details)
	}
	if strings.Contains(body.Message, "boom") {
		t.Errorf("unsupported_server message %q repeats the server's message", body.Message)
	}
	none.fail.Store(false)

	before = none.requests.Load()
	if rec := do(h, http.MethodDelete, "/api/v1/server"); rec.Code != http.StatusNoContent {
		t.Fatalf("disconnect = %d %s", rec.Code, rec.Body)
	}
	if n := none.requests.Load() - before; n != 0 {
		t.Fatalf("disconnect made %d calls to the server", n)
	}
	if st := getServer(t, h); st.Connection != nil {
		t.Fatalf("after disconnect: %+v", st.Connection)
	}
	wantError(t, do(h, http.MethodDelete, "/api/v1/server"), http.StatusConflict, api.CodeNotConnected)
}

func TestServerConnectWithToken(t *testing.T) {
	store := secrets.NewMemoryStore(secrets.KindKeyring)
	h := connectionHandler(t, store)
	si := newStandIn(t, apigen.AuthTypeOIDC)
	none := newStandIn(t, apigen.AuthTypeDummy)
	token := si.idp.Token(alice)

	connect := func(url, token string) *httptest.ResponseRecorder {
		body, _ := json.Marshal(api.ConnectServerRequest{URL: url, Token: token})
		return postJSON(h, "/api/v1/server/connect", string(body))
	}

	wantError(t, connect(si.URL(), ""), http.StatusConflict, api.CodeServerAuthRequired)
	// A username is only for a dummy server.
	wantError(t, postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"username":"alice"}`, si.URL())), http.StatusConflict, api.CodeServerAuthNotSupported)
	// A token works on a dummy server when it has a user claim.
	wantError(t, connect(none.URL(), "not-a-token"), http.StatusConflict, api.CodeServerAuthFailed)
	wantError(t, connect(si.URL(), "not-a-token"), http.StatusConflict, api.CodeServerAuthFailed)
	if store.Len() != 0 || getServer(t, h).Connection != nil {
		t.Fatal("a refused connect stored something")
	}

	conn := decodeResponse[api.ServerConnection](t, connect(si.URL(), token), http.StatusOK)
	if conn.Auth != api.ServerAuthToken || conn.SignedInAs != alice.Email || conn.Username != alice.Username || conn.TokenExpiry == nil {
		t.Fatalf("connect with a token = %+v", conn)
	}

	// A failed connect leaves the connection as it was.
	wantError(t, connect(si.URL(), "not-a-token"), http.StatusConflict, api.CodeServerAuthFailed)
	if st := getServer(t, h); st.Connection == nil || st.Connection.Auth != api.ServerAuthToken {
		t.Fatalf("after a failed connect: %+v", st.Connection)
	}

	// The server refuses the stored token: the connection is kept, marked
	// expired, and GET /server says so without asking the server.
	si.refuse.Store(true)
	wantError(t, do(h, http.MethodPost, "/api/v1/server/verify"), http.StatusConflict, api.CodeServerAuthExpired)
	before := si.requests.Load()
	if st := getServer(t, h); st.Connection == nil || !st.Connection.AuthExpired {
		t.Fatalf("after a refused verify: %+v", st.Connection)
	}
	if si.requests.Load() != before {
		t.Fatal("GET /server called the server")
	}
	si.refuse.Store(false)

	// A server that went away is unreachable, not expired.
	si.srv.Close()
	wantError(t, do(h, http.MethodPost, "/api/v1/server/verify"), http.StatusBadGateway, api.CodeServerUnreachable)
	if st := getServer(t, h); st.Connection == nil || st.Connection.UnreachableSince == nil {
		t.Fatalf("after an unreachable verify: %+v", st.Connection)
	}
}

func TestServerConnectWithoutSecretStore(t *testing.T) {
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindNone))
	si := newStandIn(t, apigen.AuthTypeOIDC)
	none := newStandIn(t, apigen.AuthTypeDummy)

	if st := getServer(t, h); st.SecretStore != "none" {
		t.Fatalf("secret_store %q, want none", st.SecretStore)
	}
	body := wantError(t, postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"token":%q}`, si.URL(), si.idp.Token(alice))),
		http.StatusConflict, api.CodeSecretStoreNotConfigured)
	if !strings.Contains(body.Message, "NEBI_SECRETS_KEY") {
		t.Errorf("message %q does not name NEBI_SECRETS_KEY", body.Message)
	}
	wantError(t, postJSON(h, "/api/v1/server/sign-ins", fmt.Sprintf(`{"url":%q}`, si.URL())), http.StatusConflict, api.CodeSecretStoreNotConfigured)
	// A dummy server is connected as a user, with nothing to keep.
	decodeResponse[api.ServerConnection](t, postJSON(h, "/api/v1/server/connect", fmt.Sprintf(`{"url":%q,"username":"alice"}`, none.URL())), http.StatusOK)
}

// startSignIn starts a sign-in to url through the API.
func startSignIn(t *testing.T, h http.Handler, url string) api.SignIn {
	t.Helper()
	rec := postJSON(h, "/api/v1/server/sign-ins", fmt.Sprintf(`{"url":%q}`, url))
	signIn := decodeResponse[api.SignIn](t, rec, http.StatusCreated)
	if signIn.ID == "" || signIn.UserCode == "" || signIn.VerificationURI == "" || signIn.ExpiresAt.IsZero() {
		t.Fatalf("sign-in %+v", signIn)
	}
	return signIn
}

func TestServerSignIn(t *testing.T) {
	h := connectionHandler(t, secrets.NewMemoryStore(secrets.KindKeyring))
	si := newStandIn(t, apigen.AuthTypeOIDC)
	none := newStandIn(t, apigen.AuthTypeDummy)

	wantError(t, postJSON(h, "/api/v1/server/sign-ins", fmt.Sprintf(`{"url":%q}`, none.URL())), http.StatusConflict, api.CodeServerAuthNotSupported)

	t.Run("approved", func(t *testing.T) {
		signIn := startSignIn(t, h, si.URL())
		path := "/api/v1/server/sign-ins/" + signIn.ID

		// Without wait it answers at once; with wait it holds the request.
		st := decodeResponse[api.SignInStatus](t, do(h, http.MethodGet, path), http.StatusOK)
		if st.Status != api.SignInPending || st.Connection != nil {
			t.Fatalf("status %+v, want pending", st)
		}
		start := time.Now()
		st = decodeResponse[api.SignInStatus](t, do(h, http.MethodGet, path+"?wait=1"), http.StatusOK)
		if st.Status != api.SignInPending || time.Since(start) < time.Second {
			t.Fatalf("status %+v after %s, want pending after a second", st, time.Since(start))
		}

		if err := si.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		rec := do(h, http.MethodGet, path+"?wait=30")
		st = decodeResponse[api.SignInStatus](t, rec, http.StatusOK)
		if st.Status != api.SignInApproved || st.Connection == nil || st.Connection.Auth != api.ServerAuthSignIn || st.Connection.SignedInAs != alice.Email {
			t.Fatalf("status %+v, want approved", st)
		}
		var raw struct {
			Connection json.RawMessage `json:"connection"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &raw); err != nil {
			t.Fatal(err)
		}
		wantKeys(t, raw.Connection, connectionKeys)

		// It keeps answering approved, also after a cancel, which comes
		// too late and says so.
		if st := decodeResponse[api.SignInStatus](t, do(h, http.MethodGet, path), http.StatusOK); st.Status != api.SignInApproved {
			t.Fatalf("status %+v, want approved", st)
		}
		wantError(t, do(h, http.MethodDelete, path), http.StatusConflict, api.CodeSignInApproved)
		if st := decodeResponse[api.SignInStatus](t, do(h, http.MethodGet, path), http.StatusOK); st.Status != api.SignInApproved {
			t.Fatalf("status %+v after a cancel, want approved", st)
		}
		if c := getServer(t, h).Connection; c == nil || c.Auth != api.ServerAuthSignIn {
			t.Fatalf("GET /server = %+v", c)
		}
	})

	t.Run("denied", func(t *testing.T) {
		signIn := startSignIn(t, h, si.URL())
		if err := si.idp.DenyDevice(signIn.UserCode); err != nil {
			t.Fatal(err)
		}
		wantError(t, do(h, http.MethodGet, "/api/v1/server/sign-ins/"+signIn.ID+"?wait=30"), http.StatusConflict, api.CodeSignInDenied)
	})

	t.Run("expired", func(t *testing.T) {
		signIn := startSignIn(t, h, si.URL())
		if err := si.idp.ExpireDevice(signIn.UserCode); err != nil {
			t.Fatal(err)
		}
		wantError(t, do(h, http.MethodGet, "/api/v1/server/sign-ins/"+signIn.ID+"?wait=30"), http.StatusConflict, api.CodeSignInExpired)
	})

	t.Run("cancelled", func(t *testing.T) {
		signIn := startSignIn(t, h, si.URL())
		path := "/api/v1/server/sign-ins/" + signIn.ID
		if rec := do(h, http.MethodDelete, path); rec.Code != http.StatusNoContent {
			t.Fatalf("cancel = %d %s", rec.Code, rec.Body)
		}
		wantError(t, do(h, http.MethodGet, path), http.StatusNotFound, api.CodeSignInNotFound)
		wantError(t, do(h, http.MethodDelete, path), http.StatusNotFound, api.CodeSignInNotFound)
	})

	t.Run("replaced", func(t *testing.T) {
		first := startSignIn(t, h, si.URL())
		startSignIn(t, h, si.URL())
		wantError(t, do(h, http.MethodGet, "/api/v1/server/sign-ins/"+first.ID), http.StatusNotFound, api.CodeSignInNotFound)
	})

	t.Run("parameters", func(t *testing.T) {
		wantError(t, do(h, http.MethodGet, "/api/v1/server/sign-ins/not-a-uuid"), http.StatusNotFound, api.CodeSignInNotFound)
		wantError(t, do(h, http.MethodDelete, "/api/v1/server/sign-ins/not-a-uuid"), http.StatusNotFound, api.CodeSignInNotFound)
		signIn := startSignIn(t, h, si.URL())
		for _, wait := range []string{"-1", "abc", "1.5"} {
			body := wantError(t, do(h, http.MethodGet, "/api/v1/server/sign-ins/"+signIn.ID+"?wait="+wait), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
			if body.Details["parameter"] != "wait" {
				t.Errorf("wait=%s: details %v", wait, body.Details)
			}
		}
	})
}

func TestSignInWaitIsCapped(t *testing.T) {
	for raw, want := range map[string]time.Duration{
		"": 0, "0": 0, "5": 5 * time.Second, "30": 30 * time.Second, "31": 30 * time.Second, "100000": 30 * time.Second,
	} {
		r, _ := http.NewRequest(http.MethodGet, "/x?wait="+url.QueryEscape(raw), nil)
		if raw == "" {
			r, _ = http.NewRequest(http.MethodGet, "/x", nil)
		}
		got, err := signInWait(r)
		if err != nil || got != want {
			t.Errorf("wait=%q = %s, %v; want %s", raw, got, err, want)
		}
	}
}

// TestServerErrorMapping: every typed error of the connection functions
// maps to the status and code of the design's table
// (https://github.com/nebari-dev/nebi/issues/734), also when wrapped, and
// an error answer of the server that none of them names is a 502
// server_error.
func TestServerErrorMapping(t *testing.T) {
	m := newErrorMap(errorTable)
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{sdkserver.ErrNotConnected, 409, "not_connected"},
		{sdkserver.ErrInvalidURL, 422, "invalid_server_url"},
		{sdkserver.ErrUnreachable, 502, "server_unreachable"},
		{sdkserver.ErrUnsupportedServer, 502, "unsupported_server"},
		{sdkserver.ErrAuthRequired, 409, "server_auth_required"},
		{sdkserver.ErrAuthNotSupported, 409, "server_auth_not_supported"},
		{sdkserver.ErrAuthFailed, 409, "server_auth_failed"},
		{sdkserver.ErrAuthExpired, 409, "server_auth_expired"},
		{sdkserver.ErrSignInNotFound, 404, "sign_in_not_found"},
		{sdkserver.ErrSignInDenied, 409, "sign_in_denied"},
		{sdkserver.ErrSignInExpired, 409, "sign_in_expired"},
		{sdkserver.ErrSignInApproved, 409, "sign_in_approved"},
		{secrets.ErrNoSecretStore, 409, "secret_store_not_configured"},
		{secrets.ErrSecretKey, 409, "secret_key_invalid"},
		{secrets.ErrSecretStore, 500, "secret_store_unavailable"},
		{&sdkserver.ServerError{Host: "nebi.example.com", Status: 404, Code: "not_found"}, 502, "server_error"},
	} {
		for _, err := range []error{tt.err, fmt.Errorf("context: %w", tt.err)} {
			status, body := m.resolve(err)
			if status != tt.status || body.Code != tt.code {
				t.Errorf("%v = %d %s, want %d %s", err, status, body.Code, tt.status, tt.code)
			}
		}
	}

	// A typed error that also carries a server answer is mapped by its
	// type.
	joined := errors.Join(sdkserver.ErrAuthExpired, &sdkserver.ServerError{Host: "h", Status: 401, Code: "unauthorized"})
	if _, body := m.resolve(joined); body.Code != api.CodeServerAuthExpired {
		t.Errorf("joined error = %s, want %s", body.Code, api.CodeServerAuthExpired)
	}
}

// TestServerNoLeaks connects with a known token through the API, and
// passes a URL that carries user info, and searches every response body
// and the log for the token and for the typed URL.
func TestServerNoLeaks(t *testing.T) {
	var logs bytes.Buffer
	store := secrets.NewMemoryStore(secrets.KindKeyring)
	opts := testOptionsFull(t, jobs.Options{}, fakePixi{}, store, nil)
	opts.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := newHandler(t, opts)
	si := newStandIn(t, apigen.AuthTypeOIDC)
	token := si.idp.Token(alice)
	const urlSecret = "url-secret-7f3e"
	typedURL := "http://alice:" + urlSecret + "@" + si.host()
	typedQuery := si.URL() + "/?access_token=" + urlSecret

	var bodies []string
	send := func(method, path string, body any) *httptest.ResponseRecorder {
		t.Helper()
		var rec *httptest.ResponseRecorder
		if body == nil {
			rec = do(h, method, path)
		} else {
			data, _ := json.Marshal(body)
			rec = do(h, method, path, withBody(string(data)))
		}
		bodies = append(bodies, rec.Body.String())
		return rec
	}

	for _, u := range []string{typedURL, typedQuery} {
		wantError(t, send(http.MethodPost, "/api/v1/server/probe", api.ServerURLRequest{URL: u}), http.StatusUnprocessableEntity, api.CodeInvalidServerURL)
		wantError(t, send(http.MethodPost, "/api/v1/server/connect", api.ConnectServerRequest{URL: u, Token: token}), http.StatusUnprocessableEntity, api.CodeInvalidServerURL)
		wantError(t, send(http.MethodPost, "/api/v1/server/sign-ins", api.ServerURLRequest{URL: u}), http.StatusUnprocessableEntity, api.CodeInvalidServerURL)
	}
	// A body the decoder refuses, with the token in it.
	send(http.MethodPost, "/api/v1/server/connect", map[string]any{"url": si.URL(), "token": token, "extra": token})
	send(http.MethodPost, "/api/v1/server/connect", map[string]any{"url": si.URL(), "token": map[string]string{"x": token}})

	// The secret store fails: a 500, which the router logs.
	store.FailSet(errors.New("the keyring is locked"))
	wantError(t, send(http.MethodPost, "/api/v1/server/connect", api.ConnectServerRequest{URL: si.URL(), Token: token}), http.StatusInternalServerError, api.CodeSecretStoreUnavailable)
	store.FailSet(nil)
	if !strings.Contains(logs.String(), "client API request failed") {
		t.Fatalf("the failed connect was not logged: %s", logs.String())
	}

	decodeResponse[api.ServerConnection](t, send(http.MethodPost, "/api/v1/server/connect", api.ConnectServerRequest{URL: si.URL(), Token: token}), http.StatusOK)
	send(http.MethodGet, "/api/v1/server", nil)
	send(http.MethodPost, "/api/v1/server/verify", nil)
	si.fail.Store(true)
	send(http.MethodPost, "/api/v1/server/verify", nil)
	si.fail.Store(false)
	si.refuse.Store(true)
	send(http.MethodPost, "/api/v1/server/verify", nil)
	send(http.MethodGet, "/api/v1/server", nil)
	si.refuse.Store(false)
	send(http.MethodPost, "/api/v1/server/connect", api.ConnectServerRequest{URL: si.URL(), Token: token + "x"})
	send(http.MethodDelete, "/api/v1/server", nil)

	for _, text := range append(bodies, logs.String()) {
		for name, secret := range map[string]string{"the token": token, "the URL's secret": urlSecret, "the typed URL": typedURL} {
			if strings.Contains(text, secret) {
				t.Errorf("%s leaks into %q", name, text)
			}
		}
	}
}

// TestSignInWaitAtShutdown: a held wait for a sign-in that the app's
// shutdown ends answers 503 app_stopping, and nothing is logged, as for a
// client that went away.
func TestSignInWaitAtShutdown(t *testing.T) {
	var logs bytes.Buffer
	opts := testOptionsFull(t, jobs.Options{}, fakePixi{}, secrets.NewMemoryStore(secrets.KindKeyring), nil)
	opts.Logger = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h := newHandler(t, opts)
	si := newStandIn(t, apigen.AuthTypeOIDC)
	signIn := startSignIn(t, h, si.URL())

	// The app's server: its requests' context is cancelled at shutdown.
	requestCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()
	srv := httptest.NewUnstartedServer(h)
	srv.Config.BaseContext = func(net.Listener) context.Context { return requestCtx }
	srv.Start()
	defer srv.Close()

	go func() {
		time.Sleep(500 * time.Millisecond)
		cancelRequests()
	}()
	resp, err := http.Get(srv.URL + "/api/v1/server/sign-ins/" + signIn.ID + "?wait=30")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var body api.ErrorResponse
	if err := json.NewDecoder(resp.Body).Decode(&body); err != nil {
		t.Fatal(err)
	}
	if resp.StatusCode != http.StatusServiceUnavailable || body.Error.Code != api.CodeAppStopping {
		t.Fatalf("held wait at shutdown = %d %+v, want 503 %s", resp.StatusCode, body.Error, api.CodeAppStopping)
	}
	if strings.Contains(logs.String(), "request failed") {
		t.Errorf("the shutdown was logged as an error: %s", logs.String())
	}
}

// cancelAfterDevice is a transport that cancels a request's parent
// context once the identity provider has answered a device
// authorization, with the answer read, and counts the provider's token
// requests.
type cancelAfterDevice struct {
	cancel context.CancelFunc
	polls  atomic.Int64
}

func (c *cancelAfterDevice) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Path == "/token" {
		c.polls.Add(1)
	}
	resp, err := http.DefaultTransport.RoundTrip(r)
	if err != nil || r.URL.Path != "/device" {
		return resp, err
	}
	body, err := io.ReadAll(resp.Body)
	resp.Body.Close()
	if err != nil {
		return nil, err
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	c.cancel()
	return resp, nil
}

// TestSignInStartClientGone: a sign-in whose start request was cancelled
// by its client, as on Ctrl-C, after the identity provider answered is
// cancelled: the client never learns it, and it does not poll the
// provider until its code expires.
func TestSignInStartClientGone(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "nebi-client.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := db.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	if err := sdkserver.Migrate(db); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	transport := &cancelAfterDevice{cancel: cancel}
	conn, err := sdkserver.New(sdkserver.Options{DB: db, Secrets: secrets.NewMemoryStore(secrets.KindKeyring), HTTPClient: &http.Client{Transport: transport}})
	if err != nil {
		t.Fatal(err)
	}
	opts := testOptionsFull(t, jobs.Options{}, fakePixi{}, secrets.NewMemoryStore(secrets.KindKeyring), nil)
	opts.Server = conn
	h := newHandler(t, opts)

	rec := do(h, http.MethodPost, "/api/v1/server/sign-ins", withBody(fmt.Sprintf(`{"url":%q}`, si.URL())), func(r *http.Request) {
		*r = *r.WithContext(ctx)
	})
	if rec.Code == http.StatusCreated {
		t.Fatalf("a start whose client went away answered %d %s", rec.Code, rec.Body)
	}

	// The sign-in would poll every second.
	time.Sleep(2500 * time.Millisecond)
	if n := transport.polls.Load(); n != 0 {
		t.Fatalf("the sign-in nobody knows of polled the identity provider %d times", n)
	}
}
