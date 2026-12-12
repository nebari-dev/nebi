package core_test

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"strings"
	"testing"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

var serverTables = []string{"audit_entries", "group_members", "groups", "identities", "project_publications", "project_shares", "project_tags", "project_versions", "projects", "users"}

func tables(t *testing.T, db *gorm.DB) []string {
	t.Helper()
	got, err := db.Migrator().GetTables()
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(got)
	return got
}

// TestMigrateFreshDatabase checks that Migrate creates the ten tables
// and nothing else, on an empty database of each driver, and that running
// it again changes nothing.
func TestMigrateFreshDatabase(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		db := d.Open(t)
		if got := tables(t, db); len(got) != 0 {
			t.Fatalf("a new database has tables: %v", got)
		}
		for range 2 {
			if err := core.Migrate(context.Background(), db); err != nil {
				t.Fatal(err)
			}
			if got := tables(t, db); !slices.Equal(got, serverTables) {
				t.Fatalf("tables %v, want %v", got, serverTables)
			}
		}
	})
}

// TestMigrateRefusesOldServerDatabase checks assumption 18 of
// https://github.com/nebari-dev/nebi/issues/737: on a database with the
// old server's jobs or casbin_rule table, Migrate returns
// ErrOldServerDatabase, says to use a new database, and changes nothing:
// the old tables, their schema and their rows are as they were, and none
// of the server's tables is created, not even the ones whose names the
// old server does not use.
func TestMigrateRefusesOldServerDatabase(t *testing.T) {
	for _, c := range []struct {
		name string
		old  []string
	}{
		{"jobs", []string{"jobs"}},
		{"casbin_rule", []string{"casbin_rule"}},
		{"both", []string{"jobs", "casbin_rule"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
				t.Parallel()
				db := d.Open(t)
				// The old projects and users tables share names with the
				// new ones and have other columns.
				stmts := []string{
					`CREATE TABLE projects (id TEXT PRIMARY KEY, name TEXT NOT NULL, owner_id TEXT NOT NULL, status TEXT NOT NULL)`,
					`CREATE INDEX idx_projects_status ON projects (status)`,
					`INSERT INTO projects VALUES ('p1', 'demo', 'u1', 'ready')`,
					`CREATE TABLE users (id TEXT PRIMARY KEY, username TEXT NOT NULL, email TEXT NOT NULL UNIQUE, password_hash TEXT)`,
					`INSERT INTO users VALUES ('u1', 'ada', 'ada@example.com', 'x')`,
				}
				for _, table := range c.old {
					stmts = append(stmts,
						`CREATE TABLE `+table+` (id TEXT PRIMARY KEY, v TEXT)`,
						`INSERT INTO `+table+` VALUES ('1', 'old')`)
				}
				for _, s := range stmts {
					if err := db.Exec(s).Error; err != nil {
						t.Fatalf("%s: %v", s, err)
					}
				}
				before := snapshot(t, db, d.Options.Driver)

				err := core.Migrate(context.Background(), db)
				if !errors.Is(err, core.ErrOldServerDatabase) {
					t.Fatalf("Migrate: got %v, want ErrOldServerDatabase", err)
				}
				if !strings.Contains(err.Error(), "use a new, empty database") {
					t.Errorf("message %q does not say to use a new database", err)
				}
				if after := snapshot(t, db, d.Options.Driver); !reflect.DeepEqual(before, after) {
					t.Errorf("Migrate changed the database:\nbefore %v\nafter  %v", before, after)
				}
				want := append([]string{"projects", "users"}, c.old...)
				slices.Sort(want)
				if got := tables(t, db); !slices.Equal(got, want) {
					t.Errorf("tables %v, want %v", got, want)
				}
			})
		})
	}
}

// snapshot is the schema of every table and index, and the rows of every
// table.
func snapshot(t *testing.T, db *gorm.DB, driver core.Driver) map[string][]map[string]any {
	t.Helper()
	query := func(sql string) []map[string]any {
		t.Helper()
		var rows []map[string]any
		if err := db.Raw(sql).Scan(&rows).Error; err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return rows
	}
	s := map[string][]map[string]any{}
	switch driver {
	case core.DriverSQLite:
		s["schema"] = query(`SELECT type, name, tbl_name, sql FROM sqlite_master ORDER BY name`)
	case core.DriverPostgres:
		s["columns"] = query(`SELECT table_name, column_name, data_type, is_nullable, column_default FROM information_schema.columns WHERE table_schema = current_schema() ORDER BY table_name, column_name`)
		s["indexes"] = query(`SELECT indexname, indexdef FROM pg_indexes WHERE schemaname = current_schema() ORDER BY indexname`)
	}
	for _, table := range tables(t, db) {
		s["rows of "+table] = query(`SELECT * FROM ` + table + ` ORDER BY id`)
	}
	return s
}
