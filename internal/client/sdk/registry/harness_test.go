package registry

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func TestMain(m *testing.M) {
	// Tests never touch the real OS keyring.
	keyring.MockInit()
	os.Exit(m.Run())
}

// openTestDB opens a fresh SQLite file database (not :memory:, whose
// connections would each see a different database), opened as
// setup.OpenDatabase opens the client database, with the tables of sdk/local
// and of this package.
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nebi.db")
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := local.Migrate(db); err != nil {
		t.Fatalf("migrate sdk/local: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
}

// fakePixi stands in for sdk/exec, so the project SDK runs without a pixi
// binary. Lock writes a pixi.lock derived from pixi.toml (fakeLockFor),
// CheckLock reports a stale lock unless pixi.lock is the one Lock would
// write, and Install creates .pixi/envs/default. Each writes a line to the
// job's log.
type fakePixi struct {
	mu sync.Mutex
	// installErr, when set, fails Install.
	installErr error
	// installGate, when set, makes Install wait until it is closed or the
	// job is cancelled. installStarted, when set, receives once per waiting
	// call.
	installGate    chan struct{}
	installStarted chan struct{}
	installCalls   []string
}

// fakeLockFor is the pixi.lock the fake writes, and accepts, for a manifest.
func fakeLockFor(manifest string) string {
	sum := sha256.Sum256([]byte(manifest))
	return fmt.Sprintf("version: 6\n# fake lock for %x\n", sum[:8])
}

func (f *fakePixi) Lock(_ context.Context, dir string, out io.Writer) error {
	fmt.Fprintf(out, "pixi lock: solving %s\n", dir)
	manifest, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile))
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(dir, artifact.LockFile), []byte(fakeLockFor(string(manifest))), 0o644)
}

// fakeStaleLock is the fake's stale-lock error. Like the real runner's, it
// is its own type with a StaleLock method (see local.StaleLockError).
type fakeStaleLock struct{ dir string }

func (e fakeStaleLock) Error() string   { return "lock file is not up to date in " + e.dir }
func (e fakeStaleLock) StaleLock() bool { return true }

func (f *fakePixi) CheckLock(_ context.Context, dir string, out io.Writer) error {
	fmt.Fprintf(out, "pixi lock --check: %s\n", dir)
	manifest, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile))
	if err != nil {
		return err
	}
	lock, err := os.ReadFile(filepath.Join(dir, artifact.LockFile))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	if err != nil || string(lock) != fakeLockFor(string(manifest)) {
		return fmt.Errorf("pixi lock --check: %w", fakeStaleLock{dir})
	}
	return nil
}

func (f *fakePixi) Install(ctx context.Context, dir string, out io.Writer) error {
	f.mu.Lock()
	f.installCalls = append(f.installCalls, dir)
	err, gate, started := f.installErr, f.installGate, f.installStarted
	f.mu.Unlock()
	fmt.Fprintf(out, "pixi install: installing %s\n", dir)
	if gate != nil {
		if started != nil {
			started <- struct{}{}
		}
		select {
		case <-gate:
		case <-ctx.Done():
			return ctx.Err()
		}
	}
	if err != nil {
		return err
	}
	return os.MkdirAll(filepath.Join(dir, ".pixi", "envs", "default"), 0o755)
}

// testEnv is a Service with everything it depends on: the client database,
// a job runner, the project SDK over a fake pixi, an in-memory secret store
// and in-memory registries. The tests of publish, unpublish, import and
// browse run on it, so none of them needs a registry process.
type testEnv struct {
	t           *testing.T
	db          *gorm.DB
	svc         *Service
	local       *local.Service
	runner      *jobs.Memory
	pixi        *fakePixi
	secrets     *memSecrets
	projectsDir string

	mu sync.Mutex
	// registries are the in-memory registries by host; see registry.
	registries map[string]*MemoryRegistry
	// built are the configs the Service built a Registry from, in order.
	built []RegistryConfig
}

// newTestEnv returns a testEnv over a fresh database. mods change the
// Options the Service is built with.
func newTestEnv(t *testing.T, mods ...func(*Options)) *testEnv {
	t.Helper()
	return newTestEnvOn(t, openTestDB(t), mods...)
}

// newTestEnvOn is newTestEnv over db, which openTestDB returned or which is
// built on a pool of one it returned.
func newTestEnvOn(t *testing.T, db *gorm.DB, mods ...func(*Options)) *testEnv {
	t.Helper()
	e := &testEnv{
		t:           t,
		db:          db,
		runner:      jobs.NewMemory(jobs.Options{}),
		pixi:        &fakePixi{},
		secrets:     newMemSecrets(),
		projectsDir: filepath.Join(t.TempDir(), "projects"),
		registries:  map[string]*MemoryRegistry{},
	}
	var err error
	e.local, err = local.New(local.Options{
		DB:          db,
		Jobs:        e.runner,
		Pixi:        e.pixi,
		DataDir:     t.TempDir(),
		ProjectsDir: e.projectsDir,
		Author:      "tester",
		DeleteHooks: []local.DeleteHook{DeletePublications},
	})
	if err != nil {
		t.Fatalf("local.New: %v", err)
	}
	opts := Options{
		DB:      db,
		Local:   e.local,
		Secrets: e.secrets,
		NewRegistry: func(cfg RegistryConfig) (Registry, error) {
			e.mu.Lock()
			e.built = append(e.built, cfg)
			e.mu.Unlock()
			return e.registry(cfg.Host), nil
		},
	}
	for _, mod := range mods {
		mod(&opts)
	}
	if e.svc, err = New(opts); err != nil {
		t.Fatalf("New: %v", err)
	}
	// Registered after every TempDir, so it runs first: jobs stop before
	// the directories they may touch are removed.
	t.Cleanup(func() {
		e.runner.Close()
		e.local.Close()
	})
	return e
}

// registry returns the in-memory registry that stands for host, created on
// first use. The Service's registries with that host are built as it.
func (e *testEnv) registry(host string) *MemoryRegistry {
	e.mu.Lock()
	defer e.mu.Unlock()
	reg, ok := e.registries[host]
	if !ok {
		reg = NewMemoryRegistry()
		e.registries[host] = reg
	}
	return reg
}

// configs returns the configs the Service built a Registry from, in order.
func (e *testEnv) configs() []RegistryConfig {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]RegistryConfig(nil), e.built...)
}

// wait returns the job once it has finished.
func (e *testEnv) wait(job *jobs.Job) jobs.Job {
	e.t.Helper()
	if job == nil {
		e.t.Fatal("wait: nil job")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	got, err := e.runner.Wait(ctx, job.ID)
	if err != nil {
		e.t.Fatalf("waiting for job %s: %v", job.ID, err)
	}
	return got
}

// logs returns the log of a job.
func (e *testEnv) logs(jobID uuid.UUID) string {
	e.t.Helper()
	data, err := e.runner.Logs(jobID)
	if err != nil {
		e.t.Fatalf("logs of job %s: %v", jobID, err)
	}
	return string(data)
}

// testManifest is a pixi.toml for a project called name.
func testManifest(name string) string {
	return fmt.Sprintf("[workspace]\nname = %q\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\npython = \"*\"\n", name)
}

// createProject creates a project called name and waits for its create job,
// so the project has one version. It returns the project and that version.
func (e *testEnv) createProject(name string) (*local.Project, *local.ProjectVersion) {
	e.t.Helper()
	ctx := context.Background()
	p, job, err := e.local.CreateProject(ctx, local.CreateProjectRequest{Name: name, Manifest: testManifest(name)})
	if err != nil {
		e.t.Fatalf("CreateProject(%q): %v", name, err)
	}
	if done := e.wait(job); done.Status != jobs.StatusCompleted {
		e.t.Fatalf("create job of %q ended %s: %s\n%s", name, done.Status, done.Error, e.logs(done.ID))
	}
	v, err := e.local.ResolveVersion(ctx, p.ID, "latest")
	if err != nil {
		e.t.Fatalf("ResolveVersion(%q, latest): %v", name, err)
	}
	return p, v
}

// addRegistry adds a saved registry and returns its record.
func (e *testEnv) addRegistry(req AddRegistryRequest) *RegistrySummary {
	e.t.Helper()
	reg, err := e.svc.AddRegistry(context.Background(), req)
	if err != nil {
		e.t.Fatalf("AddRegistry(%q): %v", req.Name, err)
	}
	return reg
}

// memSecrets is an in-memory SecretStore whose writes can be made to fail.
type memSecrets struct {
	mu        sync.Mutex
	secrets   map[uuid.UUID]string
	setErr    error
	getErr    error
	deleteErr error
	// during, when set, runs at the start of every Set and Delete.
	during func()
}

func newMemSecrets() *memSecrets { return &memSecrets{secrets: map[uuid.UUID]string{}} }

func (m *memSecrets) Set(id uuid.UUID, secret string) error {
	if m.during != nil {
		m.during()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setErr != nil {
		return m.setErr
	}
	m.secrets[id] = secret
	return nil
}

func (m *memSecrets) Get(id uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return "", m.getErr
	}
	s, ok := m.secrets[id]
	if !ok {
		return "", ErrNoSecret
	}
	return s, nil
}

func (m *memSecrets) Delete(id uuid.UUID) error {
	if m.during != nil {
		m.during()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deleteErr != nil {
		return m.deleteErr
	}
	delete(m.secrets, id)
	return nil
}

func (m *memSecrets) Kind() string { return "memory" }

// stored returns the secret kept for id, and whether there is one.
func (m *memSecrets) stored(id uuid.UUID) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.secrets[id]
	return s, ok
}

func (m *memSecrets) count() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.secrets)
}

var errBroken = errors.New("secret store is broken")

// realRegistries makes a testEnv's Service build its registries with the
// package's NewRegistry, the OCI implementation, as it does outside tests.
func realRegistries(o *Options) { o.NewRegistry = nil }

// newTestService returns a Service over a fresh database and an in-memory
// secret store. Its registries are real ones; see realRegistries.
func newTestService(t *testing.T) (*Service, *memSecrets, *gorm.DB) {
	t.Helper()
	e := newTestEnv(t, realRegistries)
	return e.svc, e.secrets, e.db
}

func ptr[T any](v T) *T { return &v }

// commitFailingPool is a test's database connection pool whose
// transactions can be made to fail at commit. The failing commit rolls the
// transaction back and returns errCommit, so the database is left
// unchanged, as after a COMMIT that SQLite refused.
type commitFailingPool struct {
	*sql.DB
	fail atomic.Bool
}

var errCommit = errors.New("commit failed")

func (p *commitFailingPool) BeginTx(ctx context.Context, opts *sql.TxOptions) (gorm.ConnPool, error) {
	tx, err := p.DB.BeginTx(ctx, opts)
	if err != nil {
		return nil, err
	}
	return &commitFailingTx{Tx: tx, fail: p.fail.Load()}, nil
}

type commitFailingTx struct {
	*sql.Tx
	fail bool
}

func (t *commitFailingTx) Commit() error {
	if t.fail {
		_ = t.Tx.Rollback()
		return errCommit
	}
	return t.Tx.Commit()
}

// newCommitFailingService returns a Service whose transactions fail at
// commit once pool.fail is set.
func newCommitFailingService(t *testing.T) (*Service, *memSecrets, *commitFailingPool) {
	t.Helper()
	sqlDB, err := openTestDB(t).DB()
	if err != nil {
		t.Fatalf("sql db: %v", err)
	}
	pool := &commitFailingPool{DB: sqlDB}
	db, err := gorm.Open(&sqlite.Dialector{Conn: pool}, &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	e := newTestEnvOn(t, db, realRegistries)
	return e.svc, e.secrets, pool
}
