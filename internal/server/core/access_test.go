package core_test

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// accessFixture is a project ada pushed, so ada is its owner, and users
// and groups to share it with.
type accessFixture struct {
	svc   *core.Service
	db    *gorm.DB
	clock *coretest.Clock
	// ada pushed the project. bob has Can edit and cy Can view, directly.
	// dan is in the group data, which has Can view. eve has no role.
	ada, bob, cy, dan, eve core.Caller
	admin                  core.Caller
	data, ops              core.Group
	project                core.Project
}

func newAccess(t *testing.T, d coretest.Database) *accessFixture {
	t.Helper()
	f := &accessFixture{clock: coretest.NewClock(clockAt)}
	// The clock ticks at every read, so the entries of the writes are in
	// the order of the writes.
	tick := func() time.Time {
		f.clock.Advance(time.Second)
		return f.clock.Now()
	}
	f.svc, f.db = d.Service(t, core.Options{Now: tick})
	user := func(name string) core.Caller { return core.Caller{User: coretest.AddUser(t, f.db, name)} }
	f.ada, f.bob, f.cy, f.dan, f.eve = user("ada"), user("bob"), user("cy"), user("dan"), user("eve")
	f.admin = user("root")
	f.admin.Admin = true
	f.data = coretest.AddGroup(t, f.db, "data", f.dan.User)
	// ops has no member who has signed in.
	f.ops = coretest.AddGroup(t, f.db, "ops")
	f.project, _ = coretest.PushLine(t, f.svc, f.ada, "demo", 1)
	coretest.AddUserShare(t, f.db, f.project, f.bob.User, core.RoleEdit)
	coretest.AddUserShare(t, f.db, f.project, f.cy.User, core.RoleView)
	coretest.AddGroupShare(t, f.db, f.project, f.data, core.RoleView)
	return f
}

// shares are the project's shares as "kind name role", in the order
// ListAccess returns them, read by the admin.
func (f *accessFixture) shares(t *testing.T) []string {
	t.Helper()
	list, err := f.svc.ListAccess(context.Background(), f.admin, f.project.ID)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(list.Shares))
	for i, s := range list.Shares {
		out[i] = s.Subject.Kind + " " + s.Subject.Name + " " + string(s.Role)
	}
	return out
}

// shareEntries are the share.* entries, oldest first.
func shareEntries(t *testing.T, db *gorm.DB) []core.AuditEntry {
	t.Helper()
	var es []core.AuditEntry
	if err := db.Where("action LIKE ?", "share.%").Order("at, id").Find(&es).Error; err != nil {
		t.Fatal(err)
	}
	return es
}

// checkShareEntry checks a share.* entry: its action, actor and target,
// and that its details name the subject and hold the old and the new
// role, null for none.
func checkShareEntry(t *testing.T, f *accessFixture, e core.AuditEntry, action core.Action, actor core.User, subject core.Subject, old, new any) {
	t.Helper()
	if e.Action != string(action) || e.ActorID != actor.ID || e.TargetKind != core.TargetProject ||
		e.TargetID != f.project.ID.String() || e.TargetName != f.project.Name {
		t.Errorf("entry %+v, want %s by %s", e, action, actor.Username)
	}
	d := detailsOf(t, e)
	want := map[string]any{"kind": subject.Kind, "id": subject.ID.String(), "name": subject.Name}
	if fmt.Sprint(d["subject"]) != fmt.Sprint(want) {
		t.Errorf("%s: subject %v, want %v", action, d["subject"], want)
	}
	if fmt.Sprint(d["role"]) != fmt.Sprint(map[string]any{"old": old, "new": new}) {
		t.Errorf("%s: role %v, want %v to %v", action, d["role"], old, new)
	}
}

func userOf(c core.Caller) core.Subject {
	return core.Subject{Kind: core.SubjectUser, ID: c.User.ID, Name: c.User.Username}
}

func groupOf(g core.Group) core.Subject {
	return core.Subject{Kind: core.SubjectGroup, ID: g.ID, Name: g.Name}
}

// TestListAccess checks the access list: every share, users first, then
// groups, each by name, with who gave it and when, for anyone who can
// view the project, a group's member included, and for an admin; not for
// anyone else.
func TestListAccess(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newAccess(t, d)
		ctx := context.Background()
		coretest.AddUserShare(t, f.db, f.project, coretest.AddUser(t, f.db, "Zed"), core.RoleView)
		coretest.AddGroupShare(t, f.db, f.project, f.ops, core.RoleOwner)
		coretest.AddGroupShare(t, f.db, f.project, coretest.AddGroup(t, f.db, "Admins"), core.RoleEdit)

		want := []string{
			// Byte order: "Zed" < "ada", and "Admins" < "data".
			"user Zed view", "user ada owner", "user bob edit", "user cy view",
			"group Admins edit", "group data view", "group ops owner",
		}
		// The caller's own role comes with the list: an admin's is Owner.
		roles := map[string]core.Role{"ada": core.RoleOwner, "bob": core.RoleEdit, "cy": core.RoleView, "dan": core.RoleView, "root": core.RoleOwner}
		for _, c := range []core.Caller{f.ada, f.bob, f.cy, f.dan, f.admin} {
			list, err := f.svc.ListAccess(ctx, c, f.project.ID)
			if err != nil {
				t.Fatalf("%s: %v", c.User.Username, err)
			}
			if list.Role != roles[c.User.Username] {
				t.Errorf("%s's role: %q, want %q", c.User.Username, list.Role, roles[c.User.Username])
			}
			var got []string
			for _, s := range list.Shares {
				got = append(got, s.Subject.Kind+" "+s.Subject.Name+" "+string(s.Role))
			}
			if !slices.Equal(got, want) {
				t.Errorf("%s lists %v, want %v", c.User.Username, got, want)
			}
		}
		access, err := f.svc.ListAccess(ctx, f.cy, f.project.ID)
		if err != nil {
			t.Fatal(err)
		}
		list := access.Shares
		// The first push gave ada Owner, by herself, when it ran.
		var created core.AuditEntry
		if err := f.db.Take(&created, "action = ?", core.ActionProjectCreate).Error; err != nil {
			t.Fatal(err)
		}
		ada := list[1]
		if ada.Subject != userOf(f.ada) || ada.GivenBy != f.ada.User.Ref() || ada.GivenAt.Location() != time.UTC ||
			ada.GivenAt.Before(clockAt) || ada.GivenAt.After(created.At) {
			t.Errorf("ada's share: %+v, the project created at %s", ada, created.At)
		}
		if bob := list[2]; bob.Subject != userOf(f.bob) || bob.GivenBy != f.ada.User.Ref() {
			t.Errorf("bob's share: %+v", bob)
		}
		if ops := list[6]; ops.Subject != groupOf(f.ops) {
			t.Errorf("ops's share: %+v", ops)
		}

		if _, err := f.svc.ListAccess(ctx, f.eve, f.project.ID); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("no role: %v, want ErrForbidden", err)
		}
		for _, c := range []core.Caller{f.eve, f.admin} {
			if _, err := f.svc.ListAccess(ctx, c, uuid.New()); !errors.Is(err, core.ErrNotFound) {
				t.Errorf("%s, no project: %v, want ErrNotFound", c.User.Username, err)
			}
		}
	})
}

// TestSetAccess checks giving and changing a role: by an owner, an owner
// through a group and an admin; to a user or a group, each role, Owner
// included; one entry with the old and the new role for each write and
// none for a write that changes nothing; and the refusals, which write
// nothing.
func TestSetAccess(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newAccess(t, d)
		ctx := context.Background()
		// listed is the subject's share as ListAccess has it.
		listed := func(s core.Subject) core.Share {
			t.Helper()
			list, err := f.svc.ListAccess(ctx, f.admin, f.project.ID)
			if err != nil {
				t.Fatal(err)
			}
			for _, sh := range list.Shares {
				if sh.Subject == s {
					return sh
				}
			}
			t.Fatalf("%v has no share", s)
			return core.Share{}
		}

		// Give: eve gets Can view.
		at := f.clock.Now()
		w, err := f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.eve.User.ID, core.RoleView)
		if err != nil {
			t.Fatal(err)
		}
		want := listed(userOf(f.eve))
		if !w.Changed || w.PreviousRole != "" || w.Share != want || want.Role != core.RoleView || want.GivenBy != f.ada.User.Ref() || !want.GivenAt.After(at) {
			t.Errorf("give: %+v, listed %+v", w, want)
		}
		// The answer holds the access after the write, as ListAccess
		// answers it to the caller.
		if list, err := f.svc.ListAccess(ctx, f.ada, f.project.ID); err != nil || w.Access == nil || !reflect.DeepEqual(*w.Access, *list) {
			t.Errorf("give: access %+v, listed %+v, %v", w.Access, list, err)
		}
		if _, _, err := f.svc.Authorize(ctx, f.eve, f.project.ID, core.RoleView); err != nil {
			t.Errorf("eve after the give: %v", err)
		}

		// The same role again changes nothing and writes nothing.
		w, err = f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.eve.User.ID, core.RoleView)
		if err != nil || w.Changed || w.PreviousRole != core.RoleView || w.Share != want || listed(userOf(f.eve)) != want || w.Access == nil {
			t.Errorf("the same role again: %+v, %v", w, err)
		}

		// Change: bob from Can edit to Can view, by the admin, who has no
		// share. Who gave the role and when are those of the change.
		at = f.clock.Now()
		w, err = f.svc.SetAccess(ctx, f.admin, f.project.ID, core.SubjectUser, f.bob.User.ID, core.RoleView)
		if err != nil || !w.Changed || w.PreviousRole != core.RoleEdit || w.Share != listed(userOf(f.bob)) ||
			w.Share.Role != core.RoleView || w.Share.GivenBy != f.admin.User.Ref() || !w.Share.GivenAt.After(at) ||
			w.Access == nil || w.Access.Role != core.RoleOwner {
			t.Errorf("change: %+v, %v", w, err)
		}
		if _, _, err := f.svc.Authorize(ctx, f.bob, f.project.ID, core.RoleEdit); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("bob after the change: %v", err)
		}

		// Owner for a group: every member of ops is an owner, and can give
		// access.
		if _, err := f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectGroup, f.ops.ID, core.RoleOwner); err != nil {
			t.Fatalf("Owner for a group: %v", err)
		}
		if err := f.db.Create(&core.GroupMember{GroupID: f.ops.ID, UserID: f.eve.User.ID}).Error; err != nil {
			t.Fatal(err)
		}
		if _, role, err := f.svc.Authorize(ctx, f.eve, f.project.ID, core.RoleOwner); err != nil || role != core.RoleOwner {
			t.Errorf("a member of ops: %q, %v", role, err)
		}
		if _, err := f.svc.SetAccess(ctx, f.eve, f.project.ID, core.SubjectGroup, f.data.ID, core.RoleEdit); err != nil {
			t.Errorf("an owner through a group gives access: %v", err)
		}
		// Each role to a group and to a user.
		for _, role := range allRoles {
			if _, err := f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectGroup, f.data.ID, role); err != nil {
				t.Errorf("%s to a group: %v", role, err)
			}
			if _, err := f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.cy.User.ID, role); err != nil {
				t.Errorf("%s to a user: %v", role, err)
			}
		}

		es := shareEntries(t, f.db)
		if len(es) != 10 {
			t.Fatalf("%d share entries, want 10: %v", len(es), actions(es))
		}
		checkShareEntry(t, f, es[0], core.ActionShareGive, f.ada.User, userOf(f.eve), nil, "view")
		checkShareEntry(t, f, es[1], core.ActionShareChange, f.admin.User, userOf(f.bob), "edit", "view")
		checkShareEntry(t, f, es[2], core.ActionShareGive, f.ada.User, groupOf(f.ops), nil, "owner")
		checkShareEntry(t, f, es[3], core.ActionShareChange, f.eve.User, groupOf(f.data), "view", "edit")
		// data was on edit, so the loop's first write to it is owner.
		checkShareEntry(t, f, es[4], core.ActionShareChange, f.ada.User, groupOf(f.data), "edit", "owner")
		checkShareEntry(t, f, es[5], core.ActionShareChange, f.ada.User, userOf(f.cy), "view", "owner")
		checkShareEntry(t, f, es[9], core.ActionShareChange, f.ada.User, userOf(f.cy), "edit", "view")

		// The refusals write nothing.
		editor := core.Caller{User: coretest.AddUser(t, f.db, "editor")}
		viewer := core.Caller{User: coretest.AddUser(t, f.db, "viewer")}
		stranger := core.Caller{User: coretest.AddUser(t, f.db, "stranger")}
		coretest.AddUserShare(t, f.db, f.project, editor.User, core.RoleEdit)
		coretest.AddUserShare(t, f.db, f.project, viewer.User, core.RoleView)
		before := f.shares(t)
		entriesBefore := count(t, f.db, &core.AuditEntry{})
		ghost := uuid.New()
		for _, c := range []struct {
			name    string
			caller  core.Caller
			project uuid.UUID
			kind    string
			subject uuid.UUID
			role    core.Role
			want    error
		}{
			{"Can edit", editor, f.project.ID, core.SubjectUser, viewer.User.ID, core.RoleEdit, core.ErrForbidden},
			{"Can edit, its own role", editor, f.project.ID, core.SubjectUser, editor.User.ID, core.RoleOwner, core.ErrForbidden},
			{"Can edit, lowering its own role", editor, f.project.ID, core.SubjectUser, editor.User.ID, core.RoleView, core.ErrForbidden},
			{"Can edit, a group", editor, f.project.ID, core.SubjectGroup, f.data.ID, core.RoleOwner, core.ErrForbidden},
			{"Can view", viewer, f.project.ID, core.SubjectUser, stranger.User.ID, core.RoleView, core.ErrForbidden},
			{"Can view, its own role", viewer, f.project.ID, core.SubjectUser, viewer.User.ID, core.RoleEdit, core.ErrForbidden},
			{"no role", stranger, f.project.ID, core.SubjectUser, stranger.User.ID, core.RoleView, core.ErrForbidden},
			{"no project", f.admin, uuid.New(), core.SubjectUser, f.bob.User.ID, core.RoleView, core.ErrNotFound},
			{"no user", f.ada, f.project.ID, core.SubjectUser, ghost, core.RoleView, core.ErrNotFound},
			{"no group", f.ada, f.project.ID, core.SubjectGroup, ghost, core.RoleView, core.ErrNotFound},
			{"a user's ID as a group", f.ada, f.project.ID, core.SubjectGroup, f.bob.User.ID, core.RoleView, core.ErrNotFound},
			{"an unknown kind", f.ada, f.project.ID, "team", f.data.ID, core.RoleView, core.ErrInvalidParameter},
			{"an unknown role", f.ada, f.project.ID, core.SubjectUser, f.bob.User.ID, "admin", core.ErrInvalidField},
			{"no role given", f.ada, f.project.ID, core.SubjectUser, f.bob.User.ID, "", core.ErrInvalidField},
		} {
			_, err := f.svc.SetAccess(ctx, c.caller, c.project, c.kind, c.subject, c.role)
			if !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", c.name, err, c.want)
			}
		}
		_, err = f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectGroup, ghost, core.RoleView)
		if snf, ok := errors.AsType[*core.SubjectNotFoundError](err); !ok || snf.Kind != core.SubjectGroup || snf.ID != ghost {
			t.Errorf("no group: %v, want a SubjectNotFoundError", err)
		}
		_, err = f.svc.SetAccess(ctx, f.ada, f.project.ID, "team", f.data.ID, core.RoleView)
		if p, ok := errors.AsType[*core.InvalidParameterError](err); !ok || p.Name != "kind" || p.Value != "team" {
			t.Errorf("an unknown kind: %v", err)
		}
		_, err = f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.bob.User.ID, "admin")
		if fe, ok := errors.AsType[*core.InvalidFieldError](err); !ok || fe.Name != "role" {
			t.Errorf("an unknown role: %v", err)
		}
		if got := f.shares(t); !slices.Equal(got, before) {
			t.Errorf("the refusals changed the shares: %v, then %v", before, got)
		}
		if n := count(t, f.db, &core.AuditEntry{}); n != entriesBefore {
			t.Errorf("the refusals wrote %d entries", n-entriesBefore)
		}
	})
}

// TestRemoveAccess checks removing a share: an owner or an admin removes
// anyone's, a user with Can edit or Can view only their own, a removal of
// no share writes nothing, and the removal takes effect at the user's
// next request.
func TestRemoveAccess(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newAccess(t, d)
		ctx := context.Background()

		// Who shares: a user with Can edit or Can view removes no one's
		// access but their own.
		before := f.shares(t)
		for _, c := range []struct {
			name   string
			caller core.Caller
			kind   string
			id     uuid.UUID
		}{
			{"Can edit removes Can view", f.bob, core.SubjectUser, f.cy.User.ID},
			{"Can edit removes the owner", f.bob, core.SubjectUser, f.ada.User.ID},
			{"Can view removes Can edit", f.cy, core.SubjectUser, f.bob.User.ID},
			{"a group's member removes its group", f.dan, core.SubjectGroup, f.data.ID},
			{"no role removes its own", f.eve, core.SubjectUser, f.eve.User.ID},
			{"no role removes another", f.eve, core.SubjectUser, f.cy.User.ID},
		} {
			if _, err := f.svc.RemoveAccess(ctx, c.caller, f.project.ID, c.kind, c.id); !errors.Is(err, core.ErrForbidden) {
				t.Errorf("%s: %v, want ErrForbidden", c.name, err)
			}
		}
		if _, err := f.svc.RemoveAccess(ctx, f.admin, uuid.New(), core.SubjectUser, f.bob.User.ID); !errors.Is(err, core.ErrNotFound) {
			t.Errorf("no project: %v", err)
		}
		_, err := f.svc.RemoveAccess(ctx, f.ada, f.project.ID, "team", f.data.ID)
		if p, ok := errors.AsType[*core.InvalidParameterError](err); !ok || p.Name != "kind" {
			t.Errorf("an unknown kind: %v", err)
		}
		if got := f.shares(t); !slices.Equal(got, before) {
			t.Errorf("the refusals changed the shares: %v, then %v", before, got)
		}
		if es := shareEntries(t, f.db); len(es) != 0 {
			t.Errorf("the refusals wrote %v", actions(es))
		}

		// No share: nothing is removed or written.
		if w, err := f.svc.RemoveAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.eve.User.ID); err != nil || w.PreviousRole != "" || w.Changed || w.Access == nil {
			t.Errorf("no share: %+v, %v", w, err)
		}
		if w, err := f.svc.RemoveAccess(ctx, f.ada, f.project.ID, core.SubjectGroup, uuid.New()); err != nil || w.PreviousRole != "" || w.Changed {
			t.Errorf("no group: %+v, %v", w, err)
		}

		// Effect: bob can read the project; after his access is removed,
		// his next request is refused.
		if _, err := f.svc.GetProject(ctx, f.bob, f.project.ID); err != nil {
			t.Fatal(err)
		}
		if w, err := f.svc.RemoveAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.bob.User.ID); err != nil || w.PreviousRole != core.RoleEdit {
			t.Fatalf("the owner removes Can edit: %+v, %v", w, err)
		}
		if _, err := f.svc.GetProject(ctx, f.bob, f.project.ID); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("bob reads after the removal: %v, want ErrForbidden", err)
		}
		if _, err := f.svc.PushVersion(ctx, f.bob, f.project.ID, coretest.VersionOn(nil, 5)); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("bob pushes after the removal: %v, want ErrForbidden", err)
		}
		if page, err := f.svc.ListProjects(ctx, f.bob, core.PageRequest{}); err != nil || len(page.Items) != 0 {
			t.Errorf("bob's list after the removal: %v, %v", page.Items, err)
		}

		// A user removes their own access; a member of a group that has a
		// role keeps that role.
		coretest.AddUserShare(t, f.db, f.project, f.dan.User, core.RoleEdit)
		// cy's share was all that let cy view the project: the answer has
		// no access list. dan still views it through data.
		if w, err := f.svc.RemoveAccess(ctx, f.cy, f.project.ID, core.SubjectUser, f.cy.User.ID); err != nil || w.PreviousRole != core.RoleView || !w.Changed || w.Access != nil {
			t.Errorf("Can view removes its own: %+v, %v", w, err)
		}
		if w, err := f.svc.RemoveAccess(ctx, f.dan, f.project.ID, core.SubjectUser, f.dan.User.ID); err != nil || w.PreviousRole != core.RoleEdit ||
			w.Access == nil || w.Access.Role != core.RoleView || slices.ContainsFunc(w.Access.Shares, func(sh core.Share) bool { return sh.Subject == userOf(f.dan) }) {
			t.Errorf("Can edit removes its own: %+v, %v", w, err)
		}
		if _, role, err := f.svc.Authorize(ctx, f.dan, f.project.ID, core.RoleView); err != nil || role != core.RoleView {
			t.Errorf("dan keeps data's role: %q, %v", role, err)
		}

		// An admin removes a group's share.
		if w, err := f.svc.RemoveAccess(ctx, f.admin, f.project.ID, core.SubjectGroup, f.data.ID); err != nil || w.PreviousRole != core.RoleView {
			t.Errorf("the admin removes a group's share: %+v, %v", w, err)
		}

		es := shareEntries(t, f.db)
		if len(es) != 4 {
			t.Fatalf("%d share entries, want 4: %v", len(es), actions(es))
		}
		checkShareEntry(t, f, es[0], core.ActionShareRemove, f.ada.User, userOf(f.bob), "edit", nil)
		checkShareEntry(t, f, es[1], core.ActionShareRemove, f.cy.User, userOf(f.cy), "view", nil)
		checkShareEntry(t, f, es[2], core.ActionShareRemove, f.dan.User, userOf(f.dan), "edit", nil)
		checkShareEntry(t, f, es[3], core.ActionShareRemove, f.admin.User, groupOf(f.data), "view", nil)
		if got := f.shares(t); !slices.Equal(got, []string{"user ada owner"}) {
			t.Errorf("shares at the end: %v", got)
		}
		// The versions bob pushed are not his share: nothing else went.
		if n := count(t, f.db, &core.ProjectVersion{}, "project_id = ?", f.project.ID); n != 1 {
			t.Errorf("%d versions", n)
		}
	})
}

// TestLastOwner checks that no sequence of calls leaves a project without
// a share with Owner: the last one cannot be removed or lowered, by
// itself, another owner or an admin; any share with Owner counts, of a
// user or of a group, also a group with no member; and an admin hands a
// project owned by such a group to someone else.
func TestLastOwner(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newAccess(t, d)
		ctx := context.Background()
		refused := func(what string, err error) {
			t.Helper()
			if !errors.Is(err, core.ErrLastOwner) {
				t.Errorf("%s: %v, want ErrLastOwner", what, err)
			}
		}
		owners := func() []string {
			t.Helper()
			e, err := f.svc.GetProject(ctx, f.admin, f.project.ID)
			if err != nil {
				t.Fatal(err)
			}
			return ownerNames(e.Owners)
		}

		entriesBefore := count(t, f.db, &core.AuditEntry{})
		_, err := f.svc.RemoveAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.ada.User.ID)
		refused("the only owner removes itself", err)
		_, err = f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.ada.User.ID, core.RoleEdit)
		refused("the only owner lowers itself", err)
		_, err = f.svc.RemoveAccess(ctx, f.admin, f.project.ID, core.SubjectUser, f.ada.User.ID)
		refused("an admin removes the only owner", err)
		_, err = f.svc.SetAccess(ctx, f.admin, f.project.ID, core.SubjectUser, f.ada.User.ID, core.RoleView)
		refused("an admin lowers the only owner", err)
		if n := count(t, f.db, &core.AuditEntry{}); n != entriesBefore {
			t.Errorf("the refusals wrote %d entries", n-entriesBefore)
		}

		// A group with no member is an owner: ada can leave.
		if _, err := f.svc.SetAccess(ctx, f.ada, f.project.ID, core.SubjectGroup, f.ops.ID, core.RoleOwner); err != nil {
			t.Fatal(err)
		}
		if got := owners(); !slices.Equal(got, []string{"ada", "group ops"}) {
			t.Errorf("owners %v", got)
		}
		if _, err := f.svc.RemoveAccess(ctx, f.ada, f.project.ID, core.SubjectUser, f.ada.User.ID); err != nil {
			t.Fatalf("an owner leaves while a group owns the project: %v", err)
		}
		if got := owners(); !slices.Equal(got, []string{"group ops"}) {
			t.Errorf("owners %v, want the group alone", got)
		}
		_, err = f.svc.RemoveAccess(ctx, f.admin, f.project.ID, core.SubjectGroup, f.ops.ID)
		refused("an admin removes the only owner, a group", err)
		_, err = f.svc.SetAccess(ctx, f.admin, f.project.ID, core.SubjectGroup, f.ops.ID, core.RoleEdit)
		refused("an admin lowers the only owner, a group", err)

		// The admin gives Owner to bob, then the group can go.
		if _, err := f.svc.SetAccess(ctx, f.admin, f.project.ID, core.SubjectUser, f.bob.User.ID, core.RoleOwner); err != nil {
			t.Fatal(err)
		}
		if w, err := f.svc.RemoveAccess(ctx, f.admin, f.project.ID, core.SubjectGroup, f.ops.ID); err != nil || w.PreviousRole != core.RoleOwner {
			t.Errorf("the group goes once bob owns the project: %+v, %v", w, err)
		}
		if got := owners(); !slices.Equal(got, []string{"bob"}) {
			t.Errorf("owners %v", got)
		}
		// bob hands the project to cy: give Owner, then lower his own.
		if _, err := f.svc.SetAccess(ctx, f.bob, f.project.ID, core.SubjectUser, f.cy.User.ID, core.RoleOwner); err != nil {
			t.Fatal(err)
		}
		if _, err := f.svc.SetAccess(ctx, f.bob, f.project.ID, core.SubjectUser, f.bob.User.ID, core.RoleView); err != nil {
			t.Fatal(err)
		}
		if got := owners(); !slices.Equal(got, []string{"cy"}) {
			t.Errorf("owners %v", got)
		}
	})
}

// TestLastOwnerConcurrent checks acceptance criterion "Last owner" of
// https://github.com/nebari-dev/nebi/issues/742 for calls at the same
// moment: two owners who remove each other, remove themselves, or lower
// themselves, all at once, never leave the project without an owner. One
// of each pair goes through, and the other is refused.
func TestLastOwnerConcurrent(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ctx := context.Background()
		ada := core.Caller{User: coretest.AddUser(t, db, "ada")}
		bob := core.Caller{User: coretest.AddUser(t, db, "bob")}
		root := core.Caller{User: coretest.AddUser(t, db, "root"), Admin: true}
		ops := coretest.AddGroup(t, db, "ops")
		remove := func(c core.Caller, kind string, id uuid.UUID) func(uuid.UUID) error {
			return func(p uuid.UUID) error {
				_, err := svc.RemoveAccess(ctx, c, p, kind, id)
				return err
			}
		}
		lower := func(c core.Caller, kind string, id uuid.UUID) func(uuid.UUID) error {
			return func(p uuid.UUID) error {
				_, err := svc.SetAccess(ctx, c, p, kind, id, core.RoleEdit)
				return err
			}
		}
		pairs := []struct {
			name string
			// group says the second owner is ops rather than bob.
			group bool
			a, b  func(p uuid.UUID) error
		}{
			{"remove each other", false, remove(ada, core.SubjectUser, bob.User.ID), remove(bob, core.SubjectUser, ada.User.ID)},
			{"remove themselves", false, remove(ada, core.SubjectUser, ada.User.ID), remove(bob, core.SubjectUser, bob.User.ID)},
			{"lower themselves", false, lower(ada, core.SubjectUser, ada.User.ID), lower(bob, core.SubjectUser, bob.User.ID)},
			{"one removes, one lowers", false, remove(ada, core.SubjectUser, ada.User.ID), lower(bob, core.SubjectUser, bob.User.ID)},
			{"an admin removes both", false, remove(root, core.SubjectUser, ada.User.ID), remove(root, core.SubjectUser, bob.User.ID)},
			{"a user and a group", true, remove(ada, core.SubjectGroup, ops.ID), remove(root, core.SubjectUser, ada.User.ID)},
		}
		const rounds = 15
		for _, pair := range pairs {
			for i := range rounds {
				p := coretest.AddProject(t, db, fmt.Sprintf("%s-%d", strings.ReplaceAll(pair.name, " ", "-"), i), ada.User)
				coretest.AddUserShare(t, db, p, ada.User, core.RoleOwner)
				if pair.group {
					coretest.AddGroupShare(t, db, p, ops, core.RoleOwner)
				} else {
					coretest.AddUserShare(t, db, p, bob.User, core.RoleOwner)
				}
				start := make(chan struct{})
				var wg sync.WaitGroup
				errs := make([]error, 2)
				for j, call := range []func(uuid.UUID) error{pair.a, pair.b} {
					wg.Go(func() {
						<-start
						errs[j] = call(p.ID)
					})
				}
				close(start)
				wg.Wait()
				if n := count(t, db, &core.ProjectShare{}, "project_id = ? AND role = ?", p.ID, core.RoleOwner); n != 1 {
					t.Fatalf("%s, round %d: %d owners after %v", pair.name, i, n, errs)
				}
				failed := 0
				for _, err := range errs {
					switch {
					case err == nil:
					case errors.Is(err, core.ErrLastOwner) || errors.Is(err, core.ErrForbidden):
						failed++
					default:
						t.Fatalf("%s, round %d: %v", pair.name, i, err)
					}
				}
				if failed != 1 {
					t.Errorf("%s, round %d: %v, want one refusal", pair.name, i, errs)
				}
				if n := count(t, db, &core.AuditEntry{}, "target_id = ? AND action LIKE ?", p.ID.String(), "share.%"); n != 1 {
					t.Errorf("%s, round %d: %d share entries, want 1", pair.name, i, n)
				}
			}
		}
	})
}

// TestSearchUsersAndGroups checks the searches: a page of the users or
// groups whose name holds the text, ignoring case (every letter for a
// username, which is stored in lower case, and ASCII letters only for a
// group), with LIKE's wildcards taken as text, in name order, for any signed-in user; an empty text
// lists every one; and the paging rule.
func TestSearchUsersAndGroups(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		ctx := context.Background()
		for _, name := range []string{"ada", "bob", "abby", "a_b", "a%b", `a\b`, "xavier", "élodie"} {
			coretest.AddUser(t, db, name)
		}
		for _, name := range []string{"Data", "data-eng", "Admins", "ops", "a_b", "Équipe"} {
			coretest.AddGroup(t, db, name)
		}
		caller := core.Caller{User: coretest.AddUser(t, db, "zoe")}
		users := func(search string, limit int) []string {
			t.Helper()
			var out []string
			req := core.SearchRequest{Search: search, Page: core.PageRequest{Limit: &limit}}
			for {
				page, err := svc.SearchUsers(ctx, caller, req)
				if err != nil {
					t.Fatalf("users %q: %v", search, err)
				}
				if len(page.Items) > limit || page.Items == nil {
					t.Fatalf("users %q: page %v, limit %d", search, page.Items, limit)
				}
				for _, u := range page.Items {
					if u.ID == uuid.Nil {
						t.Errorf("user %s has no ID", u.Username)
					}
					out = append(out, u.Username)
				}
				if page.NextCursor == "" {
					return out
				}
				req.Page.Cursor = page.NextCursor
			}
		}
		groups := func(search string, limit int) []string {
			t.Helper()
			var out []string
			req := core.SearchRequest{Search: search, Page: core.PageRequest{Limit: &limit}}
			for {
				page, err := svc.SearchGroups(ctx, caller, req)
				if err != nil {
					t.Fatalf("groups %q: %v", search, err)
				}
				for _, g := range page.Items {
					if g.ID == uuid.Nil {
						t.Errorf("group %s has no ID", g.Name)
					}
					out = append(out, g.Name)
				}
				if page.NextCursor == "" {
					return out
				}
				req.Page.Cursor = page.NextCursor
			}
		}
		for _, c := range []struct {
			search string
			want   []string
		}{
			{"", []string{"a%b", `a\b`, "a_b", "abby", "ada", "bob", "xavier", "zoe", "élodie"}},
			{"b", []string{"a%b", `a\b`, "a_b", "abby", "bob"}},
			{"B", []string{"a%b", `a\b`, "a_b", "abby", "bob"}},
			{"_", []string{"a_b"}},
			{"%", []string{"a%b"}},
			{`\`, []string{`a\b`}},
			{"a_", []string{"a_b"}},
			{"xav", []string{"xavier"}},
			// A username is in lower case, so a search is lowercased in
			// full: É finds é.
			{"ÉLODIE", []string{"élodie"}},
			{"élodie", []string{"élodie"}},
			{"nobody", nil},
		} {
			for _, limit := range []int{1, 3, 100} {
				if got := users(c.search, limit); !slices.Equal(got, c.want) {
					t.Errorf("users %q, limit %d: %v, want %v", c.search, limit, got, c.want)
				}
			}
		}
		for _, c := range []struct {
			search string
			want   []string
		}{
			// Byte order: upper case first, and a name that starts outside
			// ASCII last.
			{"", []string{"Admins", "Data", "a_b", "data-eng", "ops", "Équipe"}},
			{"DATA", []string{"Data", "data-eng"}},
			{"a", []string{"Admins", "Data", "a_b", "data-eng"}},
			{"_", []string{"a_b"}},
			// Only the case of ASCII letters is ignored, on both drivers:
			// É matches itself, and é does not match it.
			{"Équipe", []string{"Équipe"}},
			{"QUIPE", []string{"Équipe"}},
			{"équipe", nil},
		} {
			for _, limit := range []int{1, 2, 100} {
				if got := groups(c.search, limit); !slices.Equal(got, c.want) {
					t.Errorf("groups %q, limit %d: %v, want %v", c.search, limit, got, c.want)
				}
			}
		}

		// The refusals.
		if _, err := svc.SearchUsers(ctx, core.Caller{}, core.SearchRequest{}); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("users with no caller: %v", err)
		}
		if _, err := svc.SearchGroups(ctx, core.Caller{}, core.SearchRequest{}); !errors.Is(err, core.ErrForbidden) {
			t.Errorf("groups with no caller: %v", err)
		}
		long := strings.Repeat("é", core.MaxGroupNameBytes+1)
		for name, search := range map[string]func(core.SearchRequest) error{
			"users": func(r core.SearchRequest) error { _, err := svc.SearchUsers(ctx, caller, r); return err },
			"groups": func(r core.SearchRequest) error {
				_, err := svc.SearchGroups(ctx, caller, r)
				return err
			},
		} {
			if p, ok := errors.AsType[*core.InvalidParameterError](search(core.SearchRequest{Search: long})); !ok || p.Name != "search" {
				t.Errorf("%s, a search over its bound: %v", name, p)
			}
			if err := search(core.SearchRequest{Search: strings.Repeat("é", core.MaxGroupNameBytes)}); err != nil {
				t.Errorf("%s, a search at its bound: %v", name, err)
			}
			for _, limit := range []int{0, core.MaxLimit + 1} {
				if p, ok := errors.AsType[*core.InvalidParameterError](search(core.SearchRequest{Page: core.PageRequest{Limit: &limit}})); !ok || p.Name != "limit" {
					t.Errorf("%s, limit %d: %v", name, limit, p)
				}
			}
			cursor := base64.RawURLEncoding.EncodeToString([]byte(`{"l":"projects","k":["x","` + uuid.NewString() + `"]}`))
			if p, ok := errors.AsType[*core.InvalidParameterError](search(core.SearchRequest{Page: core.PageRequest{Cursor: cursor}})); !ok || p.Name != "cursor" {
				t.Errorf("%s, another list's cursor: %v", name, p)
			}
		}
		// A cursor of one list is not the other's.
		page, err := svc.SearchUsers(ctx, caller, core.SearchRequest{Page: core.PageRequest{Limit: coretest.IntPtr(1)}})
		if err != nil || page.NextCursor == "" {
			t.Fatal(err)
		}
		if _, err := svc.SearchGroups(ctx, caller, core.SearchRequest{Page: core.PageRequest{Cursor: page.NextCursor}}); !errors.Is(err, core.ErrInvalidParameter) {
			t.Errorf("groups with a cursor of users: %v", err)
		}
	})
}
