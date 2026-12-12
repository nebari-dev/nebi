package api_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// TestBusyDatabaseEndpoint checks that a write that waited for another
// write longer than SQLite's busy timeout is a 503 database_unavailable
// with Retry-After, not a 500, for a write of an operation and for the
// sign-in of a new token. Only SQLite has a busy timeout.
func TestBusyDatabaseEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		if d.Options.Driver != core.DriverSQLite {
			t.Skip("the busy timeout is SQLite's")
		}
		t.Parallel()
		d.Options.BusyTimeout = 100 * time.Millisecond
		f := newLineServer(t, d, 1)
		newcomer := f.srv.Token("newcomer")

		other := d.Open(t).Begin() // BEGIN IMMEDIATE: takes the write lock
		if err := other.Exec("CREATE TABLE lock_holder (x int)").Error; err != nil {
			t.Fatal(err)
		}
		defer other.Rollback()
		for what, r := range map[string]result{
			"PUT /tags/stable":           f.setTag(t, f.editor, "stable", apigen.SetTagRequest{VersionID: f.line[0].ID}),
			"a new user's first request": call(t, f.srv, http.MethodGet, "/auth/me", newcomer),
		} {
			wantError(t, what, r, http.StatusServiceUnavailable, apigen.ErrorCodeDatabaseUnavailable)
			if got := r.header.Get("Retry-After"); got != "1" {
				t.Errorf("%s: Retry-After %q, want 1", what, got)
			}
		}
	})
}
