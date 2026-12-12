package core_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// holdWriteLock takes SQLite's write lock from another connection pool
// until the returned function is called, as a long write of another
// request would.
func holdWriteLock(t *testing.T, d coretest.Database) (release func()) {
	t.Helper()
	other := d.Open(t).Begin() // BEGIN IMMEDIATE: takes the write lock
	if other.Error != nil {
		t.Fatal(other.Error)
	}
	if err := other.Exec("CREATE TABLE lock_holder (x int)").Error; err != nil {
		t.Fatal(err)
	}
	released := false
	release = func() {
		if !released {
			released = true
			other.Rollback()
		}
	}
	t.Cleanup(release)
	return release
}

// TestWriteWhileTheDatabaseIsBusy checks that a write that waits for
// another write longer than the busy timeout fails with ErrDatabaseBusy,
// writes nothing, and succeeds when sent again. Only SQLite has a busy
// timeout: Postgres writes wait for row locks, not for the database.
func TestWriteWhileTheDatabaseIsBusy(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		if d.Options.Driver != core.DriverSQLite {
			t.Skip("the busy timeout is SQLite's")
		}
		t.Parallel()
		d.Options.BusyTimeout = 100 * time.Millisecond
		f := newLine(t, d, 1)
		ctx := context.Background()
		req := core.SetTagRequest{Name: "stable", VersionID: f.latest()}

		release := holdWriteLock(t, d)
		start := time.Now()
		_, err := f.svc.SetTag(ctx, f.editor, f.project.ID, req)
		if !errors.Is(err, core.ErrDatabaseBusy) {
			t.Fatalf("a write while another holds the lock: got %v, want ErrDatabaseBusy", err)
		}
		if waited := time.Since(start); waited < 100*time.Millisecond || waited > 5*time.Second {
			t.Errorf("the write failed after %v, want the busy timeout of 100ms", waited)
		}
		release()
		if n := count(t, f.db, &core.ProjectTag{}); n != 0 {
			t.Errorf("the refused write stored %d tags", n)
		}
		if _, err := f.svc.SetTag(ctx, f.editor, f.project.ID, req); err != nil {
			t.Errorf("the write sent again: %v", err)
		}
	})
}
