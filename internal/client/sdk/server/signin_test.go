package server

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

func TestSignInOneAtATime(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)

	first, err := h.svc.StartSignIn(ctx, ts.URL())
	if err != nil {
		t.Fatal(err)
	}
	if first.UserCode == "" || first.VerificationURI == "" || first.VerificationURIComplete == "" {
		t.Errorf("sign-in = %+v", first)
	}
	// authtest's codes expire after 600 seconds.
	if d := first.ExpiresAt.Sub(h.clock.Now()); d < 590*time.Second || d > 600*time.Second {
		t.Errorf("ExpiresAt is %v after the service's now, want about 600s", d)
	}
	second, err := h.svc.StartSignIn(ctx, ts.URL())
	if err != nil {
		t.Fatal(err)
	}
	if second.ID == first.ID || second.UserCode == first.UserCode {
		t.Fatal("the second sign-in is the first one")
	}
	// The first one was dropped: waiting for it, or approving its code,
	// stores nothing.
	_, err = h.svc.WaitSignIn(ctx, first.ID)
	mustErr(t, err, ErrSignInNotFound)
	if err := ts.idp.ApproveDevice(first.UserCode, alice); err != nil {
		t.Fatal(err)
	}
	if err := ts.idp.ApproveDevice(second.UserCode, alice); err != nil {
		t.Fatal(err)
	}
	conn, err := h.svc.WaitSignIn(ctx, second.ID)
	if err != nil {
		t.Fatal(err)
	}
	if h.row().ID != conn.ID {
		t.Error("the second sign-in did not store its connection")
	}
	// A finished sign-in keeps its outcome.
	again, err := h.svc.WaitSignIn(ctx, second.ID)
	if err != nil || again.ID != conn.ID {
		t.Errorf("WaitSignIn again = %s, %v", describe(again), err)
	}
	_, err = h.svc.WaitSignIn(ctx, uuid.New())
	mustErr(t, err, ErrSignInNotFound)
}

func TestWaitSignInAgainAfterContextEnds(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	signIn, err := h.svc.StartSignIn(ctxT(t), ts.URL())
	if err != nil {
		t.Fatal(err)
	}

	// An ended context asks without waiting.
	ended, cancel := context.WithCancel(context.Background())
	cancel()
	_, err = h.svc.WaitSignIn(ended, signIn.ID)
	mustErr(t, err, context.Canceled)

	short, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	_, err = h.svc.WaitSignIn(short, signIn.ID)
	mustErr(t, err, context.DeadlineExceeded)
	h.assertNothingStored()

	if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
		t.Fatal(err)
	}
	conn, err := h.svc.WaitSignIn(ctxT(t), signIn.ID)
	if err != nil {
		t.Fatal(err)
	}
	if conn.Auth != AuthSignIn || h.row().ID != conn.ID {
		t.Errorf("connection = %s", describe(conn))
	}
}

func TestCancelSignIn(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	signIn, err := h.svc.StartSignIn(ctx, ts.URL())
	if err != nil {
		t.Fatal(err)
	}

	waited := make(chan error, 1)
	go func() {
		_, err := h.svc.WaitSignIn(ctx, signIn.ID)
		waited <- err
	}()
	if err := h.svc.CancelSignIn(ctx, signIn.ID); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-waited:
		mustErr(t, err, ErrSignInNotFound)
	case <-ctx.Done():
		t.Fatal("a waiter was not released by the cancel")
	}
	_, err = h.svc.WaitSignIn(ctx, signIn.ID)
	mustErr(t, err, ErrSignInNotFound)
	mustErr(t, h.svc.CancelSignIn(ctx, signIn.ID), ErrSignInNotFound)

	// Approving the dropped code afterwards stores nothing.
	if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
		t.Fatal(err)
	}
	time.Sleep(1500 * time.Millisecond) // longer than one poll interval
	h.assertNothingStored()
}

// TestConnectAndDisconnectDropPendingSignIn: a successful Connect, and a
// Disconnect, drop a pending sign-in, so approving its code later stores
// nothing and does not replace the connection the user chose.
func TestConnectAndDisconnectDropPendingSignIn(t *testing.T) {
	t.Parallel()
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	none := newTestServer(t, apigen.AuthTypeDummy)

	t.Run("connect, then disconnect", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		ctx := ctxT(t)
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		waited := make(chan error, 1)
		go func() {
			_, err := h.svc.WaitSignIn(ctx, signIn.ID)
			waited <- err
		}()
		if _, err := h.svc.Connect(ctx, ConnectRequest{URL: none.URL(), Username: "dev"}); err != nil {
			t.Fatal(err)
		}
		mustErr(t, wait(t, waited, "the waiter to be released"), ErrSignInNotFound)
		if err := h.svc.Disconnect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.WaitSignIn(ctx, signIn.ID)
		mustErr(t, err, ErrSignInNotFound)
		time.Sleep(1500 * time.Millisecond) // longer than one poll interval
		h.assertNothingStored()
	})

	t.Run("connect with a token", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		ctx := ctxT(t)
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		conn, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)})
		if err != nil {
			t.Fatal(err)
		}
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.WaitSignIn(ctx, signIn.ID)
		mustErr(t, err, ErrSignInNotFound)
		time.Sleep(1500 * time.Millisecond)
		if row := h.row(); row.ID != conn.ID || row.Auth != AuthToken {
			t.Errorf("the token connection was replaced: %+v", row)
		}
		if h.store.Len() != 1 {
			t.Errorf("%d secrets stored, want the token connection's only", h.store.Len())
		}
	})

	t.Run("disconnect", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		ctx := ctxT(t)
		if _, err := h.svc.Connect(ctx, ConnectRequest{URL: ts.URL(), Token: ts.idp.Token(alice)}); err != nil {
			t.Fatal(err)
		}
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		if err := h.svc.Disconnect(ctx); err != nil {
			t.Fatal(err)
		}
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.WaitSignIn(ctx, signIn.ID)
		mustErr(t, err, ErrSignInNotFound)
		time.Sleep(1500 * time.Millisecond)
		h.assertNothingStored()
	})

	// A failed Connect keeps the pending sign-in.
	t.Run("failed connect", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		ctx := ctxT(t)
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		_, err = h.svc.Connect(ctx, ConnectRequest{URL: closedURL(t), Username: "dev"})
		mustErr(t, err, ErrUnreachable)
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		conn, err := h.svc.WaitSignIn(ctx, signIn.ID)
		if err != nil {
			t.Fatal(err)
		}
		if h.row().ID != conn.ID {
			t.Error("the sign-in did not store its connection")
		}
	})
}

func TestSignInDenied(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	signIn, err := h.svc.StartSignIn(ctx, ts.URL())
	if err != nil {
		t.Fatal(err)
	}
	if err := ts.idp.DenyDevice(signIn.UserCode); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.WaitSignIn(ctx, signIn.ID)
	mustErr(t, err, ErrSignInDenied)
	h.assertNothingStored()
}

func TestSignInExpired(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	// An identity provider whose codes have expired by the first poll.
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                        idp.URL,
				"authorization_endpoint":        idp.URL + "/auth",
				"token_endpoint":                idp.URL + "/token",
				"device_authorization_endpoint": idp.URL + "/device",
				"jwks_uri":                      idp.URL + "/keys",
			})
		case "/device":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code": "dc", "user_code": "CODE", "verification_uri": idp.URL + "/activate",
				"expires_in": 600, "interval": 1,
			})
		case "/token":
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "expired_token"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(idp.Close)
	srv := apitest.NewServer(t, &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeOIDC, IssuerURL: idp.URL, ClientID: testClientID}, nil
		},
	})

	signIn, err := h.svc.StartSignIn(ctx, srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.WaitSignIn(ctx, signIn.ID)
	mustErr(t, err, ErrSignInExpired)
	h.assertNothingStored()
}

// TestProviderResponseSizeLimit: a response of the identity provider over
// the limit is refused, also a discovery document that is valid JSON.
func TestProviderResponseSizeLimit(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	padding := strings.Repeat(" ", maxProviderResponseBytes)
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                        idp.URL,
				"authorization_endpoint":        idp.URL + "/auth",
				"token_endpoint":                idp.URL + "/token",
				"device_authorization_endpoint": idp.URL + "/device",
				"jwks_uri":                      idp.URL + "/keys",
			})
			_, _ = w.Write([]byte(padding))
		case "/device":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"device_code": "dc", "user_code": "CODE", "verification_uri": idp.URL + "/activate",
				"expires_in": 600, "interval": 1,
			})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(idp.Close)
	srv := apitest.NewServer(t, &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeOIDC, IssuerURL: idp.URL, ClientID: testClientID}, nil
		},
	})

	signIn, err := h.svc.StartSignIn(ctx, srv.URL)
	if err == nil {
		_ = h.svc.CancelSignIn(ctx, signIn.ID)
	}
	mustErr(t, err, ErrUnsupportedServer)
	h.assertNothingStored()
}

// TestSignInServerRefusesToken: a sign-in whose token the server refuses
// stores nothing.
func TestSignInServerRefusesToken(t *testing.T) {
	t.Parallel()
	h := newHarness(t)
	ctx := ctxT(t)
	ts := newTestServer(t, apigen.AuthTypeOIDC)
	signIn, err := h.svc.StartSignIn(ctx, ts.URL())
	if err != nil {
		t.Fatal(err)
	}
	ts.answer(func(w http.ResponseWriter, r *http.Request) {
		apitest.WriteError(w, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized, "no", nil)
	})
	if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
		t.Fatal(err)
	}
	_, err = h.svc.WaitSignIn(ctx, signIn.ID)
	if !errors.Is(err, ErrAuthFailed) {
		t.Fatalf("got %v, want ErrAuthFailed", err)
	}
	h.assertNothingStored()
}

// deviceIdP starts an identity provider whose device authorization answers
// with device, and a server that names it.
func deviceIdP(t *testing.T, device map[string]any) string {
	t.Helper()
	var idp *httptest.Server
	idp = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/.well-known/openid-configuration":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"issuer":                        idp.URL,
				"authorization_endpoint":        idp.URL + "/auth",
				"token_endpoint":                idp.URL + "/token",
				"device_authorization_endpoint": idp.URL + "/device",
				"jwks_uri":                      idp.URL + "/keys",
			})
		case "/device":
			body := map[string]any{"device_code": "dc", "expires_in": 600, "interval": 1}
			for k, v := range device {
				body[k] = v
			}
			_ = json.NewEncoder(w).Encode(body)
		case "/token":
			w.WriteHeader(http.StatusBadRequest)
			_ = json.NewEncoder(w).Encode(map[string]string{"error": "authorization_pending"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	t.Cleanup(idp.Close)
	srv := apitest.NewServer(t, &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeOIDC, IssuerURL: idp.URL, ClientID: testClientID}, nil
		},
	})
	return srv.URL
}

// TestSignInRefusesUnsafeDeviceAuthorization: a verification URI that is
// not an http or https URL with a host, or a user code that is not
// printable ASCII, is refused as an unsupported server, so no caller ever
// opens or prints it. The error does not quote the value.
func TestSignInRefusesUnsafeDeviceAuthorization(t *testing.T) {
	t.Parallel()
	const page = "https://idp.example.com/activate"
	for name, device := range map[string]map[string]any{
		"option":              {"verification_uri": "-a Calculator", "user_code": "ABCD"},
		"file":                {"verification_uri": "file:///Applications/Calculator.app", "user_code": "ABCD"},
		"file complete":       {"verification_uri": page, "verification_uri_complete": "file:///tmp/a.command", "user_code": "ABCD"},
		"unc":                 {"verification_uri": `\\attacker\share\a.exe`, "user_code": "ABCD"},
		"javascript":          {"verification_uri": "javascript:alert(1)", "user_code": "ABCD"},
		"relative":            {"verification_uri": "/activate", "user_code": "ABCD"},
		"no host":             {"verification_uri": "https:///activate", "user_code": "ABCD"},
		"user info":           {"verification_uri": "https://user:pw@idp.example.com/activate", "user_code": "ABCD"},
		"escape in uri":       {"verification_uri": page + "\x1b]8;;https://evil\x07", "user_code": "ABCD"},
		"space in uri":        {"verification_uri": page + " now", "user_code": "ABCD"},
		"non-ascii uri":       {"verification_uri": page + "\u009b31m", "user_code": "ABCD"},
		"escape in code":      {"verification_uri": page, "user_code": "AB\x1b[2JCD"},
		"newline in code":     {"verification_uri": page, "user_code": "AB\nCD"},
		"non-ascii code":      {"verification_uri": page, "user_code": "AB‮CD"},
		"space around code":   {"verification_uri": page, "user_code": " ABCD"},
		"empty code":          {"verification_uri": page, "user_code": ""},
		"long code":           {"verification_uri": page, "user_code": strings.Repeat("A", maxUserCodeLength+1)},
		"ftp complete":        {"verification_uri": page, "verification_uri_complete": "ftp://idp.example.com/x", "user_code": "ABCD"},
		"option complete":     {"verification_uri": page, "verification_uri_complete": "--help", "user_code": "ABCD"},
		"empty uri with code": {"verification_uri": "", "verification_uri_complete": page, "user_code": "ABCD"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			_, err := h.svc.StartSignIn(ctxT(t), deviceIdP(t, device))
			mustErr(t, err, ErrUnsupportedServer)
			for _, k := range []string{"verification_uri", "verification_uri_complete", "user_code"} {
				if v, _ := device[k].(string); len(v) > 3 && strings.Contains(err.Error(), v) {
					t.Errorf("the error quotes %s: %v", k, err)
				}
			}
			if h.svc.signIn != nil {
				t.Error("a refused sign-in is pending")
			}
		})
	}

	// Real providers' values pass: plain http for a provider in
	// development, a code with a space or a '-' inside, no complete URI.
	for name, device := range map[string]map[string]any{
		"http":         {"verification_uri": "http://localhost:8080/realms/nebi/device", "verification_uri_complete": "http://localhost:8080/realms/nebi/device?user_code=WDJB-MJHT", "user_code": "WDJB-MJHT"},
		"space inside": {"verification_uri": "https://microsoft.com/devicelogin", "user_code": "ABC DEF GHI"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			h := newHarness(t)
			signIn, err := h.svc.StartSignIn(ctxT(t), deviceIdP(t, device))
			if err != nil {
				t.Fatal(err)
			}
			if signIn.UserCode != device["user_code"] || signIn.VerificationURI != device["verification_uri"] {
				t.Errorf("sign-in %+v", signIn)
			}
			_ = h.svc.CancelSignIn(ctxT(t), signIn.ID)
		})
	}
}

// TestCancelSignInAfterApproval: a cancel that comes after the sign-in's
// connection was stored says so, with ErrSignInApproved, and keeps the
// connection and the outcome, also while the sign-in is still finishing.
func TestCancelSignInAfterApproval(t *testing.T) {
	t.Parallel()
	ts := newTestServer(t, apigen.AuthTypeOIDC)

	t.Run("finished", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		ctx := ctxT(t)
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		conn, err := h.svc.WaitSignIn(ctx, signIn.ID)
		if err != nil {
			t.Fatal(err)
		}
		mustErr(t, h.svc.CancelSignIn(ctx, signIn.ID), ErrSignInApproved)
		again, err := h.svc.WaitSignIn(ctx, signIn.ID)
		if err != nil || again.ID != conn.ID || h.row().ID != conn.ID {
			t.Fatalf("after the cancel: %s, %v", describe(again), err)
		}
	})

	// The connection is stored and the sign-in is still refreshing the
	// project list when the cancel comes.
	t.Run("finishing", func(t *testing.T) {
		t.Parallel()
		h := newHarness(t)
		ctx := ctxT(t)
		refreshing := make(chan struct{})
		release := make(chan struct{})
		h.svc.refreshProjects = func(context.Context) error {
			close(refreshing)
			<-release
			return nil
		}
		signIn, err := h.svc.StartSignIn(ctx, ts.URL())
		if err != nil {
			t.Fatal(err)
		}
		if err := ts.idp.ApproveDevice(signIn.UserCode, alice); err != nil {
			t.Fatal(err)
		}
		wait(t, refreshing, "the sign-in to store its connection")
		cancelErr := h.svc.CancelSignIn(ctx, signIn.ID)
		close(release)
		mustErr(t, cancelErr, ErrSignInApproved)
		conn, err := h.svc.WaitSignIn(ctx, signIn.ID)
		if err != nil || h.row().ID != conn.ID {
			t.Fatalf("after the cancel: %s, %v", describe(conn), err)
		}
	})
}
