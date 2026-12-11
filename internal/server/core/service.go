package core

import (
	"errors"
	"time"

	"gorm.io/gorm"
)

// Options configure a Service.
type Options struct {
	// DB is the server database, opened with Open and migrated with
	// Migrate. Required.
	DB *gorm.DB
	// Now is the server's clock. Nil means time.Now. Every time core writes
	// comes from it, in UTC with microseconds.
	Now func() time.Time
}

// Service holds the data and the rules of the server. Its methods are
// safe for concurrent use.
type Service struct {
	db  *gorm.DB
	now func() time.Time
}

// New returns a Service over opts.DB.
func New(opts Options) (*Service, error) {
	if opts.DB == nil {
		return nil, errors.New("core: Options.DB is required")
	}
	if opts.DB.Callback().Create().Get(timeCallback) == nil {
		return nil, errors.New("core: Options.DB was not opened with core.Open")
	}
	clock := opts.Now
	if clock == nil {
		clock = time.Now
	}
	s := &Service{now: func() time.Time { return utcMicro(clock()) }}
	// Times gorm sets itself, such as CreatedAt, come from the same clock.
	s.db = opts.DB.Session(&gorm.Session{NewDB: true, NowFunc: s.now})
	return s, nil
}
