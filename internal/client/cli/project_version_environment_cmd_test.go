package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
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

// lockFixtures is the directory of the pixi.lock files real pixi releases
// wrote (see its README), as an absolute path: the scripts change the
// current directory.
var lockFixtures = func() string {
	dir, err := filepath.Abs("../../artifact/testdata/locks")
	if err != nil {
		panic(err)
	}

	return dir
}()

// readFixture returns a fixture's pixi.toml and pixi.lock.
func readFixture(t *testing.T, name string) (manifest, lock string) {
	t.Helper()

	return readFile(t, filepath.Join(lockFixtures, name, artifact.ManifestFile)), readFile(t, filepath.Join(lockFixtures, name, artifact.LockFile))
}

// writeProjectFiles puts pixi.toml and pixi.lock in a project directory, for
// 'nebi project version create' to record.
func writeProjectFiles(t *testing.T, dir, manifest, lock string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(dir, artifact.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, artifact.LockFile), []byte(lock), 0o644); err != nil {
		t.Fatal(err)
	}
}

// environmentScriptErrors are the steps of runEnvironmentScript that fail,
// with the error they match on both paths (nil for one of this package's
// own) and a part of their message.
var environmentScriptErrors = map[int]struct {
	is   error
	text string
}{
	8:  {local.ErrNotFound, `project version show failed: not found: the pixi.lock of version <version> has no platform "win-64"; it has linux-64, osx-arm64`},
	9:  {artifact.ErrInvalidLock, "project version show failed: pixi.lock of version <version>: invalid pixi.lock: environments is missing or not a mapping"},
	11: {artifact.ErrUnsupportedLockVersion, "project version show failed: pixi.lock of version <version>: unsupported pixi.lock version 5: nebi reads versions 6 and 7"},
	12: {local.ErrNotFound, `project version show failed: not found: no tag or version "nosuch" in project demo`},
	13: {local.ErrInvalidRequest, `project version show failed: invalid request: "abc" is too short`},
	15: {errFileExists, "project version download failed: file already exists: demo-<version>.zip; remove it or name another file with -o"},
	17: {errFileExists, "project version download failed: file already exists: <projects>/downloads/fx.zip; remove it or name another file with -o"},
	18: {local.ErrNotFound, `project version download failed: not found: no tag or version "nosuch" in project demo`},
}

// runEnvironmentScript runs the specification, packages and download
// commands, with each refusal, against the test's data directory. It
// returns what each printed and returned, normalized, and its error.
func runEnvironmentScript(t *testing.T, normalize func(string) string) ([]commandResult, []error) {
	t.Helper()

	projectsDir := os.Getenv(setup.EnvProjectsDir)
	demoDir := filepath.Join(projectsDir, "demo")
	downloads := filepath.Join(projectsDir, "downloads")
	resolved := realPath(projectsDir)
	normalizeAll := func(s string) string { return normalize(strings.ReplaceAll(s, resolved, projectsDir)) }

	manifest, lock := readFixture(t, "v7-pixi-0.82.1")
	show := func(args ...string) func() []string {
		return cmdArgs(append([]string{"project", "version", "show"}, args...)...)
	}
	download := func(args ...string) func() []string {
		return cmdArgs(append([]string{"project", "version", "download"}, args...)...)
	}

	script := []versionStep{
		/* 0 */ {args: cmdArgs("project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first")},
		/* 1 */ {prepare: func() { writeProjectFiles(t, demoDir, manifest+"\n[tasks]\nhello = \"echo hi\"\n", lock) },
			args: cmdArgs("project", "version", "create", "demo", "-m", "fixture", "--tag", "fx")},
		/* 2 */ {args: show("fx", "demo", "--spec")},
		/* 3 */ {args: show("fx", "demo", "--spec", "--json")},
		/* 4 */ {args: show("first", "demo", "--spec")},
		/* 5 */ {args: show("fx", "demo", "--packages")},
		/* 6 */ {args: show("fx", "demo", "--packages", "--json")},
		/* 7 */ {args: show("fx", "demo", "--packages", "--platform", "osx-arm64")},
		/* 8 */ {args: show("fx", "demo", "--packages", "--platform", "win-64")},
		// The first version's lock is the fake pixi's placeholder.
		/* 9 */ {args: show("first", "demo", "--packages")},
		/* 10 */ {prepare: func() { writeProjectFiles(t, demoDir, manifest, strings.Replace(lock, "version: 7", "version: 5", 1)) },
			args: cmdArgs("project", "version", "create", "demo", "-m", "old", "--tag", "old")},
		/* 11 */ {args: show("old", "demo", "--packages")},
		/* 12 */ {args: show("nosuch", "demo", "--spec")},
		/* 13 */ {args: show("abc", "demo", "--packages")},
		/* 14 */ {args: download("fx", "demo"), inDir: func() string { return downloads }},
		/* 15 */ {args: download("fx", "demo")},
		/* 16 */ {args: download("fx", "demo", "-o", filepath.Join(downloads, "fx.zip"))},
		/* 17 */ {args: download("latest", "demo", "-o", filepath.Join(downloads, "fx.zip"))},
		/* 18 */ {args: download("nosuch", "demo", "-o", filepath.Join(downloads, "nosuch.zip"))},
		// Without a project, the project whose directory holds the current
		// directory.
		/* 19 */ {args: show("fx", "--spec"), inDir: func() string { return demoDir }},
		/* 20 */ {args: download("fx", "-o", filepath.Join(downloads, "here.zip"))},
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

// wantArchiveOf fails the test unless the zip at path is the archive of
// the version of the project demo that ref names, byte for byte.
func wantArchiveOf(t *testing.T, path, ref string) {
	t.Helper()

	var v api.Version
	if err := json.Unmarshal([]byte(mustShow(t, ref, "--json")), &v); err != nil {
		t.Fatal(err)
	}

	var want bytes.Buffer
	if err := artifact.WriteArchive(&want, mustShow(t, ref, "--manifest"), mustShow(t, ref, "--lock"), v.CreatedAt); err != nil {
		t.Fatal(err)
	}

	if got := readFile(t, path); got != want.String() {
		t.Errorf("%s is not the archive of version %s", path, local.ShortID(v.ID))
	}

	unzipTest(t, path)
}

// unzipTest runs unzip -t on the zip at path, when unzip is installed.
func unzipTest(t *testing.T, path string) {
	t.Helper()

	unzip, err := exec.LookPath("unzip")
	if err != nil {
		t.Log("unzip is not installed; the archive is compared byte for byte only")

		return
	}

	if out, err := exec.Command(unzip, "-t", path).CombinedOutput(); err != nil || !strings.Contains(string(out), "No errors detected") {
		t.Errorf("unzip -t %s: %v\n%s", path, err, out)
	}
}

// wantNoPartialFiles fails the test unless dir holds exactly the files
// named: no temporary file of a download is left behind.
func wantNoPartialFiles(t *testing.T, dir string, names ...string) {
	t.Helper()

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}

	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}

	if strings.Join(got, " ") != strings.Join(names, " ") {
		t.Errorf("%s holds %v, want %v", dir, got, names)
	}
}

// TestVersionEnvironmentCommandsRouted: the specification, packages and
// download commands print the same output and return the same errors and
// exit codes in this process and routed through an app's client API.
func TestVersionEnvironmentCommandsRouted(t *testing.T) {
	var results [2][]commandResult

	for path, routed := range []bool{false, true} {
		dataDir := setupCLI(t)
		if routed {
			startOwnerHelper(t)
		}

		projectsDir := os.Getenv(setup.EnvProjectsDir)
		res, errs := runEnvironmentScript(t, normalizer(dataDir, projectsDir))
		results[path] = res

		for i, r := range res {
			want, ok := environmentScriptErrors[i]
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

		// Each download is the version's archive, byte for byte; the
		// refused ones left no file behind.
		downloads := filepath.Join(projectsDir, "downloads")
		fx := listVersionsJSON(t, "demo")[1].ID
		wantArchiveOf(t, filepath.Join(downloads, "demo-"+fx[:7]+".zip"), "fx")
		wantArchiveOf(t, filepath.Join(downloads, "fx.zip"), "fx")
		wantArchiveOf(t, filepath.Join(downloads, "here.zip"), "fx")
		wantNoPartialFiles(t, downloads, "demo-"+fx[:7]+".zip", "fx.zip", "here.zip")

		// The JSON, before normalizing replaces the long numbers in it.
		var spec api.VersionSpec
		if err := json.Unmarshal([]byte(mustShow(t, "fx", "--spec", "--json")), &spec); err != nil || spec.VersionID != fx || spec.Name != "lock-fixture" || len(spec.UnreadTables) != 1 {
			t.Errorf("routed %v: --spec --json: %v %+v", routed, err, spec)
		}

		var pkgs api.VersionPackages
		if err := json.Unmarshal([]byte(mustShow(t, "fx", "--packages", "--json")), &pkgs); err != nil || pkgs.VersionID != fx || pkgs.LockVersion != 7 ||
			len(pkgs.Packages) != 2 || !pkgs.Packages[0].DownloadSizeIsLowerBound {
			t.Errorf("routed %v: --packages --json: %v %+v", routed, err, pkgs)
		}
	}

	inProcess, routed := results[0], results[1]
	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	wantFields(t, "spec", routed[2].stdout, true, "Version:", "<version>")
	wantFields(t, "spec", routed[2].stdout, true, "Name:", "lock-fixture")
	wantFields(t, "spec", routed[2].stdout, true, "Platforms:", "linux-64,", "osx-arm64")
	wantFields(t, "spec", routed[2].stdout, true, "Channels:", "conda-forge")
	wantFields(t, "spec", routed[2].stdout, true, "PACKAGE", "KIND", "SPEC")
	wantFields(t, "spec", routed[2].stdout, true, "python", "conda", "3.12.*", "channel=conda-forge")
	wantFields(t, "spec", routed[2].stdout, true, "six", "pypi", ">=1.16")
	wantFields(t, "spec", routed[2].stdout, true, "Not", "shown:", "tasks")
	wantFields(t, "spec of an empty version", routed[4].stdout, true, "Packages:", "-")
	wantFields(t, "packages", routed[5].stdout, true, "Lock", "format:", "7")
	wantFields(t, "packages", routed[5].stdout, false, "default", "on", "linux-64:", "25", "packages,", "at", "least")
	wantFields(t, "packages", routed[5].stdout, true, "NAME", "VERSION", "BUILD", "KIND", "FROM", "SIZE")
	wantFields(t, "packages", routed[5].stdout, false, "python", "3.12.16", "h5f976f7_0_cpython", "conda", "conda-forge")
	wantFields(t, "packages", routed[5].stdout, true, "six", "1.17.0", "-", "pypi", "https://pypi.org/simple", "-")
	wantFields(t, "packages", routed[5].stdout, false, "idna", "3.10", "-", "pypi", "git+https://github.com/kjd/idna.git?tag=v3.10#<version>", "-")
	wantFields(t, "packages", routed[5].stdout, false, "localpkg", "-", "-", "pypi", "./localpkg", "-")
	wantContains(t, "packages of one platform", routed[7].stdout, "default on osx-arm64:")

	if strings.Contains(routed[7].stdout, "default on linux-64") {
		t.Errorf("--platform osx-arm64 printed linux-64:\n%s", routed[7].stdout)
	}

	wantContains(t, "download", routed[14].stderr, `Wrote pixi.toml and pixi.lock of version <version> of project "demo" to demo-<version>.zip`)
	wantContains(t, "download -o", routed[16].stderr, `Wrote pixi.toml and pixi.lock of version <version> of project "demo" to <projects>/downloads/fx.zip`)
	wantFields(t, "spec in the project directory", routed[19].stdout, true, "Name:", "lock-fixture")
}

// TestVersionEnvironmentUsage: flag combinations the commands cannot run
// are refused before anything is opened.
func TestVersionEnvironmentUsage(t *testing.T) {
	setupCLI(t)

	for _, tt := range []struct {
		args []string
		want string
	}{
		{[]string{"project", "version", "show", "latest", "--platform", "linux-64"}, "--platform needs --packages"},
		{[]string{"project", "version", "show", "latest", "--spec", "--platform", "linux-64"}, "--platform needs --packages"},
		{[]string{"project", "version", "show", "latest", "--spec", "--packages"}, "none of the others can be"},
		{[]string{"project", "version", "show", "latest", "--spec", "--manifest"}, "none of the others can be"},
		{[]string{"project", "version", "show", "latest", "--packages", "--lock"}, "none of the others can be"},
		{[]string{"project", "version", "show", "latest", "--json", "--lock"}, "none of the others can be"},
		{[]string{"project", "version", "download", "latest", "-o", "-"}, "the archive is written to a file only"},
		{[]string{"project", "version", "download", "latest", "-o", ""}, "-o needs a file name"},
		{[]string{"project", "version", "download"}, "accepts between 1 and 2 arg(s)"},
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

// failingArchive is a handle whose archive fails after the first bytes, as
// a download cut short or interrupted does.
type failingArchive struct {
	handle
}

var errCutShort = errors.New("the connection was cut")

func (f failingArchive) WriteVersionArchive(_ context.Context, _ uuid.UUID, _ string, w io.Writer) (versionArchive, error) {
	_, _ = w.Write([]byte("PK\x03\x04 a part of a zip"))

	return versionArchive{}, errCutShort
}

// interruptedArchive is a handle whose archive write ends ctx (cancel)
// once the first bytes are in the temporary file, as a Ctrl-C during a
// download does. The write itself goes on: in this process nothing stops
// it, and the owner's answer may already be read.
type interruptedArchive struct {
	handle
	cancel context.CancelFunc
	// parts are the files in the download's directory when ctx ended.
	dir   string
	parts []string
}

func (a *interruptedArchive) WriteVersionArchive(ctx context.Context, id uuid.UUID, ref string, w io.Writer) (versionArchive, error) {
	return a.handle.WriteVersionArchive(ctx, id, ref, writerFunc(func(p []byte) (int, error) {
		n, err := w.Write(p)
		if a.parts == nil && n > 0 {
			entries, _ := os.ReadDir(a.dir)
			for _, e := range entries {
				a.parts = append(a.parts, e.Name())
			}

			a.cancel()
		}

		return n, err
	}))
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(p []byte) (int, error) { return f(p) }

// A download that fails partway, or is interrupted after it wrote a part
// of the archive, leaves no file, at -o or anywhere in its directory. On
// both paths.
func TestVersionDownloadLeavesNoPartialFile(t *testing.T) {
	for _, routed := range []bool{false, true} {
		t.Run(map[bool]string{false: "in process", true: "routed"}[routed], func(t *testing.T) {
			setupCLI(t)
			if routed {
				startOwnerHelper(t)
			}

			createDemo(t, "demo")

			s, err := openHandle(t.Context(), io.Discard)
			if err != nil {
				t.Fatal(err)
			}

			defer func() {
				if cerr := s.close(); cerr != nil {
					t.Fatal(cerr)
				}
			}()

			dir := t.TempDir()
			err = runProjectVersionDownload(t.Context(), failingArchive{s}, "latest", []string{"demo"}, filepath.Join(dir, "out.zip"))

			if !errors.Is(err, errCutShort) {
				t.Fatalf("error %v, want the archive's", err)
			}

			wantNoPartialFiles(t, dir)

			// The same, interrupted once a part of the archive is written.
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()

			interrupted := &interruptedArchive{handle: s, cancel: cancel, dir: dir}
			err = runProjectVersionDownload(ctx, interrupted, "latest", []string{"demo"}, filepath.Join(dir, "out.zip"))

			if !errors.Is(err, context.Canceled) {
				t.Errorf("an interrupted download: error %v, want context.Canceled", err)
			}

			if len(interrupted.parts) != 1 || !strings.HasSuffix(interrupted.parts[0], ".zip.part") {
				t.Fatalf("when the download was interrupted, %s held %v, want its temporary file", dir, interrupted.parts)
			}

			wantNoPartialFiles(t, dir)
		})
	}
}

// A version on the server only: its specification, packages and archive
// are read from the copy of the server's line, the same on both paths,
// with no request to the server; one whose files no refresh has fetched
// is refused with files_not_fetched.
func TestVersionEnvironmentServerOnly(t *testing.T) {
	si := newStandIn(t, apigen.AuthTypeDummy)
	manifest, lock := readFixture(t, "v7-pixi-0.86.0-two-envs")
	created := time.Date(2026, 12, 10, 8, 0, 0, 0, time.UTC)

	var results [2][]commandResult

	for path, routed := range []bool{false, true} {
		dataDir := setupServerPath(t, routed)
		p := createDemo(t, "demo")
		mustRun(t, "server", "connect", si.URL())

		// The copy, as a refresh writes it: the version here, a
		// teammate's version with its files, and one whose files no
		// refresh has fetched.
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

		downloads := t.TempDir()
		normalize := normalizer(dataDir, os.Getenv(setup.EnvProjectsDir))
		before := si.requests.Load()

		var res []commandResult

		for _, args := range [][]string{
			{"project", "version", "show", "theirs", "demo", "--spec"},
			{"project", "version", "show", teammate[:8], "demo", "--packages", "--platform", "osx-arm64"},
			{"project", "version", "download", "theirs", "demo", "-o", filepath.Join(downloads, "theirs.zip")},
			{"project", "version", "show", later[:10], "demo", "--spec"},
			{"project", "version", "download", later, "demo", "-o", filepath.Join(downloads, "later.zip")},
		} {
			stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)

			r := commandResult{stdout: normalize(stdout), stderr: normalize(strings.ReplaceAll(stderr, downloads, "<downloads>")), exit: exitCode(err)}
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

		var want bytes.Buffer
		if err := artifact.WriteArchive(&want, manifest, lock, created); err != nil {
			t.Fatal(err)
		}

		if got := readFile(t, filepath.Join(downloads, "theirs.zip")); got != want.String() {
			t.Errorf("routed %v: the archive is not the teammate's version's", routed)
		}

		wantNoPartialFiles(t, downloads, "theirs.zip")
		results[path] = res
	}

	for i := range results[0] {
		if results[0][i] != results[1][i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, results[0][i], results[1][i])
		}
	}

	r := results[1]
	wantFields(t, "spec", r[0].stdout, true, "Name:", "lock-fixture")
	wantContains(t, "packages", r[1].stdout, "default on osx-arm64:", "test on osx-arm64:")
	wantContains(t, "download", r[2].stderr, `Wrote pixi.toml and pixi.lock of version <version> of project "demo" to <downloads>/theirs.zip`)
	wantContains(t, "not fetched", r[3].err, "version <version> is on the server only; refresh the project to fetch its pixi.toml and pixi.lock")
}

// TestCodeErrorsCoverEnvironmentCodes: every error code of the
// specification, packages and archive matches its error on the routed path.
func TestCodeErrorsCoverEnvironmentCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeInvalidLock: artifact.ErrInvalidLock, api.CodeUnsupportedLockVersion: artifact.ErrUnsupportedLockVersion,
		api.CodeFilesNotFetched: sdkserver.ErrFilesNotFetched, api.CodeInvalidManifest: artifact.ErrInvalid,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}

	if err := error(&APIError{Code: api.CodeInvalidManifest}); !errors.Is(err, local.ErrInvalidManifest) {
		t.Error("invalid_manifest no longer matches local.ErrInvalidManifest")
	}
}
