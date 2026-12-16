package api

import "time"

// Access to a project on the connected server
// (https://github.com/nebari-dev/nebi/issues/742, "Sharing from the
// client"). The routes ask the server each time and store nothing. Those
// under /projects/{id} name a local project, whose link to the connected
// server names the server project; those under /server/projects/{id} name
// the server project by its ID, for a project that is not imported.
//
// The server's refusals pass through with its codes: CodeForbidden,
// CodeLastOwner, CodeNotFound and CodeInvalidParameter. A local project
// with no link to the connected server is CodeNotLinked, and the
// connection's errors have their codes (CodeNotConnected,
// CodeServerAuthExpired, CodeServerUnreachable and the others of
// server.go).
const (
	// CodeForbidden: the server refused the signed-in user. They cannot
	// view the project, or they changed who has access to it and are
	// neither an owner of it nor a server admin. A 409, not a 403: 401 and
	// 403 are about the caller's session with this machine.
	CodeForbidden = "forbidden"
	// CodeLastOwner: the write would remove or lower the project's last
	// share with Owner, of a user or of a group. Give Owner to another
	// user or group first.
	CodeLastOwner = "last_owner"
)

// What ServerSubject.Kind holds.
const (
	ServerSubjectUser  = "user"
	ServerSubjectGroup = "group"
)

// ServerSubject is a user or a group on the server: an owner of a server
// project, or the subject of a share.
type ServerSubject struct {
	Kind string `json:"kind" enums:"user,group" example:"user"`
	// ID is the user's or the group's ID on the server.
	ID string `json:"id" swaggertype:"string" format:"uuid" example:"5d6e7f80-1a2b-4c3d-9e8f-0a1b2c3d4e5f"`
	// Name is the user's username or the group's name. It is empty for a
	// user or a group the server no longer has: name it by its ID.
	Name string `json:"name" example:"alice"`
}

// ServerUser is a user on the server: never an email.
type ServerUser struct {
	ID       string `json:"id" swaggertype:"string" format:"uuid" example:"5d6e7f80-1a2b-4c3d-9e8f-0a1b2c3d4e5f"`
	Username string `json:"username" example:"alice"`
}

// ServerGroup is a group on the server.
type ServerGroup struct {
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"8a9b0c1d-2e3f-4a5b-8c6d-7e8f9a0b1c2d"`
	Name string `json:"name" example:"data-team"`
}

// ServerShare is a role given to a user or a group on a server project.
type ServerShare struct {
	Subject ServerSubject `json:"subject"`
	// Role is owner (shown as Owner), edit (Can edit) or view (Can view).
	Role string `json:"role" enums:"owner,edit,view" example:"edit"`
	// GivenBy is who gave the share its role, and GivenAt when, by the
	// server's clock.
	GivenBy ServerUser `json:"given_by"`
	GivenAt time.Time  `json:"given_at" example:"2026-12-11T10:00:00Z"`
}

// ServerAccess is the body of GET /projects/{id}/access and GET
// /server/projects/{id}/access: who has access to the server project, as
// the server answered just now.
type ServerAccess struct {
	// ServerProjectID is the project's ID on the server.
	ServerProjectID string `json:"server_project_id" swaggertype:"string" format:"uuid" example:"7c4b2a10-3e5f-4d6a-9b8c-1d2e3f4a5b6c"`
	// Role is the signed-in user's highest role on the project. A server
	// admin is told owner.
	Role string `json:"role" enums:"owner,edit,view" example:"owner"`
	// CanManage is true when the signed-in user can give, change and
	// remove access: an owner of the project or a server admin. Anyone can
	// remove their own access.
	CanManage bool `json:"can_manage" example:"true"`
	// Shares are users first, then groups, each by name.
	Shares []ServerShare `json:"shares"`
}

// SetServerAccessRequest is the body of PUT
// /projects/{id}/access/{kind}/{subject_id} and PUT
// /server/projects/{id}/access/{kind}/{subject_id}.
type SetServerAccessRequest struct {
	// Role is owner, edit or view.
	Role string `json:"role" enums:"owner,edit,view" example:"edit"`
}

// ServerAccessWrite is the body of a PUT and of a DELETE of access: what
// the write did, and who has access to the project after it, so a client
// needs no second request.
type ServerAccessWrite struct {
	// Share is the share as it is after a PUT, and null after a DELETE.
	Share *ServerShare `json:"share" extensions:"x-nullable"`
	// Changed is false when the write changed nothing: a PUT of the role
	// the subject already had (share's given_by and given_at are then the
	// write before's) or a DELETE of a subject with no share.
	Changed bool `json:"changed" example:"true"`
	// PreviousRole is the role the subject had, or null when it had no
	// share: after a DELETE, the role removed.
	PreviousRole *string `json:"previous_role" enums:"owner,edit,view" example:"view" extensions:"x-nullable"`
	// Access is who has access to the project after the write, the body
	// of GET .../access. It is null when the signed-in user can no longer
	// view the project: a DELETE of their own share, when no other share
	// or admin status lets them view it. That is the answer, not a
	// refusal: the removal succeeded, and the list is theirs no more.
	Access *ServerAccess `json:"access" extensions:"x-nullable"`
}

// ServerUserList is the body of GET /server/users.
type ServerUserList struct {
	// Users are ordered by username.
	Users []ServerUser `json:"users"`
	// NextCursor is the cursor of the next page; empty on the last.
	NextCursor string `json:"next_cursor" example:""`
}

// ServerGroupList is the body of GET /server/groups.
type ServerGroupList struct {
	// Groups are ordered by name.
	Groups []ServerGroup `json:"groups"`
	// NextCursor is the cursor of the next page; empty on the last.
	NextCursor string `json:"next_cursor" example:""`
}
