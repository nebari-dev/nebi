package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/zalando/go-keyring"
)

// ownerHelperEnv makes the test binary run as an owner process: it takes
// the owner lock for NEBI_DATA_DIR, serves the client API on loopback with
// fakePixi, publishes its address and token, prints "ready", and exits when
// stdin closes. ownerHelperAPIEnv overrides the client API version it
// publishes, ownerHelperNoKeyringEnv gives it no OS keyring,
// ownerHelperGateEnv gives it a gatedPixi on the gate directory it names,
// and ownerHelperLogEnv names a file it writes its client API log to, at
// debug level.
const (
	ownerHelperEnv          = "NEBI_TEST_CLI_OWNER_HELPER"
	ownerHelperAPIEnv       = "NEBI_TEST_CLI_OWNER_API_VERSION"
	ownerHelperNoKeyringEnv = "NEBI_TEST_CLI_OWNER_NO_KEYRING"
	ownerHelperGateEnv      = "NEBI_TEST_CLI_OWNER_GATE_DIR"
	ownerHelperLogEnv       = "NEBI_TEST_CLI_OWNER_LOG"
	ownerHelperToken        = "helper-token"
)

// gatedPixi is fakePixi whose lock and install wait while the project has
// a gate file: a file in dir named like the project directory, which is the
// project's name for a project at the default path. Before it waits it
// writes "<step> <name>: waiting" to the job's log, and once the gate is
// removed "<step> <name>: released". It stops waiting when the job is
// cancelled. A step fails, after writing "<step> <name>: failing", when
// dir holds a file <name>.fail-<step>.
type gatedPixi struct {
	fakePixi
	dir string
}

func (p gatedPixi) gate(ctx context.Context, projectDir, step string, log io.Writer) error {
	name := filepath.Base(projectDir)
	gate := filepath.Join(p.dir, name)

	if _, err := os.Stat(filepath.Join(p.dir, name+".fail-"+step)); err == nil {
		fmt.Fprintf(log, "%s %s: failing\n", step, name)

		return fmt.Errorf("pixi %s failed", step)
	}

	if _, err := os.Stat(gate); err != nil {
		return nil
	}

	fmt.Fprintf(log, "%s %s: waiting\n", step, name)

	for {
		if _, err := os.Stat(gate); errors.Is(err, fs.ErrNotExist) {
			fmt.Fprintf(log, "%s %s: released\n", step, name)

			return nil
		}

		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
}

func (p gatedPixi) Lock(ctx context.Context, dir string, log io.Writer) error {
	if err := p.gate(ctx, dir, "lock", log); err != nil {
		return err
	}

	return p.fakePixi.Lock(ctx, dir, log)
}

func (p gatedPixi) Install(ctx context.Context, dir string, log io.Writer) error {
	if err := p.gate(ctx, dir, "install", log); err != nil {
		return err
	}

	return p.fakePixi.Install(ctx, dir, log)
}

// CheckLock fails, as pixi failing to run would, when dir holds a file
// <name>.fail-check, and appends a line to pixi.toml, as an edit made while
// the check runs would, when it holds <name>.change-check.
func (p gatedPixi) CheckLock(ctx context.Context, projectDir string, log io.Writer) error {
	name := filepath.Base(projectDir)
	if _, err := os.Stat(filepath.Join(p.dir, name+".fail-check")); err == nil {
		return errors.New("pixi check failed")
	}

	if _, err := os.Stat(filepath.Join(p.dir, name+".change-check")); err == nil {
		f, err := os.OpenFile(filepath.Join(projectDir, artifact.ManifestFile), os.O_APPEND|os.O_WRONLY, 0)
		if err != nil {
			return err
		}

		if _, err := f.WriteString("# changed during the check\n"); err != nil {
			f.Close()

			return err
		}

		return f.Close()
	}

	return p.fakePixi.CheckLock(ctx, projectDir, log)
}

// helperPixi is the owner helper's pixi: a gatedPixi when
// ownerHelperGateEnv names a gate directory, fakePixi otherwise.
func helperPixi() local.PixiRunner {
	if dir := os.Getenv(ownerHelperGateEnv); dir != "" {
		return gatedPixi{dir: dir}
	}

	return fakePixi{}
}

func TestMain(m *testing.M) {
	// Tests never touch the real OS keyring, in this process or in the
	// owner helper.
	keyring.MockInit()
	// A connect to a dummy server without --user is as the OS user, which
	// is dev in every test.
	osUserName = func() (string, error) { return "dev", nil }
	if os.Getenv(ownerHelperNoKeyringEnv) != "" {
		keyring.MockInitWithError(errors.New("no keyring in this test"))
	}

	if os.Getenv(ownerHelperEnv) != "" {
		if err := runOwnerHelper(); err != nil {
			fmt.Fprintln(os.Stderr, "owner helper:", err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	os.Exit(m.Run())
}

func runOwnerHelper() error {
	dataDir, err := setup.DataDir()
	if err != nil {
		return err
	}

	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		return err
	}
	defer owner.Release()

	info := jobs.OwnerInfo{Kind: jobs.OwnerWeb, NebiVersion: "test", ClientAPIVersion: api.ClientAPIVersion}
	if v := os.Getenv(ownerHelperAPIEnv); v != "" {
		info.ClientAPIVersion = v
	}

	if err := owner.Publish(info); err != nil {
		return err
	}

	db, err := setup.OpenDatabase(filepath.Join(dataDir, setup.DatabaseFile))
	if err != nil {
		return err
	}

	sqlDB, err := db.DB()
	if err != nil {
		return err
	}
	defer sqlDB.Close()

	if err := local.Migrate(db); err != nil {
		return err
	}

	if err := registry.Migrate(db); err != nil {
		return err
	}

	if err := sdkserver.Migrate(db); err != nil {
		return err
	}

	runner := jobs.NewMemory(jobs.Options{ErrorCode: apiconv.JobError})
	defer runner.Close()

	svc, err := local.New(local.Options{DB: db, Jobs: runner, Pixi: helperPixi(), DataDir: dataDir, ProjectsDir: setup.ProjectsDir(),
		DeleteHooks:         []local.DeleteHook{registry.DeletePublications, sdkserver.DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{sdkserver.CheckVersionDelete, registry.CheckVersionDelete},
		VersionHooks:        []local.VersionHook{registry.MovePublications, sdkserver.VersionChanged}})
	if err != nil {
		return err
	}
	defer svc.Close()

	secrets, _ := setup.OpenSecretStore(dataDir)

	regs, err := registry.New(registry.Options{DB: db, Local: svc, Secrets: secrets})
	if err != nil {
		return err
	}

	// The publications a push sends, as boot adapts them.
	published := func(ctx context.Context, projectID uuid.UUID) ([]sdkserver.PublishedRef, error) {
		pubs, err := regs.ListPublications(ctx, projectID)
		if err != nil {
			return nil, err
		}

		var out []sdkserver.PublishedRef

		for _, p := range pubs {
			if p.Status == registry.PublicationPublished {
				out = append(out, sdkserver.PublishedRef{VersionID: p.VersionID, Host: p.Host, Repository: p.Repository, Tag: p.Tag, Digest: p.Digest})
			}
		}

		return out, nil
	}

	conn, err := sdkserver.New(sdkserver.Options{DB: db, Local: svc, Secrets: secrets, Publications: published})
	if err != nil {
		return err
	}

	logOut := io.Discard
	if path := os.Getenv(ownerHelperLogEnv); path != "" {
		f, err := os.Create(path)
		if err != nil {
			return err
		}
		defer f.Close()

		logOut = f
	}

	logger := slog.New(slog.NewTextHandler(logOut, &slog.HandlerOptions{Level: slog.LevelDebug}))
	slog.SetDefault(logger)

	h, err := server.New(server.Options{Service: svc, Jobs: runner, Registries: regs, Server: conn,
		Version: server.VersionInfo{NebiVersion: "test"}, Logger: logger})
	if err != nil {
		return err
	}

	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return err
	}

	// The requests' context is cancelled at shutdown, as the app's is.
	requestCtx, cancelRequests := context.WithCancel(context.Background())
	defer cancelRequests()

	srv := &http.Server{BaseContext: func(net.Listener) context.Context { return requestCtx }, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+ownerHelperToken {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusUnauthorized)
			_ = json.NewEncoder(w).Encode(api.ErrorResponse{Error: api.ErrorBody{Code: api.CodeUnauthorized, Message: "unauthorized"}})

			return
		}
		h.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 10 * time.Second, ErrorLog: slog.NewLogLogger(logger.Handler(), slog.LevelWarn)}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	info.Address, info.Token = ln.Addr().String(), ownerHelperToken
	if err := owner.Publish(info); err != nil {
		return err
	}

	fmt.Println("ready")
	_, _ = io.Copy(io.Discard, os.Stdin)

	// Stop as the app does (internal/client/boot): stop accepting, cancel
	// the requests in flight, and let them answer.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()

	stopped := make(chan struct{})
	go func() {
		_ = srv.Shutdown(shutdownCtx)
		close(stopped)
	}()
	cancelRequests()
	<-stopped

	return nil
}

// startOwnerHelper starts a second process that owns the test's data
// directory and serves the client API, and waits until it is ready. env is
// added to the process environment. It stops when the test ends, or when
// the returned stop is called: as the app stops, or, with kill, at once,
// as an app that dies does.
func startOwnerHelper(t *testing.T, env ...string) (stop func(kill bool)) {
	t.Helper()

	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(append(os.Environ(), ownerHelperEnv+"=1"), env...)
	cmd.Stderr = os.Stderr

	stdin, err := cmd.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}

	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}

	// Wait closes stdout, so it runs only once the helper is told to stop.
	var reap sync.Once
	done := make(chan struct{})

	stop = func(kill bool) {
		if kill {
			_ = cmd.Process.Kill()
		}
		_ = stdin.Close()

		reap.Do(func() {
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
		})

		select {
		case <-done:
		case <-time.After(timeout):
			_ = cmd.Process.Kill()
			<-done
		}
	}
	t.Cleanup(func() { stop(false) })

	ready := make(chan bool, 1)
	go func() {
		sc := bufio.NewScanner(stdout)
		ready <- sc.Scan() && sc.Text() == "ready"
		_, _ = io.Copy(io.Discard, stdout)
	}()

	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("the owner helper did not start")
		}
	case <-time.After(timeout):
		t.Fatal("the owner helper did not get ready")
	}

	return stop
}

// commandResult is what a command printed and returned, with what differs
// between two data directories (paths, IDs, times) left out, and the code
// the process exits with.
type commandResult struct {
	stdout, stderr, err string
	exit                int
}

// exitCode is the code the nebi process exits with when its command
// returns err, as Execute's caller is told to: 0 with no error, Code for an
// *ExitError, 1 for any other error.
func exitCode(err error) int {
	var exitErr *ExitError

	switch {
	case err == nil:
		return 0
	case errors.As(err, &exitErr):
		return exitErr.Code
	default:
		return 1
	}
}

// runScript runs the same project commands against the projects in the
// test's data directory and returns what each printed. The text outputs
// hold paths, IDs and times, which differ between runs; normalize replaces
// them.
func runScript(t *testing.T, normalize func(string) string) []commandResult {
	t.Helper()

	scripts := [][]string{
		{"project", "create", "alpha", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first"},
		{"project", "create", "beta", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--install"},
		{"project", "create", "alpha", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
		{"project", "list"},
		{"project", "show", "alpha"},
		{"project", "rename", "alpha", "beta"},
		{"project", "rename", "alpha", "gamma"},
		{"project", "show", "alpha"},
		{"project", "delete", "gamma"},
		{"project", "delete", "beta", "--delete-files", "--force"},
		{"project", "list"},
	}

	out := make([]commandResult, len(scripts))
	for i, args := range scripts {
		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)

		r := commandResult{stdout: normalize(stdout), stderr: normalize(stderr), exit: exitCode(err)}
		if err != nil {
			r.err = normalize(err.Error())
		}

		out[i] = r
	}

	return out
}

// normalizer replaces the data directory, projects directory, UUIDs,
// version IDs and times in command output.
func normalizer(dataDir, projectsDir string) func(string) string {
	return func(s string) string {
		s = strings.ReplaceAll(s, projectsDir, "<projects>")
		s = strings.ReplaceAll(s, dataDir, "<data>")
		s = uuidPattern.ReplaceAllString(s, "<uuid>")
		s = shortVersionPattern.ReplaceAllString(s, "<version>")
		s = datePattern.ReplaceAllString(s, "<time>")

		return s
	}
}

// TestProjectCommandsRouted: while an app owns the database, every project
// command goes through its client API, in a second process, and prints the
// same output, returns the same errors and exit codes, as when it runs in
// this process.
func TestProjectCommandsRouted(t *testing.T) {
	// In this process.
	dataDir := setupCLI(t)
	inProcess := runScript(t, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)))

	// Through a second process that owns another data directory.
	dataDir = setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	startOwnerHelper(t)

	routed := runScript(t, normalizer(dataDir, projectsDir))

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	// The commands did their work, and the expected errors happened.
	wantErr := map[int]string{2: "name is already taken", 5: "name is already taken", 7: "not found"}
	for i, r := range routed {
		if want, ok := wantErr[i]; ok != (r.err != "") || !strings.Contains(r.err, want) {
			t.Errorf("command %d: error %q, want %q", i, r.err, want)
		}
	}

	if last := routed[len(routed)-1]; last.stderr == "" || !strings.Contains(last.stderr, "No tracked projects") {
		t.Errorf("the last list printed %+v, want no projects", last)
	}

	// The routed commands never opened this process's database: the helper
	// owns it. The data directory holds the helper's database, and the
	// helper still holds the lock.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// TestProjectCommandsRoutedErrorsAreTyped: an error from the client API
// matches the SDK's error with errors.Is, as on the in-process path.
func TestProjectCommandsRoutedErrorsAreTyped(t *testing.T) {
	setupCLI(t)
	startOwnerHelper(t)

	createDemo(t, "demo")
	createDemo(t, "other")

	_, _, err := runCLI(t, "project", "rename", "demo", "other")
	if !errors.Is(err, local.ErrNameTaken) {
		t.Errorf("rename to a taken name: error %v, want ErrNameTaken", err)
	}

	if _, _, err := runCLI(t, "project", "show", "nosuch"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("show of a missing project: error %v, want ErrNotFound", err)
	}

	if _, _, err := runCLI(t, "project", "create", "third", "-d", "First version", "--from-file", writeManifest(t, "[workspace]\nchannels = [\"conda-forge\"]\n")); !errors.Is(err, local.ErrNoPlatform) {
		t.Errorf("create with no platform: error %v, want ErrNoPlatform", err)
	}
}

func writeManifest(t *testing.T, content string) string {
	t.Helper()

	path := filepath.Join(t.TempDir(), "pixi.toml")
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}

	return path
}

// TestProjectCommandsVersionMismatch: a CLI and an owner whose client API
// versions do not work together fail at once, before anything is sent,
// with a message that names both versions and what to upgrade.
func TestProjectCommandsVersionMismatch(t *testing.T) {
	major, minor, ok := parseAPIVersion(api.ClientAPIVersion)
	if !ok {
		t.Fatalf("api.ClientAPIVersion %q", api.ClientAPIVersion)
	}

	tests := []struct {
		name, owner, upgrade string
	}{
		{"older major", fmt.Sprintf("%d.%d", major-1, minor), "upgrade nebi-web"},
		{"newer major", fmt.Sprintf("%d.0", major+1), "upgrade this nebi CLI"},
		{"unreadable", "v9", "upgrade this nebi CLI"},
	}
	if minor > 0 {
		tests = append(tests, struct{ name, owner, upgrade string }{"older minor", fmt.Sprintf("%d.%d", major, minor-1), "upgrade nebi-web"})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := setupCLI(t)
			startOwnerHelper(t, ownerHelperAPIEnv+"="+tt.owner)

			ctx, cancel := context.WithTimeout(t.Context(), timeout)
			defer cancel()

			_, _, _, err := runCLIFull(t, ctx, strings.NewReader(""), "project", "list")
			if !errors.Is(err, ErrIncompatibleOwner) {
				t.Fatalf("error %v, want ErrIncompatibleOwner", err)
			}

			for _, want := range []string{fmt.Sprintf("%q", tt.owner), fmt.Sprintf("%q", api.ClientAPIVersion), tt.upgrade} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("error %q, want %q", err, want)
				}
			}

			if _, err := os.Stat(filepath.Join(dataDir, setup.DatabaseFile)); err != nil {
				t.Errorf("the helper's database: %v", err)
			}
		})
	}
}

func TestCheckClientAPIVersion(t *testing.T) {
	major, minor, _ := parseAPIVersion(api.ClientAPIVersion)

	for _, v := range []string{api.ClientAPIVersion, fmt.Sprintf("%d.%d", major, minor+1)} {
		if err := checkClientAPIVersion(jobs.OwnerInfo{Kind: jobs.OwnerDesktop, PID: 1, ClientAPIVersion: v}); err != nil {
			t.Errorf("owner %s: %v, want it to work with %s", v, err, api.ClientAPIVersion)
		}
	}

	for _, v := range []string{"", "2", "2.x", "-1.0", fmt.Sprintf("%d.0", major+1)} {
		if err := checkClientAPIVersion(jobs.OwnerInfo{Kind: jobs.OwnerDesktop, PID: 1, ClientAPIVersion: v}); !errors.Is(err, ErrIncompatibleOwner) {
			t.Errorf("owner %q: %v, want ErrIncompatibleOwner", v, err)
		}
	}
}

// TestCodeErrorsCoverProjectCodes: every project error code the server
// can return matches its SDK error on the routed path.
func TestCodeErrorsCoverProjectCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeNotFound: local.ErrNotFound, api.CodeInvalidName: local.ErrInvalidName,
		api.CodeNoPlatform: local.ErrNoPlatform, api.CodeInvalidManifest: local.ErrInvalidManifest,
		api.CodeInvalidTag: local.ErrInvalidTag, api.CodeInvalidPath: local.ErrInvalidPath,
		api.CodeNameTaken: local.ErrNameTaken, api.CodePathTaken: local.ErrPathTaken,
		api.CodePathNotEmpty: local.ErrPathNotEmpty, api.CodeProtectedPath: local.ErrProtectedPath,
		api.CodeProjectBusy: local.ErrProjectBusy,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}
}

var (
	uuidPattern         = regexp.MustCompile(`[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}`)
	shortVersionPattern = regexp.MustCompile(`\b[0-9a-f]{7,64}\b`)
	datePattern         = regexp.MustCompile(`\d{4}-\d{2}-\d{2}[ T]\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})?`)
)
