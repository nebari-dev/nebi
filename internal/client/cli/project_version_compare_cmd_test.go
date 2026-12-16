package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// compareScriptErrors are the steps of runCompareScript that fail, with
// the error they match on both paths and a part of their message.
var compareScriptErrors = map[int]struct {
	is   error
	text string
}{
	12: {local.ErrNotFound, `project version compare failed: not found: no tag or version "nosuch" in project demo`},
	13: {local.ErrInvalidRequest, `project version compare failed: invalid request: "abc" is too short`},
	14: {local.ErrInvalidRequest, "project version compare failed: invalid request: name a version by tag or ID"},
}

// runCompareScript records three versions of a project and compares them
// every way the command can, with each refusal. It returns what each step
// printed and returned, normalized, and its error.
func runCompareScript(t *testing.T, normalize func(string) string) ([]commandResult, []error) {
	t.Helper()

	projectsDir := os.Getenv(setup.EnvProjectsDir)
	demoDir := filepath.Join(projectsDir, "demo")
	resolved := realPath(projectsDir)
	normalizeAll := func(s string) string { return normalize(strings.ReplaceAll(s, resolved, projectsDir)) }

	manifestA, lockA := readFixture(t, "v7-pixi-0.82.1")
	manifestB, lockB := readFixture(t, "v7-pixi-0.86.0-two-envs")
	compare := func(args ...string) func() []string {
		return cmdArgs(append([]string{"project", "version", "compare"}, args...)...)
	}
	// byID names the versions tagged a and b by a prefix and a full ID,
	// read when the step runs.
	byID := func(flags ...string) func() []string {
		return func() []string {
			list := listVersionsJSON(t, "demo")

			return append([]string{"project", "version", "compare", "demo", list[1].ID[:6], list[0].ID}, flags...)
		}
	}

	script := []versionStep{
		/* 0 */ {args: cmdArgs("project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first")},
		/* 1 */ {prepare: func() { writeProjectFiles(t, demoDir, manifestA, lockA) },
			args: cmdArgs("project", "version", "create", "demo", "-m", "a", "--tag", "a")},
		/* 2 */ {prepare: func() { writeProjectFiles(t, demoDir, manifestB, lockB) },
			args: cmdArgs("project", "version", "create", "demo", "-m", "b", "--tag", "b")},
		/* 3 */ {args: compare("demo", "a", "b")},
		/* 4 */ {args: compare("demo", "a", "b", "--json")},
		/* 5 */ {args: compare("demo", "a", "b", "--requested")},
		/* 6 */ {args: compare("demo", "a", "b", "--platform", "osx-arm64")},
		/* 7 */ {args: compare("demo", "a", "b", "--platform", "win-64")},
		// The first version's lock is the fake pixi's placeholder.
		/* 8 */ {args: compare("demo", "first", "a")},
		/* 9 */ {args: compare("demo", "latest", "a")},
		/* 10 */ {args: compare("demo", "b", "latest")},
		/* 11 */ {args: byID("--json")},
		/* 12 */ {args: compare("demo", "nosuch", "b")},
		/* 13 */ {args: compare("demo", "a", "abc")},
		/* 14 */ {args: compare("demo", "a", "")},
		// Without a project, the project whose directory holds the current
		// directory.
		/* 15 */ {args: compare("a", "b", "--requested"), inDir: func() string { return demoDir }},
	}

	results := make([]commandResult, len(script))
	errs := make([]error, len(script))

	for i, step := range script {
		if step.prepare != nil {
			step.prepare()
		}

		if step.inDir != nil {
			t.Chdir(step.inDir())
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

// rawCompare returns the body of GET /projects/{id}/compare of the
// process that owns dataDir, as it sent it.
func rawCompare(t *testing.T, dataDir string, projectID, base, to string) []byte {
	t.Helper()

	q := url.Values{"base": {base}, "to": {to}}

	resp, err := ownerClient(t, dataDir).do(t.Context(), http.MethodGet, "/projects/"+projectID+"/compare?"+q.Encode(), nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}

	return body
}

// sameJSON fails the test unless a and b are the same JSON document.
func sameJSON(t *testing.T, what string, a, b []byte) {
	t.Helper()

	var x, y any
	if err := json.Unmarshal(a, &x); err != nil {
		t.Fatalf("%s: %q: %v", what, a, err)
	}

	if err := json.Unmarshal(b, &y); err != nil {
		t.Fatalf("%s: %q: %v", what, b, err)
	}

	if !reflect.DeepEqual(x, y) {
		t.Errorf("%s: the documents differ:\n%s\n%s", what, a, b)
	}
}

// TestVersionCompareCommandRouted: the command prints the same output and
// returns the same errors and exit codes in this process and routed
// through an app's client API, and its --json is the endpoint's document.
func TestVersionCompareCommandRouted(t *testing.T) {
	var results [2][]commandResult

	for path, routed := range []bool{false, true} {
		dataDir := setupCLI(t)
		if routed {
			startOwnerHelper(t)
		}

		res, errs := runCompareScript(t, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)))
		results[path] = res

		for i, r := range res {
			want, ok := compareScriptErrors[i]
			if ok != (r.err != "") || !strings.Contains(r.err, want.text) {
				t.Errorf("routed %v: command %d: error %q, want %q", routed, i, r.err, want.text)
			}

			if wantExit := map[bool]int{false: 0, true: 1}[ok]; r.exit != wantExit {
				t.Errorf("routed %v: command %d: exit code %d, want %d", routed, i, r.exit, wantExit)
			}

			if want.is != nil && !errors.Is(errs[i], want.is) {
				t.Errorf("routed %v: command %d: error %v does not match %v", routed, i, errs[i], want.is)
			}
		}

		// The JSON, before normalizing replaces the IDs and long numbers
		// in it: the comparison of the files of a and b, with their IDs.
		list := listVersionsJSON(t, "demo")
		a, b := list[1].ID, list[0].ID
		stdout, _ := mustRun(t, "project", "version", "compare", "demo", "a", "b", "--json")

		var c api.VersionComparison
		if err := json.Unmarshal([]byte(stdout), &c); err != nil || c.BaseVersionID != a || c.ToVersionID != b {
			t.Fatalf("routed %v: --json: %v %+v", routed, err, c)
		}

		byID, _ := mustRun(t, "project", "version", "compare", "demo", a[:6], b, "--json")
		sameJSON(t, "by ID and by tag", []byte(byID), []byte(stdout))

		manifestA, lockA := readFixture(t, "v7-pixi-0.82.1")
		manifestB, lockB := readFixture(t, "v7-pixi-0.86.0-two-envs")

		want, err := artifact.Compare(artifact.Side{Manifest: manifestA, Lock: lockA}, artifact.Side{Manifest: manifestB, Lock: lockB})
		if err != nil {
			t.Fatal(err)
		}

		var parts map[string]json.RawMessage
		if err := json.Unmarshal([]byte(stdout), &parts); err != nil {
			t.Fatal(err)
		}

		wantJSON, err := json.Marshal(want)
		if err != nil {
			t.Fatal(err)
		}

		var wantParts map[string]json.RawMessage
		if err := json.Unmarshal(wantJSON, &wantParts); err != nil {
			t.Fatal(err)
		}

		for _, part := range []string{"requested", "resolved"} {
			sameJSON(t, fmt.Sprintf("routed %v: %s", routed, part), parts[part], wantParts[part])
		}

		// Through a running app, --json is the endpoint's body.
		if routed {
			p := showProject(t, "demo")
			sameJSON(t, "the endpoint and --json", rawCompare(t, dataDir, p.ID, "a", "b"), []byte(stdout))
		}
	}

	inProcess, routed := results[0], results[1]
	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	r := routed
	// The default output: the two versions, the requested part, then each
	// environment and platform.
	wantFields(t, "compare", r[3].stdout, true, "Base:", "<version>")
	wantFields(t, "compare", r[3].stdout, true, "To:", "<version>")
	wantFields(t, "compare", r[3].stdout, false, "Requested", "packages:")
	wantFields(t, "compare", r[3].stdout, true, "CHANGE", "PACKAGE", "KIND", "BASE", "TO")
	wantContains(t, "compare", r[3].stdout, "The pixi.toml files also differ in what is not compared here",
		"\nResolved packages:\n", "default on linux-64: ", "test on linux-64: only in the pixi.lock of the to version")
	wantFields(t, "compare", r[3].stdout, true, "CHANGE", "NAME", "KIND", "BASE", "TO")
	// --requested stops before the resolved part, with or without a
	// project.
	for _, i := range []int{5, 15} {
		if strings.Contains(r[i].stdout, "Resolved packages:") || !strings.Contains(r[i].stdout, "Requested packages:") {
			t.Errorf("command %d: --requested printed %q", i, r[i].stdout)
		}
	}
	// One platform.
	if strings.Contains(r[6].stdout, "on linux-64") || !strings.Contains(r[6].stdout, "default on osx-arm64: ") {
		t.Errorf("--platform osx-arm64 printed %q", r[6].stdout)
	}
	wantContains(t, "a platform neither lock holds", r[7].stdout, "Neither version's pixi.lock holds platform win-64.")
	// A lock that cannot be read: the side, why, and the requested part.
	wantContains(t, "an unreadable lock", r[8].stdout, "Requested packages: 4 added",
		"The pixi.lock of the base version could not be read (invalid_lock): ", "The resolved packages are not compared.")
	// A version with itself.
	wantContains(t, "the same version", r[10].stdout, "Requested packages: 0 added, 0 removed, 0 changed, ")
	wantContains(t, "the same version", r[10].stdout, "default on linux-64: 0 added, 0 removed, 0 changed, ", "download size unchanged")
	// The same comparison by a prefix and a full ID as by the tags.
	if r[11].stdout != r[4].stdout {
		t.Errorf("by ID:\n%s\nby tag:\n%s", r[11].stdout, r[4].stdout)
	}
}

// TestVersionCompareUsage: arguments and flags the command cannot run
// are refused before anything is opened.
func TestVersionCompareUsage(t *testing.T) {
	setupCLI(t)

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"project", "version", "compare", "latest"}, "accepts between 2 and 3 arg(s)"},
		{[]string{"project", "version", "compare", "demo", "a", "b", "c"}, "accepts between 2 and 3 arg(s)"},
		{[]string{"project", "version", "compare", "a", "b", "--requested", "--json"}, "none of the others can be"},
		{[]string{"project", "version", "compare", "a", "b", "--requested", "--platform", "linux-64"}, "none of the others can be"},
	} {
		_, printed, err := runCLI(t, tt.args...)
		if err == nil || !strings.Contains(err.Error(), tt.want) || exitCode(err) != 1 {
			t.Errorf("%v: error %v (exit %d), want %q", tt.args, err, exitCode(err), tt.want)
		}

		if !strings.Contains(printed, "Usage:") {
			t.Errorf("%v printed no usage: %q", tt.args, printed)
		}
	}
}

// A version on the server only can be either side of a comparison, the
// same on both paths, with no request to the server; one whose files no
// refresh has fetched is refused with files_not_fetched.
func TestVersionCompareServerOnly(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeDummy)
	manifest, lock := readFixture(t, "v7-pixi-0.86.0-two-envs")
	created := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

	var results [2][]commandResult

	for path, routed := range []bool{false, true} {
		dataDir := setupServerPath(t, routed)
		p := createDemo(t, "demo")
		mustRun(t, "server", "connect", si.URL())

		first := *p.LatestVersionID
		teammate := artifact.VersionID(artifact.VersionInputs{Base: &first, Manifest: manifest, Lock: lock, Author: "bob", CreatedAt: created})
		later := strings.Repeat("e", 64)

		db, err := setup.OpenDatabase(filepath.Join(dataDir, setup.DatabaseFile))
		if err != nil {
			t.Fatal(err)
		}

		var conn sdkserver.Connection
		if err := db.First(&conn).Error; err != nil {
			t.Fatal(err)
		}

		link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: uuid.MustParse(p.ID), ServerURL: conn.URL, ServerProjectID: uuid.NewString(),
			ServerProjectName: "demo", Status: "ok", LatestVersionID: &later}
		rows := []sdkserver.ServerVersion{
			{LinkID: link.ID, ID: first, ContentHash: "sha-a", Author: "me", CreatedAt: created, PushedBy: "me", PushedAt: created},
			{LinkID: link.ID, ID: teammate, BaseVersionID: &first, ContentHash: "sha-b", Author: "bob", CreatedAt: created, PushedBy: "bob", PushedAt: created, Manifest: manifest, Lock: lock},
			{LinkID: link.ID, ID: later, BaseVersionID: &teammate, ContentHash: "sha-c", Author: "bob", CreatedAt: created, PushedBy: "bob", PushedAt: created},
		}

		for _, row := range []any{&link, &rows, &sdkserver.ServerTag{LinkID: link.ID, Name: "theirs", VersionID: &teammate}} {
			if err := db.Create(row).Error; err != nil {
				t.Fatal(err)
			}
		}

		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}

		normalize := normalizer(dataDir, os.Getenv(setup.EnvProjectsDir))
		before := si.requests.Load()

		var res []commandResult

		for _, args := range [][]string{
			{"project", "version", "compare", "demo", "latest", "theirs", "--requested"},
			{"project", "version", "compare", "demo", teammate[:8], "latest", "--platform", "osx-arm64"},
			{"project", "version", "compare", "demo", "theirs", teammate, "--json"},
			{"project", "version", "compare", "demo", "latest", later[:10]},
			{"project", "version", "compare", "demo", later, "theirs"},
		} {
			stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)

			r := commandResult{stdout: normalize(stdout), stderr: normalize(stderr), exit: exitCode(err)}
			if err != nil {
				r.err = normalize(err.Error())
			}

			res = append(res, r)

			if wantErr := strings.Contains(strings.Join(args, " "), later[:10]); wantErr != errors.Is(err, sdkserver.ErrFilesNotFetched) {
				t.Errorf("routed %v: %v: error %v", routed, args, err)
			}
		}

		if n := si.requests.Load() - before; n != 0 {
			t.Errorf("routed %v: the commands made %d requests to the server", routed, n)
		}

		results[path] = res
	}

	for i := range results[0] {
		if results[0][i] != results[1][i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, results[0][i], results[1][i])
		}
	}

	r := results[1]
	wantContains(t, "requested", r[0].stdout, "Requested packages: ")
	wantContains(t, "resolved", r[1].stdout, "The pixi.lock of the to version could not be read (invalid_lock): ")
	wantContains(t, "the same version", r[2].stdout, `"base_version_id": "<version>"`)
	wantContains(t, "not fetched", r[3].err, "version <version> is on the server only; refresh the project to fetch its pixi.toml and pixi.lock")
}
