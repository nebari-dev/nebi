package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// versionStep is one step of runVersionScript: prepare, when set, changes
// files first; args returns the command; inDir, when set, is the directory
// the command runs in.
type versionStep struct {
	prepare func()
	args    func() []string
	inDir   func() string
}

// listVersionsJSON returns what project version list --json prints.
func listVersionsJSON(t *testing.T, args ...string) []api.Version {
	t.Helper()

	stdout, _ := mustRun(t, append([]string{"project", "version", "list", "--json"}, args...)...)

	var list api.VersionList
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		t.Fatalf("project version list --json wrote %q: %v", stdout, err)
	}

	return list.Versions
}

// versionScriptErrors are the steps of runVersionScript that fail, with
// the SDK error they match on both paths (nil for a failed job) and a part
// of their message.
var versionScriptErrors = map[int]struct {
	is   error
	text string
}{
	10: {local.ErrOlderBase, "project version create failed: the version to create from is not the latest version: version <version> is not the latest version (<version>), and a changed version made from it leaves out what later versions changed; confirm to create from it; add --allow-older-base to confirm: the new version then starts from the files of version <version> and leaves out what later versions changed"},
	15: {local.ErrTagExists, `project version tag failed: tag is already on another version: "stable" is on version <version>; add --move to move it to version <version>`},
	17: {local.ErrNotFound, `project version tag failed: not found: tag "first" is not on version <version> of project demo`},
	19: {local.ErrInvalidTag, `invalid tag: "latest" is reserved`},
	20: {local.ErrInvalidTag, `the "sha-" prefix is reserved`},
	21: {local.ErrInvalidTag, `project version tag failed: invalid tag: "": use up to 128 letters`},
	22: {local.ErrInvalidTag, `"latest" is reserved and cannot be deleted`},
	25: {local.ErrLockStale, "project version create failed: pixi.lock is out of date: there is no pixi.lock in <projects>/demo; run pixi lock or pixi install first"},
	26: {local.ErrWorkingCopyModified, "project version create failed: working copy has changes that are in no version: a new version is locked in the project directory, which has changes that are in no version; record them as a resolved version or discard them first; 'nebi project version create demo' records them as a version"},
	27: {local.ErrTagExists, `project version create failed: tag is already on another version: "hand" is on another version; move it with SetTag; create the version without it, then move it with 'nebi project version tag <version> --add <tag> --move'`},
	28: {local.ErrNotFound, `project version show failed: not found: no tag or version "nosuch" in project demo`},
	29: {local.ErrInvalidRequest, `"abc" is too short`},
	30: {local.ErrNotFound, `project "nosuch" not found`},
	31: {nil, "project version create failed: the version create job failed: pixi lock: pixi lock failed"},
	32: {nil, "project version create failed: the install job failed: pixi install: pixi install failed; version <version> of project \"demo\" is recorded and is not installed"},
	33: {nil, "--manifest, --install and --allow-older-base need --from"},
	34: {local.ErrNotFound, "no project is in <projects> or a directory above it; name the project: not found"},
	36: {local.ErrInvalidManifest, "project version create failed: invalid pixi.toml"},
	38: {local.ErrInvalidTag, `project version tag failed: invalid tag: "sha-1": the "sha-" prefix is reserved for content-hash tags`},
	39: {local.ErrInvalidTag, `project version tag failed: invalid tag: "LATEST" is reserved: it always names the latest version`},
	40: {local.ErrInvalidTag, `project version tag failed: invalid tag: "-bad": use up to 128 letters`},
	41: {local.ErrInvalidTag, `project version tag failed: invalid tag: "Latest" is reserved and cannot be deleted`},
	43: {local.ErrLockCheckFailed, "project version create failed: unable to check pixi.lock: pixi check failed"},
	44: {local.ErrWorkingCopyChanged, "project version create failed: pixi.toml or pixi.lock changed while being checked; try again"},
	46: {nil, `project version create failed: the install job failed: pixi install: pixi install failed; version <version> of project "demo" is recorded and is not installed`},
}

// runVersionScript runs every version command, with each version form and
// each refusal, against the test's data directory, whose pixi is a
// gatedPixi on gateDir. It returns what each command printed and returned,
// normalized, and its error.
func runVersionScript(t *testing.T, gateDir string, normalize func(string) string) ([]commandResult, []error) {
	t.Helper()

	projectsDir := os.Getenv(setup.EnvProjectsDir)
	demoDir := filepath.Join(projectsDir, "demo")
	manifestPath := filepath.Join(demoDir, artifact.ManifestFile)
	lockPath := filepath.Join(demoDir, artifact.LockFile)

	resolved := realPath(projectsDir)
	normalizeAll := func(s string) string { return normalize(strings.ReplaceAll(s, resolved, projectsDir)) }

	// Manifests for --manifest: the project's pixi.toml with a comment.
	edits := t.TempDir()
	editPath := func(name string) string { return filepath.Join(edits, name) }
	writeEdit := func(name, comment string) func() {
		return func() {
			data, err := os.ReadFile(manifestPath)
			if err != nil {
				t.Fatal(err)
			}

			if err := os.WriteFile(editPath(name), append(data, "# "+comment+"\n"...), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}

	var savedManifest, savedLock []byte
	save := func() {
		var err error
		if savedManifest, err = os.ReadFile(manifestPath); err != nil {
			t.Fatal(err)
		}

		if savedLock, err = os.ReadFile(lockPath); err != nil {
			t.Fatal(err)
		}
	}
	restore := func() {
		if err := os.WriteFile(manifestPath, savedManifest, 0o644); err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(lockPath, savedLock, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// create gives a new version the description "New version" unless
	// the step gives its own: a new version needs one.
	create := func(args ...string) []string {
		if !slices.Contains(args, "-m") {
			args = append([]string{"-m", "New version"}, args...)
		}
		return append([]string{"project", "version", "create", "demo"}, args...)
	}
	tag := func(args ...string) []string {
		return append([]string{"project", "version", "tag"}, args...)
	}

	script := []versionStep{
		/* 0 */ {args: cmdArgs("project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first")},
		/* 1 */ {args: cmdArgs("project", "version", "list", "demo")},
		/* 2 */ {args: cmdArgs("project", "version", "list", "demo", "--json")},
		/* 3 */ {args: cmdArgs("project", "version", "show", "first", "demo")},
		/* 4 */ {args: cmdArgs("project", "version", "show", "latest", "demo", "--json")},
		/* 5 */ {args: cmdArgs("project", "version", "show", "first", "demo", "--manifest")},
		/* 6 */ {args: cmdArgs("project", "version", "show", "first", "demo", "--lock")},
		/* 7 */ {prepare: writeEdit("older.toml", "older"), args: cmdArgs(create("-m", "copy of first", "--from", "first")...)},
		// A resolved version: the files in the project directory.
		/* 8 */ {prepare: func() { appendToFile(t, manifestPath, "# by hand\n") }, args: cmdArgs(create("-m", "by hand", "--tag", "hand")...)},
		// An unchanged copy of an older version needs no confirmation.
		/* 9 */ {args: cmdArgs(create("--from", "first", "--tag", "again")...)},
		/* 10 */ {args: func() []string { return create("--from", "first", "--manifest", editPath("older.toml")) }},
		/* 11 */ {args: func() []string {
			return create("--from", "first", "--manifest", editPath("older.toml"), "--allow-older-base", "-m", "older")
		}},
		/* 12 */ {prepare: writeEdit("third.toml", "third"), args: func() []string {
			return create("--from", "latest", "--manifest", editPath("third.toml"), "--install", "--tag", "v3")
		}},
		/* 13 */ {args: cmdArgs(create("--from", "latest", "--install", "-m", "installed copy")...)},
		/* 14 */ {args: cmdArgs(tag("first", "demo", "--add", "stable")...)},
		/* 15 */ {args: cmdArgs(tag("latest", "demo", "--add", "stable")...)},
		/* 16 */ {args: cmdArgs(tag("latest", "demo", "--add", "stable", "--move", "--add", "other")...)},
		/* 17 */ {args: cmdArgs(tag("latest", "demo", "--remove", "first")...)},
		/* 18 */ {args: cmdArgs(tag("latest", "demo", "--remove", "other", "--add", "stable")...)},
		/* 19 */ {args: cmdArgs(tag("latest", "demo", "--add", "latest")...)},
		/* 20 */ {args: cmdArgs(tag("latest", "demo", "--add", "sha-1")...)},
		/* 21 */ {args: cmdArgs(tag("latest", "demo", "--add", "")...)},
		/* 22 */ {args: cmdArgs(tag("latest", "demo", "--remove", "latest")...)},
		/* 23 */ {args: cmdArgs("project", "tags", "demo")},
		/* 24 */ {args: cmdArgs("project", "tags", "demo", "--json")},
		/* 25 */ {prepare: func() {
			save()
			if err := os.Remove(lockPath); err != nil {
				t.Fatal(err)
			}
		}, args: cmdArgs(create()...)},
		/* 26 */ {prepare: func() {
			restore()
			writeEdit("fourth.toml", "fourth")()
			appendToFile(t, manifestPath, "# unsaved\n")
		}, args: func() []string { return create("--from", "latest", "--manifest", editPath("fourth.toml")) }},
		/* 27 */ {prepare: restore, args: cmdArgs(create("--from", "latest", "--tag", "hand")...)},
		/* 28 */ {args: cmdArgs("project", "version", "show", "nosuch", "demo")},
		/* 29 */ {args: cmdArgs("project", "version", "show", "abc", "demo", "--manifest")},
		/* 30 */ {args: cmdArgs("project", "version", "list", "nosuch")},
		/* 31 */ {prepare: func() {
			if err := os.WriteFile(filepath.Join(gateDir, "demo.fail-lock"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, args: func() []string { return create("--from", "latest", "--manifest", editPath("fourth.toml")) }},
		/* 32 */ {prepare: func() {
			release(t, gateDir, "demo.fail-lock")
			if err := os.WriteFile(filepath.Join(gateDir, "demo.fail-install"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, args: cmdArgs(create("--from", "latest", "--install")...)},
		/* 33 */ {prepare: func() { release(t, gateDir, "demo.fail-install") }, args: cmdArgs(create("--manifest", "x.toml")...)},
		// Without a project, the project whose directory holds the
		// current directory.
		/* 34 */ {args: cmdArgs("project", "version", "list"), inDir: func() string { return projectsDir }},
		/* 35 */ {args: cmdArgs("project", "version", "show", "latest"), inDir: func() string { return filepath.Join(demoDir, ".pixi") }},
		/* 36 */ {prepare: func() {
			if err := os.WriteFile(editPath("broken.toml"), []byte("[workspace"), 0o644); err != nil {
				t.Fatal(err)
			}
		}, args: func() []string { return create("--from", "latest", "--manifest", editPath("broken.toml")) }},
		/* 37 */ {args: cmdArgs("project", "version", "list", "demo")},
		// A tag command with one name that is sure to be refused makes no
		// change, whichever --add or --remove it is.
		/* 38 */ {args: cmdArgs(tag("latest", "demo", "--add", "good", "--add", "sha-1")...)},
		/* 39 */ {args: cmdArgs(tag("latest", "demo", "--add", "good", "--add", "LATEST")...)},
		/* 40 */ {args: cmdArgs(tag("latest", "demo", "--add", "good", "--add", "-bad")...)},
		/* 41 */ {args: cmdArgs(tag("latest", "demo", "--add", "good", "--remove", "Latest")...)},
		/* 42 */ {args: cmdArgs("project", "tags", "demo")},
		// Recording the project directory when the check of pixi.lock
		// fails, and when pixi.toml changes while it runs.
		/* 43 */ {prepare: func() {
			if err := os.WriteFile(filepath.Join(gateDir, "demo.fail-check"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, args: cmdArgs(create()...)},
		/* 44 */ {prepare: func() {
			release(t, gateDir, "demo.fail-check")
			if err := os.WriteFile(filepath.Join(gateDir, "demo.change-check"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, args: cmdArgs(create()...)},
		/* 45 */ {prepare: func() {
			release(t, gateDir, "demo.change-check")
			restore()
		}, args: cmdArgs("project", "version", "list", "demo")},
		// A solve whose install fails: the job recorded the version, and
		// the error names it from the job's final version ID.
		/* 46 */ {prepare: func() {
			writeEdit("fifth.toml", "fifth")()
			if err := os.WriteFile(filepath.Join(gateDir, "demo.fail-install"), nil, 0o644); err != nil {
				t.Fatal(err)
			}
		}, args: func() []string {
			return create("--from", "latest", "--manifest", editPath("fifth.toml"), "--install", "-m", "fifth")
		}},
		/* 47 */ {prepare: func() { release(t, gateDir, "demo.fail-install") }, args: cmdArgs("project", "version", "show", "latest", "demo")},
	}

	results := make([]commandResult, len(script))
	errs := make([]error, len(script))

	for i, step := range script {
		if step.prepare != nil {
			step.prepare()
		}

		if step.inDir != nil {
			dir := step.inDir()
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}

			t.Chdir(dir)
		}

		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), step.args()...)

		r := commandResult{stdout: normalizeAll(stdout), stderr: normalizeAll(stderr), exit: exitCode(err)}
		if err != nil {
			r.err = normalizeAll(err.Error())
		}

		results[i], errs[i] = r, err
	}

	return results, errs
}

// TestVersionCommandsRouted: every version and tag command prints the same
// output and returns the same errors and exit codes in this process, where
// each command takes the owner lock and calls the SDK, and while an app
// owns the database, where it goes through the app's client API in a
// second process. Every refusal is reported with a clear message.
func TestVersionCommandsRouted(t *testing.T) {
	// In this process.
	dataDir := setupCLI(t)
	gateDir := useGatedPixi(t)
	inProcess, inProcessErrs := runVersionScript(t, gateDir, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)))

	// Every command released the lock.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatalf("the owner lock is still held after the commands: %v", err)
	}

	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}

	// Through a second process that owns another data directory.
	dataDir = setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	gateDir, _ = startGatedOwnerHelper(t, dataDir)
	routed, routedErrs := runVersionScript(t, gateDir, normalizer(dataDir, projectsDir))

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	for i, r := range routed {
		want, ok := versionScriptErrors[i]
		if ok != (r.err != "") || !strings.Contains(r.err, want.text) {
			t.Errorf("command %d: error %q, want %q", i, r.err, want.text)
		}

		// A refusal and a failed job exit with 1, a command that worked
		// with 0; the comparison above holds the in-process code to the
		// same.
		if wantExit := map[bool]int{false: 0, true: 1}[ok]; r.exit != wantExit {
			t.Errorf("command %d: exit code %d, want %d", i, r.exit, wantExit)
		}

		if want.is != nil {
			for path, errs := range map[string][]error{"in process": inProcessErrs, "routed": routedErrs} {
				if !errors.Is(errs[i], want.is) {
					t.Errorf("command %d %s: error %v does not match %v", i, path, errs[i], want.is)
				}
			}
		}
	}

	wantFields(t, "list", routed[1].stdout, false, "DESCRIPTION", "TAGS", "VERSION", "ORIGIN", "AUTHOR", "CREATED", "INSTALLED")
	wantFields(t, "list", routed[1].stdout, false, "First", "version", "latest,first", "<version>", "created")
	wantFields(t, "show", routed[3].stdout, true, "Version:", "<version>")
	wantFields(t, "show", routed[3].stdout, true, "Tags:", "latest,", "first")
	wantFields(t, "show", routed[3].stdout, true, "Base:", "-")
	wantFields(t, "show", routed[3].stdout, true, "Installed:", "no")
	wantFields(t, "show", routed[3].stdout, true, "Origin:", "created")
	wantContains(t, "show --manifest", routed[5].stdout, "[workspace]", `platforms = ["linux-64"]`)
	wantContains(t, "show --lock", routed[6].stdout, "version: 6\n")
	wantContains(t, "copy of the latest", routed[7].stderr, `Created version <version> of project "demo", a copy of version <version>`)
	wantContains(t, "resolved", routed[8].stderr, `Recorded the files in <projects>/demo as version <version> of project "demo"`)
	wantContains(t, "solve", routed[11].stderr, `Creating a version of project "demo" from version <version>`, `Created version <version> of project "demo"`)
	wantContains(t, "solve and install", routed[12].stderr, `Created version <version> of project "demo"`, `Installed version <version> of project "demo"`)
	wantContains(t, "copy and install", routed[13].stderr, `Installing version <version> of project "demo" in <projects>/demo`, `Installed version <version> of project "demo"`)
	wantContains(t, "tag", routed[14].stderr, "Added tag stable to version <version>")
	wantContains(t, "tag --move", routed[16].stderr, "Moved tag stable from version <version> to version <version>\nAdded tag other to version <version>\n")
	wantContains(t, "tag --remove", routed[18].stderr, "Tag stable is already on version <version>\nRemoved tag other from version <version>\n")
	wantFields(t, "tags", routed[23].stdout, true, "TAG", "VERSION", "DESCRIPTION")
	wantFields(t, "tags", routed[23].stdout, true, "latest", "<version>", "installed", "copy")
	wantFields(t, "tags", routed[23].stdout, true, "stable", "<version>", "installed", "copy")
	wantFields(t, "tags", routed[23].stdout, true, "v3", "<version>", "New", "version")
	wantFields(t, "tags", routed[23].stdout, true, "first", "<version>", "First", "version")
	wantContains(t, "failed solve", routed[31].stderr, "lock demo: failing\n")
	wantFields(t, "show in the project directory", routed[35].stdout, true, "Tags:", "latest")
	wantFields(t, "show in the project directory", routed[35].stdout, true, "Installed:", "no")

	wantContains(t, "solve with a failed install", routed[46].stderr, `Creating a version of project "demo" from version <version>`, "install demo: failing\n")
	wantFields(t, "show after a failed install", routed[47].stdout, true, "Description:", "fifth")
	wantFields(t, "show after a failed install", routed[47].stdout, true, "Installed:", "no")

	for i, r := range routed[38:42] {
		if strings.Contains(r.stderr, "good") {
			t.Errorf("refused tag command %d printed a change: %q", 38+i, r.stderr)
		}
	}

	if strings.Contains(routed[42].stdout, "good") || strings.Contains(inProcess[42].stdout, "good") {
		t.Errorf("a refused tag command added a tag:\nin process: %s\nrouted: %s", inProcess[42].stdout, routed[42].stdout)
	}

	// The routed commands never opened this process's database.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// TestVersionCommandsResult: the commands record what they say, in the
// order of the chain, with the tags and the description given.
func TestVersionCommandsResult(t *testing.T) {
	setupCLI(t)
	p := createDemo(t, "demo", "--tag", "first")
	first := *p.LatestVersionID

	edited := writeManifest(t, readFile(t, filepath.Join(p.Path, artifact.ManifestFile))+"# edited\n")
	mustRun(t, "project", "version", "create", "demo", "--from", "first", "--manifest", edited, "-m", "edited", "--tag", "v2")
	mustRun(t, "project", "version", "create", "demo", "--from", first[:7], "-m", "first again")

	list := listVersionsJSON(t, "demo")
	if len(list) != 3 {
		t.Fatalf("versions %+v, want 3", list)
	}

	if list[0].Description != "first again" || *list[0].BaseVersionID != list[1].ID || !slices.Equal(list[0].Tags, []string{"latest"}) {
		t.Errorf("latest version %+v, want the copy on %s", list[0], list[1].ID)
	}

	if list[1].Description != "edited" || *list[1].BaseVersionID != first || !slices.Equal(list[1].Tags, []string{"v2"}) {
		t.Errorf("second version %+v", list[1])
	}

	if got := readFile(t, edited); mustShow(t, "v2", "--manifest") != got {
		t.Errorf("pixi.toml of v2 is not the --manifest file")
	}

	if mustShow(t, "latest", "--manifest") != mustShow(t, "first", "--manifest") {
		t.Errorf("the copy's pixi.toml differs from the first version's")
	}

	mustRun(t, "project", "version", "tag", "v2", "demo", "--add", "a", "--add", "b", "--remove", "v2")

	var shown api.Version
	if err := json.Unmarshal([]byte(mustShow(t, list[1].ID, "--json")), &shown); err != nil {
		t.Fatal(err)
	}

	if !slices.Equal(shown.Tags, []string{"a", "b"}) {
		t.Errorf("tags after the tag command %v, want a and b", shown.Tags)
	}

	// --json prints the API's version, every key present.
	wantAPIKeys(t, []byte(mustShow(t, first, "--json")), api.Version{}, "base_version_id")
}

// wantFields fails unless a line of out has the fields, split by white
// space: exactly these, or with exact false, these first.
func wantFields(t *testing.T, what, out string, exact bool, fields ...string) {
	t.Helper()

	for _, line := range strings.Split(out, "\n") {
		got := strings.Fields(line)
		if exact && slices.Equal(got, fields) || !exact && len(got) >= len(fields) && slices.Equal(got[:len(fields)], fields) {
			return
		}
	}

	t.Errorf("%s printed %q, want a line with %q", what, out, fields)
}

func mustShow(t *testing.T, ref string, flags ...string) string {
	t.Helper()

	stdout, _ := mustRun(t, append([]string{"project", "version", "show", ref, "demo"}, flags...)...)

	return stdout
}

func readFile(t *testing.T, path string) string {
	t.Helper()

	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	return string(data)
}

// TestVersionCommandsUsage: flag combinations the commands cannot run are
// refused before anything is opened.
func TestVersionCommandsUsage(t *testing.T) {
	setupCLI(t)

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"project", "version", "create", "--install"}, "need --from"},
		{[]string{"project", "version", "create", "--allow-older-base"}, "need --from"},
		{[]string{"project", "version", "create", "demo"}, "-m/--message is required"},
		{[]string{"project", "version", "create", "demo", "--from", "latest", "-m", "  "}, "-m/--message is required"},
		{[]string{"project", "version", "tag", "latest"}, "give at least one --add or --remove"},
		{[]string{"project", "version", "tag", "latest", "--remove", "a", "--move"}, "--move needs --add"},
		{[]string{"project", "version", "tag", "latest", "--add", "a", "--remove", "a"}, `tag "a" is given to both --add and --remove`},
		{[]string{"project", "version", "show", "latest", "--json", "--manifest"}, "none of the others can be"},
		{[]string{"project", "version", "show"}, "accepts between 1 and 2 arg(s)"},
	} {
		_, printed, err := runCLI(t, tt.args...)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%v: error %v, want %q", tt.args, err, tt.want)
		}

		if !strings.Contains(printed, "Usage:") {
			t.Errorf("%v printed no usage: %q", tt.args, printed)
		}
	}

	// A --manifest file that cannot be read is not a usage error.
	_, printed, err := runCLI(t, "project", "version", "create", "demo", "-m", "New version", "--from", "latest", "--manifest", filepath.Join(t.TempDir(), "nosuch.toml"))
	if err == nil || !strings.Contains(err.Error(), "unable to read --manifest") || strings.Contains(printed, "Usage:") {
		t.Errorf("unreadable --manifest: error %v, printed %q", err, printed)
	}
}

// TestVersionCreateRefusesBusyProjectRouted: while a job for the project
// runs in the app, recording the project directory is refused, and the
// message names the job to follow or cancel.
func TestVersionCreateRefusesBusyProjectRouted(t *testing.T) {
	dataDir := setupCLI(t)
	gateDir, c := startGatedOwnerHelper(t, dataDir)
	t.Cleanup(func() { release(t, gateDir, "demo") })

	p := createDemo(t, "demo")
	hold(t, gateDir, "demo")

	job, err := c.InstallProject(t.Context(), uuid.MustParse(p.ID), api.InstallRequest{})
	if err != nil {
		t.Fatal(err)
	}

	waitJobStatus(t, c, job.ID, jobs.StatusRunning)

	_, _, err = runCLI(t, "project", "version", "create", "demo", "-m", "New version")
	if !errors.Is(err, local.ErrProjectBusy) {
		t.Fatalf("error %v, want ErrProjectBusy", err)
	}

	if want := "follow the job with 'nebi job logs --follow " + job.ID + "'"; !strings.Contains(err.Error(), want) {
		t.Errorf("error %q, want %q", err, want)
	}
}

// TestCodeErrorsCoverVersionCodes: every version and tag error code the
// server can return matches its SDK error on the routed path.
func TestCodeErrorsCoverVersionCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeNotFound: local.ErrNotFound, api.CodeAmbiguousVersion: local.ErrAmbiguousVersion,
		api.CodeInvalidRequest: local.ErrInvalidRequest, api.CodeInvalidTag: local.ErrInvalidTag,
		api.CodeInvalidManifest: local.ErrInvalidManifest, api.CodeNoPlatform: local.ErrNoPlatform,
		api.CodeOlderBase: local.ErrOlderBase, api.CodeTagExists: local.ErrTagExists,
		api.CodeLockStale: local.ErrLockStale, api.CodeWorkingCopyMissing: local.ErrWorkingCopyMissing,
		api.CodeWorkingCopyModified: local.ErrWorkingCopyModified, api.CodeProjectBusy: local.ErrProjectBusy,
		api.CodeLockCheckFailed: local.ErrLockCheckFailed, api.CodeWorkingCopyChanged: local.ErrWorkingCopyChanged,
		api.CodeProjectRetired: jobs.ErrProjectRetired, api.CodeRunnerClosed: jobs.ErrClosed,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}
}

// moveBeforeDelete is a handle that moves a tag to another version just
// before each tag delete, as another process could between the tag
// command's check and its delete.
type moveBeforeDelete struct {
	handle
	move local.SetTagRequest
}

func (m moveBeforeDelete) DeleteTag(ctx context.Context, req local.DeleteTagRequest) error {
	if _, err := m.SetTag(ctx, m.move); err != nil {
		return err
	}

	return m.handle.DeleteTag(ctx, req)
}

// TestVersionTagRemoveChecksTheVersion: --remove deletes the tag only when
// it is still on the version the command names, checked in the delete
// itself, so a tag another process moved after the command read it stays
// where it is now. On both paths.
func TestVersionTagRemoveChecksTheVersion(t *testing.T) {
	for _, routed := range []bool{false, true} {
		t.Run(map[bool]string{false: "in process", true: "routed"}[routed], func(t *testing.T) {
			dataDir := setupCLI(t)
			if routed {
				startOwnerHelper(t)
			}

			p := createDemo(t, "demo")
			first := *p.LatestVersionID
			mustRun(t, "project", "version", "create", "demo", "-m", "New version", "--from", "latest")
			mustRun(t, "project", "version", "tag", first, "demo", "--add", "stable")
			second := listVersionsJSON(t, "demo")[0].ID

			s, err := openHandle(t.Context(), io.Discard)
			if err != nil {
				t.Fatal(err)
			}

			if _, isOwner := s.(*ownerAPI); isOwner != routed {
				t.Fatalf("handle %T, want routed %v (data directory %s)", s, routed, dataDir)
			}

			id := uuid.MustParse(p.ID)
			moving := moveBeforeDelete{handle: s, move: local.SetTagRequest{ProjectID: id, Name: "stable", VersionID: second, Move: true}}
			err = runProjectVersionTag(t.Context(), moving, first, []string{"demo"}, nil, []string{"stable"}, false)

			if cerr := s.close(); cerr != nil {
				t.Fatal(cerr)
			}

			want := `tag "stable" is not on version ` + local.ShortID(first) + " of project demo"
			if !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), want) {
				t.Fatalf("error %v, want ErrNotFound with %q", err, want)
			}

			if got := listVersionsJSON(t, "demo")[0]; got.ID != second || !slices.Contains(got.Tags, "stable") {
				t.Errorf("latest version %+v, want the moved tag stable to stay on it", got)
			}
		})
	}
}

// ambiguousPrefix records unchanged copies of the latest version of the
// project demo through a handle, in this process or through the owner's
// client API, until two of its versions share their first 4 characters,
// and returns those 4 characters. Version IDs are hashes, so that takes a
// few hundred copies.
func ambiguousPrefix(t *testing.T, latest string) string {
	t.Helper()

	s, err := openHandle(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	defer func() {
		if err := s.close(); err != nil {
			t.Fatal(err)
		}
	}()

	p, id, err := projectArg(t.Context(), s, []string{"demo"})
	if err != nil {
		t.Fatal(err)
	}

	seen := map[string]bool{latest[:4]: true}
	for range 5000 {
		res, err := s.CreateVersion(t.Context(), local.CreateVersionRequest{Description: "New version", ProjectID: id, FromVersionID: latest})
		if err != nil {
			t.Fatalf("copying the latest version of %s: %v", p.Name, err)
		}

		latest = res.Version.ID
		if seen[latest[:4]] {
			return latest[:4]
		}

		seen[latest[:4]] = true
	}

	t.Fatal("no two versions share a 4-character prefix")

	return ""
}

// TestVersionAmbiguousPrefix: a prefix that matches several versions is
// refused with ErrAmbiguousVersion, the same message and exit code 1, in
// this process and routed.
func TestVersionAmbiguousPrefix(t *testing.T) {
	var results [2][]commandResult

	for path, routed := range []bool{false, true} {
		dataDir := setupCLI(t)
		if routed {
			startOwnerHelper(t)
		}

		normalize := normalizer(dataDir, os.Getenv(setup.EnvProjectsDir))
		p := createDemo(t, "demo")
		prefix := ambiguousPrefix(t, *p.LatestVersionID)

		for _, args := range [][]string{
			{"project", "version", "show", prefix, "demo"},
			{"project", "version", "show", prefix, "demo", "--manifest"},
			{"project", "version", "tag", prefix, "demo", "--add", "x"},
			{"project", "version", "create", "demo", "-m", "New version", "--from", prefix},
		} {
			stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)

			want := `version ID prefix matches more than one version: "` + prefix + `" matches more than one version of project demo; use more characters`
			if !errors.Is(err, local.ErrAmbiguousVersion) || !strings.Contains(err.Error(), want) || exitCode(err) != 1 {
				t.Fatalf("routed %v: %v: error %v (exit %d), want ErrAmbiguousVersion with %q", routed, args, err, exitCode(err), want)
			}

			results[path] = append(results[path], commandResult{
				stdout: normalize(stdout), stderr: normalize(stderr),
				err: strings.ReplaceAll(normalize(err.Error()), prefix, "<prefix>"), exit: exitCode(err),
			})
		}
	}

	for i := range results[0] {
		if results[0][i] != results[1][i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, results[0][i], results[1][i])
		}
	}
}
