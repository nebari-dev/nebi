package cli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// The two ways each server command runs: in this process, which takes the
// owner lock, and through the client API of a second process that owns the
// data directory, which then holds the connection, its tokens and a
// pending sign-in.
var serverPaths = []struct {
	name   string
	routed bool
}{{"in process", false}, {"routed", true}}

// setupServerPath points the commands at a fresh data directory and, for
// the routed path, starts an owner helper for it with env. It returns the
// data directory.
func setupServerPath(t *testing.T, routed bool, env ...string) string {
	t.Helper()

	dataDir := setupCLI(t)
	if routed {
		startOwnerHelper(t, env...)
	}

	return dataDir
}

// serverNormalizer replaces what differs between two runs of the same
// commands: the stand-ins' addresses, the identity provider's user codes,
// and what normalizer replaces.
func serverNormalizer(dataDir string, replace map[string]string) func(string) string {
	base := normalizer(dataDir, os.Getenv(setup.EnvProjectsDir))
	codes := regexp.MustCompile(`CODE-\d+`)

	// The longest first, so an address is never replaced inside a longer
	// one, in the same order on every run.
	froms := slices.SortedFunc(maps.Keys(replace), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b))
	})

	return func(s string) string {
		for _, from := range froms {
			s = strings.ReplaceAll(s, from, replace[from])
		}

		return codes.ReplaceAllString(base(s), "<code>")
	}
}

// serverStatus returns what server status --json prints.
func serverStatus(t *testing.T) api.ServerStatus {
	t.Helper()

	stdout, printed, err := runCLI(t, "server", "status", "--json")
	if err != nil {
		t.Fatalf("server status --json: %v\n%s", err, printed)
	}

	var st api.ServerStatus
	if err := json.Unmarshal([]byte(stdout), &st); err != nil {
		t.Fatalf("server status --json wrote %q: %v", stdout, err)
	}

	return st
}

// TestServerCommandsRouted: while an app owns the database, every server
// command goes through its client API, in a second process, and prints the
// same output and returns the same errors as in this process. No output
// holds the token.
func TestServerCommandsRouted(t *testing.T) {
	none := newStandIn(t, apigen.AuthTypeDummy)
	oidcServer := newStandIn(t, apigen.AuthTypeOIDC)
	token := oidcServer.idp.Token(alice)
	down := closedURL(t)

	script := []scriptCommand{
		{"", []string{"server", "status"}},
		{"", []string{"server", "status", "--json"}},
		{"", []string{"server", "status", "--verify"}},
		{"", []string{"server", "disconnect", "--force"}},
		{"", []string{"server", "disconnect"}},
		{"", []string{"server", "connect", "ftp://example.com"}},
		{"", []string{"server", "connect", down}},
		{"", []string{"server", "connect", none.URL() + "/"}},
		{"", []string{"server", "status"}},
		{"", []string{"server", "status", "--json"}},
		{"", []string{"server", "status", "--verify"}},
		{token + "\n", []string{"server", "connect", oidcServer.URL(), "--token-stdin"}},
		{"", []string{"server", "connect", oidcServer.URL(), "--user", "alice"}},
		{"not-a-token\n", []string{"server", "connect", oidcServer.URL(), "--token-stdin"}},
		{"", []string{"server", "connect", oidcServer.URL(), "--token-stdin"}},
		{"", []string{"server", "status"}},
		{"", []string{"server", "status", "--json"}},
		{"", []string{"server", "disconnect"}},
		{"", []string{"server", "disconnect", "--force"}},
		{"", []string{"server", "status"}},
	}

	run := func(routed bool) []commandResult {
		dataDir := setupServerPath(t, routed)
		normalize := serverNormalizer(dataDir, map[string]string{
			none.URL(): "<none>", oidcServer.URL(): "<oidc>", down: "<down>",
			strings.TrimPrefix(down, "http://"): "<down-host>",
		})

		return runCommands(t, normalize, script)
	}

	inProcess := run(false)
	routed := run(true)

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d %v differs:\nin process: %+v\nrouted:     %+v", i, script[i].args, inProcess[i], routed[i])
		}
	}

	wantErr := map[int]string{
		3: "not connected", 4: "not connected", 5: "invalid server URL", 6: "could not be reached",
		12: "only for a dummy server", 13: "refused the token", 14: "no token on stdin", 17: "without confirmation",
	}
	for i, r := range routed {
		if want, ok := wantErr[i]; ok != (r.err != "") || !strings.Contains(r.err, want) {
			t.Errorf("command %d %v: error %q, want %q", i, script[i].args, r.err, want)
		}

		for _, out := range []string{r.stdout, r.stderr, r.err} {
			if strings.Contains(out, token) {
				t.Errorf("command %d %v printed the token: %q", i, script[i].args, out)
			}
		}
	}

	for i, want := range map[int]string{
		0:  "Not connected to a server",
		2:  "Not connected to a server",
		7:  "Connected to <none>, signed in as dev",
		11: "Replaced the connection to <none>, signed in as dev. No local project is linked to a project on it.\nConnected to <oidc> with the access token, signed in as alice@example.com",
		18: "Disconnected from <oidc>. Local projects and their versions stay on this machine.",
		19: "Not connected to a server",
	} {
		if !strings.Contains(routed[i].stderr, want) {
			t.Errorf("command %d %v printed %q, want %q", i, script[i].args, routed[i].stderr, want)
		}
	}

	if got := routed[1].stdout; got != "{\n  \"connection\": null,\n  \"secret_store\": \"keyring\",\n  \"linked_projects\": 0\n}\n" {
		t.Errorf("status --json without a connection printed %q", got)
	}

	for _, want := range []string{"Server:", "<none>", "a username, on a dummy server", "Signed in as:       dev", "Project list read:", "never"} {
		if !strings.Contains(routed[8].stdout, want) {
			t.Errorf("status printed %q, want %q", routed[8].stdout, want)
		}
	}

	if !strings.Contains(routed[10].stderr, "Verified the connection with <none>") {
		t.Errorf("status --verify printed %+v", routed[10])
	}

	// The failed connects left the token connection as it was.
	for _, want := range []string{"<oidc>", "access token, never refreshed", "alice@example.com", "valid until <time>"} {
		if !strings.Contains(routed[15].stdout, want) {
			t.Errorf("status printed %q, want %q", routed[15].stdout, want)
		}
	}

	// The output is normalized, so its times are not JSON times.
	for _, want := range []string{`"url": "<oidc>"`, `"auth": "token"`, `"signed_in_as": "alice@example.com"`, `"secret_store": "keyring"`} {
		if !strings.Contains(routed[16].stdout, want) {
			t.Errorf("status --json printed %q, want %q", routed[16].stdout, want)
		}
	}
}

// TestServerReadsMakeNoNetworkCall: status without --verify, status --json
// and disconnect never contact the server, on either path; status --verify
// does.
func TestServerReadsMakeNoNetworkCall(t *testing.T) {
	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			setupServerPath(t, path.routed)
			si := newStandIn(t, apigen.AuthTypeOIDC)

			if _, stderr, err := runWithStdin(t, si.idp.Token(alice)+"\n", "server", "connect", si.URL(), "--token-stdin"); err != nil {
				t.Fatalf("connect: %v\n%s", err, stderr)
			}

			before := si.requests.Load()
			for _, args := range [][]string{{"server", "status"}, {"server", "status", "--json"}, {"server", "disconnect", "--force"}, {"server", "status"}} {
				if _, printed, err := runCLI(t, args...); err != nil {
					t.Fatalf("%v: %v\n%s", args, err, printed)
				}
			}

			if n := si.requests.Load() - before; n != 0 {
				t.Fatalf("the reads made %d calls to the server", n)
			}

			if _, stderr, err := runWithStdin(t, si.idp.Token(alice)+"\n", "server", "connect", si.URL(), "--token-stdin"); err != nil {
				t.Fatalf("connect: %v\n%s", err, stderr)
			}

			before = si.requests.Load()
			if _, printed, err := runCLI(t, "server", "status", "--verify"); err != nil {
				t.Fatalf("status --verify: %v\n%s", err, printed)
			}

			if si.requests.Load() == before {
				t.Fatal("status --verify did not call the server")
			}
		})
	}
}

// signInBrowser stands in for the browser of a sign-in: when the command
// opens the page, it does what the user would, through act with the
// page's user code. It returns the pages that were opened.
func signInBrowser(t *testing.T, act func(userCode string)) *[]string {
	t.Helper()

	var (
		mu     sync.Mutex
		opened []string
	)

	openBrowser = func(page string) error {
		u, err := url.Parse(page)
		if err != nil {
			t.Errorf("the opened page %q: %v", page, err)

			return err
		}

		mu.Lock()
		opened = append(opened, page)
		mu.Unlock()

		act(u.Query().Get("user_code"))

		return nil
	}

	return &opened
}

// TestServerSignIn: 'nebi server connect' signs in to a server that needs
// authentication, on both paths with the same output and exit code. On
// the routed path the app holds the sign-in that the command started and
// waits for. A refused sign-in fails, and Ctrl-C cancels a pending one, in
// the app too.
func TestServerSignIn(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	none := newStandIn(t, apigen.AuthTypeDummy)
	results := map[bool][]commandResult{}

	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			dataDir := setupServerPath(t, path.routed)
			normalize := serverNormalizer(dataDir, map[string]string{si.URL(): "<oidc>", si.idp.URL: "<idp>", none.URL(): "<none>"})
			var out []commandResult
			record := func(stdout, stderr string, err error) {
				r := commandResult{stdout: normalize(stdout), stderr: normalize(stderr)}
				if err != nil {
					r.err = normalize(err.Error())
				}

				out = append(out, r)
			}

			if _, _, err := runCLI(t, "server", "connect", none.URL()); err != nil {
				t.Fatal(err)
			}

			// Approved in the browser.
			opened := signInBrowser(t, func(code string) {
				if err := si.idp.ApproveDevice(code, alice); err != nil {
					t.Error(err)
				}
			})
			stdout, stderr, err := runWithStdin(t, "", "server", "connect", si.URL())
			record(stdout, stderr, err)

			if err != nil {
				t.Fatalf("connect: %v\n%s", err, stderr)
			}

			if len(*opened) != 1 || !strings.Contains((*opened)[0], "user_code=") || !strings.Contains(stderr, (*opened)[0]) {
				t.Errorf("opened %v, printed %q", *opened, stderr)
			}

			for _, want := range []string{"open this page in a browser", "shows the code CODE-", "Replaced the connection to " + none.URL(),
				"Connected to " + si.URL() + ", signed in as alice@example.com"} {
				if !strings.Contains(stderr, want) {
					t.Errorf("connect printed %q, want %q", stderr, want)
				}
			}

			if st := serverStatus(t); st.Connection == nil || st.Connection.Auth != api.ServerAuthSignIn || st.Connection.SignedInAs != alice.Email {
				t.Fatalf("after the sign-in: %+v", st.Connection)
			}

			// Refused in the browser.
			signInBrowser(t, func(code string) {
				if err := si.idp.DenyDevice(code); err != nil {
					t.Error(err)
				}
			})
			stdout, stderr, err = runWithStdin(t, "", "server", "connect", si.URL())
			record(stdout, stderr, err)

			if !errors.Is(err, sdkserver.ErrSignInDenied) {
				t.Fatalf("a refused sign-in: %v, want ErrSignInDenied", err)
			}

			var exitErr *ExitError
			if errors.As(err, &exitErr) {
				t.Errorf("a refused sign-in exits with %d, want 1", exitErr.Code)
			}

			// Ctrl-C while the sign-in is pending cancels it: approving
			// it afterwards connects nothing.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			var code string
			signInBrowser(t, func(c string) {
				code = c
				cancel()
			})
			stdout, stderr, _, err = runCLIFull(t, ctx, strings.NewReader(""), "server", "connect", si.URL())
			record(stdout, stderr, err)

			if !errors.As(err, &exitErr) || exitErr.Code != exitInterrupted || !errors.Is(err, errSignInCancelled) {
				t.Fatalf("Ctrl-C: %v, want an ExitError %d", err, exitInterrupted)
			}

			if !strings.Contains(stderr, "Cancelled the sign-in") {
				t.Errorf("Ctrl-C printed %q", stderr)
			}

			if err := si.idp.ApproveDevice(code, authtest.Identity{Subject: "sub-bob", Username: "bob", Email: "bob@example.com"}); err != nil {
				t.Fatal(err)
			}

			// The sign-in polls every second: two polls would have seen
			// the approval.
			time.Sleep(2500 * time.Millisecond)

			if st := serverStatus(t); st.Connection == nil || st.Connection.SignedInAs != alice.Email {
				t.Fatalf("after a cancelled sign-in: %+v, want alice's connection", st.Connection)
			}

			if path.routed {
				// The helper held the sign-ins: this process never took
				// the lock.
				if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
					t.Fatalf("the helper must still own %s: %v", dataDir, err)
				}
			}

			results[path.routed] = out
		})
	}

	in, routed := results[false], results[true]
	if len(in) != len(routed) {
		t.Fatalf("%d results in process, %d routed", len(in), len(routed))
	}

	for i := range in {
		if in[i] != routed[i] {
			t.Errorf("sign-in %d differs:\nin process: %+v\nrouted:     %+v", i, in[i], routed[i])
		}
	}
}

// TestServerCommandsRoutedErrorsAreTyped: the server connection errors
// from the client API match the SDK's errors, as on the in-process path,
// with the same message.
func TestServerCommandsRoutedErrorsAreTyped(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	none := newStandIn(t, apigen.AuthTypeDummy)
	token := si.idp.Token(alice)

	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			setupServerPath(t, path.routed)

			for _, tt := range []struct {
				stdin string
				args  []string
				want  error
			}{
				{"", []string{"server", "connect", "https://user:pw@example.com"}, sdkserver.ErrInvalidURL},
				{"", []string{"server", "connect", closedURL(t)}, sdkserver.ErrUnreachable},
				{"", []string{"server", "connect", si.URL(), "--user", "alice"}, sdkserver.ErrAuthNotSupported},
				{"", []string{"server", "connect", si.URL(), "--group", "admin"}, sdkserver.ErrAuthNotSupported},
				{token, []string{"server", "connect", none.URL(), "--token-stdin"}, sdkserver.ErrAuthFailed},
				{"x", []string{"server", "connect", si.URL(), "--token-stdin"}, sdkserver.ErrAuthFailed},
				{"", []string{"server", "disconnect", "--force"}, sdkserver.ErrNotConnected},
			} {
				if _, _, err := runWithStdin(t, tt.stdin, tt.args...); !errors.Is(err, tt.want) {
					t.Errorf("%v: error %v, want %v", tt.args, err, tt.want)
				}
			}

			if _, stderr, err := runWithStdin(t, token, "server", "connect", si.URL(), "--token-stdin"); err != nil {
				t.Fatalf("connect: %v\n%s", err, stderr)
			}

			// The server refuses the stored token: expired, and the status
			// says so.
			si.refuse.Store(true)
			stdout, _, err := runCLI(t, "server", "status", "--verify")
			si.refuse.Store(false)

			if !errors.Is(err, sdkserver.ErrAuthExpired) || !strings.Contains(err.Error(), "nebi server connect "+si.URL()) {
				t.Fatalf("status --verify: %v, want ErrAuthExpired naming the command to run", err)
			}

			if !strings.Contains(stdout, "expired: run 'nebi server connect "+si.URL()+"'") {
				t.Errorf("status --verify printed %q", stdout)
			}

			// An error answer of the server names it on both paths.
			si.fail.Store(true)
			_, _, err = runCLI(t, "server", "status", "--verify")
			si.fail.Store(false)

			var serverErr *sdkserver.ServerError
			if !errors.Is(err, sdkserver.ErrUnsupportedServer) || !errors.As(err, &serverErr) ||
				serverErr.Status != 500 || serverErr.Code != "internal_error" || serverErr.Host != si.host() {
				t.Fatalf("status --verify against a failing server: %v (%+v)", err, serverErr)
			}
		})
	}

	t.Run("no secret store", func(t *testing.T) {
		setupCLI(t)
		startOwnerHelper(t, ownerHelperNoKeyringEnv+"=1")

		_, _, err := runWithStdin(t, token, "server", "connect", si.URL(), "--token-stdin")
		if !errors.Is(err, secrets.ErrNoSecretStore) || !strings.Contains(err.Error(), setup.EnvSecretsKey) {
			t.Fatalf("connect with a token and no store: %v, want ErrNoSecretStore naming %s", err, setup.EnvSecretsKey)
		}

		_, _, err = runCLI(t, "server", "connect", si.URL())
		if !errors.Is(err, secrets.ErrNoSecretStore) {
			t.Fatalf("sign-in with no store: %v, want ErrNoSecretStore", err)
		}

		if st := serverStatus(t); st.Connection != nil || st.SecretStore != api.SecretStoreNone {
			t.Fatalf("status %+v, want no connection and no store", st)
		}

		if _, _, err := runCLI(t, "server", "connect", none.URL(), "--user", "alice"); err != nil {
			t.Fatalf("connect to a dummy server and no store: %v", err)
		}

		if st := serverStatus(t); st.Connection == nil || st.Connection.SignedInAs != "alice" || st.Connection.Auth != api.ServerAuthDummy {
			t.Fatalf("status %+v, want alice on the dummy server", st.Connection)
		}
	})
}

// TestServerDisconnectConfirms: without --force, disconnect asks on a
// terminal, and does nothing unless the answer is yes.
func TestServerDisconnectConfirms(t *testing.T) {
	setupCLI(t)
	none := newStandIn(t, apigen.AuthTypeDummy)

	orig := stdinIsTerminal
	stdinIsTerminal = func(io.Reader) bool { return true }
	t.Cleanup(func() { stdinIsTerminal = orig })

	if _, _, err := runCLI(t, "server", "connect", none.URL()); err != nil {
		t.Fatal(err)
	}

	_, stderr, err := runWithStdin(t, "n\n", "server", "disconnect")
	if err != nil || !strings.Contains(stderr, "Disconnect from "+none.URL()+", signed in as dev?") || !strings.Contains(stderr, "Aborted.") {
		t.Fatalf("disconnect answered no: %v\n%s", err, stderr)
	}

	if serverStatus(t).Connection == nil {
		t.Fatal("disconnect answered no disconnected")
	}

	if _, stderr, err := runWithStdin(t, "y\n", "server", "disconnect"); err != nil || !strings.Contains(stderr, "Disconnected from") {
		t.Fatalf("disconnect answered yes: %v\n%s", err, stderr)
	}

	if c := serverStatus(t).Connection; c != nil {
		t.Fatalf("after disconnect: %+v", c)
	}
}

// TestServerCommandsNoLeaks connects with a known token and passes a URL
// that carries user info, on both paths, and searches the command output,
// the errors and the app's log for the token and the typed URL.
func TestServerCommandsNoLeaks(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeOIDC)
	token := si.idp.Token(alice)
	const urlSecret = "url-secret-c41d"
	typedURL := "http://alice:" + urlSecret + "@" + si.host()
	typedQuery := si.URL() + "/?access_token=" + urlSecret

	for _, path := range serverPaths {
		t.Run(path.name, func(t *testing.T) {
			logFile := filepath.Join(t.TempDir(), "owner.log")
			setupServerPath(t, path.routed, ownerHelperLogEnv+"="+logFile)

			var texts []string
			run := func(stdin string, args ...string) {
				stdout, stderr, printed, err := runCLIFull(t, t.Context(), strings.NewReader(stdin), args...)
				texts = append(texts, stdout, stderr, printed)
				if err != nil {
					texts = append(texts, err.Error(), fmt.Sprintf("%+v %#v", err, err))
				}
			}

			run(token, "server", "connect", typedURL, "--token-stdin")
			run(token, "server", "connect", typedQuery, "--token-stdin")
			run("", "server", "connect", typedURL)
			run(token+"x", "server", "connect", si.URL(), "--token-stdin")
			run(token, "server", "connect", si.URL(), "--token-stdin")
			run("", "server", "status")
			run("", "server", "status", "--json")
			run("", "server", "status", "--verify")
			si.fail.Store(true)
			run("", "server", "status", "--verify")
			si.fail.Store(false)
			si.refuse.Store(true)
			run("", "server", "status", "--verify")
			si.refuse.Store(false)
			run("", "server", "disconnect", "--force")

			if path.routed {
				// The helper writes its log as it goes; the commands have
				// returned, so what they caused is in it.
				data, err := os.ReadFile(logFile)
				if err != nil {
					t.Fatal(err)
				}

				texts = append(texts, string(data))
			}

			for _, text := range texts {
				for name, secret := range map[string]string{"the token": token, "the URL's secret": urlSecret, "the typed URL": typedURL} {
					if strings.Contains(text, secret) {
						t.Errorf("%s leaks into %q", name, text)
					}
				}
			}
		})
	}
}

// TestCodeErrorsCoverServerCodes: every server connection code the client
// API returns matches its SDK error on the routed path.
func TestCodeErrorsCoverServerCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeNotConnected: sdkserver.ErrNotConnected, api.CodeInvalidServerURL: sdkserver.ErrInvalidURL,
		api.CodeServerUnreachable: sdkserver.ErrUnreachable, api.CodeUnsupportedServer: sdkserver.ErrUnsupportedServer,
		api.CodeServerAuthRequired: sdkserver.ErrAuthRequired, api.CodeServerAuthNotSupported: sdkserver.ErrAuthNotSupported,
		api.CodeServerAuthFailed: sdkserver.ErrAuthFailed, api.CodeServerAuthExpired: sdkserver.ErrAuthExpired,
		api.CodeSignInNotFound: sdkserver.ErrSignInNotFound, api.CodeSignInDenied: sdkserver.ErrSignInDenied,
		api.CodeSignInExpired: sdkserver.ErrSignInExpired, api.CodeSignInApproved: sdkserver.ErrSignInApproved,
		api.CodeSecretStoreNotConfigured: secrets.ErrNoSecretStore,
		api.CodeSecretKeyInvalid:         secrets.ErrSecretKey, api.CodeSecretStoreUnavailable: secrets.ErrSecretStore,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}

	err := error(&APIError{Code: api.CodeServerError, Details: map[string]any{"host": "nebi.example.com", "status": float64(500), "server_code": "internal_error"}})

	var serverErr *sdkserver.ServerError
	if !errors.As(err, &serverErr) || serverErr.Host != "nebi.example.com" || serverErr.Status != 500 || serverErr.Code != "internal_error" {
		t.Errorf("server_error as a ServerError: %+v", serverErr)
	}

	if errors.As(error(&APIError{Code: api.CodeNotFound}), &serverErr) {
		t.Error("not_found is a ServerError")
	}
}

func TestBrowserNeedsADisplay(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "10.0.0.1 22 10.0.0.2 22")

	if hasDisplay() {
		t.Error("a browser opens over SSH")
	}

	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("DISPLAY", "")
	t.Setenv("WAYLAND_DISPLAY", "")

	if runtime.GOOS != "darwin" && runtime.GOOS != "windows" && hasDisplay() {
		t.Error("a browser opens with no display")
	}
}
