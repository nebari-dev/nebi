package setup

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"

	"gorm.io/gorm"
)

// TestReadThenWriteWaitsForAWriter: a transaction that reads and then
// writes while another transaction holds the database's write lock waits
// for it (the busy timeout) and then commits. Under SQLite's default
// deferred transactions it would fail at once with SQLITE_BUSY ("database
// is locked") at its write: SQLite does not wait to turn a read lock into
// a write lock while another connection holds the write lock, because
// waiting could deadlock.
func TestReadThenWriteWaitsForAWriter(t *testing.T) {
	db, err := OpenDatabase(filepath.Join(t.TempDir(), DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.Exec("CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("INSERT INTO counter (id, n) VALUES (1, 0)").Error; err != nil {
		t.Fatal(err)
	}

	// The writer adds one and holds the write lock until released.
	holding, release := make(chan struct{}), make(chan struct{})
	writer := make(chan error, 1)
	go func() {
		writer <- db.Transaction(func(tx *gorm.DB) error {
			if err := tx.Exec("UPDATE counter SET n = n + 1 WHERE id = 1").Error; err != nil {
				close(holding)
				return err
			}
			close(holding)
			<-release
			return nil
		})
	}()
	<-holding
	time.AfterFunc(200*time.Millisecond, func() { close(release) })

	// The reader reads, then writes what it read plus one.
	err = db.Transaction(func(tx *gorm.DB) error {
		var n int
		if err := tx.Raw("SELECT n FROM counter WHERE id = 1").Scan(&n).Error; err != nil {
			return err
		}
		return tx.Exec("UPDATE counter SET n = ? WHERE id = 1", n+1).Error
	})
	if err != nil {
		t.Fatalf("a transaction that reads, then writes, while another writes: %v", err)
	}
	if err := <-writer; err != nil {
		t.Fatalf("the writer: %v", err)
	}
	var n int
	if err := db.Raw("SELECT n FROM counter WHERE id = 1").Scan(&n).Error; err != nil {
		t.Fatal(err)
	}
	if n != 2 {
		t.Fatalf("n = %d, want 2: the reader did not see the writer's update", n)
	}
}

// TestReadOnlyTransactionDoesNotWait: a transaction begun with
// sql.TxOptions{ReadOnly: true} begins deferred, so it reads while
// another transaction holds the write lock.
func TestReadOnlyTransactionDoesNotWait(t *testing.T) {
	db, err := OpenDatabase(filepath.Join(t.TempDir(), DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if sqlDB, err := db.DB(); err == nil {
			_ = sqlDB.Close()
		}
	})
	if err := db.Exec("CREATE TABLE counter (id INTEGER PRIMARY KEY, n INTEGER NOT NULL)").Error; err != nil {
		t.Fatal(err)
	}
	holding, release := make(chan struct{}), make(chan struct{})
	writer := make(chan error, 1)
	go func() {
		writer <- db.Transaction(func(tx *gorm.DB) error {
			err := tx.Exec("INSERT INTO counter (id, n) VALUES (1, 1)").Error
			close(holding)
			<-release
			return err
		})
	}()
	<-holding
	defer func() {
		close(release)
		if err := <-writer; err != nil {
			t.Fatalf("the writer: %v", err)
		}
	}()
	read := make(chan error, 1)
	go func() {
		read <- db.Transaction(func(tx *gorm.DB) error {
			var n int64
			return tx.Raw("SELECT COUNT(*) FROM counter").Scan(&n).Error
		}, &sql.TxOptions{ReadOnly: true})
	}()
	select {
	case err := <-read:
		if err != nil {
			t.Fatalf("the read-only transaction: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read-only transaction waited for the writer")
	}
}
