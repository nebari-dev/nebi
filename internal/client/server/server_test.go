package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	sdkexec "github.com/nebari-dev/nebi/internal/client/sdk/exec"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// fakePixi is a PixiRunner for a Service whose projects these tests never
// install. Its Lock writes a placeholder lock file, so a create job
// completes.
type fakePixi struct{}

func (fakePixi) Lock(_ context.Context, dir string, _ io.Writer) error {
	return os.WriteFile(filepath.Join(dir, artifact.LockFile), []byte("version: 6\n"), 0o644)
}
func (fakePixi) Install(context.Context, string, io.Writer) error   { return nil }
func (fakePixi) CheckLock(context.Context, string, io.Writer) error { return nil }

// testOptions returns Options with a real Service over a fresh database.
func testOptions(t *testing.T) Options {
	t.Helper()
	return testOptionsWith(t, jobs.Options{})
}

// testOptionsWith is testOptions with a runner built from runnerOpts.
func testOptionsWith(t *testing.T, runnerOpts jobs.Options) Options {
	t.Helper()
	return testOptionsWithPixi(t, runnerOpts, fakePixi{})
}

// testOptionsWithPixi is testOptionsWith with pixi as the Service's runner.
func testOptionsWithPixi(t *testing.T, runnerOpts jobs.Options, pixi local.PixiRunner) Options {
	t.Helper()
	return testOptionsFull(t, runnerOpts, pixi, secrets.NewMemoryStore(secrets.KindKeyring), nil)
}

// testOptionsFull is testOptionsWithPixi with the registry SDK's secret
// store and NewRegistry. A nil newRegistry means the SDK's own.
func testOptionsFull(t *testing.T, runnerOpts jobs.Options, pixi local.PixiRunner,
	secretStore secrets.Store, newRegistry func(registry.RegistryConfig) (registry.Registry, error)) Options {
	t.Helper()
	opts, _ := testOptionsDB(t, runnerOpts, pixi, secretStore, newRegistry)
	return opts
}

// testOptionsDB is testOptionsFull that also returns the database, for a
// test that writes rows no SDK call can, such as a stored version from
// before a check.
func testOptionsDB(t *testing.T, runnerOpts jobs.Options, pixi local.PixiRunner,
	secretStore secrets.Store, newRegistry func(registry.RegistryConfig) (registry.Registry, error)) (Options, *gorm.DB) {
	t.Helper()
	// Opened as setup.OpenDatabase opens the client database: a publish
	// job writes its rows while the request that started it still writes,
	// and without the busy timeout one of them fails with SQLITE_BUSY.
	db, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "nebi-client.db")+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)&_txlock=immediate"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	if err := local.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := registry.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := sdkserver.Migrate(db); err != nil {
		t.Fatal(err)
	}
	// The runner classifies a failed job's error as the app's does.
	if runnerOpts.ErrorCode == nil {
		runnerOpts.ErrorCode = apiconv.JobError
	}
	runner := jobs.NewMemory(runnerOpts)
	t.Cleanup(runner.Close)
	svc, err := local.New(local.Options{DB: db, Jobs: runner, Pixi: pixi, DataDir: t.TempDir(), ProjectsDir: t.TempDir(),
		DeleteHooks:         []local.DeleteHook{registry.DeletePublications, sdkserver.DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{sdkserver.CheckVersionDelete, registry.CheckVersionDelete},
		VersionHooks:        []local.VersionHook{registry.MovePublications, sdkserver.VersionChanged}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	regs, err := registry.New(registry.Options{DB: db, Local: svc, Secrets: secretStore, NewRegistry: newRegistry})
	if err != nil {
		t.Fatal(err)
	}
	// The publications a push sends, from sdk/registry, as boot adapts
	// them.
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
	conn, err := sdkserver.New(sdkserver.Options{DB: db, Local: svc, Secrets: secretStore, Publications: published})
	if err != nil {
		t.Fatal(err)
	}
	return Options{Service: svc, Jobs: runner, Registries: regs, Server: conn,
		Logger: testLogger(), Version: VersionInfo{NebiVersion: "1.2.3", Commit: "abc123"}}, db
}

func testLogger() *slog.Logger { return slog.New(slog.NewTextHandler(io.Discard, nil)) }

func newHandler(t *testing.T, opts Options) http.Handler {
	t.Helper()
	h, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return h
}

func do(h http.Handler, method, path string, edit ...func(*http.Request)) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, path, nil)
	for _, e := range edit {
		e(req)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func decodeError(t *testing.T, rec *httptest.ResponseRecorder) api.ErrorBody {
	t.Helper()
	var resp api.ErrorResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &resp); err != nil {
		t.Fatalf("error body %q is not an ErrorResponse: %v", rec.Body, err)
	}
	if resp.Error.Code == "" || resp.Error.Message == "" || resp.Error.Details == nil {
		t.Fatalf("error body %q lacks code, message or details", rec.Body)
	}
	return resp.Error
}

// withBody sets the request's JSON body.
func withBody(body string) func(*http.Request) {
	return func(r *http.Request) {
		r.Body = io.NopCloser(strings.NewReader(body))
		r.ContentLength = int64(len(body))
		r.Header.Set("Content-Type", "application/json")
	}
}

func decodeResponse[T any](t *testing.T, rec *httptest.ResponseRecorder, status int) T {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d, body %s", rec.Code, status, rec.Body)
	}
	var v T
	if err := json.Unmarshal(rec.Body.Bytes(), &v); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return v
}

func wantError(t *testing.T, rec *httptest.ResponseRecorder, status int, code string) api.ErrorBody {
	t.Helper()
	if rec.Code != status {
		t.Fatalf("status %d, want %d %s, body %s", rec.Code, status, code, rec.Body)
	}
	body := decodeError(t, rec)
	if body.Code != code {
		t.Fatalf("code %s, want %s: %s", body.Code, code, body.Message)
	}
	return body
}

func TestNewRequiresDependencies(t *testing.T) {
	full := testOptions(t)
	for name, edit := range map[string]func(*Options){
		"service":    func(o *Options) { o.Service = nil },
		"jobs":       func(o *Options) { o.Jobs = nil },
		"registries": func(o *Options) { o.Registries = nil },
		"server":     func(o *Options) { o.Server = nil },
		"version":    func(o *Options) { o.Version.NebiVersion = "" },
	} {
		opts := full
		edit(&opts)
		if _, err := New(opts); err == nil {
			t.Errorf("New without %s succeeded", name)
		}
	}
}

func TestVersion(t *testing.T) {
	h := newHandler(t, testOptions(t))
	rec := do(h, http.MethodGet, "/api/v1/version")
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /version = %d %s", rec.Code, rec.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"nebi_version": "1.2.3", "commit": "abc123", "client_api_version": api.ClientAPIVersion, "mode": "local"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Fatalf("GET /version = %v, want %v", got, want)
	}
	if rec.Header().Get("Cache-Control") != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", rec.Header().Get("Cache-Control"))
	}
}

func TestClientAPIVersionIsMajorMinor(t *testing.T) {
	var major, minor int
	if n, err := fmt.Sscanf(api.ClientAPIVersion, "%d.%d", &major, &minor); n != 2 || err != nil ||
		fmt.Sprintf("%d.%d", major, minor) != api.ClientAPIVersion {
		t.Fatalf("api.ClientAPIVersion %q is not major.minor", api.ClientAPIVersion)
	}
}

type fakePicker struct {
	path string
	err  error
}

func (p fakePicker) PickFolder(context.Context) (string, error) { return p.path, p.err }

type fakeWindow struct {
	shown int
	err   error
}

func (w *fakeWindow) Show(context.Context) error {
	if w.err != nil {
		return w.err
	}
	w.shown++
	return nil
}

func TestCapabilitiesAndPickFolder(t *testing.T) {
	t.Run("no picker", func(t *testing.T) {
		h := newHandler(t, testOptions(t))
		rec := do(h, http.MethodGet, "/api/v1/capabilities")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"folder_picker":false,"save_file":false,"allowed_origins":[],"platform":"`+sdkexec.Platform()+`"}` {
			t.Fatalf("GET /capabilities = %d %s", rec.Code, rec.Body)
		}
		rec = do(h, http.MethodPost, "/api/v1/desktop/pick-folder")
		if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeFolderPickerUnavailable {
			t.Fatalf("POST /desktop/pick-folder without a picker = %d %s", rec.Code, rec.Body)
		}
		rec = do(h, http.MethodPost, "/api/v1/desktop/show-window")
		if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeWindowUnavailable {
			t.Fatalf("POST /desktop/show-window without a window = %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("picker", func(t *testing.T) {
		opts := testOptions(t)
		opts.FolderPicker = fakePicker{path: "/home/me/projects"}
		h := newHandler(t, opts)
		rec := do(h, http.MethodGet, "/api/v1/capabilities")
		if strings.TrimSpace(rec.Body.String()) != `{"folder_picker":true,"save_file":false,"allowed_origins":[],"platform":"`+sdkexec.Platform()+`"}` {
			t.Fatalf("GET /capabilities = %s", rec.Body)
		}
		rec = do(h, http.MethodPost, "/api/v1/desktop/pick-folder")
		if rec.Code != http.StatusOK || strings.TrimSpace(rec.Body.String()) != `{"path":"/home/me/projects"}` {
			t.Fatalf("POST /desktop/pick-folder = %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("cancelled", func(t *testing.T) {
		opts := testOptions(t)
		opts.FolderPicker = fakePicker{}
		rec := do(newHandler(t, opts), http.MethodPost, "/api/v1/desktop/pick-folder")
		if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
			t.Fatalf("POST /desktop/pick-folder after cancel = %d %q", rec.Code, rec.Body)
		}
	})

	t.Run("picker fails", func(t *testing.T) {
		opts := testOptions(t)
		opts.FolderPicker = fakePicker{err: errors.New("secret internal detail")}
		rec := do(newHandler(t, opts), http.MethodPost, "/api/v1/desktop/pick-folder")
		body := decodeError(t, rec)
		if rec.Code != http.StatusInternalServerError || body.Code != api.CodeInternal || strings.Contains(rec.Body.String(), "secret") {
			t.Fatalf("POST /desktop/pick-folder with a failing picker = %d %s", rec.Code, rec.Body)
		}
	})

	t.Run("window", func(t *testing.T) {
		opts := testOptions(t)
		w := &fakeWindow{}
		opts.Window = w
		rec := do(newHandler(t, opts), http.MethodPost, "/api/v1/desktop/show-window")
		if rec.Code != http.StatusNoContent || w.shown != 1 {
			t.Fatalf("POST /desktop/show-window = %d, shown %d times", rec.Code, w.shown)
		}
	})

	// The desktop window answers this error while it is still opening or
	// after it has closed; the router passes it on as it is.
	t.Run("window not ready", func(t *testing.T) {
		opts := testOptions(t)
		opts.Window = &fakeWindow{err: &Error{Status: http.StatusServiceUnavailable, Code: api.CodeWindowNotReady,
			Message: "the desktop window is not open"}}
		rec := do(newHandler(t, opts), http.MethodPost, "/api/v1/desktop/show-window")
		if body := decodeError(t, rec); rec.Code != http.StatusServiceUnavailable || body.Code != api.CodeWindowNotReady {
			t.Fatalf("POST /desktop/show-window before the window opened = %d %s", rec.Code, rec.Body)
		}
	})
}

// Unknown routes and methods answer in the error format, not net/http's
// plain text.
func TestRouterErrors(t *testing.T) {
	h := newHandler(t, testOptions(t))
	rec := do(h, http.MethodGet, "/api/v1/nothing-here")
	if rec.Code != http.StatusNotFound || decodeError(t, rec).Code != api.CodeNotFound {
		t.Fatalf("unknown route = %d %s", rec.Code, rec.Body)
	}
	rec = do(h, http.MethodDelete, "/api/v1/version")
	if rec.Code != http.StatusMethodNotAllowed || decodeError(t, rec).Code != api.CodeMethodNotAllowed {
		t.Fatalf("wrong method = %d %s", rec.Code, rec.Body)
	}
	if rec.Header().Get("Allow") != "GET" {
		t.Errorf("Allow = %q, want GET", rec.Header().Get("Allow"))
	}
	if rec := do(h, http.MethodHead, "/api/v1/version"); rec.Code != http.StatusOK {
		t.Errorf("HEAD /version = %d", rec.Code)
	}
}

func TestRouterRecoversPanics(t *testing.T) {
	r := newRouter(testLogger(), errorMap{})
	r.handle(http.MethodGet, "/boom", func(http.ResponseWriter, *http.Request) error { panic("boom") })
	rec := do(r, http.MethodGet, "/api/v1/boom")
	if rec.Code != http.StatusInternalServerError || decodeError(t, rec).Code != api.CodeInternal {
		t.Fatalf("panicking handler = %d %s", rec.Code, rec.Body)
	}
}

// A request cancelled because its client went away answers as any error
// does, but is not logged as a server error; a real one is.
func TestRouterDoesNotLogCancelledRequests(t *testing.T) {
	var logs strings.Builder
	r := newRouter(slog.New(slog.NewTextHandler(&logs, nil)), errorMap{})
	r.handle(http.MethodGet, "/wait", func(_ http.ResponseWriter, req *http.Request) error {
		<-req.Context().Done()
		return fmt.Errorf("picking: %w", req.Context().Err())
	})
	r.handle(http.MethodGet, "/fail", func(http.ResponseWriter, *http.Request) error {
		return context.Canceled // not this request's: a real failure
	})
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	rec := do(r, http.MethodGet, "/api/v1/wait", func(req *http.Request) { *req = *req.WithContext(ctx) })
	if rec.Code != http.StatusInternalServerError || logs.Len() != 0 {
		t.Fatalf("cancelled request = %d, logged %q; want 500 and no log", rec.Code, logs.String())
	}
	do(r, http.MethodGet, "/api/v1/fail")
	if !strings.Contains(logs.String(), "client API request failed") {
		t.Fatalf("a server error was not logged: %q", logs.String())
	}
}

func TestRouterRefusesDuplicateRoute(t *testing.T) {
	r := newRouter(testLogger(), errorMap{})
	h := func(http.ResponseWriter, *http.Request) error { return nil }
	r.handle(http.MethodGet, "/x", h)
	r.handle(http.MethodPost, "/x", h) // another method on the same path is fine
	defer func() {
		if recover() == nil {
			t.Fatal("registering GET /x twice did not panic")
		}
	}()
	r.handle(http.MethodGet, "/x", h)
}

// A handler returns an SDK error, wrapped; the router writes the status and
// code errorTable gives it, with the error's text and details.
func TestRouterMapsErrors(t *testing.T) {
	busy := &local.BusyError{ProjectID: uuid.New(), JobIDs: []uuid.UUID{uuid.New(), uuid.New()}}
	r := newRouter(testLogger(), newErrorMap([]errorMapping{
		{Err: local.ErrNameTaken, Status: http.StatusConflict, Code: "name_taken"},
		{Err: local.ErrProjectBusy, Status: http.StatusConflict, Code: "project_busy",
			Details: func(err error) map[string]any {
				var b *local.BusyError
				if errors.As(err, &b) {
					return map[string]any{"job_ids": b.JobIDs}
				}
				return nil
			}},
	}))
	r.handle(http.MethodPost, "/things", func(http.ResponseWriter, *http.Request) error {
		return fmt.Errorf("creating thing: %w", local.ErrNameTaken)
	})
	r.handle(http.MethodDelete, "/things/{id}", func(http.ResponseWriter, *http.Request) error {
		return fmt.Errorf("deleting: %w", busy)
	})

	rec := do(r, http.MethodPost, "/api/v1/things")
	body := decodeError(t, rec)
	if rec.Code != http.StatusConflict || body.Code != "name_taken" || body.Message != "creating thing: project name is already taken" ||
		len(body.Details) != 0 {
		t.Fatalf("name taken = %d %s", rec.Code, rec.Body)
	}
	if !strings.Contains(rec.Body.String(), `"details":{}`) {
		t.Errorf("empty details are not {} in %s", rec.Body)
	}

	rec = do(r, http.MethodDelete, "/api/v1/things/"+uuid.NewString())
	body = decodeError(t, rec)
	if rec.Code != http.StatusConflict || body.Code != "project_busy" {
		t.Fatalf("busy = %d %s", rec.Code, rec.Body)
	}
	ids, _ := body.Details["job_ids"].([]any)
	if len(ids) != 2 || ids[0] != busy.JobIDs[0].String() || ids[1] != busy.JobIDs[1].String() {
		t.Fatalf("busy details = %v, want the job IDs %v", body.Details, busy.JobIDs)
	}
}

func TestErrorMapResolve(t *testing.T) {
	specific := errors.New("specific")
	general := fmt.Errorf("general: %w", specific)
	m := newErrorMap([]errorMapping{
		{Err: general, Status: http.StatusConflict, Code: "general"},
		{Err: specific, Status: http.StatusUnprocessableEntity, Code: "specific"},
	})
	for name, tc := range map[string]struct {
		err    error
		status int
		code   string
		msg    string
	}{
		"exact":   {specific, http.StatusUnprocessableEntity, "specific", "specific"},
		"wrapped": {fmt.Errorf("op: %w", specific), http.StatusUnprocessableEntity, "specific", "op: specific"},
		// The first mapping that matches wins: general wraps specific, so
		// general's error matches general first.
		"first match": {general, http.StatusConflict, "general", "general: specific"},
		"joined":      {errors.Join(errors.New("other"), specific), http.StatusUnprocessableEntity, "specific", "other\nspecific"},
		"api error": {&Error{Status: http.StatusTeapot, Code: "teapot", Message: "short and stout"},
			http.StatusTeapot, "teapot", "short and stout"},
		"unknown": {errors.New("disk on fire at /secret/path"), http.StatusInternalServerError, api.CodeInternal, "internal error"},
	} {
		t.Run(name, func(t *testing.T) {
			status, body := m.resolve(tc.err)
			if status != tc.status || body.Code != tc.code || body.Message != tc.msg || body.Details == nil {
				t.Fatalf("resolve(%v) = %d %+v, want %d %s %q", tc.err, status, body, tc.status, tc.code, tc.msg)
			}
		})
	}
}

func TestNewErrorMapRefusesInvalidMappings(t *testing.T) {
	sentinel := errors.New("x")
	valid := errorMapping{Err: sentinel, Status: 400, Code: "a"}
	for name, mappings := range map[string][]errorMapping{
		"nil error":     {{Status: 400, Code: "x"}},
		"status 200":    {{Err: sentinel, Status: 200, Code: "x"}},
		"status 600":    {{Err: sentinel, Status: 600, Code: "x"}},
		"empty code":    {{Err: sentinel, Status: 400}},
		"code case":     {{Err: sentinel, Status: 400, Code: "NameTaken"}},
		"code dash":     {{Err: sentinel, Status: 400, Code: "name-taken"}},
		"code trailing": {{Err: sentinel, Status: 400, Code: "name_"}},
		// errorTable lists each error once, even with the same mapping.
		"listed twice": {valid, valid},
		"other status": {valid, {Err: sentinel, Status: 409, Code: "a"}},
	} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recover() == nil {
					t.Fatalf("newErrorMap(%+v) did not panic", mappings)
				}
			}()
			newErrorMap(mappings)
		})
	}
}

// errorTable is valid, and maps an SDK error that several resources return
// once for all of them.
func TestErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	for _, err := range []error{
		fmt.Errorf("%w: project x", local.ErrNotFound),
		fmt.Errorf("%w: version 3", local.ErrNotFound),
	} {
		if status, body := m.resolve(err); status != http.StatusNotFound || body.Code != api.CodeNotFound || body.Message != err.Error() {
			t.Fatalf("resolve(%v) = %d %+v, want 404 %s", err, status, body, api.CodeNotFound)
		}
	}
}
