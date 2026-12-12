package core_test

import (
	"reflect"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// TestConstraints checks the constraints of the model on both drivers.
func TestConstraints(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		db := d.Migrated(t)
		create := func(v any) error { return db.Create(v).Error }
		mustCreate := func(what string, v any) {
			t.Helper()
			if err := create(v); err != nil {
				t.Fatalf("%s: %v", what, err)
			}
		}
		mustFail := func(what string, v any) {
			t.Helper()
			if err := create(v); err == nil {
				t.Errorf("%s: want an error", what)
			}
		}

		// Emails may be empty and are not unique; usernames are unique.
		ada := core.User{ID: uuid.New(), Username: "ada"}
		mustCreate("a user with no email", &ada)
		mustCreate("a second user with no email", &core.User{ID: uuid.New(), Username: "bob"})
		mustCreate("a user with an email", &core.User{ID: uuid.New(), Username: "cy", Email: "x@example.com"})
		mustCreate("a second user with the same email", &core.User{ID: uuid.New(), Username: "dee", Email: "x@example.com"})
		mustFail("a second user named ada", &core.User{ID: uuid.New(), Username: "ada"})

		// An issuer and subject name one user.
		mustCreate("an identity", &core.Identity{Issuer: "https://idp", Subject: "1", UserID: ada.ID})
		mustCreate("the same subject of another issuer", &core.Identity{Issuer: "https://other", Subject: "1", UserID: ada.ID})
		mustFail("the same issuer and subject again", &core.Identity{Issuer: "https://idp", Subject: "1", UserID: uuid.New()})

		g := core.Group{ID: uuid.New(), Name: "data"}
		mustCreate("a group", &g)
		mustFail("a second group named data", &core.Group{ID: uuid.New(), Name: "data"})
		mustCreate("a member", &core.GroupMember{GroupID: g.ID, UserID: ada.ID})
		mustFail("the same member again", &core.GroupMember{GroupID: g.ID, UserID: ada.ID})

		// A project name is unique on the whole server.
		p := core.Project{ID: uuid.New(), CreatedBy: ada.ID, Name: "demo"}
		mustCreate("a project", &p)
		mustFail("a second project named demo", &core.Project{ID: uuid.New(), CreatedBy: uuid.New(), Name: "demo"})

		// One share per project and subject.
		mustCreate("an owner share", &core.ProjectShare{ProjectID: p.ID, SubjectKind: core.SubjectUser, SubjectID: ada.ID, Role: core.RoleOwner, CreatedBy: ada.ID})
		mustCreate("a group share", &core.ProjectShare{ProjectID: p.ID, SubjectKind: core.SubjectGroup, SubjectID: g.ID, Role: core.RoleView, CreatedBy: ada.ID})
		mustFail("a second share for the same user", &core.ProjectShare{ProjectID: p.ID, SubjectKind: core.SubjectUser, SubjectID: ada.ID, Role: core.RoleEdit, CreatedBy: ada.ID})

		// No two versions of a project share a base, and the primary key
		// is the project and the ID.
		first := core.ProjectVersion{ProjectID: p.ID, ID: "v1", ContentHash: "h", Author: "ada", PushedBy: ada.ID, Manifest: "m", Lock: "l"}
		mustCreate("a first version", &first)
		mustCreate("a version on it", &core.ProjectVersion{ProjectID: p.ID, ID: "v2", BaseVersionID: &first.ID, ContentHash: "h", Author: "ada", PushedBy: ada.ID, Manifest: "m", Lock: "l"})
		mustFail("a second version on it", &core.ProjectVersion{ProjectID: p.ID, ID: "v3", BaseVersionID: &first.ID, ContentHash: "h", Author: "ada", PushedBy: ada.ID, Manifest: "m", Lock: "l"})
		mustFail("the same ID again", &core.ProjectVersion{ProjectID: p.ID, ID: "v2", ContentHash: "h", Author: "ada", PushedBy: ada.ID, Manifest: "m", Lock: "l"})
		other := core.Project{ID: uuid.New(), CreatedBy: ada.ID, Name: "other"}
		mustCreate("another project", &other)
		mustCreate("the same version in another project", &core.ProjectVersion{ProjectID: other.ID, ID: "v1", ContentHash: "h", Author: "ada", PushedBy: ada.ID, Manifest: "m", Lock: "l"})
		mustCreate("a tag", &core.ProjectTag{ProjectID: p.ID, Name: "stable", VersionID: "v1", UpdatedBy: ada.ID})
		mustFail("the same tag again", &core.ProjectTag{ProjectID: p.ID, Name: "stable", VersionID: "v2", UpdatedBy: ada.ID})
		mustCreate("a record", &core.ProjectPublication{ProjectID: p.ID, Host: "h", Repository: "r", Tag: "t", VersionID: "v1", Digest: "d", ReportedBy: ada.ID})
		mustFail("the same reference again", &core.ProjectPublication{ProjectID: p.ID, Host: "h", Repository: "r", Tag: "t", VersionID: "v2", Digest: "d", ReportedBy: ada.ID})

		var got core.ProjectShare
		if err := db.First(&got, "project_id = ? AND subject_kind = ?", p.ID, core.SubjectGroup).Error; err != nil {
			t.Fatal(err)
		}
		if got.SubjectID != g.ID || got.Role != core.RoleView {
			t.Errorf("group share read back as %+v", got)
		}
	})
}

// TestNoSoftDelete checks that no model has a gorm.DeletedAt: a delete is
// a delete, and users, groups and audit entries are never deleted.
func TestNoSoftDelete(t *testing.T) {
	deletedAt := reflect.TypeFor[gorm.DeletedAt]()
	for _, m := range []any{core.User{}, core.Identity{}, core.Group{}, core.GroupMember{}, core.Project{}, core.ProjectShare{}, core.ProjectVersion{}, core.ProjectTag{}, core.ProjectPublication{}, core.AuditEntry{}} {
		rt := reflect.TypeOf(m)
		for i := range rt.NumField() {
			if rt.Field(i).Type == deletedAt {
				t.Errorf("%s.%s is a soft delete", rt.Name(), rt.Field(i).Name)
			}
		}
	}
}
