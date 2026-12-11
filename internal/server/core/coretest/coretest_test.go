package coretest

import (
	"database/sql"
	"os"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"
)

// TestPostgresIsReachable fails when the Postgres run is required, as CI
// requires it, and cannot happen: without it a lost DSN would turn every
// Postgres subtest into a skip and CI would pass on SQLite alone.
func TestPostgresIsReachable(t *testing.T) {
	dsn := os.Getenv(PostgresDSNEnv)
	if dsn == "" {
		if PostgresRequired() {
			t.Fatalf("%s is set but %s is empty", PostgresRequiredEnv, PostgresDSNEnv)
		}
		t.Skipf("set %s to run against Postgres", PostgresDSNEnv)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if err := db.Ping(); err != nil {
		t.Fatalf("%s does not connect: %v", PostgresDSNEnv, err)
	}
}

func TestWithDatabase(t *testing.T) {
	for _, c := range []struct{ in, want string }{
		{"postgres://u:p@localhost:5432/postgres?sslmode=disable", "postgres://u:p@localhost:5432/nebi_test_x?sslmode=disable"},
		{"postgresql://u@h/db", "postgresql://u@h/nebi_test_x"},
		{"postgres://u@h", "postgres://u@h/nebi_test_x"},
		{"host=h user=u dbname=postgres", "host=h user=u dbname=postgres dbname=nebi_test_x"},
	} {
		got, err := withDatabase(c.in, "nebi_test_x")
		if err != nil || got != c.want {
			t.Errorf("withDatabase(%q) = %q, %v; want %q", c.in, got, err, c.want)
		}
	}
}
