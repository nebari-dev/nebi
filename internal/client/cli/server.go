package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/user"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// newServerCmd is the 'nebi server' group
// (https://github.com/nebari-dev/nebi/issues/734): the connection to a
// nebi server, with 'nebi server project' and 'nebi server link', each a
// subcommand group of its own (server_projects.go).
func newServerCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "server",
		Short: "Connect this machine to a nebi server",
		Long: `Connect this machine to a nebi server, see the connection, and disconnect; list
the server's projects ('nebi server project'), and a local project's links to
them ('nebi server link'). A server project is imported with
'nebi import --from-server'.

This machine is connected to at most one server at a time, and the nebi app and
the CLI share the connection. Connecting to another server replaces it.

Most servers need a sign-in: 'nebi server connect' shows a page and a code to
approve in a browser, and keeps a refresh token so the connection lasts. A job
with nobody at a browser passes an access token from the server's identity
provider on stdin with --token-stdin instead; nebi does not refresh that token
itself (see NEBI_SERVER_TOKEN_HELPER in 'nebi server connect --help').

A dummy server (auth.type dummy, for development and testing) has no identity
provider: 'nebi server connect --user <name>' connects to it as that user, and
the client makes an unsigned token for each request.

Tokens are kept in the OS keyring or, when NEBI_SECRETS_KEY is set, in a file in
the data directory encrypted with that key. They are never shown, and never
taken from a flag value. With no keyring and no NEBI_SECRETS_KEY, only a dummy
server can be connected, with --user.`,
	}

	cmd.AddCommand(newServerConnectCmd())
	cmd.AddCommand(newServerStatusCmd())
	cmd.AddCommand(newServerDisconnectCmd())
	cmd.AddCommand(newServerProjectCmd())
	cmd.AddCommand(newServerLinkCmd())

	return cmd
}

func newServerConnectCmd() *cobra.Command {
	var (
		tokenStdin bool
		user       string
		groups     []string
	)

	cmd := &cobra.Command{
		Use:   "connect <url>",
		Short: "Connect to a nebi server",
		Long: `Connect this machine to the nebi server at <url>.

<url> is the server's address, such as nebi.example.com or
https://nebi.example.com/base; with no scheme it is https://. A URL with a user
name, a password, a query or a fragment is refused: pass a token on stdin.

The command asks the server how it authenticates first. For a server with an
identity provider, it starts a sign-in: it prints a page and a code, opens the
page in a browser when it can, and waits until the sign-in is approved there.
Ctrl-C cancels the sign-in.

A dummy server (auth.type dummy) is for development and testing: it believes
any token that names a user. The command connects to it as --user, or as the
OS user name when --user is not given, in each group named by --group, which
can be repeated. A group the server lists in auth.oidc_admin_groups makes the
user an admin. The client makes an unsigned token for each request, so nothing
is kept in the OS keyring or the file of NEBI_SECRETS_KEY. --user and --group
are an error on any other server.

With --token-stdin it reads an access token from the server's identity provider
on stdin and connects with it, without a browser; on a dummy server any JWT
with a user claim works. nebi cannot refresh that token: once it expires,
connect again with a new one. A host that signs the user in itself (JupyterHub,
for one) sets NEBI_SERVER_TOKEN_HELPER to a program that prints a new access
token for the same user; nebi then runs it when the token is about to expire or
the server refuses it, and the connection lasts.

A connection to another server is replaced only when the new one succeeds.
Local projects are not touched.

Usage:
  nebi server connect <url> [--token-stdin | --user <name> [--group <name>]...]

Examples:
  nebi server connect nebi.example.com                             # Sign in through a browser
  echo "$ACCESS_TOKEN" | nebi server connect nebi.example.com --token-stdin
  nebi server connect http://localhost:8460                        # A local dummy server, as the OS user
  nebi server connect http://localhost:8460 --user alice --group admin  # As alice, an admin`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			var token string
			if tokenStdin {
				var err error
				if token, err = readSecretStdin(cmd.InOrStdin(), "--token-stdin", "token"); err != nil {
					return fmt.Errorf("server connect failed: %w", err)
				}
			}

			err := withHandle(cmd, "server connect", func(ctx context.Context, s handle) error {
				return runServerConnect(ctx, s, args[0], connectCredentials{token: token, user: user, groups: groups})
			})

			// Ctrl-C outside the wait for a sign-in, which reports its own
			// outcome: while waiting for the app, probing, starting the
			// sign-in or connecting. The error would be the context's,
			// worded by whichever path ran.
			var exitErr *ExitError
			if err != nil && cmd.Context().Err() != nil && !errors.As(err, &exitErr) {
				return &ExitError{Code: exitInterrupted, Err: errConnectInterrupted}
			}

			return err
		},
	}

	cmd.Flags().BoolVar(&tokenStdin, "token-stdin", false, "Read an access token from stdin and connect with it, without a sign-in")
	cmd.Flags().StringVar(&user, "user", "", "The user to connect to a dummy server as (default: the OS user name)")
	cmd.Flags().StringArrayVar(&groups, "group", nil, "A group the user is in on a dummy server; can be repeated")
	cmd.MarkFlagsMutuallyExclusive("token-stdin", "user")
	cmd.MarkFlagsMutuallyExclusive("token-stdin", "group")

	return cmd
}

func newServerStatusCmd() *cobra.Command {
	var verify, outputJSON bool

	cmd := &cobra.Command{
		Use:   "status",
		Short: "Show the server connection",
		Long: `Show the server this machine is connected to: its URL, how the client
authenticates, who it is signed in as, whether the credentials have expired,
since when the server could not be reached, and when the server project list
was last read.

It shows what is stored and does not contact the server: connected means a URL
and credentials are stored, not that the server answers. --verify asks the
server who the client is, with the stored credentials, and updates the
connection.

With no connection it says so and succeeds.

Usage:
  nebi server status [--verify] [--json]

Examples:
  nebi server status             # Show the stored connection
  nebi server status --verify    # Check it with the server
  nebi server status --json      # The connection in JSON format`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "server status", func(ctx context.Context, s handle) error {
				return runServerStatus(ctx, s, verify, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&verify, "verify", false, "Check the connection with the server")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newServerDisconnectCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:   "disconnect",
		Short: "Disconnect from the server",
		Long: `Disconnect this machine from its server: remove the connection, its tokens and
this machine's copy of the server project list. The server is not contacted.

Local projects and their versions stay on this machine. Connecting to the same
server again picks them up.

Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi server disconnect [--force]

Examples:
  nebi server disconnect            # Disconnect, after confirmation
  nebi server disconnect --force    # Disconnect without confirmation`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if err := runServerDisconnect(cmd.Context(), cmd.InOrStdin(), force); err != nil {
				return fmt.Errorf("server disconnect failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")

	return cmd
}

// signInPollWait is how long one wait for a sign-in lasts before the
// command asks again. On the routed path it is the wait of
// GET /server/sign-ins/{id}, which the owner caps at api.MaxSignInWait.
const signInPollWait = api.MaxSignInWait * time.Second

// errConnectInterrupted: Ctrl-C stopped 'nebi server connect' before a
// sign-in's code was shown. A connect with a token, or to a dummy server,
// may have been stored as the interrupt came, so it names the command that
// tells.
var errConnectInterrupted = errors.New("server connect interrupted; run 'nebi server status' to see the connection")

// errSignInCancelled: Ctrl-C cancelled the sign-in.
var errSignInCancelled = errors.New("the sign-in was cancelled")

// exitInterrupted is the exit code after Ctrl-C: 128 + SIGINT, as a shell
// reports it, like ExitDetached.
const exitInterrupted = 130

// connectCredentials are the credentials 'nebi server connect' was given:
// a token from stdin, or the user and groups for a dummy server.
type connectCredentials struct {
	token  string
	user   string
	groups []string
}

// errNoOSUser: a connect to a dummy server without --user, on a machine
// whose user name cannot be found.
var errNoOSUser = errors.New("the OS user name cannot be found; pass --user <name>")

// osUserName is the name of the user running the command, without the
// domain Windows puts before it. Tests replace it.
var osUserName = func() (string, error) {
	u, err := user.Current()
	if err != nil || strings.TrimSpace(u.Username) == "" {
		return "", errNoOSUser
	}

	name := u.Username
	if i := strings.LastIndex(name, `\`); i >= 0 {
		name = name[i+1:]
	}

	return name, nil
}

// runServerConnect connects to the server at rawURL: with the token when
// one was given, and otherwise as the server's probe says, as a user of a
// dummy server or by a sign-in.
func runServerConnect(ctx context.Context, s serverConnection, rawURL string, cred connectCredentials) error {
	before, err := s.GetServer(ctx)
	if err != nil {
		return err
	}

	info, err := s.ProbeServer(ctx, rawURL)
	if err != nil {
		return err
	}

	asUser := cred.user != "" || len(cred.groups) > 0
	if asUser && info.Auth != api.ServerAuthDummy {
		return fmt.Errorf("%w: %s signs in with an identity provider, and --user and --group are only for a dummy server; "+
			"run 'nebi server connect %s' without them", sdkserver.ErrAuthNotSupported, info.URL, info.URL)
	}

	var conn api.ServerConnection

	switch {
	case cred.token != "":
		conn, err = s.ConnectServer(ctx, api.ConnectServerRequest{URL: info.URL, Token: cred.token})
	case info.Auth == api.ServerAuthDummy:
		name := cred.user
		if name == "" {
			if name, err = osUserName(); err != nil {
				return err
			}
		}

		conn, err = s.ConnectServer(ctx, api.ConnectServerRequest{URL: info.URL, Username: name, Groups: cred.groups})
	default:
		conn, err = signIn(ctx, s, info)
	}

	if err != nil {
		return connectHint(err, info.URL, cred.token != "")
	}

	if old := before.Connection; old != nil && old.URL != conn.URL {
		fmt.Fprintln(os.Stderr, replacedText(*old, before.LinkedProjects))
	}

	switch conn.Auth {
	case api.ServerAuthDummy:
		fmt.Fprintf(os.Stderr, "Connected to %s, signed in as %s\n", conn.URL, terminalSafe(conn.SignedInAs))
	case api.ServerAuthToken:
		fmt.Fprintf(os.Stderr, "Connected to %s with the access token, signed in as %s\n", conn.URL, terminalSafe(conn.SignedInAs))
		if tokenHelperSet() {
			fmt.Fprintf(os.Stderr, "The token is renewed by %s when it is about to expire.\n", setup.EnvServerTokenHelper)
		} else {
			fmt.Fprintln(os.Stderr, "The token is not refreshed: once it expires, connect again with a new one.")
		}
	default:
		fmt.Fprintf(os.Stderr, "Connected to %s, signed in as %s\n", conn.URL, terminalSafe(conn.SignedInAs))
	}

	return nil
}

// replacedText says which connection a connect replaced, and how many
// local projects are linked to a project on its server: they stop syncing
// until this machine connects to it again, and nothing is lost.
func replacedText(old api.ServerConnection, linked int) string {
	who := ""
	if old.SignedInAs != "" {
		who = ", signed in as " + terminalSafe(old.SignedInAs)
	}

	projects := "No local project is linked to a project on it."
	switch {
	case linked == 1:
		projects = "1 local project is linked to a project on it and stops syncing until this machine connects to it again."
	case linked > 1:
		projects = fmt.Sprintf("%d local projects are linked to projects on it and stop syncing until this machine connects to it again.", linked)
	}

	return fmt.Sprintf("Replaced the connection to %s%s. %s", old.URL, who, projects)
}

// signIn starts a sign-in to the server info names, shows the user where to
// approve it, and waits until it is approved. Ctrl-C cancels it: the
// result is then an *ExitError with exitInterrupted, unless the sign-in was
// approved first, which connected.
func signIn(ctx context.Context, s serverConnection, info api.ServerInfo) (api.ServerConnection, error) {
	started, err := s.StartSignIn(ctx, info.URL)
	if err != nil {
		return api.ServerConnection{}, err
	}

	id, err := uuid.Parse(started.ID)
	if err != nil {
		return api.ServerConnection{}, fmt.Errorf("sign-in id %q: %w", started.ID, err)
	}

	page := started.VerificationURIComplete
	if page == "" {
		page = started.VerificationURI
	}

	// The SDK refuses a page or a code that is unsafe to print or open, in
	// this process and in the app. Both come from the identity provider,
	// so they are checked again before they are printed.
	if code := started.UserCode; checkPage(page) != nil || !printableASCII(code, true) || strings.TrimSpace(code) != code {
		cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ownerProbeTimeout)
		defer cancel()

		_ = s.CancelSignIn(cancelCtx, id)

		return api.ServerConnection{}, fmt.Errorf("%w: the identity provider sent a page or a code that is not safe to show", sdkserver.ErrUnsupportedServer)
	}

	fmt.Fprintf(os.Stderr, "To sign in to %s, open this page in a browser:\n\n  %s\n\nand check that it shows the code %s\n\n", info.URL, page, started.UserCode)
	// The page is printed either way: a browser that does not open, or
	// opens on another screen, is no error.
	_ = openBrowser(page)
	fmt.Fprintln(os.Stderr, "Waiting for the sign-in to be approved (Ctrl-C cancels it)...")

	for {
		st, err := s.WaitSignIn(ctx, id, signInPollWait)

		// An approval is the outcome, also when Ctrl-C came meanwhile: the
		// connection is stored.
		if err == nil && st.Status == api.SignInApproved && st.Connection != nil {
			if ctx.Err() != nil {
				fmt.Fprintln(os.Stderr, approvedBeforeCancelText)
			}

			return *st.Connection, nil
		}

		if ctx.Err() != nil {
			return cancelSignIn(ctx, s, id)
		}

		if errors.Is(err, errAppStopped) {
			return api.ServerConnection{}, fmt.Errorf("%w, so the sign-in was not completed; run 'nebi server connect %s' again", err, info.URL)
		}

		if err != nil {
			return api.ServerConnection{}, err
		}
	}
}

// approvedBeforeCancelText says why a sign-in interrupted by Ctrl-C
// connected all the same.
const approvedBeforeCancelText = "\nThe sign-in was approved before Ctrl-C could cancel it."

// cancelSignIn cancels the sign-in id after Ctrl-C and reports what
// happened: cancelled, an *ExitError with exitInterrupted, unless the
// sign-in was approved first. Then its connection is stored, and kept, and
// it returns that connection.
func cancelSignIn(ctx context.Context, s serverConnection, id uuid.UUID) (api.ServerConnection, error) {
	// The context is over: cancel with one of its own.
	cancelCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), ownerProbeTimeout)
	defer cancel()

	err := s.CancelSignIn(cancelCtx, id)
	switch {
	case errors.Is(err, sdkserver.ErrSignInApproved):
		st, getErr := s.GetServer(cancelCtx)
		if getErr != nil || st.Connection == nil {
			return api.ServerConnection{}, fmt.Errorf("%w; run 'nebi server status' to see it", errors.Join(err, getErr))
		}

		fmt.Fprintln(os.Stderr, approvedBeforeCancelText)

		return *st.Connection, nil
	case err != nil && !errors.Is(err, sdkserver.ErrSignInNotFound):
		return api.ServerConnection{}, &ExitError{Code: exitInterrupted, Err: errors.Join(errSignInCancelled, err)}
	}

	fmt.Fprintln(os.Stderr, "\nCancelled the sign-in.")

	return api.ServerConnection{}, &ExitError{Code: exitInterrupted, Err: errSignInCancelled}
}

// connectHint adds what to do to the connect errors a user can act on.
// The SDK's message names the server's host, never the typed URL.
func connectHint(err error, url string, withToken bool) error {
	switch {
	case errors.Is(err, secrets.ErrNoSecretStore):
		return fmt.Errorf("%w; to keep server tokens, set %s to a key of at least 32 characters, such as the output of "+
			"'openssl rand -base64 32', where nebi and the nebi app run", err, setup.EnvSecretsKey)
	case errors.Is(err, sdkserver.ErrAuthFailed) && withToken:
		return fmt.Errorf("%w; pass an access token from the server's identity provider that has not expired, "+
			"or run 'nebi server connect %s' without --token-stdin to sign in", err, url)
	}

	return err
}

// expiredHint says how to sign in again after ErrAuthExpired.
func expiredHint(err error, url string) error {
	if !errors.Is(err, sdkserver.ErrAuthExpired) {
		return err
	}

	return fmt.Errorf("%w; run 'nebi server connect %s'", err, url)
}

func runServerStatus(ctx context.Context, s serverConnection, verify, outputJSON bool) error {
	st, err := s.GetServer(ctx)
	if err != nil {
		return err
	}

	var verifyErr error
	if verify && st.Connection != nil {
		url := st.Connection.URL
		if _, verifyErr = s.VerifyServer(ctx); verifyErr != nil {
			verifyErr = expiredHint(verifyErr, url)
		}

		// A verify that failed still updates the connection: the
		// credentials expired, or the server could not be reached.
		if st, err = s.GetServer(ctx); err != nil {
			return errors.Join(verifyErr, err)
		}
	}

	// --json prints the client API's type, the body of GET /server, the
	// same on both paths.
	if outputJSON {
		if err := writeJSON(st); err != nil {
			return err
		}
	} else if err := printServerStatus(os.Stdout, st); err != nil {
		return err
	}

	if verify && st.Connection != nil && verifyErr == nil {
		fmt.Fprintf(os.Stderr, "Verified the connection with %s\n", st.Connection.URL)
	}

	return verifyErr
}

// printServerStatus writes the connection in st, or that there is none.
func printServerStatus(out io.Writer, st api.ServerStatus) error {
	c := st.Connection
	if c == nil {
		fmt.Fprintln(os.Stderr, "Not connected to a server. Run 'nebi server connect <url>' to connect.")
		if st.SecretStore == api.SecretStoreNone {
			fmt.Fprintf(os.Stderr, "Only a dummy server can be connected, with --user: this machine has no OS keyring and %s is not set.\n", setup.EnvSecretsKey)
		}

		return nil
	}

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Server:\t%s\n", c.URL)
	fmt.Fprintf(w, "Authentication:\t%s\n", authText(c.Auth))

	fmt.Fprintf(w, "Signed in as:\t%s\n", orDash(terminalSafe(c.SignedInAs)))
	fmt.Fprintf(w, "Credentials:\t%s\n", credentialsText(*c, timeNow()))

	reachable := "yes, as far as is known"
	if c.UnreachableSince != nil {
		reachable = "no, since " + timeText(c.UnreachableSince)
	}

	fmt.Fprintf(w, "Reachable:\t%s\n", reachable)

	synced := "never"
	if c.ProjectsSyncedAt != nil {
		synced = timeText(c.ProjectsSyncedAt)
	}

	fmt.Fprintf(w, "Project list read:\t%s\n", synced)
	fmt.Fprintf(w, "Linked projects:\t%d\n", st.LinkedProjects)
	fmt.Fprintf(w, "Connected:\t%s\n", timeText(&c.ConnectedAt))
	fmt.Fprintf(w, "Verified:\t%s\n", timeText(&c.VerifiedAt))
	if c.Auth != api.ServerAuthDummy {
		fmt.Fprintf(w, "Tokens kept in:\t%s\n", secretStoreText(st.SecretStore))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the server connection: %w", err)
	}

	return nil
}

func authText(auth string) string {
	switch auth {
	case api.ServerAuthDummy:
		return "a username, on a dummy server"
	case api.ServerAuthToken:
		if tokenHelperSet() {
			return "access token, renewed by " + setup.EnvServerTokenHelper
		}
		return "access token, never refreshed"
	case api.ServerAuthSignIn:
		return "signed in through the server's identity provider"
	default:
		return auth
	}
}

// timeNow is the CLI's clock. Tests replace it.
var timeNow = time.Now

// credentialsText says whether the stored credentials work, as last seen
// and, for an access token that nothing refreshes, by its expiry at now: a
// token whose expiry has passed has expired, whether or not a call to the
// server has found that out yet. With a token helper
// (NEBI_SERVER_TOKEN_HELPER) the next call gets a new token, so the expiry
// of the stored one says nothing.
func credentialsText(c api.ServerConnection, now time.Time) string {
	switch {
	case c.AuthExpired:
		return "expired: run 'nebi server connect " + c.URL + "' to sign in again"
	case c.Auth == api.ServerAuthToken && tokenHelperSet():
		return "valid, renewed by " + setup.EnvServerTokenHelper
	case c.Auth == api.ServerAuthToken && c.TokenExpiry != nil && !now.Before(*c.TokenExpiry):
		return "expired at " + timeText(c.TokenExpiry) + ": run 'nebi server connect " + c.URL + " --token-stdin' with a new token"
	case c.Auth == api.ServerAuthToken && c.TokenExpiry != nil:
		return "valid until " + timeText(c.TokenExpiry)
	default:
		return "valid"
	}
}

// tokenHelperSet reports whether this process has a token helper. Tests
// replace it.
var tokenHelperSet = func() bool { return setup.ServerTokenSource() != nil }

func secretStoreText(kind string) string {
	switch kind {
	case api.SecretStoreKeyring:
		return "the OS keyring"
	case api.SecretStoreEncryptedFile:
		return "a file encrypted with " + setup.EnvSecretsKey
	default:
		return kind
	}
}

// errServerChangedWhileConfirming: the connection was replaced or removed
// while the command waited for the confirmation.
var errServerChangedWhileConfirming = errors.New("the server connection changed while waiting for confirmation; run the command again")

// runServerDisconnect disconnects. Without force it first looks the
// connection up, releases what it holds, and asks on stdin for
// confirmation, so it does not hold the owner lock while a person reads the
// prompt. It then opens the handle again and disconnects only if the
// connection is still the one that was confirmed.
func runServerDisconnect(ctx context.Context, stdin io.Reader, force bool) (err error) {
	var confirmed *api.ServerConnection
	if !force {
		st, err := lookUpServer(ctx)
		if err != nil {
			return err
		}

		if st.Connection == nil {
			return sdkserver.ErrNotConnected
		}

		if !stdinIsTerminal(stdin) {
			return fmt.Errorf("refusing to disconnect from %s without confirmation, because the input is not a terminal; "+
				"add --force to disconnect", st.Connection.URL)
		}

		who := ""
		if st.Connection.SignedInAs != "" {
			who = ", signed in as " + terminalSafe(st.Connection.SignedInAs)
		}

		fmt.Fprintf(os.Stderr, "Disconnect from %s%s? Local projects and their versions stay on this machine. [y/N] ", st.Connection.URL, who)

		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.TrimSpace(answer); a != "y" && a != "Y" {
			fmt.Fprintln(os.Stderr, "Aborted.")

			return nil
		}

		confirmed = st.Connection
	}

	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	st, err := s.GetServer(ctx)
	if err != nil {
		return err
	}

	if st.Connection == nil {
		if confirmed != nil {
			return errServerChangedWhileConfirming
		}

		return sdkserver.ErrNotConnected
	}

	if confirmed != nil && (st.Connection.URL != confirmed.URL || !st.Connection.ConnectedAt.Equal(confirmed.ConnectedAt)) {
		return errServerChangedWhileConfirming
	}

	if err := s.DisconnectServer(ctx); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Disconnected from %s. Local projects and their versions stay on this machine.\n", st.Connection.URL)

	return nil
}

// lookUpServer reads the connection and releases what it opened to read
// it.
func lookUpServer(ctx context.Context) (_ api.ServerStatus, err error) {
	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return api.ServerStatus{}, err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	return s.GetServer(ctx)
}
