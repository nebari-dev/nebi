package core_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/contenthash"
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

// bad are strings Postgres refuses in text and SQLite would store: a NUL
// character and a byte that is not UTF-8.
var bad = []string{"a\x00b", "\xff"}

// refused says whether err is one of the refusals a value a client sent
// can get, and not an error of the database.
func refused(err error) bool {
	for _, target := range []error{core.ErrInvalidField, core.ErrInvalidParameter, core.ErrInvalidVersion, core.ErrInvalidName} {
		if errors.Is(err, target) {
			return true
		}
	}
	return false
}

// rehash gives v the IDs its fields hash to, so that a test that changes
// a field is refused for that field and not for the IDs.
func rehash(v *core.PushedVersion) {
	v.ID = artifact.VersionID(artifact.VersionInputs{Base: v.BaseVersionID, Manifest: v.Manifest, Lock: v.Lock, Author: v.Author, CreatedAt: v.CreatedAt})
	v.ContentHash = contenthash.Hash(v.Manifest, v.Lock)
}

// TestUnstorableStringsAreRefused checks that every string of every
// request a client sends, set to text both drivers cannot store as it is,
// is refused as what the client sent, and never reaches the database: on
// Postgres it would be a 500, and SQLite would store it. The strings are
// found by walking the request types, so a field added later is covered.
func TestUnstorableStringsAreRefused(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		latest := f.latest()
		pub := core.ReportedPublication{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "acme/demo", Tag: "v1"}, Digest: "sha256:1"}
		if _, err := f.svc.SetTag(ctx, f.editor, f.project.ID, core.SetTagRequest{Name: "v1", VersionID: latest}); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: latest, PublicationRef: pub.PublicationRef, Digest: pub.Digest}); err != nil {
			t.Fatal(err)
		}
		page, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{Page: core.PageRequest{Limit: coretest.IntPtr(1)}})
		if err != nil || page.NextCursor == "" {
			t.Fatalf("a cursor: %v", err)
		}
		cursor := page.NextCursor
		before := map[string]int64{}
		tables := map[string]any{"versions": &core.ProjectVersion{}, "projects": &core.Project{}, "tags": &core.ProjectTag{},
			"publications": &core.ProjectPublication{}, "entries": &core.AuditEntry{}}
		for name, model := range tables {
			before[name] = count(t, f.db, model)
		}

		for _, c := range []struct {
			name string
			// valid makes a valid request.
			valid func() any
			call  func(req any) error
		}{
			{"first push", func() any {
				v := coretest.NewVersion(nil, coretest.Manifest("other", 1), coretest.Lock(1), "ada", coretest.VersionTime(1))
				v.Publications = []core.ReportedPublication{pub}
				return &core.CreateProjectRequest{Name: "other", Version: v}
			}, func(req any) error {
				r := req.(*core.CreateProjectRequest)
				_, err := f.svc.CreateProject(ctx, f.editor, *r)
				return err
			}},
			{"push", func() any {
				v := f.next(1)
				v.Publications = []core.ReportedPublication{pub}
				return &v
			}, func(req any) error {
				_, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, *req.(*core.PushedVersion))
				return err
			}},
			{"set a tag", func() any {
				return &core.SetTagRequest{Name: "v2", VersionID: latest, ExpectedVersionID: coretest.Ptr(latest)}
			}, func(req any) error {
				_, err := f.svc.SetTag(ctx, f.editor, f.project.ID, *req.(*core.SetTagRequest))
				return err
			}},
			{"remove a tag", func() any {
				return &core.RemoveTagRequest{Name: "v1", ExpectedVersionID: coretest.Ptr(latest)}
			}, func(req any) error {
				_, err := f.svc.RemoveTag(ctx, f.editor, f.project.ID, *req.(*core.RemoveTagRequest))
				return err
			}},
			{"set a publication record", func() any {
				return &core.SetPublicationRequest{VersionID: latest, PublicationRef: core.PublicationRef{Host: "quay.io", Repository: "acme/demo", Tag: "v2"}, Digest: "sha256:2"}
			}, func(req any) error {
				_, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, *req.(*core.SetPublicationRequest))
				return err
			}},
			{"remove a publication record", func() any {
				ref := pub.PublicationRef
				return &ref
			}, func(req any) error {
				_, err := f.svc.RemovePublication(ctx, f.editor, f.project.ID, *req.(*core.PublicationRef))
				return err
			}},
			{"list versions", func() any {
				return &core.ListVersionsRequest{After: f.line[0].ID, Page: core.PageRequest{Cursor: cursor}}
			}, func(req any) error {
				_, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, *req.(*core.ListVersionsRequest))
				return err
			}},
			{"read a version", func() any { return &latest }, func(req any) error {
				_, err := f.svc.GetVersion(ctx, f.viewer, f.project.ID, *req.(*string))
				return err
			}},
			{"list tags", func() any { return &core.PageRequest{Cursor: "x"} }, func(req any) error {
				_, err := f.svc.ListTags(ctx, f.viewer, f.project.ID, *req.(*core.PageRequest))
				return err
			}},
			{"list publication records", func() any { return &core.PageRequest{Cursor: "x"} }, func(req any) error {
				_, err := f.svc.ListPublications(ctx, f.viewer, f.project.ID, *req.(*core.PageRequest))
				return err
			}},
			{"list projects", func() any { return &core.PageRequest{Cursor: "x"} }, func(req any) error {
				_, err := f.svc.ListProjects(ctx, f.viewer, *req.(*core.PageRequest))
				return err
			}},
			{"read the audit log", func() any { return &core.PageRequest{Cursor: "x"} }, func(req any) error {
				_, err := f.svc.AuditLog(ctx, f.admin, *req.(*core.PageRequest))
				return err
			}},
			{"search users", func() any { return &core.SearchRequest{Search: "a"} }, func(req any) error {
				_, err := f.svc.SearchUsers(ctx, f.viewer, *req.(*core.SearchRequest))
				return err
			}},
			{"search groups", func() any { return &core.SearchRequest{Search: "a"} }, func(req any) error {
				_, err := f.svc.SearchGroups(ctx, f.viewer, *req.(*core.SearchRequest))
				return err
			}},
		} {
			n := 0
			core.StringLeaves(reflect.ValueOf(c.valid()), c.name, func(path string, _ func(string)) { n++ })
			for i := range n {
				for _, b := range bad {
					req := c.valid()
					var leaf string
					j := 0
					core.StringLeaves(reflect.ValueOf(req), c.name, func(path string, set func(string)) {
						if j == i {
							leaf = path
							set(b)
						}
						j++
					})
					if v, ok := req.(*core.PushedVersion); ok && !strings.HasSuffix(leaf, ".ID") && !strings.HasSuffix(leaf, ".ContentHash") {
						rehash(v)
					}
					if r, ok := req.(*core.CreateProjectRequest); ok && !strings.HasSuffix(leaf, ".ID") && !strings.HasSuffix(leaf, ".ContentHash") {
						rehash(&r.Version)
					}
					if err := c.call(req); !refused(err) {
						t.Errorf("%s with %q: got %v, want a refusal of what was sent", leaf, b, err)
					}
				}
			}
		}
		for name, model := range tables {
			if n := count(t, f.db, model); n != before[name] {
				t.Errorf("the refusals changed the %s: %d, then %d", name, before[name], n)
			}
		}
	})
}

// TestCursorWithUnstorableKey checks that a cursor whose key a client
// changed to hold text both drivers cannot compare is refused as a cursor
// by every list, and never reaches the database.
func TestCursorWithUnstorableKey(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		cursor := func(list string, key ...string) string {
			b, err := json.Marshal(map[string]any{"l": list, "k": key})
			if err != nil {
				t.Fatal(err)
			}
			return base64.RawURLEncoding.EncodeToString(b)
		}
		id := f.project.ID.String()
		// Only a NUL: encoding/json reads a byte that is not UTF-8 as
		// U+FFFD, so a key never holds one.
		for _, b := range []string{"a\x00b"} {
			for _, c := range []struct {
				name string
				list func(core.PageRequest) error
				key  []string
			}{
				{"projects", func(p core.PageRequest) error {
					_, err := f.svc.ListProjects(ctx, f.viewer, p)
					return err
				}, []string{cursor("projects", b, id)}},
				{"versions", func(p core.PageRequest) error {
					_, err := f.svc.ListVersions(ctx, f.viewer, f.project.ID, core.ListVersionsRequest{Page: p})
					return err
				}, []string{cursor("versions/"+id+"/", b)}},
				{"tags", func(p core.PageRequest) error {
					_, err := f.svc.ListTags(ctx, f.viewer, f.project.ID, p)
					return err
				}, []string{cursor("tags/"+id, b)}},
				{"publications", func(p core.PageRequest) error {
					_, err := f.svc.ListPublications(ctx, f.viewer, f.project.ID, p)
					return err
				}, []string{cursor("publications/"+id, b, "r", "t"), cursor("publications/"+id, "h", "r", b)}},
				{"audit log", func(p core.PageRequest) error {
					_, err := f.svc.AuditLog(ctx, f.admin, p)
					return err
				}, []string{cursor("audit_log", "2030-01-01T00:00:00Z", b)}},
			} {
				for _, k := range c.key {
					err := c.list(core.PageRequest{Cursor: k})
					if p, ok := errors.AsType[*core.InvalidParameterError](err); !ok || p.Name != "cursor" {
						t.Errorf("%s, a key with %q: got %v, want an invalid cursor", c.name, b, err)
					}
				}
			}
		}
	})
}

// TestOverlongStringsAreRefused checks the bounds internal/artifact gives
// the text of a version and of a publication record: a value of the bound
// is accepted, counted in characters, and one character more is refused
// for its field, before anything is written.
func TestOverlongStringsAreRefused(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		// Two bytes a character, so a bound in bytes would refuse the
		// values of the bound.
		text := func(n int) string { return strings.Repeat("é", n) }
		pub := func(host, repo, tag, digest int) core.ReportedPublication {
			return core.ReportedPublication{PublicationRef: core.PublicationRef{Host: text(host), Repository: text(repo), Tag: text(tag)}, Digest: text(digest)}
		}
		atBound := pub(artifact.MaxRegistryHostLen, artifact.MaxRepositoryLen, artifact.MaxRegistryTagLen, artifact.MaxDigestLen)
		for _, c := range []struct {
			field string
			edit  func(v *core.PushedVersion)
		}{
			{"author", func(v *core.PushedVersion) { v.Author = text(artifact.MaxAuthorLen + 1) }},
			{"description", func(v *core.PushedVersion) { v.Description = text(artifact.MaxDescriptionLen + 1) }},
			{"publications[1].host", func(v *core.PushedVersion) {
				v.Publications = append(v.Publications, pub(artifact.MaxRegistryHostLen+1, 1, 1, 1))
			}},
			{"publications[1].repository", func(v *core.PushedVersion) {
				v.Publications = append(v.Publications, pub(1, artifact.MaxRepositoryLen+1, 1, 1))
			}},
			{"publications[1].tag", func(v *core.PushedVersion) {
				v.Publications = append(v.Publications, pub(1, 1, artifact.MaxRegistryTagLen+1, 1))
			}},
			{"publications[1].digest", func(v *core.PushedVersion) {
				v.Publications = append(v.Publications, pub(1, 1, 1, artifact.MaxDigestLen+1))
			}},
		} {
			v := f.next(1)
			v.Publications = []core.ReportedPublication{atBound}
			c.edit(&v)
			rehash(&v)
			_, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, v)
			if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != c.field {
				t.Errorf("push, %s over its bound: got %v", c.field, err)
			}
			_, err = f.svc.CreateProject(ctx, f.editor, core.CreateProjectRequest{Name: "other", Version: func() core.PushedVersion {
				first := coretest.NewVersion(nil, coretest.Manifest("other", 1), coretest.Lock(1), "ada", coretest.VersionTime(1))
				first.Publications = []core.ReportedPublication{atBound}
				c.edit(&first)
				rehash(&first)
				return first
			}()})
			if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != "version."+c.field {
				t.Errorf("first push, %s over its bound: got %v", c.field, err)
			}
		}
		for _, c := range []struct {
			field string
			rp    core.ReportedPublication
		}{
			{"host", pub(artifact.MaxRegistryHostLen+1, 1, 1, 1)},
			{"repository", pub(1, artifact.MaxRepositoryLen+1, 1, 1)},
			{"tag", pub(1, 1, artifact.MaxRegistryTagLen+1, 1)},
			{"digest", pub(1, 1, 1, artifact.MaxDigestLen+1)},
		} {
			_, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: f.latest(), PublicationRef: c.rp.PublicationRef, Digest: c.rp.Digest})
			if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != c.field {
				t.Errorf("set a record, %s over its bound: got %v", c.field, err)
			}
			if c.field == "digest" {
				continue
			}
			_, err = f.svc.RemovePublication(ctx, f.editor, f.project.ID, c.rp.PublicationRef)
			if p, ok := errors.AsType[*core.InvalidParameterError](err); !ok || p.Name != c.field {
				t.Errorf("remove a record, %s over its bound: got %v", c.field, err)
			}
		}
		if n := count(t, f.db, &core.ProjectVersion{}); n != 1 {
			t.Errorf("%d versions after the refusals", n)
		}
		if n := count(t, f.db, &core.ProjectPublication{}); n != 0 {
			t.Errorf("%d records after the refusals", n)
		}

		// At the bounds, everything is stored and read back.
		v := f.next(2)
		v.Author = text(artifact.MaxAuthorLen)
		v.Description = text(artifact.MaxDescriptionLen)
		v.Publications = []core.ReportedPublication{atBound}
		rehash(&v)
		if _, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, v); err != nil {
			t.Fatalf("a version at the bounds: %v", err)
		}
		got, err := f.svc.GetVersion(ctx, f.viewer, f.project.ID, v.ID)
		if err != nil || got.Author != v.Author || got.Description != v.Description {
			t.Errorf("the version at the bounds read back as %v, %v", got, err)
		}
		pubs, err := f.svc.ListPublications(ctx, f.viewer, f.project.ID, core.PageRequest{})
		if err != nil || len(pubs.Items) != 1 || pubs.Items[0].Repository != atBound.Repository {
			t.Errorf("the record at the bounds read back as %v, %v", pubs.Items, err)
		}
	})
}

// TestPublicationsPerPush checks that a push and a first push carry at
// most MaxPublicationsPerPush publication records: as many are stored,
// one more is refused for the field before anything is written.
func TestPublicationsPerPush(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		records := func(n int) []core.ReportedPublication {
			out := make([]core.ReportedPublication, n)
			for i := range out {
				out[i] = core.ReportedPublication{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "acme/demo", Tag: fmt.Sprintf("v%d", i)}, Digest: "sha256:1"}
			}
			return out
		}
		over := f.next(1)
		over.Publications = records(core.MaxPublicationsPerPush + 1)
		_, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, over)
		if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != "publications" {
			t.Errorf("a push with one record too many: got %v", err)
		}
		first := coretest.NewVersion(nil, coretest.Manifest("other", 1), coretest.Lock(1), "ada", coretest.VersionTime(1))
		first.Publications = records(core.MaxPublicationsPerPush + 1)
		_, err = f.svc.CreateProject(ctx, f.editor, core.CreateProjectRequest{Name: "other", Version: first})
		if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != "version.publications" {
			t.Errorf("a first push with one record too many: got %v", err)
		}
		if n := count(t, f.db, &core.ProjectPublication{}); n != 0 {
			t.Errorf("the refusals stored %d records", n)
		}

		at := f.next(2)
		at.Publications = records(core.MaxPublicationsPerPush)
		res, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, at)
		if err != nil || len(res.Publications) != core.MaxPublicationsPerPush {
			t.Fatalf("a push with %d records: %v", core.MaxPublicationsPerPush, err)
		}
	})
}
