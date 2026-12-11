package coretest

import (
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
)

// Clock is a clock a test sets, for core.Options.Now. The zero value
// starts at 2030-01-01 00:00 UTC. It is safe for concurrent use.
type Clock struct {
	mu sync.Mutex
	t  time.Time
}

// NewClock returns a Clock at t.
func NewClock(t time.Time) *Clock { return &Clock{t: t} }

// Now returns the clock's time.
func (c *Clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.t.IsZero() {
		c.t = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	}
	return c.t
}

// Advance moves the clock on by d.
func (c *Clock) Advance(d time.Duration) {
	c.Now()
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// The fixtures below insert rows directly, without core's rules and
// without audit entries, for a test to set up the data it needs. The
// database's constraints still apply: a group share with Owner fails.

// AddUser inserts a user with the username and returns it.
func AddUser(t testing.TB, db *gorm.DB, username string) core.User {
	t.Helper()
	u := core.User{ID: uuid.New(), Username: username}
	mustCreate(t, db, &u)
	return u
}

// AddGroup inserts a group with the name and makes the users its members.
func AddGroup(t testing.TB, db *gorm.DB, name string, members ...core.User) core.Group {
	t.Helper()
	g := core.Group{ID: uuid.New(), Name: name}
	mustCreate(t, db, &g)
	for _, u := range members {
		mustCreate(t, db, &core.GroupMember{GroupID: g.ID, UserID: u.ID})
	}
	return g
}

func mustCreate(t testing.TB, db *gorm.DB, v any) {
	t.Helper()
	if err := db.Create(v).Error; err != nil {
		t.Fatalf("inserting %T: %v", v, err)
	}
}
