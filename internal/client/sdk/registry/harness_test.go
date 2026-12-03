package registry

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

func TestMain(m *testing.M) {
	// Tests never touch the real OS keyring.
	keyring.MockInit()
	os.Exit(m.Run())
}

// openTestDB opens a fresh SQLite file database (not :memory:, whose
// connections would each see a different database).
func openTestDB(t *testing.T) *gorm.DB {
	t.Helper()
	path := filepath.Join(t.TempDir(), "nebi.db")
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(10000)"), &gorm.Config{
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
	if err := Migrate(db); err != nil {
		t.Fatalf("migrate: %v", err)
	}
	return db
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

// newTestService returns a Service over a fresh database and an in-memory
// secret store.
func newTestService(t *testing.T) (*Service, *memSecrets, *gorm.DB) {
	t.Helper()
	db := openTestDB(t)
	secrets := newMemSecrets()
	svc, err := New(Options{DB: db, Secrets: secrets})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return svc, secrets, db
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
	secrets := newMemSecrets()
	svc, err := New(Options{DB: db, Secrets: secrets})
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return svc, secrets, pool
}
