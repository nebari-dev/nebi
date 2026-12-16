package core

import (
	"context"
	"fmt"

	"gorm.io/gorm"
)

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
	if db.Dialector.Name() == string(DriverPostgres) {
		for _, index := range postgresIndexes {
			if err := db.Exec(index).Error; err != nil {
				return fmt.Errorf("creating an index: %w", err)
			}
		}
	}
	return nil
}

// postgresIndexes are the indexes the paged lists read on Postgres. A
// list orders and compares its keys byte by byte (byteSort), with COLLATE
// "C", and an index of a column answers that order only when it has the
// same collation, which gorm's indexes, in the database's collation, do
// not. Without them each page of a list sorts every row it could hold:
// every project, user or group, or every tag or publication record of the
// project. The audit log needs none: it orders by time first, which
// gorm's index on at answers, and sorts only the entries of one time by
// ID. SQLite
// compares byte by byte already, so the primary keys and gorm's indexes
// answer its lists.
var postgresIndexes = []string{
	`CREATE INDEX IF NOT EXISTS idx_projects_name_c ON projects (name COLLATE "C", id COLLATE "C")`,
	`CREATE INDEX IF NOT EXISTS idx_project_tags_name_c ON project_tags (project_id, name COLLATE "C")`,
	`CREATE INDEX IF NOT EXISTS idx_project_publications_ref_c ON project_publications (project_id, host COLLATE "C", repository COLLATE "C", tag COLLATE "C")`,
	`CREATE INDEX IF NOT EXISTS idx_users_username_c ON users (username COLLATE "C")`,
	`CREATE INDEX IF NOT EXISTS idx_groups_name_c ON "groups" (name COLLATE "C")`,
}
