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

// tagOn returns the version the tag is on, from the rows, or nil.
func tagOn(t *testing.T, f *lineFixture, name string) *string {
	t.Helper()
	var rows []core.ProjectTag
	if err := f.db.Find(&rows, "project_id = ? AND name = ?", f.project.ID, name).Error; err != nil {
		t.Fatal(err)
	}
	if len(rows) == 0 {
		return nil
	}
	return &rows[0].VersionID
}

func describe(id *string) string {
	if id == nil {
		return "none"
	}
	return (*id)[:6]
}

// TestSetTag checks a tag write for each combination of where the tag is,
// expected_version_id and overwrite: it sets or moves the tag, conflicts
// naming where the tag is, or changes nothing, and writes tag.set or
// tag.move only when it changes the tag.
func TestSetTag(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 3)
		ctx := context.Background()
		a, b, c := f.line[0].ID, f.line[1].ID, f.line[2].ID
		for i, tc := range []struct {
			name      string
			on        *string // where the tag is before
			to        string
			expected  *string
			overwrite bool
			// conflict is true for a *TagConflictError naming on.
			conflict bool
			changed  bool
		}{
			{"new, expected none", nil, a, nil, false, false, true},
			{"new, expected empty", nil, a, coretest.Ptr(""), false, false, true},
			{"new, expected a version", nil, a, &b, false, true, false},
			{"new, expected a version, overwrite", nil, a, &b, true, false, true},
			{"new, overwrite", nil, a, nil, true, false, true},
			{"move, expected where it is", &a, b, &a, false, false, true},
			{"move, expected none", &a, b, nil, false, true, false},
			{"move, expected elsewhere", &a, b, &c, false, true, false},
			{"move, expected where it goes", &a, b, &b, false, true, false},
			{"move, expected elsewhere, overwrite", &a, b, &c, true, false, true},
			{"move, expected none, overwrite", &a, b, nil, true, false, true},
			{"already there, expected there", &a, a, &a, false, false, false},
			{"already there, expected none", &a, a, nil, false, false, false},
			{"already there, expected elsewhere", &a, a, &c, false, false, false},
			{"already there, overwrite", &a, a, &c, true, false, false},
		} {
			name := fmt.Sprintf("t%d", i)
			if tc.on != nil {
				if _, err := f.svc.SetTag(ctx, f.owner, f.project.ID, core.SetTagRequest{Name: name, VersionID: *tc.on}); err != nil {
					t.Fatal(err)
				}
			}
			f.clock.Advance(time.Second)
			before := len(entries(t, f.db))
			w, err := f.svc.SetTag(ctx, f.editor, f.project.ID, core.SetTagRequest{Name: name, VersionID: tc.to, ExpectedVersionID: tc.expected, Overwrite: tc.overwrite})
			wantOn := tc.on
			if !tc.conflict {
				wantOn = &tc.to
			}
			if got := tagOn(t, f, name); !sameID(got, wantOn) {
				t.Errorf("%s: the tag is on %s, want %s", tc.name, describe(got), describe(wantOn))
			}
			es := entries(t, f.db)[before:]
			if tc.conflict {
				var tce *core.TagConflictError
				if !errors.As(err, &tce) || !errors.Is(err, core.ErrTagConflict) || tce.Tag != name || !sameID(tce.VersionID, tc.on) {
					t.Errorf("%s: got %v, want a conflict on %s", tc.name, err, describe(tc.on))
				}
				switch {
				case tc.on == nil && tce.Current != nil:
					t.Errorf("%s: a conflict on no tag carries %+v", tc.name, tce.Current)
				case tc.on != nil && (tce.Current == nil || tce.Current.Name != name || tce.Current.VersionID != *tc.on || tce.Current.UpdatedBy != f.owner.User.Ref()):
					t.Errorf("%s: the conflict carries %+v, want the tag on %s set by the owner", tc.name, tce.Current, *tc.on)
				}
				if len(es) != 0 {
					t.Errorf("%s: a conflict wrote %v", tc.name, actions(es))
				}
				continue
			}
			if err != nil {
				t.Errorf("%s: %v", tc.name, err)
				continue
			}
			if w.Changed != tc.changed || w.Tag.Name != name || w.Tag.VersionID != tc.to || !sameID(w.PreviousVersionID, tc.on) {
				t.Errorf("%s: answer %+v, want the previous version %s", tc.name, w, describe(tc.on))
			}
			if !tc.changed {
				if len(es) != 0 {
					t.Errorf("%s: a write that changes nothing wrote %v", tc.name, actions(es))
				}
				if w.Tag.UpdatedBy != f.owner.User.Ref() {
					t.Errorf("%s: updated by %+v", tc.name, w.Tag.UpdatedBy)
				}
				continue
			}
			if w.Tag.UpdatedBy != f.editor.User.Ref() || !w.Tag.UpdatedAt.Equal(f.clock.Now()) {
				t.Errorf("%s: answer %+v", tc.name, w)
			}
			if len(es) != 1 || es[0].ActorID != f.editor.User.ID || es[0].TargetID != f.project.ID.String() {
				t.Fatalf("%s: entries %v", tc.name, actions(es))
			}
			dt := detailsOf(t, es[0])
			if tc.on == nil {
				if es[0].Action != string(core.ActionTagSet) || dt["tag"] != name || dt["version_id"] != tc.to {
					t.Errorf("%s: entry %s %v", tc.name, es[0].Action, dt)
				}
			} else if o, n := change(dt, "version_id"); es[0].Action != string(core.ActionTagMove) || dt["tag"] != name || o != *tc.on || n != tc.to {
				t.Errorf("%s: entry %s %v", tc.name, es[0].Action, dt)
			}
		}
	})
}

// TestRemoveTag checks a tag removal for each combination of where the
// tag is, expected_version_id and overwrite, and that removing a tag that
// is not there succeeds and writes nothing.
func TestRemoveTag(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		a, b := f.line[0].ID, f.line[1].ID
		for i, tc := range []struct {
			name      string
			on        *string
			expected  *string
			overwrite bool
			conflict  bool
			removed   bool
		}{
			{"absent, expected none", nil, nil, false, false, false},
			{"absent, expected a version", nil, &a, false, false, false},
			{"absent, overwrite", nil, &a, true, false, false},
			{"expected where it is", &a, &a, false, false, true},
			{"expected none", &a, nil, false, true, false},
			{"expected empty", &a, coretest.Ptr(""), false, true, false},
			{"expected elsewhere", &a, &b, false, true, false},
			{"expected elsewhere, overwrite", &a, &b, true, false, true},
			{"expected none, overwrite", &a, nil, true, false, true},
		} {
			name := fmt.Sprintf("t%d", i)
			if tc.on != nil {
				if _, err := f.svc.SetTag(ctx, f.owner, f.project.ID, core.SetTagRequest{Name: name, VersionID: *tc.on}); err != nil {
					t.Fatal(err)
				}
			}
			f.clock.Advance(time.Second)
			before := len(entries(t, f.db))
			removed, err := f.svc.RemoveTag(ctx, f.editor, f.project.ID, core.RemoveTagRequest{Name: name, ExpectedVersionID: tc.expected, Overwrite: tc.overwrite})
			es := entries(t, f.db)[before:]
			if tc.conflict {
				var tce *core.TagConflictError
				if !errors.As(err, &tce) || tce.Tag != name || !sameID(tce.VersionID, tc.on) || tce.Current == nil || tce.Current.VersionID != *tc.on ||
					len(es) != 0 || !sameID(tagOn(t, f, name), tc.on) {
					t.Errorf("%s: got %v, entries %v", tc.name, err, actions(es))
				}
				continue
			}
			if err != nil || removed != tc.removed || tagOn(t, f, name) != nil {
				t.Errorf("%s: removed %v, %v", tc.name, removed, err)
				continue
			}
			if !tc.removed {
				if len(es) != 0 {
					t.Errorf("%s: removing nothing wrote %v", tc.name, actions(es))
				}
				continue
			}
			if len(es) != 1 || es[0].Action != string(core.ActionTagRemove) || es[0].ActorID != f.editor.User.ID {
				t.Fatalf("%s: entries %v", tc.name, actions(es))
			}
			if dt := detailsOf(t, es[0]); dt["tag"] != name || dt["version_id"] != *tc.on {
				t.Errorf("%s: details %v", tc.name, dt)
			}
		}
	})
}

// TestTagRefusals checks the refusals of a tag write: the roles first,
// then the name rule, "latest" included, then a version that is not in
// the line.
func TestTagRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		_, otherLine := coretest.PushLine(t, f.svc, f.owner, "other", 2)
		v := f.latest()
		for _, c := range []struct {
			name    string
			caller  core.Caller
			project uuid.UUID
			req     core.SetTagRequest
			want    error
		}{
			{"no project", f.admin, uuid.New(), core.SetTagRequest{Name: "v1", VersionID: v}, core.ErrNotFound},
			{"no role", f.none, f.project.ID, core.SetTagRequest{Name: "latest", VersionID: "x"}, core.ErrForbidden},
			{"view only", f.viewer, f.project.ID, core.SetTagRequest{Name: "latest", VersionID: "x"}, core.ErrForbidden},
			{"latest", f.editor, f.project.ID, core.SetTagRequest{Name: "latest", VersionID: "x"}, core.ErrInvalidParameter},
			{"Latest", f.editor, f.project.ID, core.SetTagRequest{Name: "Latest", VersionID: v}, core.ErrInvalidParameter},
			{"sha-", f.editor, f.project.ID, core.SetTagRequest{Name: "sha-1", VersionID: v}, core.ErrInvalidParameter},
			{"a version ID", f.editor, f.project.ID, core.SetTagRequest{Name: v, VersionID: v}, core.ErrInvalidParameter},
			{"a space", f.editor, f.project.ID, core.SetTagRequest{Name: "a b", VersionID: v}, core.ErrInvalidParameter},
			{"empty", f.editor, f.project.ID, core.SetTagRequest{Name: "", VersionID: v}, core.ErrInvalidParameter},
			{"too long", f.editor, f.project.ID, core.SetTagRequest{Name: strings.Repeat("a", 129), VersionID: v}, core.ErrInvalidParameter},
			{"another project's version", f.editor, f.project.ID, core.SetTagRequest{Name: "v1", VersionID: otherLine[1].ID}, core.ErrNotFound},
			{"no version", f.editor, f.project.ID, core.SetTagRequest{Name: "v1"}, core.ErrInvalidField},
		} {
			_, err := f.svc.SetTag(ctx, c.caller, c.project, c.req)
			if !errors.Is(err, c.want) {
				t.Errorf("set, %s: got %v, want %v", c.name, err, c.want)
			}
			var ip *core.InvalidParameterError
			if errors.As(err, &ip) && ip.Name != "tag" {
				t.Errorf("set, %s: the parameter %s", c.name, ip.Name)
			}
			_, err = f.svc.RemoveTag(ctx, c.caller, c.project, core.RemoveTagRequest{Name: c.req.Name, Overwrite: true})
			want := c.want
			if (errors.Is(want, core.ErrNotFound) || errors.Is(want, core.ErrInvalidField)) && c.project == f.project.ID {
				want = nil // a remove names no version
			}
			if !errors.Is(err, want) {
				t.Errorf("remove, %s: got %v, want %v", c.name, err, want)
			}
		}
		if n := count(t, f.db, &core.ProjectTag{}); n != 0 {
			t.Errorf("refusals stored %d tags", n)
		}
		if n := count(t, f.db, &core.AuditEntry{}, "action LIKE ?", "tag.%"); n != 0 {
			t.Errorf("refusals wrote %d entries", n)
		}
	})
}

// TestTagRoles checks who reads and who writes tags.
func TestTagRoles(t *testing.T) {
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
			_, err := f.svc.ListTags(ctx, c.caller, f.project.ID, core.PageRequest{})
			if (err == nil) != c.read || (err != nil && !errors.Is(err, core.ErrForbidden)) {
				t.Errorf("%s: list %v", c.name, err)
			}
			name := fmt.Sprint("t", i)
			_, err = f.svc.SetTag(ctx, c.caller, f.project.ID, core.SetTagRequest{Name: name, VersionID: f.latest()})
			if (err == nil) != c.write || (err != nil && !errors.Is(err, core.ErrForbidden)) {
				t.Errorf("%s: set %v", c.name, err)
			}
			_, err = f.svc.RemoveTag(ctx, c.caller, f.project.ID, core.RemoveTagRequest{Name: name, ExpectedVersionID: coretest.Ptr(f.latest())})
			if (err == nil) != c.write || (err != nil && !errors.Is(err, core.ErrForbidden)) {
				t.Errorf("%s: remove %v", c.name, err)
			}
		}
		if _, err := f.svc.ListTags(ctx, f.admin, uuid.New(), core.PageRequest{}); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("list of no project: %v", err)
		}
	})
}

// TestListTags checks the order of the list, byte by byte on both
// drivers, its paging, the user and time of each tag, and the cursors it
// refuses.
func TestListTags(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		names := []string{"b", "B", "a", "_x", "a.1", "a-1", "Z9", "stable"}
		for i, n := range names {
			if _, err := f.svc.SetTag(ctx, f.editor, f.project.ID, core.SetTagRequest{Name: n, VersionID: f.line[i%2].ID}); err != nil {
				t.Fatal(err)
			}
		}
		other, otherLine := coretest.PushLine(t, f.svc, f.owner, "other", 1)
		if _, err := f.svc.SetTag(ctx, f.owner, other.ID, core.SetTagRequest{Name: "a", VersionID: otherLine[0].ID}); err != nil {
			t.Fatal(err)
		}
		want := slices.Clone(names)
		slices.Sort(want)
		for _, limit := range []int{1, 3, 100} {
			var got []string
			cursor := ""
			for {
				pg, err := f.svc.ListTags(ctx, f.viewer, f.project.ID, core.PageRequest{Limit: &limit, Cursor: cursor})
				if err != nil {
					t.Fatal(err)
				}
				for _, tag := range pg.Items {
					got = append(got, tag.Name)
					if i := slices.Index(names, tag.Name); tag.VersionID != f.line[i%2].ID || tag.UpdatedBy != f.editor.User.Ref() || !tag.UpdatedAt.Equal(clockAt) {
						t.Errorf("tag %+v", tag)
					}
				}
				if cursor = pg.NextCursor; cursor == "" {
					break
				}
			}
			if !slices.Equal(got, want) {
				t.Errorf("limit %d: %v, want %v", limit, got, want)
			}
		}
		mine, err := f.svc.ListTags(ctx, f.owner, f.project.ID, core.PageRequest{Limit: coretest.IntPtr(1)})
		if err != nil {
			t.Fatal(err)
		}
		for name, c := range map[string]string{"another project's": mine.NextCursor, "garbage": "x"} {
			if _, err := f.svc.ListTags(ctx, f.owner, other.ID, core.PageRequest{Cursor: c}); !errors.Is(err, core.ErrInvalidParameter) {
				t.Errorf("%s cursor: %v", name, err)
			}
		}
	})
}

// TestTagCompareAndSetConcurrent checks acceptance criterion Tags of
// https://github.com/nebari-dev/nebi/issues/733 on the server: of tag
// writes that arrive together expecting the tag where it is, exactly one
// moves it, and the others conflict naming where it went; writes with
// overwrite all succeed, the last one winning; and of removals that arrive
// together one removes the tag.
func TestTagCompareAndSetConcurrent(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 9)
		ctx := context.Background()
		a := f.line[0].ID
		if _, err := f.svc.SetTag(ctx, f.owner, f.project.ID, core.SetTagRequest{Name: "stable", VersionID: a}); err != nil {
			t.Fatal(err)
		}
		const n = 8
		errs := make([]error, n)
		var wg sync.WaitGroup
		for i := range n {
			wg.Go(func() {
				_, errs[i] = f.svc.SetTag(ctx, f.editor, f.project.ID, core.SetTagRequest{Name: "stable", VersionID: f.line[i+1].ID, ExpectedVersionID: &a})
			})
		}
		wg.Wait()
		winner := tagOn(t, f, "stable")
		moved := 0
		for i, err := range errs {
			var tce *core.TagConflictError
			switch {
			case err == nil:
				moved++
				if *winner != f.line[i+1].ID {
					t.Errorf("write %d succeeded, and the tag is on %s", i, describe(winner))
				}
			case errors.As(err, &tce):
				if !sameID(tce.VersionID, winner) {
					t.Errorf("write %d: a conflict on %s, the tag is on %s", i, describe(tce.VersionID), describe(winner))
				}
			default:
				t.Errorf("write %d: %v", i, err)
			}
		}
		if moved != 1 {
			t.Errorf("%d writes moved the tag", moved)
		}
		if c := count(t, f.db, &core.AuditEntry{}, "action = ?", core.ActionTagMove); c != 1 {
			t.Errorf("%d tag.move entries", c)
		}

		// Overwrite: every write succeeds.
		for i := range n {
			wg.Go(func() {
				_, errs[i] = f.svc.SetTag(ctx, f.editor, f.project.ID, core.SetTagRequest{Name: "stable", VersionID: f.line[i].ID, Overwrite: true})
			})
		}
		wg.Wait()
		for i, err := range errs {
			if err != nil {
				t.Errorf("overwrite %d: %v", i, err)
			}
		}
		if c := count(t, f.db, &core.ProjectTag{}); c != 1 {
			t.Errorf("%d tags", c)
		}

		// Removals expecting it where it is: one removes it.
		on := tagOn(t, f, "stable")
		removed := make([]bool, n)
		for i := range n {
			wg.Go(func() {
				removed[i], errs[i] = f.svc.RemoveTag(ctx, f.editor, f.project.ID, core.RemoveTagRequest{Name: "stable", ExpectedVersionID: on})
			})
		}
		wg.Wait()
		count := 0
		for i, err := range errs {
			if err != nil {
				t.Errorf("remove %d: %v", i, err)
			}
			if removed[i] {
				count++
			}
		}
		if count != 1 || tagOn(t, f, "stable") != nil {
			t.Errorf("%d removals removed the tag", count)
		}
	})
}

// TestTagsFailedEntryRollsBack checks that a tag is not set, moved or
// removed when its entry cannot be written.
func TestTagsFailedEntryRollsBack(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLine(t, d, 2)
		ctx := context.Background()
		if _, err := f.svc.SetTag(ctx, f.owner, f.project.ID, core.SetTagRequest{Name: "stable", VersionID: f.line[0].ID}); err != nil {
			t.Fatal(err)
		}
		fail := failAuditInserts(t, f.db)
		fail.Store(true)
		if _, err := f.svc.SetTag(ctx, f.owner, f.project.ID, core.SetTagRequest{Name: "stable", VersionID: f.line[1].ID, Overwrite: true}); err == nil {
			t.Error("move with the entry failing: want an error")
		}
		if _, err := f.svc.SetTag(ctx, f.owner, f.project.ID, core.SetTagRequest{Name: "new", VersionID: f.line[1].ID}); err == nil {
			t.Error("set with the entry failing: want an error")
		}
		if _, err := f.svc.RemoveTag(ctx, f.owner, f.project.ID, core.RemoveTagRequest{Name: "stable", Overwrite: true}); err == nil {
			t.Error("remove with the entry failing: want an error")
		}
		if on := tagOn(t, f, "stable"); on == nil || *on != f.line[0].ID || tagOn(t, f, "new") != nil {
			t.Errorf("tags after failed entries: stable on %s", describe(on))
		}
	})
}
