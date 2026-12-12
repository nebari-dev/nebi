package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgconn"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// tx is a database transaction of a Service. Only Service.transact makes
// one, so a function that takes a tx, such as writeAudit, can only run
// inside a transaction. Functions that only read take a *gorm.DB instead,
// which may be a tx's (tx.DB) or the Service's.
type tx struct {
	*gorm.DB
	// now is the Service's clock, in UTC with microseconds.
	now func() time.Time
}

// transact runs fn in one transaction: it commits when fn returns nil and
// rolls back otherwise. On SQLite the transaction holds the write lock
// from its start (BEGIN IMMEDIATE, see Open), so a read in it is never
// stale when it writes.
//
// A transaction that waited for other writes longer than the busy timeout,
// on SQLite, fails with ErrDatabaseBusy.
func (s *Service) transact(ctx context.Context, fn func(t tx) error) error {
	err := s.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		return fn(tx{DB: db, now: s.now})
	})
	if isBusy(err) {
		return fmt.Errorf("%w: %w", ErrDatabaseBusy, err)
	}
	return err
}

// snapshot runs fn in a read-only transaction that reads one snapshot of
// the database: REPEATABLE READ on Postgres, and on SQLite a deferred
// transaction (BEGIN, not the BEGIN IMMEDIATE of transact), which in WAL
// mode reads the database as it was at its first read and takes no write
// lock, so writes of other requests go on meanwhile.
func (s *Service) snapshot(ctx context.Context, fn func(db *gorm.DB) error) error {
	return s.db.WithContext(ctx).Transaction(func(db *gorm.DB) error {
		return fn(db.Set(inSnapshot, true).Session(&gorm.Session{}))
	}, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
}

// inSnapshot is the gorm setting that marks the transactions of snapshot,
// in which Postgres refuses a row lock (see forKeyShare).
const inSnapshot = "nebi:snapshot"

// isBusy says whether err is SQLite's SQLITE_BUSY or SQLITE_LOCKED, with
// any extended code: the database stayed locked by another connection
// for the whole busy timeout.
func isBusy(err error) bool {
	var sqliteErr interface{ Code() int }
	if err == nil || !errors.As(err, &sqliteErr) {
		return false
	}
	switch sqliteErr.Code() & 0xff {
	case 5, 6: // SQLITE_BUSY, SQLITE_LOCKED
		return true
	}
	return false
}

// errRetry makes transactRetrying run the transaction again: something it
// read changed under it, as when another request created the same row
// first.
var errRetry = errors.New("retry the transaction")

// maxAttempts bounds transactRetrying.
const maxAttempts = 5

// transactRetrying is transact, run again when the transaction fails with
// errRetry or a duplicate key: another transaction wrote the same row
// first, and the next attempt reads it. On Postgres a duplicate key aborts
// the transaction, so it cannot be handled inside it.
func (s *Service) transactRetrying(ctx context.Context, fn func(t tx) error) error {
	var err error
	for range maxAttempts {
		err = s.transact(ctx, fn)
		if !errors.Is(err, errRetry) && !isDuplicateKey(err) {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
	}
	return fmt.Errorf("gave up after %d attempts: %w", maxAttempts, err)
}

// isDuplicateKey says whether err is a unique or primary key violation, on
// either driver. glebarez/sqlite does not translate driver errors to
// gorm.ErrDuplicatedKey, so the driver codes are checked directly.
func isDuplicateKey(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, gorm.ErrDuplicatedKey) {
		return true
	}
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) {
		return pgErr.Code == "23505" // unique_violation
	}
	var sqliteErr interface{ Code() int }
	if errors.As(err, &sqliteErr) {
		switch sqliteErr.Code() {
		case 2067, 1555: // SQLITE_CONSTRAINT_UNIQUE, SQLITE_CONSTRAINT_PRIMARYKEY
			return true
		}
	}
	return false
}

// insertUnlessExists inserts v and says whether it did. It inserts nothing
// and returns false, with no error, when a row with the same primary or
// unique key exists. It does not abort the transaction on Postgres, as a
// failed insert would, and when another transaction is inserting the same
// key it waits for that one to end. A first push uses it to tell a name
// that is taken (name_taken) from other failures.
func insertUnlessExists(db *gorm.DB, v any) (bool, error) {
	res := db.Clauses(clause.OnConflict{DoNothing: true}).Create(v)
	if res.Error != nil {
		return false, res.Error
	}
	return res.RowsAffected == 1, nil
}
