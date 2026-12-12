package cli

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// scriptCommand is one command of a script, with what it reads on stdin.
type scriptCommand struct {
	stdin string
	args  []string
}

// runCommands runs the commands against the test's data directory and
// returns what each printed, normalized, as runScript does.
func runCommands(t *testing.T, normalize func(string) string, script []scriptCommand) []commandResult {
	t.Helper()

	out := make([]commandResult, len(script))
	for i, c := range script {
		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(c.stdin), c.args...)

		r := commandResult{stdout: normalize(stdout), stderr: normalize(stderr)}
		if err != nil {
			r.err = normalize(err.Error())
		}

		out[i] = r
	}

	return out
}

// TestRegistryCommandsRouted: while an app owns the database, every
// registry command goes through its client API, in a second process, and
// prints the same output and returns the same errors as in this process.
// No output holds a password.
func TestRegistryCommandsRouted(t *testing.T) {
	const secret = "s3cret-token-93be"
	url := testRegistry(t, "octocat", secret)
	down := "http://" + closedAddress(t)

	script := []scriptCommand{
		{"", []string{"registry", "list"}},
		{secret + "\n", []string{"registry", "add", "--name", "test", "--url", url + "/team", "--username", "octocat", "--password-stdin"}},
		{"", []string{"registry", "add", "--name", "test", "--url", "quay.io"}},
		{"", []string{"registry", "add", "--name", "bad", "--url", ""}},
		{"", []string{"registry", "add", "--name", "public", "--url", url}},
		{"", []string{"registry", "add", "--name", "down", "--url", down}},
		{"", []string{"registry", "list"}},
		{"", []string{"registry", "list", "--json"}},
		{"", []string{"registry", "check", "test"}},
		{"", []string{"registry", "check", "public"}},
		{"", []string{"registry", "check", "down"}},
		{"", []string{"registry", "check", "nosuch"}},
		{"wrong\n", []string{"registry", "update", "test", "--password-stdin"}},
		{"", []string{"registry", "check", "test"}},
		{"", []string{"registry", "update", "test", "--name", "renamed", "--username", "", "--clear-password"}},
		{"", []string{"registry", "update", "public", "--namespace", "Not Valid"}},
		{"", []string{"registry", "update", "public", "--name", "renamed"}},
		{"", []string{"registry", "update", "nosuch", "--name", "x"}},
		{"", []string{"registry", "list", "--json"}},
		{"", []string{"registry", "remove", "public"}},
		{"", []string{"registry", "remove", "public", "--force"}},
		{"", []string{"registry", "remove", "nosuch", "--force"}},
		{"", []string{"registry", "remove", "renamed", "--force"}},
		{"", []string{"registry", "remove", "down", "--force"}},
		{"", []string{"registry", "list"}},
	}

	// In this process.
	dataDir := setupCLI(t)
	inProcess := runCommands(t, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)), script)

	// Through a second process that owns another data directory.
	dataDir = setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	startOwnerHelper(t)

	routed := runCommands(t, normalizer(dataDir, projectsDir), script)

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d %v differs:\nin process: %+v\nrouted:     %+v", i, script[i].args, inProcess[i], routed[i])
		}
	}

	// The commands did their work, and the expected errors happened.
	wantErr := map[int]string{
		2: "name is already taken", 3: "invalid registry", 10: "could not be reached", 11: "not found",
		13: "refused the credentials", 15: "invalid registry", 16: "name is already taken", 17: "not found",
		19: "without confirmation", 21: "not found",
	}
	for i, r := range routed {
		if want, ok := wantErr[i]; ok != (r.err != "") || !strings.Contains(r.err, want) {
			t.Errorf("command %d %v: error %q, want %q", i, script[i].args, r.err, want)
		}

		for _, out := range []string{r.stdout, r.stderr, r.err} {
			if strings.Contains(out, secret) {
				t.Errorf("command %d %v printed the secret: %q", i, script[i].args, out)
			}
		}
	}

	if got := routed[8].stderr; !strings.Contains(got, "accepted the stored credentials") {
		t.Errorf("check printed %q", got)
	}

	if last := routed[len(routed)-1]; !strings.Contains(last.stderr, "No registries") {
		t.Errorf("the last list printed %+v, want no registries", last)
	}

	// The routed commands never opened this process's database: the helper
	// owns it.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// TestRegistryCommandsRoutedErrorsAreTyped: the registry errors from the
// client API match the SDK's errors, as on the in-process path, and the
// secret store errors name NEBI_SECRETS_KEY.
func TestRegistryCommandsRoutedErrorsAreTyped(t *testing.T) {
	t.Run("errors", func(t *testing.T) {
		setupCLI(t)
		startOwnerHelper(t)

		if _, _, err := runCLI(t, "registry", "add", "--name", "taken", "--url", "ghcr.io"); err != nil {
			t.Fatal(err)
		}

		for _, tt := range []struct {
			args []string
			want error
		}{
			{[]string{"registry", "add", "--name", "taken", "--url", "quay.io"}, registry.ErrNameTaken},
			{[]string{"registry", "add", "--name", "x", "--url", ""}, registry.ErrInvalidRegistry},
			{[]string{"registry", "check", "nosuch"}, registry.ErrNotFound},
		} {
			if _, _, err := runCLI(t, tt.args...); !errors.Is(err, tt.want) {
				t.Errorf("%v: error %v, want %v", tt.args, err, tt.want)
			}
		}
	})

	t.Run("no secret store", func(t *testing.T) {
		setupCLI(t)
		startOwnerHelper(t, ownerHelperNoKeyringEnv+"=1")

		_, _, err := runWithStdin(t, "tok\n", "registry", "add", "--name", "ghcr", "--url", "ghcr.io", "--username", "u", "--password-stdin")
		if !errors.Is(err, secrets.ErrNoSecretStore) || !strings.Contains(err.Error(), setup.EnvSecretsKey) {
			t.Fatalf("add with a password and no store: %v, want ErrNoSecretStore naming %s", err, setup.EnvSecretsKey)
		}

		if list := listRegistries(t); list.SecretStore != "none" || len(list.Registries) != 0 {
			t.Fatalf("list --json %+v, want no registries and no store", list)
		}
	})

	t.Run("unusable key", func(t *testing.T) {
		setupCLI(t)
		startOwnerHelper(t, setup.EnvSecretsKey+"=too-short")

		_, _, err := runWithStdin(t, "tok\n", "registry", "add", "--name", "ghcr", "--url", "ghcr.io", "--username", "u", "--password-stdin")
		if !errors.Is(err, secrets.ErrSecretKey) || !strings.Contains(err.Error(), setup.EnvSecretsKey) {
			t.Fatalf("add with a password: %v, want ErrSecretKey naming %s", err, setup.EnvSecretsKey)
		}
	})
}
