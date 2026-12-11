package core

import (
	"context"
	"errors"
	"fmt"

	"gorm.io/gorm"
)

// ErrOldServerDatabase is returned by Migrate for a database that has the
// old team server's tables. The reworked server needs a new, empty
// database: nothing is migrated from the old one (assumptions 10 and 18 of
// https://github.com/nebari-dev/nebi/issues/737).
var ErrOldServerDatabase = errors.New("the database belongs to an older nebi server: use a new, empty database")

// oldServerTables are tables that only the old team server creates.
// AutoMigrate would otherwise change the old projects table, which has the
// same name, and inserts would then fail on its NOT NULL columns.
var oldServerTables = []string{"jobs", "casbin_rule"}

// Migrate creates the server's tables, and nothing else. Before it creates
// anything it returns ErrOldServerDatabase, having changed nothing, when
// the database has a table of the old server.
func Migrate(ctx context.Context, db *gorm.DB) error {
	db = db.WithContext(ctx)
	m := db.Migrator()
	for _, table := range oldServerTables {
		if m.HasTable(table) {
			return fmt.Errorf("%w (it has the table %q)", ErrOldServerDatabase, table)
		}
	}
	if err := db.AutoMigrate(models()...); err != nil {
		return fmt.Errorf("creating the server tables: %w", err)
	}
	return nil
}
