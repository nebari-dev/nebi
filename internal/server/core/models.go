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
type Project struct {
	ID uuid.UUID `gorm:"type:text;primaryKey"`
	// CreatedBy is the user who first pushed. It gives no rights.
	CreatedBy uuid.UUID `gorm:"type:text;not null"`
	// Name is unique on the whole server.
	Name string `gorm:"not null;uniqueIndex"`
	// LatestVersionID is the last version in the project's line, the one
	// no other version is based on. A first push creates the project with
	// its first version, so it is set on every project; it is a pointer
	// for the conditional write of the line rule (see PushVersion), and
	// is nil only on a row a test inserts. "latest" on the server is this
	// field, never a ProjectTag.
	LatestVersionID *string `gorm:"type:text"`
	CreatedAt       time.Time
	UpdatedAt       time.Time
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
// always has at least one share with RoleOwner, of a user or of a group
// (https://github.com/nebari-dev/nebi/issues/742, assumptions 3 and 4).
// Each of the three roles can go to a user or to a group.
//
// The database refuses a share with another kind or role, whichever way
// it is written.
type ProjectShare struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey"`
	// SubjectKind is "user" or "group", and SubjectID the user's or the
	// group's ID.
	SubjectKind string    `gorm:"primaryKey;check:chk_project_shares_kind,subject_kind IN ('user', 'group')"`
	SubjectID   uuid.UUID `gorm:"type:text;primaryKey;index"`
	Role        Role      `gorm:"not null;check:chk_project_shares_role,role IN ('owner', 'edit', 'view')"`
	// GivenBy is the user who gave the share its role, and GivenAt the
	// server's clock at that moment. A change of role sets both again.
	GivenBy uuid.UUID `gorm:"type:text;not null"`
	GivenAt time.Time `gorm:"not null"`
}

// TableName is the table of ProjectShare.
func (ProjectShare) TableName() string { return "project_shares" }

// ProjectVersion is one version in a project's line, as
// https://github.com/nebari-dev/nebi/issues/733 defines it. Every field
// except PushedBy and PushedAt is stored as the client sent it. No column
// is updated after insert, and no endpoint deletes a version: the line
// only grows, and a version leaves the server only with its project.
//
// The versions of a project are one chain: every version but the first is
// based on the version that was the latest when it was pushed, so no two
// versions of a project have the same base. The unique index on the
// project and the base says so in the database. The order of a line comes
// from the bases; creation time orders nothing.
type ProjectVersion struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey;uniqueIndex:idx_project_versions_base,priority:1"`
	// ID is the version hash the client computed
	// (artifact.VersionID). The server computes it again from the fields
	// below and refuses a push when they differ.
	ID string `gorm:"type:text;primaryKey"`
	// BaseVersionID is the version before this one in the line. Nil only
	// for the first version of the project.
	BaseVersionID *string `gorm:"type:text;uniqueIndex:idx_project_versions_base,priority:2"`
	// ContentHash is contenthash.Hash of the two files, as the client
	// computed it and the server checked it.
	ContentHash string `gorm:"type:text;not null;index"`
	// Author and CreatedAt come from the client and are part of the hash.
	// CreatedAt counts in microseconds, in UTC.
	Author      string `gorm:"not null"`
	Description string `gorm:"type:text"`
	CreatedAt   time.Time
	// PushedBy is the signed-in user who pushed the version, and PushedAt
	// is the server's clock at that moment.
	PushedBy uuid.UUID `gorm:"type:text;not null"`
	PushedAt time.Time `gorm:"not null"`
	// Manifest and Lock are the version's pixi.toml and pixi.lock. They
	// are the last columns, so that on SQLite a read of the other columns
	// does not walk their overflow pages: a pixi.lock can be several MB.
	Manifest string `gorm:"type:text;not null"`
	Lock     string `gorm:"type:text;not null"`
}

// TableName is the table of ProjectVersion.
func (ProjectVersion) TableName() string { return "project_versions" }

// ProjectTag is a movable name on one version of a project. "latest" is
// never stored: it is Project.LatestVersionID.
type ProjectTag struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey"`
	Name      string    `gorm:"primaryKey"`
	VersionID string    `gorm:"type:text;not null"`
	// UpdatedBy is the signed-in user who set the tag or last moved it,
	// and UpdatedAt the server's clock at that moment.
	UpdatedBy uuid.UUID `gorm:"type:text;not null"`
	UpdatedAt time.Time
}

// TableName is the table of ProjectTag.
func (ProjectTag) TableName() string { return "project_tags" }

// ProjectPublication says that a version was published under a reference:
// a registry host, a repository and a tag. The server stores what a client
// reports and never contacts a registry. A reference names one version of
// a project, so publishing another version under it moves the record. It
// holds no credential.
type ProjectPublication struct {
	ProjectID  uuid.UUID `gorm:"type:text;primaryKey"`
	Host       string    `gorm:"primaryKey"`
	Repository string    `gorm:"primaryKey"`
	Tag        string    `gorm:"primaryKey"`
	VersionID  string    `gorm:"type:text;not null;index"`
	Digest     string    `gorm:"not null"`
	// ReportedBy is the signed-in user who sent the record, and
	// ReportedAt the server's clock at that moment.
	ReportedBy uuid.UUID `gorm:"type:text;not null"`
	ReportedAt time.Time
}

// TableName is the table of ProjectPublication.
func (ProjectPublication) TableName() string { return "project_publications" }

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
		&ProjectVersion{},
		&ProjectTag{},
		&ProjectPublication{},
		&AuditEntry{},
	}
}
