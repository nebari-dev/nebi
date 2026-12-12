package core_test

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

func ref(host, repo, tag string) core.PublicationRef {
	return core.PublicationRef{Host: host, Repository: repo, Tag: tag}
}

// lastEntry is the newest entry, which must have the action. The test
// moves the clock on before the write, as entries of one time are in
// action order.
func lastEntry(t *testing.T, f *lineFixture, action core.Action) map[string]any {
	t.Helper()
	es := entries(t, f.db)
	e := es[len(es)-1]
	if e.Action != string(action) || e.TargetKind != core.TargetProject || e.TargetID != f.project.ID.String() || e.TargetName != f.project.Name {
		t.Fatalf("last entry %+v, want %s on the project", e, action)
	}
	return detailsOf(t, e)
}

// change reads a Change from details.
func change(d map[string]any, key string) (old, new any) {
	c, _ := d[key].(map[string]any)
	return c["old"], c["new"]
}

// TestPublications checks a record set, set again, given another digest,
// moved to another version and removed, with each entry and its details,
// and no entry for a write that changes nothing.
func TestPublications(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 3)
		ctx := context.Background()
		r := ref("ghcr.io", "org/demo", "v1")
		set := func(versionID, digest string) *core.PublicationWrite {
			t.Helper()
			w, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: versionID, PublicationRef: r, Digest: digest})
			if err != nil {
				t.Fatalf("set on %s with %s: %v", versionID, digest, err)
			}
			return w
		}
		f.clock.Advance(time.Minute)

		w := set(f.line[1].ID, "sha256:1")
		want := core.Publication{PublicationRef: r, VersionID: f.line[1].ID, Digest: "sha256:1", ReportedBy: f.editor.User.Ref(), ReportedAt: clockAt.Add(time.Minute)}
		if !w.Changed || w.Publication != want {
			t.Errorf("set %+v, want %+v", w, want)
		}
		dt := lastEntry(t, f, core.ActionPublicationSet)
		if o, n := change(dt, "version_id"); dt["host"] != "ghcr.io" || dt["repository"] != "org/demo" || dt["tag"] != "v1" || o != nil || n != f.line[1].ID {
			t.Errorf("set details %v", dt)
		}
		if o, n := change(dt, "digest"); o != nil || n != "sha256:1" {
			t.Errorf("set details %v", dt)
		}

		// The same again changes nothing and writes nothing.
		before := len(entries(t, f.db))
		f.clock.Advance(time.Minute)
		if w := set(f.line[1].ID, "sha256:1"); w.Changed || w.Publication != want {
			t.Errorf("set again %+v", w)
		}
		if n := len(entries(t, f.db)); n != before {
			t.Errorf("a write that changes nothing wrote %d entries", n-before)
		}

		// Another digest, then another version.
		if w := set(f.line[1].ID, "sha256:2"); !w.Changed || w.Publication.Digest != "sha256:2" || w.Publication.VersionID != f.line[1].ID {
			t.Errorf("new digest %+v", w)
		}
		dt = lastEntry(t, f, core.ActionPublicationSet)
		if o, n := change(dt, "digest"); o != "sha256:1" || n != "sha256:2" {
			t.Errorf("new digest details %v", dt)
		}
		if o, n := change(dt, "version_id"); o != f.line[1].ID || n != f.line[1].ID {
			t.Errorf("new digest details %v", dt)
		}
		f.clock.Advance(time.Minute)
		if w := set(f.line[2].ID, "sha256:3"); !w.Changed || w.Publication.VersionID != f.line[2].ID || !w.Publication.ReportedAt.Equal(clockAt.Add(3*time.Minute)) {
			t.Errorf("move %+v", w)
		}
		dt = lastEntry(t, f, core.ActionPublicationSet)
		if o, n := change(dt, "version_id"); o != f.line[1].ID || n != f.line[2].ID {
			t.Errorf("move details %v", dt)
		}
		if n := count(t, f.db, &core.ProjectPublication{}); n != 1 {
			t.Errorf("%d records: a reference names one version", n)
		}

		// Remove, and remove what is not there.
		f.clock.Advance(time.Minute)
		removed, err := f.svc.RemovePublication(ctx, f.owner, f.project.ID, r)
		if err != nil || !removed {
			t.Fatalf("remove: %v, %v", removed, err)
		}
		dt = lastEntry(t, f, core.ActionPublicationRemove)
		if dt["host"] != "ghcr.io" || dt["repository"] != "org/demo" || dt["tag"] != "v1" || dt["version_id"] != f.line[2].ID || dt["digest"] != "sha256:3" {
			t.Errorf("remove details %v", dt)
		}
		before = len(entries(t, f.db))
		for _, gone := range []core.PublicationRef{r, ref("ghcr.io", "org/demo", "never")} {
			if removed, err := f.svc.RemovePublication(ctx, f.owner, f.project.ID, gone); err != nil || removed {
				t.Errorf("remove %v again: %v, %v", gone, removed, err)
			}
		}
		if n := len(entries(t, f.db)); n != before || count(t, f.db, &core.ProjectPublication{}) != 0 {
			t.Errorf("removing nothing wrote %d entries", n-before)
		}
	})
}

// TestPublicationRefusals checks the refusals: a version that is not in
// the line, an empty part of a reference, and the roles, checked first.
func TestPublicationRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		_, otherLine := coretest.PushLine(t, f.svc, f.owner, "other", 2)
		good := core.SetPublicationRequest{VersionID: f.line[0].ID, PublicationRef: ref("h", "r", "t"), Digest: "d"}
		with := func(mut func(*core.SetPublicationRequest)) core.SetPublicationRequest {
			r := good
			mut(&r)
			return r
		}
		for _, c := range []struct {
			name    string
			caller  core.Caller
			project uuid.UUID
			req     core.SetPublicationRequest
			want    error
			param   string
		}{
			{"no project", f.admin, uuid.New(), good, core.ErrNotFound, ""},
			{"no role", f.none, f.project.ID, with(func(r *core.SetPublicationRequest) { r.VersionID = "nope" }), core.ErrForbidden, ""},
			{"view only", f.viewer, f.project.ID, with(func(r *core.SetPublicationRequest) { r.Host = "" }), core.ErrForbidden, ""},
			{"a version not in the line", f.editor, f.project.ID, with(func(r *core.SetPublicationRequest) { r.VersionID = otherLine[1].ID }), core.ErrNotFound, ""},
			{"no version", f.editor, f.project.ID, with(func(r *core.SetPublicationRequest) { r.VersionID = "" }), core.ErrInvalidField, "version_id"},
			{"no host", f.editor, f.project.ID, with(func(r *core.SetPublicationRequest) { r.Host = "" }), core.ErrInvalidField, "host"},
			{"no repository", f.editor, f.project.ID, with(func(r *core.SetPublicationRequest) { r.Repository = "" }), core.ErrInvalidField, "repository"},
			{"no tag", f.editor, f.project.ID, with(func(r *core.SetPublicationRequest) { r.Tag = "" }), core.ErrInvalidField, "tag"},
			{"no digest", f.editor, f.project.ID, with(func(r *core.SetPublicationRequest) { r.Digest = "" }), core.ErrInvalidField, "digest"},
		} {
			_, err := f.svc.SetPublication(ctx, c.caller, c.project, c.req)
			if !errors.Is(err, c.want) {
				t.Errorf("%s: got %v, want %v", c.name, err, c.want)
				continue
			}
			var fe *core.InvalidFieldError
			if c.param != "" && (!errors.As(err, &fe) || fe.Name != c.param) {
				t.Errorf("%s: %v, want the field %s", c.name, err, c.param)
			}
			var vnf *core.VersionNotFoundError
			if errors.Is(c.want, core.ErrNotFound) && c.project == f.project.ID && (!errors.As(err, &vnf) || vnf.VersionID != c.req.VersionID) {
				t.Errorf("%s: %v, want the version %s not found", c.name, err, c.req.VersionID)
			}
		}
		for _, c := range []struct {
			name    string
			caller  core.Caller
			project uuid.UUID
			ref     core.PublicationRef
			want    error
		}{
			{"no project", f.admin, uuid.New(), good.PublicationRef, core.ErrNotFound},
			{"no role", f.none, f.project.ID, good.PublicationRef, core.ErrForbidden},
			{"view only", f.viewer, f.project.ID, ref("", "", ""), core.ErrForbidden},
			{"no host", f.editor, f.project.ID, ref("", "r", "t"), core.ErrInvalidParameter},
			{"no tag", f.editor, f.project.ID, ref("h", "r", ""), core.ErrInvalidParameter},
		} {
			_, err := f.svc.RemovePublication(ctx, c.caller, c.project, c.ref)
			if !errors.Is(err, c.want) {
				t.Errorf("remove, %s: got %v, want %v", c.name, err, c.want)
			}
			if ip, ok := errors.AsType[*core.InvalidParameterError](err); ok && ip.Name != strings.TrimPrefix(c.name, "no ") {
				t.Errorf("remove, %s: the parameter %s", c.name, ip.Name)
			}
		}
		if n := count(t, f.db, &core.ProjectPublication{}); n != 0 {
			t.Errorf("refusals stored %d records", n)
		}
		if n := count(t, f.db, &core.AuditEntry{}, "action LIKE ?", "publication.%"); n != 0 {
			t.Errorf("refusals wrote %d entries", n)
		}
	})
}

// TestPublicationRoles checks who reads and who writes records: every
// role reads and Can edit and above write; nobody without a role does
// either.
func TestPublicationRoles(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		for i, c := range []struct {
			name        string
			caller      core.Caller
			read, write bool
		}{
			{"none", f.none, false, false},
			{"view", f.viewer, true, false},
			{"edit", f.editor, true, true},
			{"group edit", f.groupEditor, true, true},
			{"owner", f.owner, true, true},
			{"admin", f.admin, true, true},
		} {
			_, err := f.svc.ListPublications(ctx, c.caller, f.project.ID, core.PageRequest{})
			if (err == nil) != c.read || (err != nil && !errors.Is(err, core.ErrForbidden)) {
				t.Errorf("%s: list %v", c.name, err)
			}
			r := ref("h", "r", fmt.Sprint(i))
			_, err = f.svc.SetPublication(ctx, c.caller, f.project.ID, core.SetPublicationRequest{VersionID: f.latest(), PublicationRef: r, Digest: "d"})
			if (err == nil) != c.write || (err != nil && !errors.Is(err, core.ErrForbidden)) {
				t.Errorf("%s: set %v", c.name, err)
			}
			_, err = f.svc.RemovePublication(ctx, c.caller, f.project.ID, r)
			if (err == nil) != c.write || (err != nil && !errors.Is(err, core.ErrForbidden)) {
				t.Errorf("%s: remove %v", c.name, err)
			}
		}
		if _, err := f.svc.ListPublications(ctx, f.admin, uuid.New(), core.PageRequest{}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("list of no project: %v", err)
		}
	})
}

// TestListPublications checks the order of the list, byte by byte on
// both drivers, its paging, and the cursors it refuses.
func TestListPublications(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		refs := []core.PublicationRef{
			ref("B.io", "x", "1"), ref("a.io", "x", "1"), ref("a.io", "X", "2"), ref("a.io", "x", "0"),
			ref("a.io", "x", "a"), ref("a.io", "x", "B"), ref("quay.io", "_", "z"), ref("a.io", "x-y", "1"),
		}
		for i, r := range refs {
			if _, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: f.line[i%2].ID, PublicationRef: r, Digest: fmt.Sprint(i)}); err != nil {
				t.Fatal(err)
			}
		}
		// Another project's record is not listed.
		other, otherLine := coretest.PushLine(t, f.svc, f.owner, "other", 1)
		if _, err := f.svc.SetPublication(ctx, f.owner, other.ID, core.SetPublicationRequest{VersionID: otherLine[0].ID, PublicationRef: ref("a.io", "x", "1"), Digest: "o"}); err != nil {
			t.Fatal(err)
		}
		want := slices.Clone(refs)
		slices.SortFunc(want, func(a, b core.PublicationRef) int {
			return cmpStrings(a.Host+"\x00"+a.Repository+"\x00"+a.Tag, b.Host+"\x00"+b.Repository+"\x00"+b.Tag)
		})
		for _, limit := range []int{1, 3, 100} {
			var got []core.PublicationRef
			cursor := ""
			for {
				pg, err := f.svc.ListPublications(ctx, f.viewer, f.project.ID, core.PageRequest{Limit: &limit, Cursor: cursor})
				if err != nil {
					t.Fatal(err)
				}
				for _, p := range pg.Items {
					got = append(got, p.PublicationRef)
					if p.ReportedBy != f.editor.User.Ref() {
						t.Errorf("reported by %+v", p.ReportedBy)
					}
				}
				if cursor = pg.NextCursor; cursor == "" {
					break
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("limit %d: %v\nwant %v", limit, got, want)
			}
		}
		otherPage, err := f.svc.ListPublications(ctx, f.owner, other.ID, core.PageRequest{Limit: coretest.IntPtr(1)})
		if err != nil {
			t.Fatal(err)
		}
		mine, err := f.svc.ListPublications(ctx, f.owner, f.project.ID, core.PageRequest{Limit: coretest.IntPtr(1)})
		if err != nil {
			t.Fatal(err)
		}
		// The other project has one record: no cursor.
		if otherPage.NextCursor != "" {
			t.Fatalf("other project: next cursor %q", otherPage.NextCursor)
		}
		if _, err := f.svc.ListPublications(ctx, f.owner, other.ID, core.PageRequest{Cursor: mine.NextCursor}); !errors.Is(err, core.ErrInvalidParameter) {
			t.Errorf("another project's cursor: %v", err)
		}
	})
}

// cmpStrings compares byte by byte, as Go does.
func cmpStrings(a, b string) int {
	switch {
	case a < b:
		return -1
	case a > b:
		return 1
	}
	return 0
}

// TestPushPublications checks the records a push carries: stored with
// the version, moved from another version, unchanged ones not written
// again, and returned with the version.
func TestPushPublications(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 1)
		ctx := context.Background()
		older := ref("ghcr.io", "org/demo", "stable")
		if _, err := f.svc.SetPublication(ctx, f.owner, f.project.ID, core.SetPublicationRequest{VersionID: f.latest(), PublicationRef: older, Digest: "sha256:0"}); err != nil {
			t.Fatal(err)
		}
		v := f.next(1)
		v.Publications = []core.ReportedPublication{
			{PublicationRef: ref("quay.io", "org/demo", "v2"), Digest: "sha256:2"},
			{PublicationRef: older, Digest: "sha256:1"},
		}
		f.clock.Advance(time.Minute)
		res, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, v)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, p := range res.Publications {
			got = append(got, p.Host+"/"+p.Repository+":"+p.Tag+"@"+p.Digest+" on "+p.VersionID[:4]+" by "+p.ReportedBy.Username)
		}
		on := v.ID[:4]
		if want := []string{"ghcr.io/org/demo:stable@sha256:1 on " + on + " by editor", "quay.io/org/demo:v2@sha256:2 on " + on + " by editor"}; !slices.Equal(got, want) {
			t.Errorf("records %v\nwant %v", got, want)
		}
		es := entries(t, f.db)
		var acts []string
		for _, e := range es[len(es)-3:] {
			acts = append(acts, e.Action)
		}
		slices.Sort(acts)
		if !slices.Equal(acts, []string{"publication.set", "publication.set", "version.push"}) {
			t.Errorf("entries %v", acts)
		}

		// A record the next push carries for a reference that is on v
		// moves to the new version: one entry for the version and one for
		// the record.
		next := coretest.VersionOn(&v.ID, 2)
		next.Publications = []core.ReportedPublication{{PublicationRef: ref("x", "y", "z"), Digest: "d"}}
		if _, err := f.svc.SetPublication(ctx, f.owner, f.project.ID, core.SetPublicationRequest{VersionID: v.ID, PublicationRef: ref("x", "y", "z"), Digest: "d"}); err != nil {
			t.Fatal(err)
		}
		before := len(entries(t, f.db))
		if _, err := f.svc.PushVersion(ctx, f.editor, f.project.ID, next); err != nil {
			t.Fatal(err)
		}
		if n := len(entries(t, f.db)) - before; n != 2 {
			t.Errorf("%d entries for a push that moves one record", n)
		}
	})
}

// TestPublicationsConcurrent checks that writes of one reference that
// arrive together all succeed, the last one winning, with one record.
func TestPublicationsConcurrent(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 4)
		ctx := context.Background()
		const n = 12
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				_, errs[i] = f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{
					VersionID: f.line[i%4].ID, PublicationRef: ref("h", "r", "t"), Digest: fmt.Sprint(i),
				})
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("write %d: %v", i, err)
			}
		}
		if c := count(t, f.db, &core.ProjectPublication{}); c != 1 {
			t.Errorf("%d records", c)
		}
		if c := count(t, f.db, &core.AuditEntry{}, "action = ?", core.ActionPublicationSet); c != n {
			t.Errorf("%d entries for %d changes", c, n)
		}
	})
}

// TestPublicationsFailedEntryRollsBack checks that a record is not set,
// moved or removed when its entry cannot be written.
func TestPublicationsFailedEntryRollsBack(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		r := ref("h", "r", "t")
		if _, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: f.line[0].ID, PublicationRef: r, Digest: "d"}); err != nil {
			t.Fatal(err)
		}
		fail := failAuditInserts(t, f.db)
		fail.Store(true)
		if _, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: f.line[1].ID, PublicationRef: r, Digest: "e"}); err == nil {
			t.Error("move with the entry failing: want an error")
		}
		if _, err := f.svc.SetPublication(ctx, f.editor, f.project.ID, core.SetPublicationRequest{VersionID: f.line[1].ID, PublicationRef: ref("h", "r", "new"), Digest: "e"}); err == nil {
			t.Error("set with the entry failing: want an error")
		}
		if _, err := f.svc.RemovePublication(ctx, f.editor, f.project.ID, r); err == nil {
			t.Error("remove with the entry failing: want an error")
		}
		var rows []core.ProjectPublication
		if err := f.db.Find(&rows).Error; err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].VersionID != f.line[0].ID || rows[0].Digest != "d" {
			t.Errorf("records after failed entries: %+v", rows)
		}
	})
}
