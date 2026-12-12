package core

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/stdlib"
	"gorm.io/driver/postgres"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"
)

// Driver is a database driver Open supports.
type Driver string

// The two drivers.
const (
	DriverSQLite   Driver = "sqlite"
	DriverPostgres Driver = "postgres"
)

// Defaults of the Postgres connection pool.
const (
	defaultPostgresMaxOpenConns    = 100
	defaultPostgresMaxIdleConns    = 10
	defaultPostgresConnMaxLifetime = time.Hour
)

// DatabaseOptions say which database Open opens and how. The composition
// root fills them from its configuration: core reads no environment
// variable and no configuration file.
type DatabaseOptions struct {
	Driver Driver
	// DSN is, for SQLite, the path of the database file, which is created
	// when it is missing. Open sets the connection parameters, so the path
	// has no query string. For Postgres it is a connection string, as a URL
	// (postgres://...) or as keyword=value pairs.
	DSN string
	// MaxOpenConns, MaxIdleConns and ConnMaxLifetime size the Postgres
	// connection pool. Zero means 100, 10 and one hour. SQLite ignores
	// them.
	MaxOpenConns    int
	MaxIdleConns    int
	ConnMaxLifetime time.Duration
	// BusyTimeout is how long a write on SQLite waits for another write
	// to end before it fails with ErrDatabaseBusy. Zero means 10 seconds.
	// Postgres ignores it.
	BusyTimeout time.Duration
}

// defaultBusyTimeout is the SQLite busy timeout when none is given.
const defaultBusyTimeout = 10 * time.Second

// timeCallback is the name of the callbacks Open registers to write every
// time as UTC with microseconds. New refuses a handle without them.
const timeCallback = "nebi:utc_microseconds"

// Open opens the server database. Every handle a Service uses comes from
// Open, which sets what the rules of core rely on, on both drivers:
//
//   - Times are written in UTC, truncated to microseconds, and read back in
//     UTC, so a time read back equals the time written (assumption 24 of
//     https://github.com/nebari-dev/nebi/issues/737). Postgres keeps
//     microseconds; SQLite would keep nanoseconds, and the truncation makes
//     the two agree.
//   - SQLite runs in WAL mode and starts every transaction with BEGIN
//     IMMEDIATE, so a transaction that reads and then writes waits for
//     another writer (up to the busy timeout, BusyTimeout) instead of
//     failing when its read is stale. A transaction that still finds the
//     database locked then fails with ErrDatabaseBusy. A conditional write in a transaction holds on SQLite as
//     it does on Postgres.
//
// Open does not create tables: call Migrate.
func Open(opts DatabaseOptions) (*gorm.DB, error) {
	var (
		dialector gorm.Dialector
		pgConn    *sql.DB
	)
	switch opts.Driver {
	case DriverSQLite:
		if opts.DSN == "" || strings.Contains(opts.DSN, "?") {
			return nil, fmt.Errorf("sqlite: the DSN is the path of the database file, with no query string: %q", opts.DSN)
		}
		// busy_timeout comes first, so the pragmas after it wait for a lock
		// too.
		busy := orDefault(opts.BusyTimeout, defaultBusyTimeout)
		dialector = sqlite.Open(opts.DSN + fmt.Sprintf("?_pragma=busy_timeout(%d)", busy.Milliseconds()) +
			"&_pragma=journal_mode(WAL)" +
			"&_pragma=synchronous(NORMAL)" +
			"&_pragma=foreign_keys(ON)" +
			"&_txlock=immediate")
	case DriverPostgres:
		cfg, err := pgx.ParseConfig(opts.DSN)
		if err != nil {
			return nil, fmt.Errorf("postgres: parsing the DSN: %w", err)
		}
		pgConn = stdlib.OpenDB(*cfg, stdlib.OptionAfterConnect(scanTimesInUTC))
		dialector = postgres.New(postgres.Config{Conn: pgConn})
	default:
		return nil, fmt.Errorf("unsupported database driver %q: use %q or %q", opts.Driver, DriverSQLite, DriverPostgres)
	}

	db, err := gorm.Open(dialector, &gorm.Config{
		Logger:  logger.Default.LogMode(logger.Silent),
		NowFunc: func() time.Time { return utcMicro(time.Now()) },
	})
	if err != nil {
		if pgConn != nil {
			_ = pgConn.Close()
		}
		return nil, fmt.Errorf("opening the %s database: %w", opts.Driver, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return nil, fmt.Errorf("opening the %s database: %w", opts.Driver, err)
	}
	fail := func(err error) (*gorm.DB, error) {
		_ = sqlDB.Close()
		return nil, err
	}
	if opts.Driver == DriverPostgres {
		sqlDB.SetMaxOpenConns(orDefault(opts.MaxOpenConns, defaultPostgresMaxOpenConns))
		sqlDB.SetMaxIdleConns(orDefault(opts.MaxIdleConns, defaultPostgresMaxIdleConns))
		sqlDB.SetConnMaxLifetime(orDefault(opts.ConnMaxLifetime, defaultPostgresConnMaxLifetime))
	}
	if err := sqlDB.Ping(); err != nil {
		return fail(fmt.Errorf("connecting to the %s database: %w", opts.Driver, err))
	}
	if err := errors.Join(
		db.Callback().Create().Before("gorm:create").Register(timeCallback, writeTimesInUTC),
		db.Callback().Update().Before("gorm:update").Register(timeCallback, writeTimesInUTC),
	); err != nil {
		return fail(fmt.Errorf("registering database callbacks: %w", err))
	}
	return db, nil
}

func orDefault[T int | time.Duration](v, def T) T {
	if v <= 0 {
		return def
	}
	return v
}

// utcMicro is t in UTC, truncated to microseconds.
func utcMicro(t time.Time) time.Time {
	return t.UTC().Truncate(time.Microsecond)
}

// scanTimesInUTC makes a new Postgres connection return timestamptz values
// in UTC. pgx returns them in the local time zone otherwise.
func scanTimesInUTC(_ context.Context, conn *pgx.Conn) error {
	conn.TypeMap().RegisterType(&pgtype.Type{
		Name:  "timestamptz",
		OID:   pgtype.TimestamptzOID,
		Codec: &pgtype.TimestamptzCodec{ScanLocation: time.UTC},
	})
	return nil
}

// writeTimesInUTC sets every time a create or an update writes to UTC with
// microseconds: the times in the model, in a struct given to Updates and in
// a map given to Update or Updates. Times gorm sets itself come from
// NowFunc, which does the same. SQLite stores a time as text with its
// offset, so without this a time in another zone would sort and compare
// wrongly there, and keep its nanoseconds.
func writeTimesInUTC(db *gorm.DB) {
	st := db.Statement
	if st.ReflectValue.IsValid() {
		utcTimesIn(st.ReflectValue)
	}
	switch dest := st.Dest.(type) {
	case nil:
	case map[string]any:
		for k, v := range dest {
			switch t := v.(type) {
			case time.Time:
				dest[k] = utcMicro(t)
			case *time.Time:
				if t != nil {
					dest[k] = utcMicro(*t)
				}
			}
		}
	default:
		rv := reflect.ValueOf(dest)
		if rv.Kind() == reflect.Struct {
			// A struct passed by value cannot be changed in place.
			cp := reflect.New(rv.Type()).Elem()
			cp.Set(rv)
			utcTimesIn(cp)
			st.Dest = cp.Interface()
		} else {
			utcTimesIn(rv)
		}
	}
}

var timeType = reflect.TypeFor[time.Time]()

// utcTimesIn sets every settable time.Time in v, through pointers, slices
// and exported struct fields, to UTC with microseconds.
func utcTimesIn(v reflect.Value) {
	switch v.Kind() {
	case reflect.Pointer:
		if !v.IsNil() {
			utcTimesIn(v.Elem())
		}
	case reflect.Slice, reflect.Array:
		for i := range v.Len() {
			utcTimesIn(v.Index(i))
		}
	case reflect.Struct:
		if v.Type() == timeType {
			if v.CanSet() {
				v.Set(reflect.ValueOf(utcMicro(v.Interface().(time.Time))))
			}
			return
		}
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				utcTimesIn(v.Field(i))
			}
		}
	}
}
