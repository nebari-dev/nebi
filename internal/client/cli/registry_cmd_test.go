package cli

import (
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"github.com/zalando/go-keyring"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// testRegistry is an OCI registry that answers /v2/ with 200 to the
// credentials user and password, and with a Basic challenge to anything
// else. It returns its URL, http://127.0.0.1:port.
func testRegistry(t *testing.T, user, password string) string {
	t.Helper()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v2/" {
			http.NotFound(w, r)

			return
		}

		if u, p, ok := r.BasicAuth(); ok && u == user && p == password {
			w.WriteHeader(http.StatusOK)

			return
		}

		w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

// closedAddress returns a loopback address nothing listens on.
func closedAddress(t *testing.T) string {
	t.Helper()

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	addr := ln.Addr().String()
	_ = ln.Close()

	return addr
}

// runWithStdin runs the nebi command with stdin as its input.
func runWithStdin(t *testing.T, stdin string, args ...string) (stdout, stderr string, err error) {
	t.Helper()

	stdout, stderr, _, err = runCLIFull(t, t.Context(), strings.NewReader(stdin), args...)

	return stdout, stderr, err
}

// listRegistries returns what registry list --json prints.
func listRegistries(t *testing.T) api.RegistryList {
	t.Helper()

	stdout, printed, err := runCLI(t, "registry", "list", "--json")
	if err != nil {
		t.Fatalf("registry list --json: %v\n%s", err, printed)
	}

	var list api.RegistryList
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		t.Fatalf("registry list --json wrote %q: %v", stdout, err)
	}

	return list
}

func findListed(t *testing.T, list api.RegistryList, name string) api.Registry {
	t.Helper()

	for _, r := range list.Registries {
		if r.Name == name {
			return r
		}
	}

	t.Fatalf("registry %q is not in %+v", name, list)

	return api.Registry{}
}

// storedSecret returns the secret of the registry in the (mock) keyring.
func storedSecret(t *testing.T, id string) string {
	t.Helper()

	secret, err := keyring.Get("nebi", "client-registry/"+id)
	if errors.Is(err, keyring.ErrNotFound) {
		return ""
	}

	if err != nil {
		t.Fatal(err)
	}

	return secret
}

// TestRegistryCommandsInProcess runs every registry command with no other
// owner: each one takes the owner lock, calls the SDK in this process and
// releases the lock.
func TestRegistryCommandsInProcess(t *testing.T) {
	dataDir := setupCLI(t)
	const secret = "s3cret-token-41ad"
	url := testRegistry(t, "octocat", secret)

	run := func(stdin string, args ...string) (string, string) {
		t.Helper()

		stdout, stderr, err := runWithStdin(t, stdin, args...)
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, stderr)
		}

		for _, out := range []string{stdout, stderr} {
			if strings.Contains(out, secret) {
				t.Fatalf("%v printed the secret: %q", args, out)
			}
		}

		// The command released the lock.
		owner, err := jobs.TryAcquireOwner(dataDir)
		if err != nil {
			t.Fatalf("after %v: %v", args, err)
		}

		if err := owner.Release(); err != nil {
			t.Fatal(err)
		}

		return stdout, stderr
	}

	if _, stderr := run("", "registry", "list"); !strings.Contains(stderr, "No registries") {
		t.Errorf("list with no registries printed %q", stderr)
	}

	if _, stderr := run(secret+"\n", "registry", "add", "--name", "test", "--url", url+"/team", "--username", "octocat", "--password-stdin"); !strings.Contains(stderr, `Added registry "test"`) {
		t.Errorf("add printed %q", stderr)
	}

	run("", "registry", "add", "--name", "public", "--url", "quay.io")

	stdout, _ := run("", "registry", "list")
	host := strings.TrimPrefix(url, "http://")
	for _, want := range []string{"NAME", "PASSWORD", "public  quay.io", "test", url, "team", "octocat", "stored"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("list printed %q, want %q", stdout, want)
		}
	}

	list := listRegistries(t)
	test := findListed(t, list, "test")
	if list.SecretStore != api.SecretStoreKeyring || !test.HasSecret || test.Host != host || !test.PlainHTTP || test.Namespace != "team" || test.Username != "octocat" {
		t.Fatalf("list --json %+v", list)
	}

	if got := storedSecret(t, test.ID); got != secret {
		t.Fatalf("the keyring holds %q, want the secret given on stdin, with no line break", got)
	}

	if _, stderr := run("", "registry", "check", "test"); !strings.Contains(stderr, "accepted the stored credentials") {
		t.Errorf("check printed %q", stderr)
	}

	run("", "registry", "update", "test", "--name", "renamed", "--namespace", "")
	if got := findListed(t, listRegistries(t), "renamed"); got.ID != test.ID || !got.HasSecret || got.Namespace != "" {
		t.Fatalf("after update %+v, want the same registry with its secret and no namespace", got)
	}

	run("other-secret\n", "registry", "update", "renamed", "--password-stdin")
	if got := storedSecret(t, test.ID); got != "other-secret" {
		t.Fatalf("after update --password-stdin the keyring holds %q", got)
	}

	if _, _, err := runCLI(t, "registry", "check", "renamed"); !errors.Is(err, registry.ErrAuthFailed) {
		t.Errorf("check with the wrong password: %v, want ErrAuthFailed", err)
	}

	run("", "registry", "update", "renamed", "--clear-password")
	if got := findListed(t, listRegistries(t), "renamed"); got.HasSecret || storedSecret(t, test.ID) != "" {
		t.Fatalf("after --clear-password %+v, want no secret", got)
	}

	// A username with no password is not anonymous access.
	if _, _, err := runCLI(t, "registry", "check", "renamed"); !errors.Is(err, registry.ErrAuthFailed) {
		t.Errorf("check with a username and no password: %v, want ErrAuthFailed", err)
	}

	run("", "registry", "update", "renamed", "--username", "")
	if _, stderr := run("", "registry", "check", "renamed"); !strings.Contains(stderr, "no stored password") {
		t.Errorf("check with no password printed %q", stderr)
	}

	run("", "registry", "remove", "renamed", "--force")
	run("", "registry", "rm", "public", "-f")

	if list := listRegistries(t); len(list.Registries) != 0 {
		t.Fatalf("list after remove %+v", list)
	}
}

func TestRegistryCommandErrors(t *testing.T) {
	setupCLI(t)

	if _, _, err := runCLI(t, "registry", "add", "--name", "taken", "--url", "ghcr.io"); err != nil {
		t.Fatal(err)
	}

	down := "http://" + closedAddress(t)
	if _, _, err := runCLI(t, "registry", "add", "--name", "down", "--url", down); err != nil {
		t.Fatal(err)
	}

	for _, tt := range []struct {
		name string
		args []string
		want error
	}{
		{"add a taken name", []string{"registry", "add", "--name", "taken", "--url", "quay.io"}, registry.ErrNameTaken},
		{"add with no host", []string{"registry", "add", "--name", "x", "--url", ""}, registry.ErrInvalidRegistry},
		{"add a bad namespace", []string{"registry", "add", "--name", "x", "--url", "ghcr.io", "--namespace", "Not Valid"}, registry.ErrInvalidRegistry},
		{"rename to a taken name", []string{"registry", "update", "down", "--name", "taken"}, registry.ErrNameTaken},
		{"update a missing registry", []string{"registry", "update", "nosuch", "--name", "x"}, registry.ErrNotFound},
		{"remove a missing registry", []string{"registry", "remove", "nosuch", "--force"}, registry.ErrNotFound},
		{"remove a missing registry with confirmation", []string{"registry", "remove", "nosuch"}, registry.ErrNotFound},
		{"check a missing registry", []string{"registry", "check", "nosuch"}, registry.ErrNotFound},
		{"check an unreachable registry", []string{"registry", "check", "down"}, registry.ErrUnreachable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := runCLI(t, tt.args...)
			if !errors.Is(err, tt.want) {
				t.Fatalf("error %v, want %v", err, tt.want)
			}

			// The error names the command once, then the cause.
			if want := "registry " + tt.args[1] + " failed: "; !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error %q, want it to start with %q", err, want)
			}
		})
	}

	// Usage errors, found before the lock is taken.
	for name, args := range map[string][]string{
		"update with nothing to change": {"registry", "update", "taken"},
		"password-stdin and clear":      {"registry", "update", "taken", "--password-stdin", "--clear-password"},
		"add with no name":              {"registry", "add", "--url", "ghcr.io"},
		"add with no URL":               {"registry", "add", "--name", "x"},
		"a password flag":               {"registry", "add", "--name", "x", "--url", "ghcr.io", "--password", "p"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := runCLI(t, args...); err == nil {
				t.Fatalf("%v succeeded", args)
			}
		})
	}

	if _, _, err := runWithStdin(t, "", "registry", "add", "--name", "x", "--url", "ghcr.io", "--username", "u", "--password-stdin"); err == nil ||
		!strings.Contains(err.Error(), "no password on stdin") {
		t.Errorf("add --password-stdin with nothing on stdin: %v", err)
	}
}

// No flag of a registry command takes a password or token as its value:
// the ones that name a password are switches.
func TestRegistryFlagsTakeNoPassword(t *testing.T) {
	var walk func(cmd *cobra.Command)
	walk = func(cmd *cobra.Command) {
		cmd.Flags().VisitAll(func(f *pflag.Flag) {
			name := strings.ToLower(f.Name)
			if (strings.Contains(name, "password") || strings.Contains(name, "secret") || strings.Contains(name, "token")) && f.Value.Type() != "bool" {
				t.Errorf("%s --%s takes a %s value", cmd.CommandPath(), f.Name, f.Value.Type())
			}
		})

		for _, sub := range cmd.Commands() {
			walk(sub)
		}
	}

	walk(newRegistryCmd())
}

// With --username on a terminal and no --password-stdin, the password is
// asked for with no echo. On update an empty answer keeps the stored one.
// Without a terminal there is no prompt.
func TestRegistryPasswordPrompt(t *testing.T) {
	setupCLI(t)

	answers := []string{"typed-s3cret", ""}
	orig := readPasswordNoEcho
	readPasswordNoEcho = func(io.Reader) (string, error) {
		answer := answers[0]
		answers = answers[1:]

		return answer, nil
	}
	t.Cleanup(func() { readPasswordNoEcho = orig })

	// Not a terminal: no prompt, no password.
	_, stderr, err := runWithStdin(t, "", "registry", "add", "--name", "piped", "--url", "ghcr.io", "--username", "octocat")
	if err != nil || strings.Contains(stderr, "Password") {
		t.Fatalf("add without a terminal: %v, printed %q", err, stderr)
	}

	if got := findListed(t, listRegistries(t), "piped"); got.HasSecret {
		t.Fatalf("add without a terminal stored a secret: %+v", got)
	}

	answerAsTerminal(t)

	_, stderr, err = runWithStdin(t, "", "registry", "add", "--name", "typed", "--url", "ghcr.io", "--username", "octocat")
	if err != nil || !strings.Contains(stderr, "Password for octocat: ") || strings.Contains(stderr, "typed-s3cret") {
		t.Fatalf("add on a terminal: %v, printed %q", err, stderr)
	}

	typed := findListed(t, listRegistries(t), "typed")
	if !typed.HasSecret || storedSecret(t, typed.ID) != "typed-s3cret" {
		t.Fatalf("after the prompt %+v, want the typed secret stored", typed)
	}

	_, stderr, err = runWithStdin(t, "", "registry", "update", "typed", "--username", "someone")
	if err != nil || !strings.Contains(stderr, "leave empty to keep the stored one") {
		t.Fatalf("update on a terminal: %v, printed %q", err, stderr)
	}

	if got := findListed(t, listRegistries(t), "typed"); got.Username != "someone" || storedSecret(t, typed.ID) != "typed-s3cret" {
		t.Fatalf("after an empty answer %+v, want the stored secret kept", got)
	}

	if len(answers) != 0 {
		t.Errorf("%d prompts were not shown", len(answers))
	}
}

// With no OS keyring and no NEBI_SECRETS_KEY, a password is refused with
// a message that names the variable, and a registry without one is added.
func TestRegistryNoSecretStore(t *testing.T) {
	setupCLI(t)
	keyring.MockInitWithError(errors.New("no keyring in this test"))
	t.Cleanup(keyring.MockInit)

	_, _, err := runWithStdin(t, "tok\n", "registry", "add", "--name", "ghcr", "--url", "ghcr.io", "--username", "u", "--password-stdin")
	if !errors.Is(err, secrets.ErrNoSecretStore) || !strings.Contains(err.Error(), setup.EnvSecretsKey) {
		t.Fatalf("add with a password and no store: %v, want ErrNoSecretStore naming %s", err, setup.EnvSecretsKey)
	}

	if _, _, err := runCLI(t, "registry", "add", "--name", "ghcr", "--url", "ghcr.io"); err != nil {
		t.Fatalf("add without a password: %v", err)
	}

	if list := listRegistries(t); list.SecretStore != api.SecretStoreNone || len(list.Registries) != 1 {
		t.Fatalf("list --json %+v, want one registry and no store", list)
	}

	if _, stderr, err := runWithStdin(t, "", "registry", "list"); err != nil || !strings.Contains(stderr, "Passwords cannot be saved") {
		t.Fatalf("list: %v, printed %q, want a note that passwords cannot be saved", err, stderr)
	}
}

// A NEBI_SECRETS_KEY that cannot be used fails the commands that need a
// secret with a message that names it, and not the ones that do not.
func TestRegistryUnusableSecretsKey(t *testing.T) {
	setupCLI(t)
	t.Setenv(setup.EnvSecretsKey, "too-short")

	if list := listRegistries(t); list.SecretStore != api.SecretStoreEncryptedFile {
		t.Fatalf("list --json %+v, want the encrypted file", list)
	}

	_, _, err := runWithStdin(t, "tok\n", "registry", "add", "--name", "ghcr", "--url", "ghcr.io", "--username", "u", "--password-stdin")
	if !errors.Is(err, secrets.ErrSecretKey) || !strings.Contains(err.Error(), setup.EnvSecretsKey) || strings.Contains(err.Error(), "too-short") {
		t.Fatalf("add with a password: %v, want ErrSecretKey naming %s and not the key", err, setup.EnvSecretsKey)
	}

	// Project commands do not open the secret store.
	if _, _, err := runCLI(t, "project", "list"); err != nil {
		t.Fatalf("project list: %v", err)
	}
}

// Naming a registry does not read the secret store: unpublish --forget,
// which needs no secret, works with a NEBI_SECRETS_KEY that cannot be used.
func TestRegistryNameLookupNeedsNoSecret(t *testing.T) {
	setupCLI(t)
	good := ociRegistry(t, ociBehaviour{})

	for _, args := range [][]string{
		{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
		{"registry", "add", "--name", "good", "--url", good + "/team"},
		{"publish", "demo"},
	} {
		if _, _, err := runCLI(t, args...); err != nil {
			t.Fatalf("%v: %v", args, err)
		}
	}

	t.Setenv(setup.EnvSecretsKey, "too-short")

	if _, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "good", "--forget"); err != nil {
		t.Fatalf("unpublish --forget with an unusable key: %v", err)
	}

	if _, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "nosuch", "--forget"); !errors.Is(err, registry.ErrNotFound) || !strings.Contains(err.Error(), `registry "nosuch" not found`) {
		t.Fatalf("unpublish from a registry that does not exist: %v, want ErrNotFound naming it", err)
	}
}

func TestRegistryRemoveConfirmation(t *testing.T) {
	setupCLI(t)

	if _, _, err := runCLI(t, "registry", "add", "--name", "ghcr", "--url", "ghcr.io"); err != nil {
		t.Fatal(err)
	}

	// Not a terminal: refused without --force.
	if _, _, err := runCLI(t, "registry", "remove", "ghcr"); err == nil || !strings.Contains(err.Error(), "add --force") {
		t.Fatalf("remove without a terminal: %v, want a refusal", err)
	}

	answerAsTerminal(t)

	_, stderr, err := runWithStdin(t, "n\n", "registry", "remove", "ghcr")
	if err != nil || !strings.Contains(stderr, `Remove registry "ghcr" at ghcr.io`) || !strings.Contains(stderr, "Aborted.") {
		t.Fatalf("remove answered n: %v, printed %q", err, stderr)
	}

	if list := listRegistries(t); len(list.Registries) != 1 {
		t.Fatalf("the registry was removed without a yes: %+v", list)
	}

	if _, stderr, err := runWithStdin(t, "y\n", "registry", "remove", "ghcr"); err != nil || !strings.Contains(stderr, `Removed registry "ghcr"`) {
		t.Fatalf("remove answered y: %v, printed %q", err, stderr)
	}

	if list := listRegistries(t); len(list.Registries) != 0 {
		t.Fatalf("list after remove %+v", list)
	}
}

// Every registry error code the server can return matches its SDK error on
// the routed path, and the codes registries share with projects match
// both.
func TestCodeErrorsCoverRegistryCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeNotFound: registry.ErrNotFound, api.CodeNameTaken: registry.ErrNameTaken,
		api.CodeInvalidRegistry: registry.ErrInvalidRegistry, api.CodeSecretStoreUnavailable: secrets.ErrSecretStore,
		api.CodeSecretStoreNotConfigured: secrets.ErrNoSecretStore, api.CodeSecretKeyInvalid: secrets.ErrSecretKey,
		api.CodeRegistryAuthFailed: registry.ErrAuthFailed, api.CodeRegistryUnreachable: registry.ErrUnreachable,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}

	if err := error(&APIError{Code: api.CodeSecretKeyInvalid}); errors.Is(err, secrets.ErrSecretStore) {
		t.Error("secret_key_invalid matches ErrSecretStore")
	}
}

// A project delete in this process deletes the project's publication rows:
// the service passes registry.DeletePublications to the project SDK.
func TestProjectDeleteRemovesPublications(t *testing.T) {
	dataDir := setupCLI(t)
	p := createDemo(t, "demo")

	// withDB opens the client database under the owner lock, as a command
	// does, and runs fn on it.
	withDB := func(fn func(db *gorm.DB) error) {
		t.Helper()

		owner, err := jobs.TryAcquireOwner(dataDir)
		if err != nil {
			t.Fatal(err)
		}
		defer owner.Release()

		db, err := setup.OpenDatabase(filepath.Join(dataDir, setup.DatabaseFile))
		if err != nil {
			t.Fatal(err)
		}

		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		defer sqlDB.Close()

		if err := fn(db); err != nil {
			t.Fatal(err)
		}
	}

	projectID := uuid.MustParse(p.ID)
	withDB(func(db *gorm.DB) error {
		return db.Create(&registry.Publication{ID: uuid.New(), ProjectID: projectID, VersionID: "v", Host: "ghcr.io",
			Repository: "team/demo", Tag: "v1", Status: registry.PublicationPublished}).Error
	})

	if _, printed, err := runCLI(t, "project", "delete", "demo"); err != nil {
		t.Fatalf("delete: %v\n%s", err, printed)
	}

	withDB(func(db *gorm.DB) error {
		var count int64
		if err := db.Model(&registry.Publication{}).Where("project_id = ?", projectID).Count(&count).Error; err != nil {
			return err
		}

		if count != 0 {
			t.Errorf("%d publications left after the project was deleted", count)
		}

		return nil
	})
}
