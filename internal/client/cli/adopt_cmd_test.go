package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// The tests here cover 'nebi project create --adopt'
// (https://github.com/nebari-dev/nebi/issues/743 part 4).

const adoptManifest = "[workspace]\nname = \"mine\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n"

// pixiProject makes a pixi project directory under the projects directory:
// a pixi.toml, and a pixi.lock unless noLock.
func pixiProject(t *testing.T, name string, noLock bool) string {
	t.Helper()

	dir := filepath.Join(os.Getenv(setup.EnvProjectsDir), name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}

	files := map[string]string{"pixi.toml": adoptManifest}
	if !noLock {
		files["pixi.lock"] = "version: 6\n"
	}

	for name, content := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	return dir
}

// adoptScript adopts a directory and reads the project back, then makes
// the two refusals that reach the SDK. It returns what each command printed
// and its error.
func adoptScript(t *testing.T, normalize func(string) string) ([]commandResult, []error) {
	t.Helper()

	mine := pixiProject(t, "mine", false)
	noLock := pixiProject(t, "nolock", true)

	scripts := [][]string{
		{"project", "create", "mine", "-d", "Adopted", "--adopt", mine, "--tag", "v1"},
		{"project", "show", "mine"},
		{"project", "version", "list", "mine"},
		{"project", "create", "other", "-d", "Adopted", "--adopt", noLock},
		{"project", "create", "again", "-d", "Adopted", "--adopt", mine},
	}

	out := make([]commandResult, len(scripts))
	errs := make([]error, len(scripts))
	for i, args := range scripts {
		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)

		r := commandResult{stdout: normalize(stdout), stderr: normalize(stderr), exit: exitCode(err)}
		if err != nil {
			r.err = normalize(err.Error())
		}

		out[i], errs[i] = r, err
	}

	if got, err := os.ReadFile(filepath.Join(mine, "pixi.toml")); err != nil || string(got) != adoptManifest {
		t.Errorf("pixi.toml %q, %v: an adopt must not change it", got, err)
	}

	return out, errs
}

// TestProjectCreateAdopt: --adopt records the directory's files in place,
// and refuses a directory with no pixi.lock and one that is already a
// project, the same in this process and routed through the app.
func TestProjectCreateAdopt(t *testing.T) {
	dataDir := setupCLI(t)
	inProcess, inProcessErrs := adoptScript(t, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)))

	dataDir = setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	startOwnerHelper(t)

	routed, routedErrs := adoptScript(t, normalizer(dataDir, projectsDir))

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	wantContains(t, "adopt", routed[0].stderr, `<projects>/mine as project "mine"`, `Created project "mine"`)
	wantContains(t, "show", routed[1].stdout, "<projects>/mine\n")
	wantFields(t, "show", routed[1].stdout, true, "State:", "not_installed")
	wantFields(t, "version list", routed[2].stdout, false, "Adopted", "latest,v1", "<version>", "resolved")

	for i, want := range map[int]error{3: local.ErrLockStale, 4: local.ErrPathTaken} {
		for path, errs := range map[string][]error{"in process": inProcessErrs, "routed": routedErrs} {
			if !errors.Is(errs[i], want) {
				t.Errorf("command %d %s: error %v, want %v", i, path, errs[i], want)
			}
		}
	}
}

// TestProjectCreateAdoptUsage: the flags that set the directory or the
// manifest cannot be combined with --adopt, and are refused before
// anything is opened.
func TestProjectCreateAdoptUsage(t *testing.T) {
	dataDir := setupCLI(t)
	dir := t.TempDir()
	manifest := writeManifest(t, adoptManifest)

	for _, tc := range []struct {
		name string
		args []string
		want string
	}{
		{"path", []string{"--adopt", dir, "--path", dir}, errAdoptFlags.Error()},
		{"from-file", []string{"--adopt", dir, "--from-file", manifest}, errAdoptFlags.Error()},
		{"platform", []string{"--adopt", dir, "--platform", "linux-64"}, errAdoptFlags.Error()},
		{"channel", []string{"--adopt", dir, "--channel", "conda-forge"}, errAdoptFlags.Error()},
		{"package", []string{"--adopt", dir, "--package", "numpy"}, errAdoptFlags.Error()},
		{"empty", []string{"--adopt", ""}, "--adopt needs the directory of a pixi project"},
		{"no description", []string{"--adopt", dir}, errProjectDescriptionRequired.Error()},
	} {
		t.Run(tc.name, func(t *testing.T) {
			args := append([]string{"project", "create", "mine"}, tc.args...)
			if tc.name != "no description" {
				args = append(args, "-d", "Adopted")
			}

			_, printed, err := runCLI(t, args...)
			if err == nil || err.Error() != tc.want {
				t.Fatalf("error %v, want %q", err, tc.want)
			}

			if !strings.Contains(printed, "Usage:") {
				t.Errorf("usage not printed:\n%s", printed)
			}
		})
	}

	if _, err := os.Stat(filepath.Join(dataDir, setup.DatabaseFile)); !os.IsNotExist(err) {
		t.Errorf("a refused adopt opened the database: %v", err)
	}
}
