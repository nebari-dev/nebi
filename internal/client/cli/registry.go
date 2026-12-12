package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/spf13/cobra"
	"golang.org/x/term"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

func newRegistryCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "registry",
		Short: "Manage the OCI registries this machine publishes to and imports from",
		Long: `Manage the OCI registries this machine publishes to and imports from.

Registries belong to this machine: the nebi app and the CLI share one list.
A registry is named by its name on the command line.

Passwords and tokens are kept in the OS keyring or, when NEBI_SECRETS_KEY is
set, in a file in the data directory encrypted with that key. They are never
shown, and never taken from a flag value: give one with --password-stdin, or
type it at the prompt that --username shows on a terminal. With no keyring and
no NEBI_SECRETS_KEY, a registry can be added, but not with a password.`,
	}

	cmd.AddCommand(newRegistryListCmd())
	cmd.AddCommand(newRegistryAddCmd())
	cmd.AddCommand(newRegistryUpdateCmd())
	cmd.AddCommand(newRegistryRemoveCmd())
	cmd.AddCommand(newRegistryCheckCmd())
	cmd.AddCommand(newRegistryBrowseCmd())

	return cmd
}

func newRegistryListCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List registries",
		Long: `List the registries of this machine with their host, namespace, username and
whether a password is stored. The password itself is never shown.

Usage:
  nebi registry list [--json]

Examples:
  nebi registry list           # List registries
  nebi registry list --json    # List registries in JSON format`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "registry list", func(ctx context.Context, s handle) error {
				return runRegistryList(ctx, s, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newRegistryAddCmd() *cobra.Command {
	var (
		req           registry.AddRegistryRequest
		passwordStdin bool
	)

	cmd := &cobra.Command{
		Use:   "add",
		Short: "Add a registry",
		Long: `Add an OCI registry to this machine.

--url is a host with an optional scheme and path, such as ghcr.io,
https://quay.io/nebari or http://localhost:5000. Only http:// means plain HTTP.
The path is the namespace repositories go under by default; --namespace
overrides it.

The password or token is read from stdin with --password-stdin. When
--username is given without it and the input is a terminal, it is asked for,
with no echo. It is never taken from a flag value.

Usage:
  nebi registry add --name <name> --url <url> [--namespace <namespace>] [--username <user>] [--password-stdin]

Examples:
  nebi registry add --name ghcr --url ghcr.io/myorg                         # Add a registry without credentials
  nebi registry add --name ghcr --url ghcr.io/myorg --username me           # Ask for the password
  echo "$TOKEN" | nebi registry add --name ghcr --url ghcr.io --username me --password-stdin`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) (err error) {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			req.Secret, _, err = readPassword(cmd.InOrStdin(), passwordStdin, req.Username != "",
				fmt.Sprintf("Password for %s: ", req.Username))
			if err != nil {
				return fmt.Errorf("registry add failed: %w", err)
			}

			return withHandle(cmd, "registry add", func(ctx context.Context, s handle) error {
				return runRegistryAdd(ctx, s, req)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "Name of the registry (required)")
	f.StringVar(&req.URL, "url", "", "Registry URL, such as ghcr.io/myorg or http://localhost:5000 (required)")
	f.StringVar(&req.Namespace, "namespace", "", "Namespace repositories go under by default; overrides the path in --url")
	f.StringVar(&req.Username, "username", "", "Username; on a terminal, the password is asked for unless --password-stdin is given")
	f.BoolVar(&passwordStdin, "password-stdin", false, "Read the password or token from stdin")
	_ = cmd.MarkFlagRequired("name")
	_ = cmd.MarkFlagRequired("url")

	return cmd
}

func newRegistryUpdateCmd() *cobra.Command {
	var (
		newName, namespace, username                 string
		passwordStdin, clearPassword, resetUnpublish bool
	)

	cmd := &cobra.Command{
		Use:   "update <name>",
		Short: "Change a registry's name, namespace, username or password",
		Long: `Change a registry's name, namespace, username or password. What is not given
is left as it is, so the password does not have to be given again. The host
cannot be changed: remove the registry and add it again.

The new password or token is read from stdin with --password-stdin. When
--username is given without it and the input is a terminal, it is asked for,
with no echo; an empty answer keeps the stored one. --clear-password deletes
the stored one.

Once a registry has refused to delete published content, 'nebi unpublish' is
refused there without asking it. After the registry's settings change,
--reset-unpublish lets the next unpublish ask it again.

Usage:
  nebi registry update <name> [--name <new-name>] [--namespace <namespace>] [--username <user>]
                              [--password-stdin] [--clear-password] [--reset-unpublish]

Examples:
  nebi registry update ghcr --name github                         # Rename a registry
  echo "$TOKEN" | nebi registry update ghcr --password-stdin      # Replace the password
  nebi registry update ghcr --username "" --clear-password        # Use the registry anonymously
  nebi registry update ghcr --reset-unpublish                     # Let unpublish ask the registry again`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			if !f.Changed("name") && !f.Changed("namespace") && !f.Changed("username") && !passwordStdin && !clearPassword && !resetUnpublish {
				return errors.New("nothing to update: give --name, --namespace, --username, --password-stdin, --clear-password or --reset-unpublish")
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			req := registry.UpdateRegistryRequest{ResetUnpublish: resetUnpublish}
			if f.Changed("name") {
				req.Name = &newName
			}

			if f.Changed("namespace") {
				req.Namespace = &namespace
			}

			if f.Changed("username") {
				req.Username = &username
			}

			if clearPassword {
				req.Secret = new(string)
			} else {
				secret, given, err := readPassword(cmd.InOrStdin(), passwordStdin, username != "",
					fmt.Sprintf("Password for %s (leave empty to keep the stored one): ", username))
				if err != nil {
					return fmt.Errorf("registry update failed: %w", err)
				}

				if given {
					req.Secret = &secret
				}
			}

			return withHandle(cmd, "registry update", func(ctx context.Context, s handle) error {
				return runRegistryUpdate(ctx, s, args[0], req)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&newName, "name", "", "New name of the registry")
	f.StringVar(&namespace, "namespace", "", "Namespace repositories go under by default; empty for none")
	f.StringVar(&username, "username", "", "Username, empty for anonymous access; on a terminal, the password is asked for unless --password-stdin or --clear-password is given")
	f.BoolVar(&passwordStdin, "password-stdin", false, "Read the new password or token from stdin")
	f.BoolVar(&clearPassword, "clear-password", false, "Delete the stored password or token")
	f.BoolVar(&resetUnpublish, "reset-unpublish", false, "Forget that the registry refused to unpublish, so the next unpublish asks it again")
	cmd.MarkFlagsMutuallyExclusive("password-stdin", "clear-password")

	return cmd
}

func newRegistryRemoveCmd() *cobra.Command {
	var force bool

	cmd := &cobra.Command{
		Use:     "remove <name>",
		Aliases: []string{"rm"},
		Short:   "Remove a registry",
		Long: `Remove a registry and its stored password from this machine. What was
published to the registry stays there.

Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi registry remove <name> [--force]

Examples:
  nebi registry remove ghcr            # Remove a registry, after confirmation
  nebi registry remove ghcr --force    # Remove a registry without confirmation`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if err := runRegistryRemove(cmd.Context(), cmd.InOrStdin(), args[0], force); err != nil {
				return fmt.Errorf("registry remove failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")

	return cmd
}

func newRegistryCheckCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "check <name>",
		Short: "Check that a registry answers and accepts the stored credentials",
		Long: `Check that a registry can be reached and accepts the stored username and
password. With no stored password, it only checks that the registry answers.
It does not check that the credentials may push to the namespace.

Usage:
  nebi registry check <name>

Examples:
  nebi registry check ghcr    # Check the registry called ghcr`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "registry check", func(ctx context.Context, s handle) error {
				return runRegistryCheck(ctx, s, args[0])
			})
		},
	}

	return cmd
}

func runRegistryList(ctx context.Context, s registries, outputJSON bool) error {
	list, err := s.ListRegistries(ctx)
	if err != nil {
		return err
	}

	// --json prints the client API's type, the body of GET /registries,
	// the same on both paths.
	if outputJSON {
		return writeJSON(list)
	}

	if len(list.Registries) == 0 {
		fmt.Fprintln(os.Stderr, "No registries. Run 'nebi registry add' to add one.")
	} else {
		w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tHOST\tNAMESPACE\tUSERNAME\tPASSWORD")

		for _, r := range list.Registries {
			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", r.Name, hostText(r), orDash(r.Namespace), orDash(r.Username), storedText(r.HasSecret))
		}

		if err := w.Flush(); err != nil {
			return fmt.Errorf("unable to write registry list: %w", err)
		}
	}

	if list.SecretStore == api.SecretStoreNone {
		fmt.Fprintf(os.Stderr, "Passwords cannot be saved: this machine has no OS keyring and %s is not set.\n", setup.EnvSecretsKey)
	}

	return nil
}

func runRegistryAdd(ctx context.Context, s registries, req registry.AddRegistryRequest) error {
	reg, err := s.AddRegistry(ctx, req)
	if err != nil {
		return withSecretStoreHint(err)
	}

	fmt.Fprintf(os.Stderr, "Added registry %q at %s\n", reg.Name, location(reg))

	return nil
}

func runRegistryUpdate(ctx context.Context, s registries, name string, req registry.UpdateRegistryRequest) error {
	id, err := s.RegistryID(ctx, name)
	if err != nil {
		return err
	}

	req.ID = id

	reg, err := s.UpdateRegistry(ctx, req)
	if err != nil {
		return withSecretStoreHint(err)
	}

	if reg.Name != name {
		fmt.Fprintf(os.Stderr, "Updated registry %q, now called %q\n", name, reg.Name)
	} else {
		fmt.Fprintf(os.Stderr, "Updated registry %q\n", name)
	}

	return nil
}

// errRegistryChangedWhileConfirming: the registry was removed, or another
// took its name, while the command waited for the confirmation.
var errRegistryChangedWhileConfirming = errors.New("the registry changed while waiting for confirmation; run the command again")

// runRegistryRemove removes the registry called name. Without force it
// first looks the registry up, releases what it holds, and asks on stdin
// for confirmation, so it does not hold the owner lock while a person reads
// the prompt. It then opens the handle again and removes the registry only
// if the name still names the one that was confirmed.
func runRegistryRemove(ctx context.Context, stdin io.Reader, name string, force bool) (err error) {
	var confirmed *api.Registry
	if !force {
		reg, err := lookUpRegistry(ctx, name)
		if err != nil {
			return err
		}

		if !stdinIsTerminal(stdin) {
			return fmt.Errorf("refusing to remove registry %q without confirmation, because the input is not a terminal; "+
				"add --force to remove it", name)
		}

		what := ""
		if reg.HasSecret {
			what = " and its stored password"
		}

		fmt.Fprintf(os.Stderr, "Remove registry %q at %s%s? [y/N] ", name, location(reg), what)

		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.TrimSpace(answer); a != "y" && a != "Y" {
			fmt.Fprintln(os.Stderr, "Aborted.")

			return nil
		}

		confirmed = &reg
	}

	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	reg, id, err := findRegistry(ctx, s, name)
	if err != nil {
		if confirmed != nil && errors.Is(err, registry.ErrNotFound) {
			return errRegistryChangedWhileConfirming
		}

		return err
	}

	if confirmed != nil && reg.ID != confirmed.ID {
		return errRegistryChangedWhileConfirming
	}

	if err := s.RemoveRegistry(ctx, id); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Removed registry %q\n", name)

	return nil
}

// lookUpRegistry finds the registry called name and releases what it
// opened to find it.
func lookUpRegistry(ctx context.Context, name string) (_ api.Registry, err error) {
	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return api.Registry{}, err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	reg, _, err := findRegistry(ctx, s, name)

	return reg, err
}

func runRegistryCheck(ctx context.Context, s registries, name string) error {
	reg, id, err := findRegistry(ctx, s, name)
	if err != nil {
		return err
	}

	if err := s.CheckRegistry(ctx, id); err != nil {
		if errors.Is(err, registry.ErrAuthFailed) {
			return fmt.Errorf("%w; change them with 'nebi registry update %s --username <user>'", err, name)
		}

		return err
	}

	if reg.HasSecret {
		fmt.Fprintf(os.Stderr, "Registry %q at %s answered and accepted the stored credentials\n", name, location(reg))
	} else {
		fmt.Fprintf(os.Stderr, "Registry %q at %s answered; it has no stored password, so no credentials were checked\n", name, location(reg))
	}

	return nil
}

// withSecretStoreHint says how to save a password on a machine with no
// secret store. The SDK's error already names NEBI_SECRETS_KEY.
func withSecretStoreHint(err error) error {
	if !errors.Is(err, secrets.ErrNoSecretStore) {
		return err
	}

	return fmt.Errorf("%w; to save passwords, set %s to a key of at least 32 characters, such as the output of "+
		"'openssl rand -base64 32', where nebi and the nebi app run, or give no password", err, setup.EnvSecretsKey)
}

// maxPasswordBytes bounds what --password-stdin and --token-stdin read: a
// password or token is far shorter, and a file piped in by mistake is not
// read whole.
const maxPasswordBytes = 64 << 10

// readSecretStdin reads a secret from stdin to its end, for the flag
// that asks for it, such as --password-stdin, and drops one trailing line
// break, as from echo. Nothing on stdin is an error. what names the
// secret in the errors, which never hold it.
//
// When stdin is a terminal, it asks on stderr and reads one line with no
// echo instead: reading to the end would wait for Ctrl-D and show what is
// typed or pasted, which would stay in the scrollback.
func readSecretStdin(stdin io.Reader, flag, what string) (string, error) {
	var data []byte
	if stdinIsTerminal(stdin) {
		fmt.Fprintf(os.Stderr, "Enter the %s (it is not shown): ", what)
		line, err := readPasswordNoEcho(stdin)
		fmt.Fprintln(os.Stderr)

		if err != nil {
			return "", fmt.Errorf("reading the %s from the terminal: %w", what, err)
		}

		data = []byte(line)
	} else {
		var err error
		if data, err = io.ReadAll(io.LimitReader(stdin, maxPasswordBytes+1)); err != nil {
			return "", fmt.Errorf("reading the %s from stdin: %w", what, err)
		}
	}

	if len(data) > maxPasswordBytes {
		return "", fmt.Errorf("%s: the input is over %d bytes", flag, maxPasswordBytes)
	}

	secret := strings.TrimSuffix(strings.TrimSuffix(string(data), "\n"), "\r")
	if secret == "" {
		return "", fmt.Errorf("%s: there is no %s on stdin", flag, what)
	}

	return secret, nil
}

// readPasswordNoEcho reads a line from the terminal r without echoing it.
// Tests replace it.
var readPasswordNoEcho = func(r io.Reader) (string, error) {
	f, ok := r.(*os.File)
	if !ok {
		return "", errors.New("the input is not a terminal")
	}

	b, err := term.ReadPassword(int(f.Fd()))

	return string(b), err
}

// readPassword returns the password for add and update, and whether one
// was given. No flag takes the password itself, so it stays out of the
// shell history and the process list:
//
//   - With fromStdin it reads stdin to its end and drops one trailing line
//     break, as from echo. Nothing on stdin is an error.
//   - Otherwise, when ask is set and stdin is a terminal, it asks on stderr
//     and reads the answer with no echo. An empty answer gives none.
//   - Otherwise there is none.
func readPassword(stdin io.Reader, fromStdin, ask bool, prompt string) (string, bool, error) {
	if fromStdin {
		password, err := readSecretStdin(stdin, "--password-stdin", "password")
		if err != nil {
			return "", false, err
		}

		return password, true, nil
	}

	if !ask || !stdinIsTerminal(stdin) {
		return "", false, nil
	}

	fmt.Fprint(os.Stderr, prompt)
	password, err := readPasswordNoEcho(stdin)
	fmt.Fprintln(os.Stderr)

	if err != nil {
		return "", false, fmt.Errorf("reading the password: %w", err)
	}

	return password, password != "", nil
}

// location is where a registry is, as the user typed it in --url: the
// host, with http:// for plain HTTP, and the namespace.
func location(r api.Registry) string {
	if r.Namespace == "" {
		return hostText(r)
	}

	return hostText(r) + "/" + r.Namespace
}

// hostText is the host, with http:// for a registry reached over plain
// HTTP.
func hostText(r api.Registry) string {
	if r.PlainHTTP {
		return "http://" + r.Host
	}

	return r.Host
}

func orDash(s string) string {
	if s == "" {
		return "-"
	}

	return s
}

func storedText(stored bool) string {
	if stored {
		return "stored"
	}

	return "-"
}
