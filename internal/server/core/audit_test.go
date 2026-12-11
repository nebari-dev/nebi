package core_test

import (
	"context"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// TestWriteAudit checks the one function that writes an entry: the time
// is the service's clock in UTC, details are a JSON object, the target's
// name is kept, and it refuses an unknown action, an entry with no target
// and details that look like they hold a token or a manifest.
func TestWriteAudit(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		at := time.Date(2030, 5, 6, 7, 8, 9, 123456789, time.FixedZone("x", -5*3600))
		svc, db := d.Service(t, core.Options{Now: func() time.Time { return at }})
		actor := uuid.New()
		if err := core.WriteAudit(svc, actor, core.ActionProjectDelete, core.TargetProject, "p-1", "demo", nil); err != nil {
			t.Fatal(err)
		}
		if err := core.WriteAudit(svc, actor, core.ActionTagMove, core.TargetProject, "p-1", "demo",
			core.Details{"tag": "v1", "version": core.Change{Old: "a", New: "b"}}); err != nil {
			t.Fatal(err)
		}
		es := entries(t, db)
		if len(es) != 2 {
			t.Fatalf("%d entries", len(es))
		}
		e := es[0]
		if e.Action != "project.delete" || e.ActorID != actor || e.TargetKind != "project" || e.TargetID != "p-1" || e.TargetName != "demo" || e.Details != "{}" {
			t.Errorf("entry %+v", e)
		}
		if want := at.UTC().Truncate(time.Microsecond); !e.At.Equal(want) || e.At.Location() != time.UTC {
			t.Errorf("at %s, want %s", e.At, want)
		}
		if got := detailsOf(t, es[1]); got["tag"] != "v1" || got["version"].(map[string]any)["old"] != "a" || got["version"].(map[string]any)["new"] != "b" {
			t.Errorf("details %v", got)
		}

		for _, c := range []struct {
			name    string
			action  core.Action
			kind    string
			id      string
			details core.Details
			want    string
		}{
			{"unknown action", "share.give", core.TargetProject, "p", nil, "unknown action"},
			{"misspelt action", "project.created", core.TargetProject, "p", nil, "unknown action"},
			{"no target kind", core.ActionProjectDelete, "", "p", nil, "no target"},
			{"no target ID", core.ActionProjectDelete, core.TargetProject, "", nil, "no target"},
			{"a token", core.ActionUserUpdate, core.TargetUser, "u", core.Details{"access_token": "x"}, "token"},
			{"a nested manifest", core.ActionVersionPush, core.TargetProject, "p", core.Details{"version": map[string]any{"Manifest": "x"}}, "manifest"},
			{"a pixi.lock in a list", core.ActionVersionPush, core.TargetProject, "p", core.Details{"files": []any{map[string]any{"pixi_lock": "x"}}}, "pixi_lock"},
			{"details that are not JSON", core.ActionProjectDelete, core.TargetProject, "p", core.Details{"x": make(chan int)}, "details"},
		} {
			err := core.WriteAudit(svc, actor, c.action, c.kind, c.id, "n", c.details)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("%s: got %v, want an error containing %q", c.name, err, c.want)
			}
		}
		if n := len(entries(t, db)); n != 2 {
			t.Errorf("refused entries were written: %d entries", n)
		}
	})
}

// failAuditInserts makes every insert into audit_entries on db fail while
// the returned flag is set.
func failAuditInserts(t *testing.T, db *gorm.DB) *atomic.Bool {
	t.Helper()
	var fail atomic.Bool
	err := db.Callback().Create().Before("gorm:create").Register("test:fail_audit", func(db *gorm.DB) {
		if fail.Load() && db.Statement.Table == "audit_entries" {
			_ = db.AddError(errors.New("the audit insert failed"))
		}
	})
	if err != nil {
		t.Fatal(err)
	}
	return &fail
}

// TestFailedEntryRollsBack checks that a change does not happen when its
// entry cannot be written: the first sight of a token, a change of the
// user and of the groups, and the built-in user.
func TestFailedEntryRollsBack(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		ctx := context.Background()
		svc, db := d.Service(t, core.Options{})
		fail := failAuditInserts(t, db)

		fail.Store(true)
		if _, err := svc.SignIn(ctx, claims("s-1", "ada", "data")); err == nil || !strings.Contains(err.Error(), "the audit insert failed") {
			t.Fatalf("SignIn with the entry failing: %v", err)
		}
		for _, m := range []any{&core.User{}, &core.Identity{}, &core.Group{}, &core.GroupMember{}, &core.AuditEntry{}} {
			if n := count(t, db, m); n != 0 {
				t.Errorf("%T: %d rows after a failed entry", m, n)
			}
		}

		fail.Store(false)
		u := signIn(t, svc, claims("s-1", "ada", "data")).User
		fail.Store(true)
		if _, err := svc.SignIn(ctx, claims("s-1", "ada2", "ml")); err == nil {
			t.Fatal("SignIn with the entry failing: want an error")
		}
		var row core.User
		if err := db.Take(&row, "id = ?", u.ID).Error; err != nil || row.Username != "ada" {
			t.Errorf("user after a failed entry: %+v, %v", row, err)
		}
		if got := groupsOf(t, db, u.ID); len(got) != 1 || got[0] != "data" || count(t, db, &core.Group{}) != 1 {
			t.Errorf("groups after a failed entry: %v", got)
		}
		// Only the group change fails.
		if _, err := svc.SignIn(ctx, claims("s-1", "ada", "ml")); err == nil {
			t.Fatal("SignIn with the entry failing: want an error")
		}
		if got := groupsOf(t, db, u.ID); len(got) != 1 || got[0] != "data" {
			t.Errorf("groups after a failed entry: %v", got)
		}

		off, err := core.New(core.Options{DB: db, AuthDisabled: true})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := off.Anonymous(ctx); err == nil {
			t.Fatal("Anonymous with the entry failing: want an error")
		}
		if n := count(t, db, &core.User{}, "username = ?", core.AnonymousUsername); n != 0 {
			t.Errorf("the built-in user was created without its entry")
		}
	})
}

// TestDuplicateKeyHelpers checks the driver-neutral handling of a row
// that already exists, on both drivers.
func TestDuplicateKeyHelpers(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		_, db := d.Service(t, core.Options{})
		ada := coretest.AddUser(t, db, "ada")

		if err := db.Create(&core.User{ID: uuid.New(), Username: "ada"}).Error; !core.IsDuplicateKey(err) {
			t.Errorf("a taken username: %v is not a duplicate key", err)
		}
		if err := db.Create(&core.User{ID: ada.ID, Username: "other"}).Error; !core.IsDuplicateKey(err) {
			t.Errorf("a taken primary key: %v is not a duplicate key", err)
		}
		if err := db.Exec("INSERT INTO users (id) VALUES (?)", uuid.New()).Error; err == nil || core.IsDuplicateKey(err) {
			t.Errorf("a missing username: %v", err)
		}
		if core.IsDuplicateKey(nil) || core.IsDuplicateKey(errors.New("unique constraint")) {
			t.Error("not a driver error")
		}

		err := db.Transaction(func(tx *gorm.DB) error {
			if ok, err := core.InsertUnlessExists(tx, &core.User{ID: uuid.New(), Username: "ada"}); ok || err != nil {
				t.Errorf("a taken username: %v, %v", ok, err)
			}
			// The transaction is still usable, also on Postgres.
			if ok, err := core.InsertUnlessExists(tx, &core.User{ID: uuid.New(), Username: "bob"}); !ok || err != nil {
				t.Errorf("a free username: %v, %v", ok, err)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
		if count(t, db, &core.User{}, "username = ?", "bob") != 1 {
			t.Error("bob was not inserted")
		}
	})
}
