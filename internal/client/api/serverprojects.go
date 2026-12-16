package api

import "time"

// Codes of the errors of the server project list, the import from a server
// and a project's server links (https://github.com/nebari-dev/nebi/issues/734).
// A link ID that names no link of the project is CodeNotFound, a busy
// project CodeProjectBusy, a project the user cannot view CodeServerDenied
// (sync.go), and a bad name or path has the codes of project create.
const (
	// CodeServerProjectNotFound: no project on the connected server has
	// that ID.
	CodeServerProjectNotFound = "server_project_not_found"
)

// What ServerProject.Role reports: the signed-in user's highest role on
// the project. A server admin is told owner.
const (
	ServerRoleOwner = "owner"
	ServerRoleEdit  = "edit"
	ServerRoleView  = "view"
)

// What ServerLink.Status and ProjectServerLink.Status report: what the last
// refresh of the linked project found.
const (
	// ServerLinkOK: the server project was there and the user could view
	// it, or no refresh has said otherwise.
	ServerLinkOK = "ok"
	// ServerLinkGone: the server answered that the project does not exist.
	ServerLinkGone = "gone"
	// ServerLinkDenied: the server answered that the user cannot view it.
	ServerLinkDenied = "denied"
)

// LocalProjectRef names a local project.
type LocalProjectRef struct {
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	Name string `json:"name" example:"data-science"`
}

// ServerProject is one project on the connected server, as this machine
// last read it: an entry of GET /server/projects, and the body of GET
// /server/projects/{id}. Users are named by username: the server sends no
// email.
type ServerProject struct {
	// ID is the project's ID on the server.
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"7c4b2a10-3e5f-4d6a-9b8c-1d2e3f4a5b6c"`
	Name string `json:"name" example:"data-science"`
	// Owners are the users and the groups with Owner on the project, users
	// first, each by name. A server project always has one.
	Owners []ServerSubject `json:"owners"`
	// Role is the signed-in user's highest role on the project. A server
	// admin is told owner.
	Role string `json:"role" enums:"owner,edit,view" example:"owner"`
	// LatestVersionID is the last version of the project's line on the
	// server.
	LatestVersionID string `json:"latest_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// LatestDescription is that version's description, as its author wrote
	// it; empty when it has none.
	LatestDescription string `json:"latest_description" example:"Add pandas"`
	// LatestPushedBy is the username of who pushed that version.
	LatestPushedBy string `json:"latest_pushed_by" example:"alice"`
	// LatestPushedByID is their ID on the server: the connection's
	// user_id when it was you.
	LatestPushedByID string    `json:"latest_pushed_by_id" example:"6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b"`
	LatestPushedAt   time.Time `json:"latest_pushed_at" example:"2026-12-11T10:00:00Z"`
	// VersionCount is how many versions the project's line has.
	VersionCount int       `json:"version_count" example:"4"`
	CreatedAt    time.Time `json:"created_at" example:"2026-11-30T10:00:00Z"`
	// LocalProjects are the local projects linked to this server project,
	// ordered by name; empty, never null, when there are none. A client
	// offers "open project" for them, and an import either way: the same
	// server project can be imported any number of times.
	LocalProjects []LocalProjectRef `json:"local_projects"`
}

// ServerProjectList is the body of GET /server/projects and POST
// /server/projects/refresh.
type ServerProjectList struct {
	// Projects are the projects of this page, in the order sort asks for.
	Projects []ServerProject `json:"projects"`
	// SyncedAt is when the whole list was last read from the server, or
	// null when it never was: the list is then empty until a refresh.
	SyncedAt *time.Time `json:"synced_at" example:"2026-12-11T10:00:05Z" extensions:"x-nullable"`
	// NextCursor is the cursor of the next page: send it as cursor, with
	// the same search and sort. Empty on the last page. Opaque to the
	// client.
	NextCursor string `json:"next_cursor" example:""`
}

// The sorts and the paging of GET /server/projects, which pages as GET
// /jobs does.
const (
	// ServerProjectSortNameAsc orders by name, ignoring case, A to Z, and
	// then by ID. The default.
	ServerProjectSortNameAsc = "name_asc"
	// ServerProjectSortNameDesc orders by name, ignoring case, Z to A.
	ServerProjectSortNameDesc = "name_desc"
	// ServerProjectSortPushedNewest orders by when the latest version was
	// pushed, the most recent first.
	ServerProjectSortPushedNewest = "pushed_newest"
	// ServerProjectSortPushedOldest orders by when the latest version was
	// pushed, the earliest first.
	ServerProjectSortPushedOldest = "pushed_oldest"

	// ServerProjectListDefaultLimit is the limit of a page when none is
	// given.
	ServerProjectListDefaultLimit = 100
	// ServerProjectListMaxLimit is the highest limit a page may have.
	ServerProjectListMaxLimit = 500
)

// ImportServerProjectRequest is the body of POST
// /projects/import-from-server.
type ImportServerProjectRequest struct {
	// ServerProjectID is the project's ID on the connected server.
	ServerProjectID string `json:"server_project_id" format:"uuid" example:"7c4b2a10-3e5f-4d6a-9b8c-1d2e3f4a5b6c"`
	// Name is the local project name, which is required. Offer the server
	// project's name as the default and check the pick with
	// GET /projects/validate-name: it need not be the server's.
	Name string `json:"name" example:"data-science"`
	// Path is the project directory, with the rules of POST /projects: it
	// must be absolute, and empty means the default path. A directory that
	// already holds a pixi.toml or a pixi.lock is refused.
	Path string `json:"path,omitempty" example:"/home/me/nebi-projects/data-science"`
	// Version is the version written to the project directory, and
	// installed with install: a version ID of the server's line, a unique
	// prefix of one, or a server tag. Empty means the server's latest.
	// Every version of the line is recorded either way.
	Version string `json:"version,omitempty" example:"stable"`
	// Install also installs that version once the line is recorded.
	Install bool `json:"install,omitempty"`
}

// ProjectServerLink is one link of a local project to a project on a nebi
// server, as the projects list shows it. GET /projects/{id}/server-links
// has the details.
type ProjectServerLink struct {
	// ID is the link's ID, which DELETE
	// /projects/{id}/server-links/{link_id} takes.
	ID string `json:"id" swaggertype:"string" format:"uuid" example:"3a1b5c7d-9e0f-4a2b-8c4d-6e8f0a2b4c6d"`
	// ServerURL is the server's normalized URL.
	ServerURL string `json:"server_url" example:"https://nebi.example.com"`
	// ServerProjectID is the project's ID on the server.
	ServerProjectID string `json:"server_project_id" swaggertype:"string" format:"uuid" example:"7c4b2a10-3e5f-4d6a-9b8c-1d2e3f4a5b6c"`
	// ServerProjectName is the server project's name as last read: when the
	// link was made, or at the last refresh of the server project list.
	ServerProjectName string `json:"server_project_name" example:"data-science"`
	// Status is what the last refresh of the project found.
	Status string `json:"status" enums:"ok,gone,denied" example:"ok"`
	// Active is true when the link's server is the connected one: only
	// then does the project sync with it.
	Active bool `json:"active" example:"true"`
}

// ServerLinkSync is the sync state of a project with its active link, as
// of the link's last refresh.
type ServerLinkSync struct {
	// State is where the project is relative to the server's line. gone
	// and denied replace the others while the link has that status.
	State string `json:"state" enums:"in_sync,ahead,behind,diverged,gone,denied" example:"in_sync"`
	// Unpushed counts the versions here that are not on the server.
	Unpushed int `json:"unpushed" example:"0"`
	// Missing counts the versions on the server that are not here.
	Missing int `json:"missing" example:"0"`
	// TagsNotInSync counts the tags that differ here and on the server;
	// TagsDiverged is true when one of them was changed here.
	TagsNotInSync int  `json:"tags_not_in_sync" example:"0"`
	TagsDiverged  bool `json:"tags_diverged" example:"false"`
	// PublicationsToSend counts the publication records a push would set
	// on the server.
	PublicationsToSend int `json:"publications_to_send" example:"0"`
	// PublicationsToRemove counts the publication records a push would
	// remove from the server.
	PublicationsToRemove int `json:"publications_to_remove" example:"0"`
}

// ServerLink is one link of a local project, with what this machine knows
// about the other end: an entry of GET /projects/{id}/server-links. Every
// field comes from this machine's database.
type ServerLink struct {
	ProjectServerLink
	// StatusAt is when Status was set to its current value; null while it
	// has never changed.
	StatusAt *time.Time `json:"status_at" example:"2026-12-11T10:00:00Z" extensions:"x-nullable"`
	// SyncedAt is when the server's line was last read, or null.
	SyncedAt *time.Time `json:"synced_at" example:"2026-12-11T10:00:00Z" extensions:"x-nullable"`
	// LatestVersionID is the server's latest version as of synced_at.
	LatestVersionID *string `json:"latest_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	// ServerVersions is how many versions this machine's copy of the
	// server's line holds.
	ServerVersions int `json:"server_versions" example:"4"`
	// Owners and Role come from this machine's copy of the server project
	// list. Both are null when the copy does not hold the project: after a
	// disconnect, when the link is not active, when access was removed or
	// the project was deleted, and before the list is first read.
	Owners []ServerSubject `json:"owners"`
	Role   *string         `json:"role" enums:"owner,edit,view" example:"owner" extensions:"x-nullable"`
	// Sync is the project's sync state with this link, or null when the
	// link is not active.
	Sync *ServerLinkSync `json:"sync" extensions:"x-nullable"`
}

// ServerLinkList is the body of GET /projects/{id}/server-links.
type ServerLinkList struct {
	// ServerLinks are ordered by server URL; empty, never null, when the
	// project has none.
	ServerLinks []ServerLink `json:"server_links"`
}
