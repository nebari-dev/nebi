package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// fakeConnection is a serverConnection whose sign-in actions a test
// scripts. The others are not called.
type fakeConnection struct {
	serverConnection

	start  func(ctx context.Context) (api.SignIn, error)
	wait   func(ctx context.Context) (api.SignInStatus, error)
	cancel func(ctx context.Context) error
	get    func(ctx context.Context) (api.ServerStatus, error)
}

func (f *fakeConnection) StartSignIn(ctx context.Context, _ string) (api.SignIn, error) {
	return f.start(ctx)
}

func (f *fakeConnection) WaitSignIn(ctx context.Context, _ uuid.UUID, _ time.Duration) (api.SignInStatus, error) {
	return f.wait(ctx)
}

func (f *fakeConnection) CancelSignIn(ctx context.Context, _ uuid.UUID) error { return f.cancel(ctx) }

func (f *fakeConnection) GetServer(ctx context.Context) (api.ServerStatus, error) { return f.get(ctx) }

// newFakeSignIn returns a fakeConnection whose sign-in starts, and whose
// wait returns ctx's error once ctx ends.
func newFakeSignIn() *fakeConnection {
	return &fakeConnection{
		start: func(context.Context) (api.SignIn, error) {
			return api.SignIn{ID: uuid.NewString(), UserCode: "ABCD-EFGH", VerificationURI: "https://idp.example.com/device"}, nil
		},
		wait: func(ctx context.Context) (api.SignInStatus, error) {
			<-ctx.Done()
			return api.SignInStatus{}, ctx.Err()
		},
	}
}

// TestSignInCtrlC: after Ctrl-C the command reports what the cancel
// found: a cancelled sign-in exits with exitInterrupted, and one that was
// approved first is the connection, with no error.
func TestSignInCtrlC(t *testing.T) {
	setupCLI(t)
	conn := api.ServerConnection{URL: "https://nebi.example.com", Auth: api.ServerAuthSignIn, SignedInAs: "alice@example.com"}
	info := api.ServerInfo{URL: conn.URL, Auth: api.ServerAuthSignIn}

	for _, tt := range []struct {
		name      string
		cancelErr error
		wantConn  bool
	}{
		{"pending", nil, false},
		{"gone", sdkserver.ErrSignInNotFound, false},
		{"approved", sdkserver.ErrSignInApproved, true},
		{"approved, routed", &APIError{Status: 409, Code: api.CodeSignInApproved, Message: "approved"}, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newFakeSignIn()
			f.cancel = func(ctx context.Context) error {
				if ctx.Err() != nil {
					t.Error("the cancel got an ended context")
				}
				return tt.cancelErr
			}
			f.get = func(context.Context) (api.ServerStatus, error) {
				return api.ServerStatus{Connection: &conn}, nil
			}
			ctx, cancel := context.WithCancel(t.Context())
			openBrowser = func(string) error { cancel(); return nil }

			got, err := signIn(ctx, f, info)

			var exitErr *ExitError
			switch {
			case tt.wantConn && (err != nil || got != conn):
				t.Fatalf("got %+v, %v; want the connection", got, err)
			case !tt.wantConn && (!errors.As(err, &exitErr) || exitErr.Code != exitInterrupted || !errors.Is(err, errSignInCancelled)):
				t.Fatalf("got %v, want an ExitError %d", err, exitInterrupted)
			}
		})
	}

	// An approval that the wait returned as Ctrl-C came is the outcome:
	// nothing is cancelled.
	f := newFakeSignIn()
	ctx, cancel := context.WithCancel(t.Context())
	openBrowser = func(string) error { cancel(); return nil }
	f.wait = func(context.Context) (api.SignInStatus, error) {
		return api.SignInStatus{Status: api.SignInApproved, Connection: &conn}, nil
	}
	f.cancel = func(context.Context) error {
		t.Error("an approved sign-in was cancelled")
		return nil
	}

	if got, err := signIn(ctx, f, info); err != nil || got != conn {
		t.Fatalf("got %+v, %v; want the connection", got, err)
	}
}

// TestServerSignInCtrlCAfterApproval: Ctrl-C that comes once the sign-in
// was approved and its connection stored, before the command saw the
// approval, reports the connection, which is stored, and succeeds, on
// both paths with the same output.
func TestServerSignInCtrlCAfterApproval(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	none := newStandIn(t, apigen.AuthTypeDummy)
	results := map[bool]commandResult{}

	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			dataDir := setupServerPath(t, path.routed)
			normalize := serverNormalizer(dataDir, map[string]string{si.URL(): "<oidc>", si.idp.URL: "<idp>", none.URL(): "<none>"})

			if _, _, err := runCLI(t, "server", "connect", none.URL()); err != nil {
				t.Fatal(err)
			}

			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			signInBrowser(t, func(code string) {
				before := si.signedIn.Load()
				if err := si.idp.ApproveDevice(code, alice); err != nil {
					t.Error(err)
				}

				// The client checks the token with auth/me, then stores
				// the connection.
				for deadline := time.Now().Add(timeout); si.signedIn.Load() == before && time.Now().Before(deadline); {
					time.Sleep(10 * time.Millisecond)
				}
				time.Sleep(500 * time.Millisecond)
				cancel()
			})

			stdout, stderr, _, err := runCLIFull(t, ctx, strings.NewReader(""), "server", "connect", si.URL())
			if err != nil {
				t.Fatalf("connect: %v\n%s", err, stderr)
			}

			for _, want := range []string{"approved before Ctrl-C could cancel it", "Replaced the connection to " + none.URL(),
				"Connected to " + si.URL() + ", signed in as alice@example.com"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("connect printed %q, want %q", stderr, want)
				}
			}

			if strings.Contains(stderr, "Cancelled") {
				t.Errorf("connect printed %q", stderr)
			}

			if st := serverStatus(t); st.Connection == nil || st.Connection.URL != si.URL() || st.Connection.SignedInAs != alice.Email {
				t.Fatalf("after the sign-in: %+v", st.Connection)
			}

			results[path.routed] = commandResult{stdout: normalize(stdout), stderr: normalize(stderr)}
		})
	}

	if results[false] != results[true] {
		t.Errorf("the paths differ:\nin process: %+v\nrouted:     %+v", results[false], results[true])
	}
}

// TestSignInRefusesUnsafePage: a page or a code from the identity
// provider that is not safe to print or open is neither printed nor
// opened, and the sign-in is cancelled, whichever path started it.
func TestSignInRefusesUnsafePage(t *testing.T) {
	setupCLI(t)
	info := api.ServerInfo{URL: "https://nebi.example.com", Auth: api.ServerAuthSignIn}

	for _, started := range []api.SignIn{
		{VerificationURI: "file:///Applications/Calculator.app", UserCode: "ABCD"},
		{VerificationURI: "https://idp.example.com/device", VerificationURIComplete: "-a Calculator", UserCode: "ABCD"},
		{VerificationURI: "https://idp.example.com/device", UserCode: "AB\x1b[2JCD"},
		{VerificationURI: "https://idp.example.com/device", UserCode: "ABCD "},
	} {
		f := newFakeSignIn()
		started.ID = uuid.NewString()
		f.start = func(context.Context) (api.SignIn, error) { return started, nil }
		cancelled := false
		f.cancel = func(context.Context) error { cancelled = true; return nil }
		openBrowser = func(page string) error {
			t.Errorf("opened %q", page)
			return nil
		}

		restore, printed := captureFile(t, &os.Stderr)
		_, err := signIn(t.Context(), f, info)
		restore()
		out := <-printed

		if !errors.Is(err, sdkserver.ErrUnsupportedServer) || !cancelled {
			t.Errorf("%+v: %v, cancelled %v; want ErrUnsupportedServer and a cancel", started, err, cancelled)
		}

		if out != "" {
			t.Errorf("%+v: printed %q", started, out)
		}
	}
}

// TestServerSignInAppStops: when the app that holds the sign-in stops
// while the command waits for it, as the app stops or by dying, the
// command says that the sign-in was not completed and to run it again,
// with no internal error and no network error.
func TestServerSignInAppStops(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)

	for _, kill := range []bool{false, true} {
		t.Run(map[bool]string{false: "stops", true: "dies"}[kill], func(t *testing.T) {
			setupCLI(t)
			stop := startOwnerHelper(t)

			signInBrowser(t, func(string) {
				// The command holds a wait once the page is open.
				go func() {
					time.Sleep(time.Second)
					stop(kill)
				}()
			})

			start := time.Now()
			_, _, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), "server", "connect", si.URL())

			want := "server connect failed: the nebi app stopped while the sign-in was pending, so the sign-in was not completed; " +
				"run 'nebi server connect " + si.URL() + "' again"
			if err == nil || err.Error() != want {
				t.Fatalf("connect: %v, want %q", err, want)
			}

			var exitErr *ExitError
			if errors.As(err, &exitErr) {
				t.Errorf("exit code %d, want 1", exitErr.Code)
			}

			if d := time.Since(start); d > 10*time.Second {
				t.Errorf("the command took %s to notice", d)
			}
		})
	}
}

// TestServerStatusTokenHelper: with a token helper, status does not call
// the stored access token expired once its expiry has passed: the next
// call gets a new one.
func TestServerStatusTokenHelper(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	setupServerPath(t, false)
	if _, stderr, err := runWithStdin(t, si.idp.Token(alice)+"\n", "server", "connect", si.URL(), "--token-stdin"); err != nil {
		t.Fatalf("connect: %v\n%s", err, stderr)
	}
	t.Setenv(setup.EnvServerTokenHelper, "/usr/local/bin/a-token-helper")

	orig := timeNow
	timeNow = func() time.Time { return time.Now().Add(time.Hour) }
	t.Cleanup(func() { timeNow = orig })

	stdout, _, err := runCLI(t, "server", "status")
	if err != nil {
		t.Fatal(err)
	}
	if want := "valid, renewed by " + setup.EnvServerTokenHelper; !strings.Contains(stdout, want) || strings.Contains(stdout, "expired") {
		t.Errorf("status printed %q, want %q", stdout, want)
	}
	// Nothing may say that the token is not refreshed when it is.
	if want := "access token, renewed by " + setup.EnvServerTokenHelper; !strings.Contains(stdout, want) || strings.Contains(stdout, "never refreshed") {
		t.Errorf("status printed %q, want %q", stdout, want)
	}

	timeNow = orig
	_, stderr, err := runWithStdin(t, si.idp.Token(alice)+"\n", "server", "connect", si.URL(), "--token-stdin")
	if err != nil {
		t.Fatalf("connect with a helper: %v\n%s", err, stderr)
	}
	if want := "renewed by " + setup.EnvServerTokenHelper; !strings.Contains(stderr, want) || strings.Contains(stderr, "not refreshed") {
		t.Errorf("connect printed %q, want %q", stderr, want)
	}
}

// TestServerStatusExpiredToken: status, without --verify and without a
// call to the server, says that an access token whose expiry has passed
// has expired, on both paths with the same output.
func TestServerStatusExpiredToken(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	results := map[bool]string{}

	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			dataDir := setupServerPath(t, path.routed)
			normalize := serverNormalizer(dataDir, map[string]string{si.URL(): "<oidc>"})

			if _, stderr, err := runWithStdin(t, si.idp.Token(alice)+"\n", "server", "connect", si.URL(), "--token-stdin"); err != nil {
				t.Fatalf("connect: %v\n%s", err, stderr)
			}

			stdout, _, err := runCLI(t, "server", "status")
			if err != nil || !strings.Contains(stdout, "valid until") {
				t.Fatalf("status before the expiry: %v\n%s", err, stdout)
			}

			orig := timeNow
			timeNow = func() time.Time { return time.Now().Add(time.Hour) }
			t.Cleanup(func() { timeNow = orig })

			before := si.requests.Load()
			stdout, _, err = runCLI(t, "server", "status")
			if err != nil {
				t.Fatal(err)
			}

			want := "expired at " + timeText(serverStatus(t).Connection.TokenExpiry) + ": run 'nebi server connect " + si.URL() + " --token-stdin' with a new token"
			if !strings.Contains(stdout, want) || strings.Contains(stdout, "valid") {
				t.Errorf("status after the expiry printed %q, want %q", stdout, want)
			}

			if si.requests.Load() != before {
				t.Error("status called the server")
			}

			results[path.routed] = normalize(stdout)
		})
	}

	if results[false] != results[true] {
		t.Errorf("the paths differ:\nin process: %s\nrouted:     %s", results[false], results[true])
	}
}

// TestSecretStdinOnATerminal: --token-stdin and --password-stdin with a
// terminal on stdin ask on stderr and read one line with no echo, rather
// than wait for the end of the input; a pipe is read as it is.
func TestSecretStdinOnATerminal(t *testing.T) {
	setupCLI(t)
	si := newStandIn(t, apigen.AuthTypeOIDC)
	token := si.idp.Token(alice)

	var answers []string
	orig := readPasswordNoEcho
	readPasswordNoEcho = func(io.Reader) (string, error) {
		answer := answers[0]
		answers = answers[1:]

		return answer, nil
	}
	t.Cleanup(func() { readPasswordNoEcho = orig })

	// A pipe: read to its end, with no prompt.
	_, stderr, err := runWithStdin(t, token+"\n", "server", "connect", si.URL(), "--token-stdin")
	if err != nil || strings.Contains(stderr, "Enter the") {
		t.Fatalf("connect with a pipe: %v, printed %q", err, stderr)
	}

	answerAsTerminal(t)

	answers = []string{token}
	_, stderr, err = runWithStdin(t, "", "server", "connect", si.URL(), "--token-stdin")
	if err != nil || !strings.Contains(stderr, "Enter the token (it is not shown): ") || strings.Contains(stderr, token) {
		t.Fatalf("connect on a terminal: %v, printed %q", err, stderr)
	}

	answers = []string{""}
	if _, _, err := runWithStdin(t, "", "server", "connect", si.URL(), "--token-stdin"); err == nil || !strings.Contains(err.Error(), "no token") {
		t.Fatalf("connect with an empty answer: %v", err)
	}

	answers = []string{"typed-s3cret"}
	_, stderr, err = runWithStdin(t, "", "registry", "add", "--name", "typed", "--url", "ghcr.io", "--username", "octocat", "--password-stdin")
	if err != nil || !strings.Contains(stderr, "Enter the password (it is not shown): ") || strings.Contains(stderr, "typed-s3cret") {
		t.Fatalf("registry add on a terminal: %v, printed %q", err, stderr)
	}

	if got := findListed(t, listRegistries(t), "typed"); storedSecret(t, got.ID) != "typed-s3cret" {
		t.Fatalf("registry %+v, want the typed password stored", got)
	}

	if len(answers) != 0 {
		t.Errorf("%d answers left", len(answers))
	}
}

// hangingServer is a nebi server that needs a sign-in, from an identity
// provider at its own address. A request to the path hang names is held
// until its client goes away; held receives a value as it is.
func hangingServer(t *testing.T, hang string) (url string, held <-chan struct{}) {
	t.Helper()

	ch := make(chan struct{}, 1)
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == hang {
			select {
			case ch <- struct{}{}:
			default:
			}
			<-r.Context().Done()

			return
		}

		if r.URL.Path == "/api/v1/auth/config" {
			w.Header().Set("Content-Type", "application/json")
			_, _ = fmt.Fprintf(w, `{"type":"oidc","issuer_url":%q,"client_id":"nebi","scopes":["openid"]}`, srv.URL)

			return
		}

		http.NotFound(w, r)
	}))
	t.Cleanup(srv.Close)

	return srv.URL, ch
}

// TestServerConnectCtrlCBeforeTheCode: Ctrl-C while connect probes the
// server or starts the sign-in exits with exitInterrupted and the same
// short message on both paths.
func TestServerConnectCtrlCBeforeTheCode(t *testing.T) {
	for _, hang := range []string{"/api/v1/auth/config", "/.well-known/openid-configuration"} {
		t.Run(hang, func(t *testing.T) {
			results := map[bool]commandResult{}

			for _, path := range serverPaths {
				t.Run(path.name, func(t *testing.T) {
					dataDir := setupServerPath(t, path.routed)
					url, held := hangingServer(t, hang)
					normalize := serverNormalizer(dataDir, map[string]string{url: "<server>"})

					ctx, cancel := context.WithCancel(t.Context())
					defer cancel()

					go func() {
						select {
						case <-held:
							cancel()
						case <-ctx.Done():
						}
					}()

					stdout, stderr, _, err := runCLIFull(t, ctx, strings.NewReader(""), "server", "connect", url)

					var exitErr *ExitError
					if !errors.As(err, &exitErr) || exitErr.Code != exitInterrupted || !errors.Is(err, errConnectInterrupted) {
						t.Fatalf("Ctrl-C: %v, want an ExitError %d", err, exitInterrupted)
					}

					results[path.routed] = commandResult{stdout: normalize(stdout), stderr: normalize(stderr), err: normalize(err.Error())}
				})
			}

			if results[false] != results[true] {
				t.Errorf("the paths differ:\nin process: %+v\nrouted:     %+v", results[false], results[true])
			}
		})
	}
}

// TestServerSignInExpired: a sign-in whose code expires before it is
// approved fails with ErrSignInExpired and exit code 1, on both paths with
// the same output, and stores nothing.
func TestServerSignInExpired(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	results := map[bool]commandResult{}

	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			dataDir := setupServerPath(t, path.routed)
			normalize := serverNormalizer(dataDir, map[string]string{si.URL(): "<oidc>", si.idp.URL: "<idp>"})

			signInBrowser(t, func(code string) {
				if err := si.idp.ExpireDevice(code); err != nil {
					t.Error(err)
				}
			})

			stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), "server", "connect", si.URL())
			if !errors.Is(err, sdkserver.ErrSignInExpired) {
				t.Fatalf("connect: %v, want ErrSignInExpired", err)
			}

			var exitErr *ExitError
			if errors.As(err, &exitErr) {
				t.Errorf("exit code %d, want 1", exitErr.Code)
			}

			if st := serverStatus(t); st.Connection != nil {
				t.Fatalf("an expired sign-in stored %+v", st.Connection)
			}

			results[path.routed] = commandResult{stdout: normalize(stdout), stderr: normalize(stderr), err: normalize(err.Error())}
		})
	}

	if results[false] != results[true] {
		t.Errorf("the paths differ:\nin process: %+v\nrouted:     %+v", results[false], results[true])
	}
}
