package core_test

import (
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// TestTimesAreUTCWithMicroseconds checks assumption 24 of
// https://github.com/nebari-dev/nebi/issues/737 on both drivers: a time
// written in any zone and read back is the same instant to the
// microsecond, in UTC, whether it is written with Create, with Updates of
// a struct or of a map, or with Update of one column.
func TestTimesAreUTCWithMicroseconds(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		db := d.Migrated(t)
		zone := time.FixedZone("UTC+5:30", 5*3600+1800)
		written := time.Date(2026, 12, 11, 15, 4, 5, 123456789, zone)
		want := written.UTC().Truncate(time.Microsecond)

		check := func(what string, got time.Time) {
			t.Helper()
			if got.Location() != time.UTC {
				t.Errorf("%s: location %v, want UTC", what, got.Location())
			}
			if !got.Equal(want) || got.Nanosecond()%1000 != 0 {
				t.Errorf("%s: got %s, want %s", what, got.Format(time.RFC3339Nano), want.Format(time.RFC3339Nano))
			}
		}

		e := core.AuditEntry{ID: uuid.New(), At: written, ActorID: uuid.New(), Action: "user.create", TargetKind: "user", TargetID: "x"}
		if err := db.Create(&e).Error; err != nil {
			t.Fatal(err)
		}
		check("the written struct", e.At)
		var got core.AuditEntry
		if err := db.First(&got, "id = ?", e.ID).Error; err != nil {
			t.Fatal(err)
		}
		check("create", got.At)

		u := core.User{ID: uuid.New(), Username: "ada"}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		for _, c := range []struct {
			what   string
			update func() error
		}{
			{"updates with a struct", func() error { return db.Model(&u).Updates(core.User{CreatedAt: written}).Error }},
			{"updates with a map", func() error {
				return db.Model(&core.User{}).Where("id = ?", u.ID).Updates(map[string]any{"created_at": written}).Error
			}},
			{"update of a column", func() error {
				return db.Model(&core.User{}).Where("id = ?", u.ID).Update("created_at", written).Error
			}},
		} {
			if err := db.Model(&core.User{}).Where("id = ?", u.ID).Update("created_at", time.Unix(0, 0)).Error; err != nil {
				t.Fatal(err)
			}
			if err := c.update(); err != nil {
				t.Fatalf("%s: %v", c.what, err)
			}
			var got core.User
			if err := db.First(&got, "id = ?", u.ID).Error; err != nil {
				t.Fatal(err)
			}
			check(c.what, got.CreatedAt)
			if got.UpdatedAt.Location() != time.UTC {
				t.Errorf("%s: UpdatedAt location %v, want UTC", c.what, got.UpdatedAt.Location())
			}
		}

		// A time written in UTC sorts and compares as a time on SQLite,
		// where it is stored as text: one more microsecond is later.
		later := core.AuditEntry{ID: uuid.New(), At: written.Add(time.Microsecond), ActorID: e.ActorID, Action: "user.update", TargetKind: "user", TargetID: "x"}
		if err := db.Create(&later).Error; err != nil {
			t.Fatal(err)
		}
		var ids []uuid.UUID
		if err := db.Model(&core.AuditEntry{}).Where("at > ?", want).Order("at DESC").Pluck("id", &ids).Error; err != nil {
			t.Fatal(err)
		}
		if len(ids) != 1 || ids[0] != later.ID {
			t.Errorf("entries after %s: %v, want only %s", want, ids, later.ID)
		}
	})
}

// TestServiceClock checks that the clock in core.Options sets the times
// gorm writes itself, in UTC with microseconds.
func TestServiceClock(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		at := time.Date(2030, 1, 2, 3, 4, 5, 999999999, time.FixedZone("x", -7*3600))
		svc, _ := d.Service(t, core.Options{Now: func() time.Time { return at }})
		db := core.DBOf(svc)
		u := core.User{ID: uuid.New(), Username: "ada"}
		if err := db.Create(&u).Error; err != nil {
			t.Fatal(err)
		}
		var got core.User
		if err := db.First(&got, "id = ?", u.ID).Error; err != nil {
			t.Fatal(err)
		}
		want := at.UTC().Truncate(time.Microsecond)
		if !got.CreatedAt.Equal(want) || got.CreatedAt.Location() != time.UTC || !got.UpdatedAt.Equal(want) {
			t.Errorf("CreatedAt %s, UpdatedAt %s, want %s in UTC", got.CreatedAt, got.UpdatedAt, want)
		}
	})
}

// TestConcurrentWriteTransactions runs transactions that read and then
// write at the same time. On SQLite a deferred transaction would fail with
// SQLITE_BUSY when another writer commits between its read and its write;
// Open starts transactions with BEGIN IMMEDIATE, so they wait instead and
// a conditional write sees the other's result.
func TestConcurrentWriteTransactions(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		db := d.Migrated(t)
		const writers = 20
		var wg sync.WaitGroup
		errs := make(chan error, writers)
		for i := range writers {
			wg.Go(func() {
				errs <- db.Transaction(func(tx *gorm.DB) error {
					var n int64
					if err := tx.Model(&core.Project{}).Count(&n).Error; err != nil {
						return err
					}
					return tx.Create(&core.Project{ID: uuid.New(), CreatedBy: uuid.New(), Name: fmt.Sprintf("p%d-%d", i, n)}).Error
				})
			})
		}
		wg.Wait()
		close(errs)
		for err := range errs {
			if err != nil {
				t.Errorf("transaction: %v", err)
			}
		}
		var n int64
		if err := db.Model(&core.Project{}).Count(&n).Error; err != nil || n != writers {
			t.Errorf("projects: %d, %v; want %d", n, err, writers)
		}
	})
}

func TestOpenRefuses(t *testing.T) {
	for _, c := range []struct {
		name string
		opts core.DatabaseOptions
		want string
	}{
		{"no driver", core.DatabaseOptions{DSN: "x.db"}, "unsupported database driver"},
		{"unknown driver", core.DatabaseOptions{Driver: "mysql", DSN: "x"}, "unsupported database driver"},
		{"sqlite without a path", core.DatabaseOptions{Driver: core.DriverSQLite}, "path of the database file"},
		{"sqlite with a query string", core.DatabaseOptions{Driver: core.DriverSQLite, DSN: "x.db?_pragma=foo"}, "path of the database file"},
		{"postgres with a bad DSN", core.DatabaseOptions{Driver: core.DriverPostgres, DSN: "postgres://%zz"}, "parsing the DSN"},
		{"postgres that does not answer", core.DatabaseOptions{Driver: core.DriverPostgres, DSN: "postgres://u@127.0.0.1:1/db?connect_timeout=2"}, "postgres database"},
	} {
		t.Run(c.name, func(t *testing.T) {
			db, err := core.Open(c.opts)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("got %v, %v; want an error containing %q", db, err, c.want)
			}
		})
	}
}

func TestNewRefuses(t *testing.T) {
	if _, err := core.New(core.Options{}); err == nil {
		t.Error("New with no DB: want an error")
	}
	other, err := gorm.Open(sqlite.Open(filepath.Join(t.TempDir(), "other.db")), &gorm.Config{})
	if err != nil {
		t.Fatal(err)
	}
	if sqlDB, err := other.DB(); err == nil {
		t.Cleanup(func() { _ = sqlDB.Close() })
	}
	if _, err := core.New(core.Options{DB: other}); err == nil || !strings.Contains(err.Error(), "core.Open") {
		t.Errorf("New with a handle not from Open: got %v", err)
	}
}
