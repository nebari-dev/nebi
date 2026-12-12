// Package coretest runs tests of the server against both database
// drivers, as part 1 of https://github.com/nebari-dev/nebi/issues/737 sets
// up. Tests of internal/server/core, internal/server/api and the parts
// after them use it for every test that touches the database:
//
//	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
//		t.Parallel()
//		svc, db := d.Service(t, core.Options{Now: clock})
//		...
//	})
//
// SQLite always runs. Postgres runs when NEBI_TEST_POSTGRES_DSN is set to
// a connection string of a user that may create databases, and is a
// failure, not a skip, when NEBI_TEST_POSTGRES_REQUIRED is set and it
// cannot run. CI sets both. Each run gets a new, empty database, which is
// removed when the test ends, so tests can run in parallel.
package coretest

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
)

// The environment variables of the Postgres run.
const (
	// PostgresDSNEnv is a connection string of a Postgres user that may
	// create and drop databases.
	PostgresDSNEnv = "NEBI_TEST_POSTGRES_DSN"
	// PostgresRequiredEnv, set to any value, makes a missing or unusable
	// PostgresDSNEnv a test failure.
	PostgresRequiredEnv = "NEBI_TEST_POSTGRES_REQUIRED"
)

// Database is a new, empty database of one driver, removed when the test
// that made it ends.
type Database struct {
	// Options open the database with core.Open.
	Options core.DatabaseOptions
}

// EachDriver runs fn as a subtest for each driver, named after it:
// "sqlite", then "postgres". The Postgres subtest is skipped when
// PostgresDSNEnv is not set, unless PostgresRequiredEnv is.
func EachDriver(t *testing.T, fn func(t *testing.T, d Database)) {
	t.Helper()
	t.Run(string(core.DriverSQLite), func(t *testing.T) {
		fn(t, Database{Options: core.DatabaseOptions{
			Driver: core.DriverSQLite,
			DSN:    filepath.Join(t.TempDir(), "nebi-server.db"),
		}})
	})
	t.Run(string(core.DriverPostgres), func(t *testing.T) {
		fn(t, newPostgresDatabase(t))
	})
}

// Open opens the database with core.Open and closes it when the test ends.
// It creates no table.
func (d Database) Open(t testing.TB) *gorm.DB {
	t.Helper()
	db, err := core.Open(d.Options)
	if err != nil {
		t.Fatalf("opening the %s test database: %v", d.Options.Driver, err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	return db
}

// Migrated opens the database and runs core.Migrate on it.
func (d Database) Migrated(t testing.TB) *gorm.DB {
	t.Helper()
	db := d.Open(t)
	if err := core.Migrate(context.Background(), db); err != nil {
		t.Fatalf("migrating the %s test database: %v", d.Options.Driver, err)
	}
	return db
}

// Service returns a Service over the migrated database, with opts.DB set
// to it, and the database handle, for a test to insert and read rows
// directly.
func (d Database) Service(t testing.TB, opts core.Options) (*core.Service, *gorm.DB) {
	t.Helper()
	opts.DB = d.Migrated(t)
	svc, err := core.New(opts)
	if err != nil {
		t.Fatalf("core.New: %v", err)
	}
	return svc, opts.DB
}

// PostgresRequired says whether PostgresRequiredEnv is set.
func PostgresRequired() bool {
	return os.Getenv(PostgresRequiredEnv) != ""
}

// newPostgresDatabase creates a database for the test on the server of
// PostgresDSNEnv and drops it when the test ends.
func newPostgresDatabase(t *testing.T) Database {
	t.Helper()
	dsn := os.Getenv(PostgresDSNEnv)
	if dsn == "" {
		if PostgresRequired() {
			t.Fatalf("%s is set, so the Postgres run is required, but %s is empty", PostgresRequiredEnv, PostgresDSNEnv)
		}
		t.Skipf("set %s to run against Postgres", PostgresDSNEnv)
	}
	admin, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatalf("connecting to %s: %v", PostgresDSNEnv, err)
	}
	defer func() { _ = admin.Close() }()

	b := make([]byte, 8)
	_, _ = rand.Read(b)
	name := "nebi_test_" + hex.EncodeToString(b)
	if _, err := admin.Exec("CREATE DATABASE " + name); err != nil {
		t.Fatalf("creating a Postgres test database through %s: %v", PostgresDSNEnv, err)
	}
	// Registered before any handle to the database is opened, so it runs
	// after they are closed. FORCE ends a connection a test left open.
	t.Cleanup(func() {
		admin, err := sql.Open("pgx", dsn)
		if err != nil {
			t.Errorf("dropping Postgres test database %s: %v", name, err)
			return
		}
		defer func() { _ = admin.Close() }()
		if _, err := admin.Exec("DROP DATABASE IF EXISTS " + name + " WITH (FORCE)"); err != nil {
			t.Errorf("dropping Postgres test database %s: %v", name, err)
		}
	})
	testDSN, err := withDatabase(dsn, name)
	if err != nil {
		t.Fatal(err)
	}
	return Database{Options: core.DatabaseOptions{Driver: core.DriverPostgres, DSN: testDSN}}
}

// withDatabase returns dsn with its database set to name, for both forms
// of a Postgres connection string. In the keyword=value form a later
// keyword wins.
func withDatabase(dsn, name string) (string, error) {
	if strings.HasPrefix(dsn, "postgres://") || strings.HasPrefix(dsn, "postgresql://") {
		u, err := url.Parse(dsn)
		if err != nil {
			return "", err
		}
		u.Path = "/" + name
		u.RawPath = ""
		return u.String(), nil
	}
	return dsn + " dbname=" + name, nil
}
