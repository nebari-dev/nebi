package api

import "time"

// Codes of the errors of syncing a project with a nebi server: push, pull,
// rebase, reset to the server and the deletes they touch
// (https://github.com/nebari-dev/nebi/issues/733). A failed job carries
// the same codes, with the same details, as error_code and error_details.
const (
	// CodeNotLinked: the project has no link on the connected server, so
	// there is nothing to pull, rebase onto or reset to.
	CodeNotLinked = "not_linked"
	// CodeNotLatest: a push whose oldest version does not build on the
	// server's latest. Details are a NotLatestDetails: the versions this
	// machine is missing, each with who pushed it, when and what changed.
	CodeNotLatest = "not_latest"
	// CodeDiverged: a pull of a project with unpushed versions that are not
	// based on the server's latest. Nothing is pulled. Details are a
	// DivergedDetails.
	CodeDiverged = "diverged"
	// CodeTagConflict: a push would change a tag that was also changed on
	// the server since the two last agreed, and overwrite_tags is false.
	// Details are a TagConflictDetails.
	CodeTagConflict = "tag_conflict"
	// CodeNothingToPush: the version, its tags and its publication records
	// are already on the server.
	CodeNothingToPush = "nothing_to_push"
	// CodeNothingToRebase: no unpushed version needs a rebase.
	CodeNothingToRebase = "nothing_to_rebase"
	// CodeVersionInstalled: a delete or a reset to the server would delete
	// the installed version, or one whose install did not finish.
	// Uninstall first.
	CodeVersionInstalled = "version_installed"
	// CodeVersionRejected: the server refused a version's IDs, creation
	// time or files, or a version the server sent does not match its ID.
	// Details are a VersionRejectedDetails.
	CodeVersionRejected = "version_rejected"
	// CodeServerNameTaken: a first push names a project that exists on the
	// server, whether or not the user can see it.
	CodeServerNameTaken = "server_name_taken"
	// CodeServerProjectGone: the linked project no longer exists on the
	// server.
	CodeServerProjectGone = "server_project_gone"
	// CodeServerDenied: the signed-in user cannot view or edit the server
	// project. A 409, not a 403: 401 and 403 are about the caller's session
	// with this machine.
	CodeServerDenied = "server_denied"
	// CodeConcurrentChange: the project or the copy of the server's line
	// changed while the operation ran, as when another process recorded a
	// version or refreshed at the same time. Running it again works from
	// what is there now.
	CodeConcurrentChange = "concurrent_change"
	// CodeVersionOnServer: a delete of a version that is in the server's
	// line of one of the project's links. Removing the link lifts it.
	CodeVersionOnServer = "version_on_server"
	// CodeVersionPublished: a delete, or a reset to the server, of a version
	// with publication records, without forget_publications. Details are a
	// VersionPublishedDetails.
	CodeVersionPublished = "version_published"
	// CodeVersionNotHead: a delete of a version that another version is
	// based on. Delete the newest first.
	CodeVersionNotHead = "version_not_head"
	// CodeOnlyVersion: a delete of a project's only version, or a reset to
	// the server of a project that shares no version with the server.
	CodeOnlyVersion = "only_version"
	// CodeVersionServerOnly: the version is on the server only, and the
	// request needs it on this machine, as an install, a delete, a tag or a
	// publish does. Pull it first. Details carry version_id.
	CodeVersionServerOnly = "version_server_only"
)

// Sync states of a version (Version.SyncState).
const (
	SyncOnServer    = "on_server"
	SyncReadyToPush = "ready_to_push"
	SyncNeedsRebase = "needs_rebase"
	SyncServerOnly  = "server_only"
)

// States of a project relative to the connected server
// (ProjectSync.State, ProjectSummary.SyncState).
const (
	StateNotLinked = "not_linked"
	StateInSync    = "in_sync"
	StateAhead     = "ahead"
	StateBehind    = "behind"
	StateDiverged  = "diverged"
	StateGone      = "gone"
	StateDenied    = "denied"
	// StateUnknown is the sync_state of GET /projects and GET
	// /projects/{id} for a project whose state could not be read, such as
	// one whose copy of the server's line is broken. It is not not_linked:
	// the project may be linked. GET /projects/{id}/sync answers with the
	// error and its code.
	StateUnknown = "unknown"
)

// States of a tag relative to the server (TagSync.State), other than
// in_sync.
const (
	TagChangedHere     = "changed_here"
	TagChangedOnServer = "changed_on_server"
	TagConflict        = "conflict"
)

// SyncLink is a project's link to the connected server, as ProjectSync
// returns it.
type SyncLink struct {
	ID string `json:"id" format:"uuid" example:"6a1d2c3b-4e5f-4a6b-8c7d-9e0f1a2b3c4d"`
	// ServerURL is the normalized URL of the server.
	ServerURL string `json:"server_url" example:"https://nebi.example.com"`
	// ServerProjectID is the project's ID on the server.
	ServerProjectID string `json:"server_project_id" example:"0b9a8c7d-6e5f-4a3b-2c1d-0e9f8a7b6c5d"`
	// ServerProjectName is its name on the server, as last read.
	ServerProjectName string `json:"server_project_name" example:"data-science"`
	// LatestVersionID is the server's latest version as of SyncedAt.
	LatestVersionID *string `json:"latest_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	// SyncedAt is when the server's line was last read with success; null
	// when it never was.
	SyncedAt *time.Time `json:"synced_at" example:"2026-12-11T10:00:00Z" extensions:"x-nullable"`
	// Status is what the last refresh found: ok, or gone (deleted on the
	// server) or denied (no longer shared with the user).
	Status   string     `json:"status" enums:"ok,gone,denied" example:"ok"`
	StatusAt *time.Time `json:"status_at" example:"2026-12-11T10:00:00Z" extensions:"x-nullable"`
}

// TagSync is one tag name of a linked project and where it is relative to
// the server. A version ID is empty when that side has no tag of the name.
type TagSync struct {
	Name  string `json:"name" example:"stable"`
	State string `json:"state" enums:"in_sync,changed_here,changed_on_server,conflict" example:"changed_here"`
	// VersionID is the version the tag is on here.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// ServerVersionID is the version it is on on the server, as last read.
	ServerVersionID string `json:"server_version_id" example:""`
}

// MissingVersion is a version of the server's line that this machine does
// not have.
type MissingVersion struct {
	ID            string    `json:"id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	BaseVersionID *string   `json:"base_version_id" example:"4b1d0c6e9a8f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4" extensions:"x-nullable"`
	ContentHash   string    `json:"content_hash" example:"sha-3a7bd3e2360a"`
	Author        string    `json:"author" example:"bob"`
	Description   string    `json:"description" example:"Added seaborn"`
	CreatedAt     time.Time `json:"created_at" example:"2026-12-11T09:58:00Z"`
	// PushedBy is the username of the user who pushed it, PushedByID
	// their ID on the server, and PushedAt the server's clock then.
	PushedBy   string    `json:"pushed_by" example:"bob"`
	PushedByID string    `json:"pushed_by_id" example:"6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b"`
	PushedAt   time.Time `json:"pushed_at" example:"2026-12-11T10:00:00Z"`
	// Added, Removed and Changed are the requested packages that differ
	// from the version's base. All three are empty while a refresh has not
	// fetched the files of the version or of its base.
	Added   []string `json:"added" example:"seaborn"`
	Removed []string `json:"removed" example:""`
	Changed []string `json:"changed" example:""`
}

// ProjectSync is the body of GET /projects/{id}/sync and POST
// /projects/{id}/sync/refresh: where a project is relative to the
// connected server, as of the last refresh (link.synced_at).
type ProjectSync struct {
	// Link is the project's link to the connected server; absent when it
	// has none, or there is no connection.
	Link  *SyncLink `json:"link,omitempty"`
	State string    `json:"state" enums:"not_linked,in_sync,ahead,behind,diverged,gone,denied" example:"ahead"`
	// Unpushed counts the versions here that are not on the server.
	Unpushed int `json:"unpushed" example:"1"`
	// Missing are the server's versions that are not on this machine, the
	// first first.
	Missing []MissingVersion `json:"missing"`
	// Tags are the tags that are not in sync. TagsDiverged is true when one
	// of them was changed here.
	Tags         []TagSync `json:"tags"`
	TagsDiverged bool      `json:"tags_diverged" example:"false"`
	// PublicationsToSend counts the publication records a push would set
	// on the server.
	PublicationsToSend int `json:"publications_to_send" example:"0"`
	// PublicationsToRemove counts the publication records a push would
	// remove from the server.
	PublicationsToRemove int `json:"publications_to_remove" example:"0"`
}

// ServerPublication is a publication record the server has for a version:
// the reference it was published under, as a client reported it.
type ServerPublication struct {
	Host       string `json:"host" example:"ghcr.io"`
	Repository string `json:"repository" example:"acme/data-science"`
	Tag        string `json:"tag" example:"v1"`
	VersionID  string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	Digest     string `json:"digest" example:"sha256:0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9"`
	// ReportedBy is the username of the user who sent the record.
	ReportedBy string    `json:"reported_by" example:"alice"`
	ReportedAt time.Time `json:"reported_at" example:"2026-12-11T10:00:00Z"`
}

// PushRequest is the body of POST /projects/{id}/push and POST
// /projects/{id}/push/check.
type PushRequest struct {
	// VersionID is the version to push, with every unpushed version it is
	// based on: latest, a tag, a full version ID or a unique prefix of one,
	// resolved among the versions here and on the server as GET
	// /projects/{id}/versions/{version} resolves it; one on the server only
	// is refused with version_server_only. Empty means the newest version
	// here when the push is asked for. The push job names the version in
	// its version_id from the start.
	VersionID string `json:"version_id,omitempty" example:"latest"`
	// ServerName names the server project a first push creates. Empty
	// means the local project's name. On a linked project it must be empty
	// or the server project's name.
	ServerName string `json:"server_name,omitempty" example:"data-science"`
	// OverwriteTags confirms sending tag changes that conflict with a
	// change on the server. Without it such a push fails with tag_conflict.
	OverwriteTags bool `json:"overwrite_tags,omitempty" example:"false"`
	// OverwriteTagsSeen, when overwrite_tags is false, confirms only these
	// conflicting tag changes, each while the tag is still where the
	// client showed it (the tag_conflicts of the push check the user
	// answered): any other conflict the push job meets, one a teammate
	// moved after the question included, fails it with tag_conflict
	// before anything is sent. A client that asked about each conflict
	// sends this rather than overwrite_tags.
	OverwriteTagsSeen []TagSeen `json:"overwrite_tags_seen,omitempty"`
}

// TagSeen is a tag as a client showed it to the user before asking
// about it.
type TagSeen struct {
	Name string `json:"name" example:"stable"`
	// VersionID is the version the tag was on here, "" for none.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// ServerVersionID is the version the server had it on, "" for none.
	ServerVersionID string `json:"server_version_id" example:""`
}

// PushCheck is the body of POST /projects/{id}/push/check: what a push
// would do, for a caller that has to ask first.
type PushCheck struct {
	// CreatesProject is true when the project has no link on the connected
	// server: the push creates the server project.
	CreatesProject bool `json:"creates_project" example:"false"`
	// Versions are the IDs that would be pushed, oldest first.
	Versions []string `json:"versions"`
	// TagChanges are the tag changes that would be sent.
	TagChanges []TagSync `json:"tag_changes"`
	// TagConflicts are those of TagChanges that also changed on the
	// server: a push without overwrite_tags fails with tag_conflict.
	TagConflicts []TagSync `json:"tag_conflicts"`
	// PublicationChanges counts the publication records that would be set
	// or removed.
	PublicationChanges int `json:"publication_changes" example:"0"`
	// Missing is not empty when the push would be refused with not_latest.
	Missing []MissingVersion `json:"missing"`
}

// PullRequest is the body of POST /projects/{id}/pull.
type PullRequest struct {
	// VersionID is the version to pull, with every version before it that
	// is not here: a server tag, a full version ID or a unique prefix of
	// one. Empty means the server's latest.
	VersionID string `json:"version_id,omitempty" example:""`
	// ResetTags puts the tags that were changed here back where the server
	// has them.
	ResetTags bool `json:"reset_tags,omitempty" example:"false"`
	// ResetTagsSeen, when reset_tags is false, puts back only these tags,
	// each while it is still where the client showed it here and on the
	// server: the ones the user agreed to reset. Any other tag changed
	// here is left as it is. A client that asked sends this rather than
	// reset_tags.
	ResetTagsSeen []TagSeen `json:"reset_tags_seen,omitempty"`
}

// ResetToServerRequest is the body of POST /projects/{id}/reset-to-server.
type ResetToServerRequest struct {
	// UnpushedVersionIDs are the full IDs of the unpushed versions the
	// user agreed to discard, in any order: the ones the client showed.
	// The job deletes exactly these. When the project's unpushed versions
	// are not exactly these when it deletes (one was recorded while the
	// user was asked, for example), it fails with concurrent_change and
	// deletes nothing. Empty when the client showed none.
	UnpushedVersionIDs []string `json:"unpushed_version_ids" example:"4b1d0c6e9a8f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4"`
	// ForgetPublications confirms deleting unpushed versions that are
	// published: their publication records go, and the registry keeps
	// what was published. Without it such a reset fails with
	// version_published.
	ForgetPublications bool `json:"forget_publications,omitempty" example:"false"`
}

// NotLatestDetails are the details of not_latest.
type NotLatestDetails struct {
	// Host is the server's normalized host.
	Host string `json:"host" example:"nebi.example.com"`
	// LatestVersionID is the server's latest version.
	LatestVersionID string `json:"latest_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Missing are the versions this machine is missing, the first first.
	Missing []MissingVersion `json:"missing"`
	// MissingCount is how many versions this machine is missing. It can be
	// larger than Missing when the copy could not be refreshed after the
	// server refused the push.
	MissingCount int `json:"missing_count" example:"1"`
}

// DivergedDetails are the details of diverged.
type DivergedDetails struct {
	Host            string `json:"host" example:"nebi.example.com"`
	LatestVersionID string `json:"latest_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Unpushed counts the versions here that are not on the server.
	Unpushed int `json:"unpushed" example:"1"`
	// Missing are the server's versions this machine lacks, the first
	// first, and MissingCount how many they are.
	Missing      []MissingVersion `json:"missing"`
	MissingCount int              `json:"missing_count" example:"1"`
}

// TagConflictDetails are the details of tag_conflict: the tags, with where
// each is here and on the server.
type TagConflictDetails struct {
	Tags []TagSync `json:"tags"`
}

// VersionRejectedDetails are the details of version_rejected. version_id
// is empty when the error does not name the version.
type VersionRejectedDetails struct {
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Reason is why: id_mismatch (the ID or content hash does not match the
	// files), invalid_files (pixi.toml does not parse, or pixi.lock is
	// empty), creation_time (dated more than five minutes after the
	// server's clock: correct the clock and rebase) or conflicting_version
	// (the server's version has the ID of a known version with other
	// fields).
	Reason string `json:"reason" enums:"id_mismatch,invalid_files,creation_time,conflicting_version" example:"creation_time"`
	// Host is the server that refused the version; empty when this
	// machine rejected what the server sent.
	Host string `json:"host,omitempty" example:"nebi.example.com"`
	// ServerTime is the server's clock, for creation_time.
	ServerTime string `json:"server_time,omitempty" example:"2026-12-11T10:00:00Z"`
}

// VersionPublication is one publication record that keeps a version from
// being deleted.
type VersionPublication struct {
	ID         string `json:"id" format:"uuid" example:"0c6a3d4e-8b1f-4a2c-9e7d-5f6a7b8c9d0e"`
	Host       string `json:"host" example:"ghcr.io"`
	Repository string `json:"repository" example:"acme/data-science"`
	Tag        string `json:"tag" example:"v1"`
	Digest     string `json:"digest,omitempty" example:"sha256:0a1b2c3d4e5f60718293a4b5c6d7e8f90a1b2c3d4e5f60718293a4b5c6d7e8f9"`
	Status     string `json:"status" example:"published"`
}

// VersionPublishedDetails are the details of version_published.
type VersionPublishedDetails struct {
	VersionID    string               `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	Publications []VersionPublication `json:"publications"`
}

// PushResult is the result of a push job that completed (Job.Result.Push): what
// the push changed on the server, as the server answered it.
type PushResult struct {
	// CreatedProject is true when the push created the server project
	// with its first version.
	CreatedProject bool `json:"created_project" example:"false"`
	// LinkedProject is true when a first push found that the server has a
	// project of that name whose first version is this project's, and
	// linked to it rather than creating one.
	LinkedProject bool `json:"linked_project" example:"false"`
	// Pushed are the versions the server took, oldest first; a version it
	// had already is not among them.
	Pushed []string `json:"pushed"`
	// Tags are the tag changes the server took, in the order sent.
	Tags []PushedTag `json:"tags"`
	// PublicationsSet counts the publication records the server took.
	PublicationsSet int `json:"publications_set" example:"0"`
	// PublicationsRemoved counts the publication records the push removed
	// from the server.
	PublicationsRemoved int `json:"publications_removed" example:"0"`
}

// PushedTag is a tag change a push made on the server.
type PushedTag struct {
	Name string `json:"name" example:"stable"`
	// VersionID is the version the tag is on now; empty when the push
	// removed it.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
}

// PullResult is the result of a pull job that completed (Job.Result.Pull):
// what it brought to this machine.
type PullResult struct {
	// Pulled are the versions it recorded here, oldest first; empty when
	// this machine had them all.
	Pulled []string `json:"pulled"`
	// Tags are the tag changes it made here, one per tag name.
	Tags []PulledTag `json:"tags"`
}

// PulledTag is a tag change a pull made on this machine.
type PulledTag struct {
	Name string `json:"name" example:"stable"`
	// VersionID is the version the tag is on now; empty when the pull
	// removed it.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
}

// RebaseResult is the result of a rebase job that completed
// (Job.Result.Rebase).
type RebaseResult struct {
	// Rebased are the versions it recorded again, oldest first.
	Rebased []RebasedVersion `json:"rebased"`
}

// ResetResult is the result of a reset_to_server job that completed
// (Job.Result.ResetToServer).
type ResetResult struct {
	// Deleted are the unpushed versions it deleted, newest first.
	Deleted []string `json:"deleted"`
	// Pulled are the server's versions it recorded here, oldest first.
	Pulled []string `json:"pulled"`
}

// RebasedVersion is one version a rebase moved: its ID before and after.
type RebasedVersion struct {
	OldID string `json:"old_id" example:"4b1d0c6e9a8f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4"`
	NewID string `json:"new_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
}
