package api

import "time"

// Codes of the version and tag errors. A project, version or tag that does
// not exist is CodeNotFound, an ambiguous prefix CodeAmbiguousVersion, a
// malformed version ref or a create with no from_version_id
// CodeInvalidRequest, a tag name that breaks the tag rule or is reserved
// CodeInvalidTag, and an edited pixi.toml that does not parse
// CodeInvalidManifest.
const (
	// CodeOlderBase: a create names a from version that is not the latest,
	// and the new pixi.toml changes it, without allow_older_base. The new
	// version would start from an older version's files and leave out what
	// later versions changed. An unchanged copy needs no confirmation.
	CodeOlderBase = "older_base"
	// CodeTagExists: the tag is on another version of the project, and the
	// request does not move it (move on a tag write; a create never moves
	// tags).
	CodeTagExists = "tag_exists"
	// CodeLockStale: a resolved version was asked for, or a directory to
	// adopt, and pixi.lock in the directory is missing or does not match
	// pixi.toml. Run pixi lock or pixi install first.
	CodeLockStale = "lock_stale"
	// CodeLockCheckFailed: a resolved version or an adopt was asked for,
	// and checking pixi.lock against pixi.toml failed for another reason
	// than a stale lock, such as pixi failing to run. The message carries
	// pixi's error and output. A 500: the request was valid.
	CodeLockCheckFailed = "lock_check_failed"
	// CodeLockFailed: a create or create_version job ran pixi to solve the
	// project and pixi failed. Only a job carries it; its log has pixi's
	// output.
	CodeLockFailed = "lock_failed"
	// CodeInstallFailed: a job ran pixi to install a version and pixi
	// failed, such as for a package download that failed. Only a job
	// carries it; its log has pixi's output.
	CodeInstallFailed = "install_failed"
	// CodeWorkingCopyChanged: a resolved version or an adopt was asked
	// for, and pixi.toml or pixi.lock in the directory changed while they
	// were checked. Nothing is recorded; trying again is safe.
	CodeWorkingCopyChanged = "working_copy_changed"
)

// Version is one version of a project: the body of GET
// /projects/{id}/versions/{version} and an entry of the version list. The
// pixi.toml and pixi.lock it holds are not part of it.
type Version struct {
	// ID is the version's identity on every machine: its hash, 64
	// lowercase hex characters. Output shows its first 7 characters.
	ID        string `json:"id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	ProjectID string `json:"project_id" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	// BaseVersionID is the version this one is recorded on, the version
	// before it in the project's one chain. Null only for the first
	// version of a project.
	BaseVersionID *string `json:"base_version_id" example:"4b1d0c6e9a8f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4b3a2918f7e6d5c4" extensions:"x-nullable"`
	// ContentHash is the hash of the version's pixi.toml and pixi.lock: two
	// versions with the same content hash are the same environment.
	ContentHash string `json:"content_hash" example:"sha-3a7bd3e2360a"`
	// Origin is how the version entered this machine's history.
	Origin      string `json:"origin" enums:"created,resolved,pulled,registry" example:"created"`
	Author      string `json:"author" example:"me"`
	Description string `json:"description" example:"Pinned numpy"`
	// Tags are the version's tags, with latest first on the newest version
	// and the others by name.
	Tags []string `json:"tags" example:"latest,v1"`
	// Installed reports whether the version is the one installed in the
	// project directory.
	Installed bool      `json:"installed" example:"false"`
	CreatedAt time.Time `json:"created_at" example:"2026-11-30T10:00:00Z"`
	// SyncState is where the version is relative to the connected server:
	// on_server (here and on the server), ready_to_push (here only, and it
	// builds on the server's latest), needs_rebase (here only, and it does
	// not) or server_only (on the server only: origin is empty, tags and
	// installed say nothing, and it is pulled with POST
	// /projects/{id}/pull). Absent on a project with no link on the
	// connected server.
	SyncState string `json:"sync_state,omitempty" enums:"on_server,ready_to_push,needs_rebase,server_only" example:"on_server"`
	// NewestOnServer marks the server's latest version.
	NewestOnServer bool `json:"newest_on_server" example:"false"`
	// ServerTags are the server's tags on the version, as last read.
	ServerTags []string `json:"server_tags" example:"stable"`
	// ServerPublications are the publication records the server has for
	// the version, as last read.
	ServerPublications []ServerPublication `json:"server_publications"`
	// PushedBy is the username of the user who pushed the version to the
	// server, PushedByID their ID on the server (the connection's user_id
	// when it was you), and PushedAt the server's clock then. Absent for a
	// version that is not on the server.
	PushedBy   string     `json:"pushed_by,omitempty" example:"alice"`
	PushedByID string     `json:"pushed_by_id,omitempty" example:"6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b"`
	PushedAt   *time.Time `json:"pushed_at,omitempty" example:"2026-12-11T10:00:00Z"`
}

// VersionList is the body of GET /projects/{id}/versions.
type VersionList struct {
	// Versions are the project's versions in the order of the chain,
	// newest first: the latest version, then the version it is recorded
	// on, and so on back to the first version. On a linked project the
	// versions on the server only are rows of their own: the unpushed
	// versions come first, then the versions on the server only, then the
	// versions both sides have, each newest first. Every row carries its
	// base, so a client can show where the two chains part.
	Versions []Version `json:"versions"`
}

// CreateVersionRequest is the body of POST /projects/{id}/versions. Set at
// most one of spec and manifest; with neither, the new version is an
// unchanged copy of the from version.
type CreateVersionRequest struct {
	// FromVersionID is the full ID of the version the new one starts from:
	// its pixi.toml is the starting point for spec, and its pixi.lock the
	// starting point for the solve. Required. GET
	// /projects/{id}/versions/{version} turns a tag, latest or a prefix
	// into a full ID. Whatever it is, the new version is recorded on the
	// project's latest version.
	FromVersionID string `json:"from_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// AllowOlderBase confirms creating a changed version from a version
	// that is not the latest: the new version starts from that older
	// version's files and leaves out what later versions changed. Without
	// it such a create is refused with older_base. An unchanged copy of an
	// older version needs no confirmation.
	AllowOlderBase bool `json:"allow_older_base,omitempty" example:"false"`
	// Spec replaces the platforms, the channels and the [dependencies]
	// table of the from version's pixi.toml; every other table is kept.
	Spec *ProjectSpec `json:"spec,omitempty"`
	// Manifest is the new pixi.toml, as it is. When the field is present
	// it must hold a pixi.toml: an empty or blank one is refused with
	// invalid_manifest, and only a request without it is an unchanged
	// copy.
	Manifest *string `json:"manifest,omitempty"`
	// Description names the new version. Required: an empty or blank one
	// is refused with invalid_request, with details {"field":
	// "description"}. It is stored trimmed.
	Description string `json:"description" example:"Pinned numpy"`
	// Tags are put on the new version. A tag that is on another version is
	// refused with tag_exists: move it with PUT /projects/{id}/tags/{tag}.
	Tags []string `json:"tags,omitempty" example:"v2"`
	// Install installs the new version once it is recorded.
	Install bool `json:"install,omitempty" example:"false"`
}

// RecordWorkingCopyRequest is the body of POST
// /projects/{id}/working-copy/record.
type RecordWorkingCopyRequest struct {
	// Description names the new version. Required: an empty or blank one
	// is refused with invalid_request, with details {"field":
	// "description"}. It is stored trimmed.
	Description string `json:"description" example:"Pinned numpy by hand"`
	// Tags are put on the new version. A tag that is on another version is
	// refused with tag_exists.
	Tags []string `json:"tags,omitempty" example:"v2"`
}

// CreatedVersion is the body of POST /projects/{id}/versions and POST
// /projects/{id}/working-copy/record. It has one of these shapes:
//
//   - version set, no job (201): the version is recorded; no solve was
//     needed.
//   - job set, no version (202): a create_version job solves the lock file
//     and records the version when it succeeds; the job then carries its
//     ID. With install, the same job installs it next.
//   - version and job set (202): the version is recorded, and job is the
//     install job that installs it.
//   - version and install_error set (201): the version is recorded, and its
//     install could not be started.
type CreatedVersion struct {
	Version *Version `json:"version,omitempty"`
	Job     *Job     `json:"job,omitempty"`
	// InstallError says why the install of a recorded version could not be
	// started, as an error answer says it: project_busy when another job
	// of the project runs, for example, and internal_error, with a generic
	// message, for an error with no code of its own.
	InstallError *ErrorBody `json:"install_error,omitempty"`
}

// ProjectTag is a tag of a project and the version it is on: the body of
// GET and PUT /projects/{id}/tags/{tag}. latest is never stored: it always
// names the latest version.
type ProjectTag struct {
	Name string `json:"name" example:"stable"`
	// VersionID is the full ID of the version the tag is on.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
}

// SetTagRequest is the body of PUT /projects/{id}/tags/{tag}.
type SetTagRequest struct {
	// VersionID is the full ID of the version to put the tag on. Required.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Move moves the tag when it is on another version. Without it, such a
	// write is refused with tag_exists.
	Move bool `json:"move,omitempty" example:"false"`
}

// WorkingCopy is the body of GET /projects/{id}/working-copy: whether
// pixi.toml and pixi.lock in the project directory hold changes that are in
// no version.
type WorkingCopy struct {
	// Status is clean when the files hold the installed version or another
	// version of the project, modified when they hold changes that are in
	// no version (as after a hand edit), missing when the directory or its
	// pixi.toml is gone, and no_base when no version is installed.
	Status string `json:"status" enums:"clean,modified,missing,no_base" example:"clean"`
}
