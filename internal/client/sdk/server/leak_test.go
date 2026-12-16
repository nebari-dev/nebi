package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"net/http"
	"os"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// formatted is every way a request is commonly printed or logged.
func formatted(req ConnectRequest) []string {
	var buf bytes.Buffer
	logger := slog.New(slog.NewTextHandler(&buf, nil))
	logger.Info("connect", "req", req, "ptr", &req)
	jsonLogger := slog.New(slog.NewJSONHandler(&buf, nil))
	jsonLogger.Info("connect", "req", req)
	return []string{
		fmt.Sprint(req), fmt.Sprintf("%v %+v %#v %s", req, req, req, req),
		fmt.Sprintf("%v %+v %#v %s", &req, &req, &req, &req),
		buf.String(),
	}
}

// TestNoLeaks connects with a known token and a URL that carries user info,
// and searches every error message, the stored row, the JSON of the
// connection and the log output for the token and the typed URL.
func TestNoLeaks(t *testing.T) {
	var logs bytes.Buffer
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	log.SetOutput(&logs)
	t.Cleanup(func() {
		slog.SetDefault(prevSlog)
		log.SetOutput(os.Stderr)
	})

	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	none := newTestServer(t, apigen.AuthTypeDummy)
	token := ts.idp.Token(alice)
	const urlSecret = "url-secret-4d1c"
	typedURL := "http://alice:" + urlSecret + "@" + ts.host()
	typedQuery := ts.URL() + "/?access_token=" + urlSecret

	var texts []string
	record := func(err error) {
		t.Helper()
		if err == nil {
			t.Fatal("expected an error")
		}
		texts = append(texts, err.Error(), fmt.Sprintf("%+v %#v", err, err))
	}

	// The URL with user info, and one with a query, are refused.
	_, err := h.svc.Connect(ctx, ConnectRequest{URL: typedURL, Token: token})
	mustErr(t, err, ErrInvalidURL)
	record(err)
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: typedQuery, Token: token})
	record(err)
	_, err = h.svc.Probe(ctx, typedURL)
	record(err)
	_, err = h.svc.StartSignIn(ctx, typedQuery)
	record(err)
	h.assertNothingStored()

	// Refusals of the token, before and after it is stored.
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Username: "alice"})
	mustErr(t, err, ErrAuthNotSupported)
	record(err)
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: none.URL(), Token: token})
	mustErr(t, err, ErrAuthFailed)
	record(err)
	h.store.FailSet(errStoreBroken)
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: token})
	mustErr(t, err, secrets.ErrSecretStore)
	record(err)
	h.store.FailSet(nil)

	conn, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: token})
	if err != nil {
		t.Fatal(err)
	}
	connJSON, _ := json.Marshal(conn)
	texts = append(texts, string(connJSON), describe(conn))

	ts.answer(func(w http.ResponseWriter, _ *http.Request) {
		apitest.WriteError(w, http.StatusInternalServerError, apigen.ErrorCodeInternalError, "boom", nil)
	})
	_, err = h.svc.Verify(ctx)
	record(err)
	ts.answer(nil)
	ts.down.Store(true)
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrUnreachable)
	record(err)
	ts.down.Store(false)
	ts.revoke(token)
	_, err = h.svc.Verify(ctx)
	mustErr(t, err, ErrAuthExpired)
	record(err)
	_, err = h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: token})
	mustErr(t, err, ErrAuthFailed)
	record(err)

	// A signed-in connection's tokens.
	signedIn := h.signIn(ts)
	access, _ := h.store.Stored(secrets.ServerAccessKey(signedIn.ID))
	refresh, _ := h.store.Stored(secrets.ServerRefreshKey(signedIn.ID))
	signedInJSON, _ := json.Marshal(signedIn)
	texts = append(texts, string(signedInJSON))

	var rows []map[string]any
	if err := h.db.Raw("SELECT * FROM client_server_connections").Scan(&rows).Error; err != nil {
		t.Fatal(err)
	}
	texts = append(texts, fmt.Sprintf("%v", rows))
	texts = append(texts, formatted(ConnectRequest{URL: typedURL, Token: token})...)
	texts = append(texts, formatted(ConnectRequest{URL: typedQuery, Token: token})...)
	texts = append(texts, logs.String())

	for _, text := range texts {
		for name, secret := range map[string]string{
			"the token": token, "the URL's secret": urlSecret, "the typed URL": typedURL,
			"the typed URL with a query": typedQuery, "the access token": access, "the refresh token": refresh,
		} {
			if secret != "" && strings.Contains(text, secret) {
				t.Errorf("%s leaks into %q", name, text)
			}
		}
	}
}
