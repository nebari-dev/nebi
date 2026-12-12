package cli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

func TestTerminalSafe(t *testing.T) {
	t.Parallel()

	for in, want := range map[string]string{
		"numpy":                          "numpy",
		">=2,<3 é 漢字 🙂":                  ">=2,<3 é 漢字 🙂",
		`back\slash`:                     `back\slash`,
		"a\nb\tc\rd":                     `a\nb\tc\rd`,
		"x\x1b[2J\x07\x00\x7f":           `x\x1b[2J\x07\x00\x7f`,
		"c1 \u0085 \u009b":               `c1 \u0085 \u009b`,
		"bidi \u202eevil\u202c":          `bidi \u202eevil\u202c`,
		"\u061c\u200e\u200f\u2066\u2069": `\u061c\u200e\u200f\u2066\u2069`,
		"lines\u2028\u2029":              `lines\u2028\u2029`,
		"bad \xff\x9b byte":              `bad \xff\x9b byte`,
	} {
		if got := terminalSafe(in); got != want {
			t.Errorf("terminalSafe(%q) = %q, want %q", in, got, want)
		}
	}
}

// escapedManifest and the lock edits put terminal controls in every kind
// of value the specification and the packages print: TOML's \u escapes and
// YAML's \e and \a, which the parsers accept.
const escapedManifest = `[workspace]
name = "demo\u001b]0;pwned\u0007"
description = "say \u001b[2Jhi"
channels = ["conda-forge\u001b[1m"]
platforms = ["linux-64", "osx-arm64"]

[dependencies]
python = { version = "3.12.*", channel = "conda-forge" }
"numpy\u001b[31m" = ">=2\u001b[2J"

[pypi-dependencies]
six = ">=1.16"

["tab\u001b[5mle"]
x = 1
`

// The human output of --spec and --packages escapes the terminal controls
// a version's files hold, and --json keeps them exact. On both paths.
func TestVersionEnvironmentEscapesControls(t *testing.T) {
	for _, routed := range []bool{false, true} {
		t.Run(map[bool]string{false: "in process", true: "routed"}[routed], func(t *testing.T) {
			setupCLI(t)
			if routed {
				startOwnerHelper(t)
			}

			createDemo(t, "demo")

			_, lock := readFixture(t, "v7-pixi-0.82.1")
			lock = strings.Replace(lock, "  version: 1.17.0\n", "  version: \"1.17.0\\e[2J\"\n", 1)
			lock = strings.Replace(lock, "- pypi: ./localpkg\n  name: localpkg\n", "- pypi: \"./local\\e]8;;x\\apkg\"\n  name: \"localpkg\\x1b[1m\"\n", 1)
			lock = strings.ReplaceAll(lock, "      - pypi: ./localpkg\n", "      - pypi: \"./local\\e]8;;x\\apkg\"\n")
			writeProjectFiles(t, filepath.Join(os.Getenv(setup.EnvProjectsDir), "demo"), escapedManifest, lock)
			mustRun(t, "project", "version", "create", "demo", "-m", "escapes")

			spec, pkgs := mustShow(t, "latest", "--spec"), mustShow(t, "latest", "--packages")
			for name, out := range map[string]string{"--spec": spec, "--packages": pkgs} {
				if strings.ContainsAny(out, "\x1b\x07") {
					t.Errorf("%s printed a terminal control:\n%q", name, out)
				}
			}

			wantContains(t, "--spec", spec, `demo\x1b]0;pwned\x07`, `say \x1b[2Jhi`, `conda-forge\x1b[1m`, `numpy\x1b[31m`, `>=2\x1b[2J`, `"tab\u001B[5mle"`)
			wantContains(t, "--packages", pkgs, `1.17.0\x1b[2J`, `localpkg\x1b[1m`, `./local\x1b]8;;x\x07pkg`)

			var exact api.VersionSpec
			if err := json.Unmarshal([]byte(mustShow(t, "latest", "--spec", "--json")), &exact); err != nil || exact.Name != "demo\x1b]0;pwned\a" {
				t.Errorf("--spec --json: %v, name %q", err, exact.Name)
			}

			if raw := mustShow(t, "latest", "--packages", "--json"); !strings.Contains(raw, `1.17.0\u001b[2J`) {
				t.Errorf("--packages --json does not keep the version exact:\n%s", raw)
			}
		})
	}
}
