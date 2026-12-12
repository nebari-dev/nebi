// Package setup is what every client entry point does before it builds the
// SDK: it finds the data directory, the projects directory and pixi, opens
// the client database and the secret store. internal/client/boot, for
// nebi-web and the desktop app, and internal/client/cli both use it, so the
// settings stay in one place.
//
// It is a leaf: it imports no other part of the client than the secret
// store (internal/client/secrets). The CLI must not depend on the client
// API's server, the UI or the composition roots, and boot imports all of
// them, so what the CLI shares with boot lives here (see imports_test.go,
// here and in internal/client/cli).
package setup

import (
	"fmt"

	"github.com/glebarez/sqlite"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// DatabaseFile is the client database, in the data directory (#678). The
// old nebi.db next to it is never opened.
const DatabaseFile = "nebi-client.db"

// OpenDatabase opens the client database at path, creating the file if it
// is missing. Call it only while holding the owner lock of the directory
// the file is in (see jobs.Owner).
//
// Every transaction begins with the write lock (BEGIN IMMEDIATE), as the
// server's SQLite database does (internal/server/core.Open). Under SQLite's
// default, a deferred transaction that has read and then writes while
// another connection holds the write lock fails at once with SQLITE_BUSY:
// SQLite does not wait to turn a read lock into a write lock, since that
// could deadlock. Beginning with the write lock makes it wait for the
// other writer, up to the busy timeout, and its reads cannot go stale
// before it writes. The cost: transactions, read-only ones included, run
// one at a time. A read outside a transaction waits only while one
// commits, and a read-only transaction that must not wait for writers can
// begin deferred with sql.TxOptions{ReadOnly: true}.
func OpenDatabase(path string) (*gorm.DB, error) {
	db, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)&_txlock=immediate"), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	return db, nil
}
