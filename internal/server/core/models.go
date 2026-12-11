package core

import (
	"time"

	"github.com/google/uuid"
)

// User is a person the identity provider has signed in at least once.
// Users are never deleted.
type User struct {
	ID       uuid.UUID `gorm:"type:text;primaryKey"`
	Username string    `gorm:"not null;uniqueIndex"`
	// Email is the verified email of the last token, or empty. It is not
	// unique.
	Email     string
	AvatarURL string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the table of User.
func (User) TableName() string { return "users" }

// Identity binds an issuer and subject to a user. It is the only way a
// token is matched to a user.
type Identity struct {
	Issuer    string    `gorm:"primaryKey"`
	Subject   string    `gorm:"primaryKey"`
	UserID    uuid.UUID `gorm:"type:text;not null;index"`
	CreatedAt time.Time
}

// TableName is the table of Identity.
func (Identity) TableName() string { return "identities" }

// Group is a group of the identity provider, first seen in a token. Groups
// are never deleted, also when their last member leaves.
type Group struct {
	ID        uuid.UUID `gorm:"type:text;primaryKey"`
	Name      string    `gorm:"not null;uniqueIndex"`
	CreatedAt time.Time
}

// TableName is the table of Group.
func (Group) TableName() string { return "groups" }

// GroupMember says a user's last token listed the group.
type GroupMember struct {
	GroupID uuid.UUID `gorm:"type:text;primaryKey"`
	UserID  uuid.UUID `gorm:"type:text;primaryKey;index"`
}

// TableName is the table of GroupMember.
func (GroupMember) TableName() string { return "group_members" }

// Project is a project on the server.
// https://github.com/nebari-dev/nebi/issues/733 adds LatestVersionID.
type Project struct {
	ID uuid.UUID `gorm:"type:text;primaryKey"`
	// CreatedBy is the user who first pushed. It gives no rights.
	CreatedBy uuid.UUID `gorm:"type:text;not null"`
	// Name is unique on the whole server.
	Name      string `gorm:"not null;uniqueIndex"`
	CreatedAt time.Time
	UpdatedAt time.Time
}

// TableName is the table of Project.
func (Project) TableName() string { return "projects" }

// Role is a role on a project.
type Role string

// The three roles, highest first.
const (
	RoleOwner Role = "owner"
	RoleEdit  Role = "edit"
	RoleView  Role = "view"
)

// The two kinds of ProjectShare.SubjectKind.
const (
	SubjectUser  = "user"
	SubjectGroup = "group"
)

// ProjectShare gives a user or a group a role on a project. A project
// always has at least one share with RoleOwner, and a share with
// RoleOwner is always a user's.
//
// The database refuses a share with another kind or role, and a group's
// share with Owner (acceptance criterion Roles of
// https://github.com/nebari-dev/nebi/issues/737), whichever way it is
// written. The last check sits on SubjectID because gorm takes one check
// per field.
type ProjectShare struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey"`
	// SubjectKind is "user" or "group", and SubjectID the user's or the
	// group's ID.
	SubjectKind string    `gorm:"primaryKey;check:chk_project_shares_kind,subject_kind IN ('user', 'group')"`
	SubjectID   uuid.UUID `gorm:"type:text;primaryKey;index;check:chk_project_shares_owner_is_user,subject_kind = 'user' OR role <> 'owner'"`
	Role        Role      `gorm:"not null;check:chk_project_shares_role,role IN ('owner', 'edit', 'view')"`
	CreatedBy   uuid.UUID `gorm:"type:text;not null"`
	CreatedAt   time.Time
}

// TableName is the table of ProjectShare.
func (ProjectShare) TableName() string { return "project_shares" }

// AuditEntry is one line of the audit log. Entries are never changed or
// deleted.
type AuditEntry struct {
	ID      uuid.UUID `gorm:"type:text;primaryKey"`
	At      time.Time `gorm:"not null;index"`
	ActorID uuid.UUID `gorm:"type:text;not null;index"`
	// Action is "<kind>.<verb>", such as "project.delete".
	Action     string `gorm:"not null;index"`
	TargetKind string `gorm:"not null"`
	TargetID   string `gorm:"not null"`
	// TargetName is the target's name when the entry was written. The
	// target may no longer exist.
	TargetName string
	// Details is a JSON object.
	Details string `gorm:"type:text"`
}

// TableName is the table of AuditEntry.
func (AuditEntry) TableName() string { return "audit_entries" }

// models are the models Migrate creates tables for, in that order.
func models() []any {
	return []any{
		&User{},
		&Identity{},
		&Group{},
		&GroupMember{},
		&Project{},
		&ProjectShare{},
		&AuditEntry{},
	}
}
