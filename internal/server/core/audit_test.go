package core_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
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
			{"unknown action", "share.grant", core.TargetProject, "p", nil, "unknown action"},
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

// TestAuditLog checks the read of the audit log: admins only, newest
// first, each actor as a UserRef, details as a JSON object.
func TestAuditLog(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		ctx := context.Background()
		clock := coretest.NewClock(time.Time{})
		svc, db := d.Service(t, core.Options{Now: clock.Now, AdminGroups: []string{"admins"}})
		ada := signIn(t, svc, claims("s-1", "ada", "admins"))
		clock.Advance(time.Second)
		bob := signIn(t, svc, claims("s-2", "bob"))

		if _, err := svc.AuditLog(ctx, bob, core.PageRequest{}); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("a user who is not an admin: %v, want ErrForbidden", err)
		}
		p, err := svc.AuditLog(ctx, ada, core.PageRequest{})
		if err != nil {
			t.Fatal(err)
		}
		if p.NextCursor != "" || len(p.Items) != 4 {
			t.Fatalf("page %+v", p)
		}
		first := p.Items[0]
		if first.Action != core.ActionUserCreate || first.Actor != bob.User.Ref() || first.TargetName != "bob" || first.TargetID != bob.User.ID.String() || first.TargetKind != core.TargetUser {
			t.Errorf("newest entry %+v", first)
		}
		if !first.At.Equal(clock.Now()) || first.At.Location() != time.UTC {
			t.Errorf("newest entry at %s, want %s", first.At, clock.Now())
		}
		var details map[string]any
		if err := json.Unmarshal(first.Details, &details); err != nil || details["username"] != "bob" {
			t.Errorf("details %s: %v", first.Details, err)
		}
		for _, r := range p.Items[1:] {
			if r.Actor != ada.User.Ref() || r.At.After(first.At) {
				t.Errorf("entry %+v", r)
			}
		}

		// The actor resolves to the current username.
		signIn(t, svc, claims("s-2", "robert"))
		p, err = svc.AuditLog(ctx, ada, core.PageRequest{})
		if err != nil || p.Items[0].Actor.Username != "robert" || p.Items[1].Actor.Username != "robert" {
			t.Errorf("after a rename: %+v, %v", p.Items[:2], err)
		}

		coretest.AddProject(t, db, "a", ada.User)
		coretest.AddProject(t, db, "b", ada.User)
		projects, err := svc.VisibleProjects(ctx, ada, core.PageRequest{Limit: ptr(1)})
		if err != nil || projects.NextCursor == "" {
			t.Fatalf("projects: %+v, %v", projects, err)
		}
		b64 := func(s string) string { return base64.RawURLEncoding.EncodeToString([]byte(s)) }
		for _, cursor := range []string{
			projects.NextCursor,
			b64(`{"l":"audit_log","k":["yesterday","` + uuid.NewString() + `"]}`),
			b64(`{"l":"audit_log","k":["2030-01-01T00:00:00Z","x"]}`),
		} {
			var ip *core.InvalidParameterError
			if _, err := svc.AuditLog(ctx, ada, core.PageRequest{Cursor: cursor}); !errors.As(err, &ip) || ip.Name != "cursor" {
				t.Errorf("cursor %q: %v, want an invalid cursor", cursor, err)
			}
		}
		var ip *core.InvalidParameterError
		if _, err := svc.AuditLog(ctx, ada, core.PageRequest{Limit: ptr(501)}); !errors.As(err, &ip) || ip.Name != "limit" {
			t.Errorf("limit 501: %v", err)
		}
	})
}

func ptr[T any](v T) *T { return &v }

// TestAuditLogPaging checks acceptance criterion Paging on the audit log:
// it is read to the end with no entry missing or twice, newest first, also
// when entries are written during the read, with entries that share a
// time and times with any number of fractional digits.
func TestAuditLogPaging(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		ctx := context.Background()
		clock := coretest.NewClock(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC))
		svc, _ := d.Service(t, core.Options{Now: clock.Now})
		admin := core.Caller{Admin: true}
		write := func(i int) uuid.UUID {
			t.Helper()
			id := uuid.New()
			if err := core.WriteAudit(svc, uuid.New(), core.ActionProjectDelete, core.TargetProject, id.String(), fmt.Sprint(i), nil); err != nil {
				t.Fatal(err)
			}
			return id
		}
		steps := []time.Duration{0, time.Microsecond, 10 * time.Microsecond, time.Millisecond, 100 * time.Millisecond, time.Second, 0, 999999 * time.Microsecond}
		start := map[string]bool{}
		for i := range 45 {
			clock.Advance(steps[i%len(steps)])
			start[write(i).String()] = true
		}

		seen := map[string]int{}
		var last time.Time
		req := core.PageRequest{Limit: ptr(6)}
		for pageNo := 0; ; pageNo++ {
			p, err := svc.AuditLog(ctx, admin, req)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range p.Items {
				seen[r.TargetID]++
				if !last.IsZero() && r.At.After(last) {
					t.Errorf("not newest first: %s after %s", r.At, last)
				}
				last = r.At
			}
			if p.NextCursor == "" {
				break
			}
			// Entries written during the read are newer than every entry
			// read so far, so they come before the cursor.
			clock.Advance(time.Millisecond)
			write(100 + pageNo)
			req.Cursor = p.NextCursor
		}
		for id := range start {
			if seen[id] != 1 {
				t.Errorf("entry %s read %d times", id, seen[id])
			}
		}
		for id, n := range seen {
			if n != 1 {
				t.Errorf("entry %s read %d times", id, n)
			}
		}
		if len(seen) != len(start) {
			t.Errorf("read %d entries, want the %d there at the start", len(seen), len(start))
		}
	})
}

// TestWriteAuditKeySpellings checks that the guard on detail keys
// normalizes a key before it checks it, so the common spellings of a
// token, a header or a manifest file are refused too, at any depth, and
// that the keys core writes pass.
func TestWriteAuditKeySpellings(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		actor := uuid.New()
		for _, key := range []string{
			"pixi.toml", "pixi.lock", "Pixi-Lock", "PIXI TOML", "Access Token", "id-token", "refresh.token",
			"Bearer", "bearer_value", "Authorization", "AUTHORIZATION_HEADER", "jwt", "id-JWT", "Secret Key", "pass-word", "PixiLock", "accessToken",
		} {
			for _, details := range []core.Details{
				{key: "x"},
				{"files": map[string]any{key: "x"}},
				{"files": []any{map[string]any{key: "x"}}},
			} {
				if err := core.WriteAudit(svc, actor, core.ActionVersionPush, core.TargetProject, "p", "n", details); err == nil {
					t.Errorf("details %v were written", details)
				}
			}
		}
		if n := len(entries(t, db)); n != 0 {
			t.Fatalf("%d refused entries were written", n)
		}
		ok := core.Details{
			"user_id": "u", "username": "ada", "email": "a@example.com", "avatar_url": "https://img",
			"issuer": issuer, "subject": "s", "name": "g", "built_in": true, "tag": "v1", "version": core.Change{Old: "a", New: "b"},
		}
		if err := core.WriteAudit(svc, actor, core.ActionVersionPush, core.TargetProject, "p", "n", ok); err != nil {
			t.Errorf("the keys core writes were refused: %v", err)
		}
	})
}

// TestAuditLogPagingThroughOneTime checks that pages of entries that all
// share one time read each of them once: the cursor's ID orders them.
func TestAuditLogPagingThroughOneTime(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, _ := d.Service(t, core.Options{Now: coretest.NewClock(time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)).Now})
		want := map[string]bool{}
		for i := range 20 {
			id := uuid.NewString()
			if err := core.WriteAudit(svc, uuid.New(), core.ActionProjectDelete, core.TargetProject, id, fmt.Sprint(i), nil); err != nil {
				t.Fatal(err)
			}
			want[id] = true
		}
		seen := map[string]int{}
		req := core.PageRequest{Limit: ptr(3)}
		for {
			p, err := svc.AuditLog(context.Background(), core.Caller{Admin: true}, req)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range p.Items {
				seen[r.TargetID]++
			}
			if p.NextCursor == "" {
				break
			}
			req.Cursor = p.NextCursor
		}
		for id := range want {
			if seen[id] != 1 {
				t.Errorf("entry %s read %d times", id, seen[id])
			}
		}
		if len(seen) != len(want) {
			t.Errorf("read %d entries, want %d", len(seen), len(want))
		}
	})
}
