package core_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// mustParseTime parses an RFC 3339 time, as a client sends one.
func mustParseTime(t *testing.T, s string) time.Time {
	t.Helper()
	at, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		t.Fatal(err)
	}
	return at
}

// TestCreationTimeOutOfRange checks that a creation time the server could
// not store and give back unchanged is refused before anything is
// written, and that the project can still be read afterwards. The IDs of
// the refused versions match their fields, so only the range refuses them.
func TestCreationTimeOutOfRange(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		before := len(entries(t, f.db))
		for _, c := range []struct {
			name string
			at   time.Time
		}{
			// Valid RFC 3339, and year -1 in UTC.
			{"year -1 in UTC", mustParseTime(t, "0000-01-01T00:00:00+01:00")},
			// Valid RFC 3339, and year 10000 in UTC.
			{"year 10000 in UTC", mustParseTime(t, "9999-12-31T23:30:00-01:00")},
			// What a missing created_at decodes to: the database would
			// store the server's clock in its place.
			{"the zero time", time.Time{}},
		} {
			push := coretest.NewVersion(coretest.Ptr(f.latest()), coretest.Manifest("demo", 7), coretest.Lock(7), "ada", c.at)
			_, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, push)
			if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != "created_at" {
				t.Errorf("push, %s: got %v, want an invalid created_at", c.name, err)
			}
			first := coretest.NewVersion(nil, coretest.Manifest("other", 7), coretest.Lock(7), "ada", c.at)
			_, err = f.svc.CreateProject(ctx, f.editor, core.CreateProjectRequest{Name: "other", Version: first})
			if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != "version.created_at" {
				t.Errorf("first push, %s: got %v, want an invalid version.created_at", c.name, err)
			}
		}
		if n := count(t, f.db, &core.ProjectVersion{}); n != 2 {
			t.Errorf("%d versions after the refusals, want 2", n)
		}
		if n := len(entries(t, f.db)); n != before {
			t.Errorf("the refusals wrote %d entries", n-before)
		}
		for _, caller := range []core.Caller{f.viewer, f.admin} {
			if _, err := f.svc.ListVersions(ctx, caller, f.project.ID, core.ListVersionsRequest{}); err != nil {
				t.Errorf("listing the versions: %v", err)
			}
			if _, err := f.svc.ListProjects(ctx, caller, core.PageRequest{}); err != nil {
				t.Errorf("listing the projects: %v", err)
			}
			if _, err := f.svc.GetProject(ctx, caller, f.project.ID); err != nil {
				t.Errorf("reading the project: %v", err)
			}
		}
	})
}

// TestCreationTimeRangeBounds checks that the first and the last time of
// the range are accepted and read back unchanged.
func TestCreationTimeRangeBounds(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		// A clock at the end of the range, so the five-minute rule passes
		// the last time.
		clock := coretest.NewClock(time.Date(9999, time.December, 31, 23, 59, 0, 0, time.UTC))
		svc, db := d.Service(t, core.Options{Now: clock.Now})
		ctx := context.Background()
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		for i, at := range []time.Time{
			mustParseTime(t, "0000-01-01T00:00:00Z"),
			mustParseTime(t, "0000-01-01T01:00:00+01:00"),
			mustParseTime(t, "9999-12-31T23:59:59.999999Z"),
		} {
			name := fmt.Sprintf("demo%d", i)
			v := coretest.NewVersion(nil, coretest.Manifest(name, i), coretest.Lock(i), "ada", at)
			created, err := svc.CreateProject(ctx, ada, core.CreateProjectRequest{Name: name, Version: v})
			if err != nil {
				t.Fatalf("%s: %v", at, err)
			}
			got, err := svc.GetVersion(ctx, ada, created.Project.ID, v.ID)
			if err != nil {
				t.Fatalf("%s: %v", at, err)
			}
			if !got.CreatedAt.Equal(at) {
				t.Errorf("%s was read back as %s", at, got.CreatedAt)
			}
		}
	})
}

// TestAuditLogCursorTimeOutOfRange checks that an audit log cursor whose
// time is outside the range a creation time has, which the server never
// issues, is refused as a cursor.
func TestAuditLogCursorTimeOutOfRange(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		root := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
		for _, at := range []string{"0000-01-01T00:00:00+01:00", "9999-12-31T23:30:00-01:00"} {
			cursor := base64.RawURLEncoding.EncodeToString(fmt.Appendf(nil, `{"l":"audit_log","k":[%q,%q]}`, at, uuid.New()))
			_, err := svc.AuditLog(context.Background(), root, core.PageRequest{Cursor: cursor})
			if p, ok := errors.AsType[*core.InvalidParameterError](err); !ok || p.Name != "cursor" {
				t.Errorf("a cursor at %s: got %v, want an invalid cursor", at, err)
			}
		}
	})
}
