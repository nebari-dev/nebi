package api

import (
	"time"
)

// Codes of the project errors.
const (
	// CodeInvalidName: the project name fails the name rule.
	CodeInvalidName = "invalid_name"
	// CodeNoPlatform: the spec or manifest of a new project or version
	// names no platform.
	CodeNoPlatform = "no_platform"
	// CodeInvalidManifest: the pixi.toml of a new project or version does
	// not parse or validate, or the request sets both spec and manifest (or,
	// for a project, neither, or either with adopt).
	CodeInvalidManifest = "invalid_manifest"
	// CodeInvalidTag: a tag fails the tag rule or is reserved.
	CodeInvalidTag = "invalid_tag"
	// CodeInvalidPath: the path of a new project cannot be a project
	// directory: it is not absolute, it is a file, or the directory or its
	// pixi.toml cannot be created there; with adopt, it is missing, is not
	// a directory or has no pixi.toml. Also the file POST /desktop/save-file
	// was asked to write cannot be written. The message says which.
	CodeInvalidPath = "invalid_path"
	// CodeNameTaken: another project has the name, ignoring case.
	CodeNameTaken = "name_taken"
	// CodePathTaken: the directory is, is inside or contains another
	// project's directory. A delete with delete_files returns it when the
	// project's directory holds another project.
	CodePathTaken = "path_taken"
	// CodePathNotEmpty: the directory of a new project already has a
	// pixi.toml.
	CodePathNotEmpty = "path_not_empty"
	// CodeProtectedPath: the project directory is a filesystem root, or is
	// or contains the home directory, the projects directory or the nebi
	// data directory. A create
	// returns it, and so does a delete with delete_files, which can be sent
	// again without delete_files to delete the records and leave the files.
	// The message names the directory and why it is protected.
	CodeProtectedPath = "protected_path"
	// CodeProjectBusy: the project has a pending or running job. Details
	// carry project_id and job_ids, the jobs to cancel first.
	CodeProjectBusy = "project_busy"
	// CodeNoVersions: an install named no version, and the project has none
	// to install.
	CodeNoVersions = "no_versions"
	// CodeWorkingCopyModified: pixi.toml or pixi.lock in the project
	// directory hold changes that are in no version, and an install without
	// force, or a new version solved in the directory, would overwrite
	// them. Details carry files, the files that hold the changes, when the
	// check named them.
	CodeWorkingCopyModified = "working_copy_modified"
	// CodeWorkingCopyMissing: the project directory is gone, or is not a
	// directory, or it has no pixi.toml where one is needed.
	CodeWorkingCopyMissing = "working_copy_missing"
	// CodeNotInstalled: an uninstall found nothing to remove.
	CodeNotInstalled = "not_installed"
)

// PackageSpec is one dependency of a ProjectSpec.
type PackageSpec struct {
	Name string `json:"name" example:"numpy"`
	// Operator and Constraint form the version spec: ">=" and "1.26" give
	// ">=1.26". An empty operator uses the constraint as written, such as
	// "1.2.*"; both empty mean any version.
	Operator   string `json:"operator,omitempty" example:">="`
	Constraint string `json:"constraint,omitempty" example:"1.26"`
}

// ProjectSpec is the structured form of a new project's pixi.toml.
type ProjectSpec struct {
	// Platforms needs at least one platform.
	Platforms []string      `json:"platforms" example:"linux-64,osx-arm64"`
	Channels  []string      `json:"channels" example:"conda-forge"`
	Packages  []PackageSpec `json:"packages"`
}

// CreateProjectRequest is the body of POST /projects. Set exactly one of
// spec and manifest.
type CreateProjectRequest struct {
	Name string `json:"name" example:"data-science"`
	// Path is the project directory. It must be absolute: a relative path,
	// or one that starts with ~, is refused with invalid_path. Empty means
	// the default path, which GET /projects/default-path returns; with
	// adopt it is required. It may be an existing directory with no
	// pixi.toml, or with adopt one that is a pixi project; a delete with
	// delete_files then removes that directory with everything in it. A
	// filesystem root, or a directory that is or contains the home
	// directory, the projects directory or the nebi data directory, is
	// refused with protected_path.
	Path string       `json:"path,omitempty" example:"/home/me/nebi-projects/data-science"`
	Spec *ProjectSpec `json:"spec,omitempty"`
	// Manifest is a raw pixi.toml.
	Manifest string `json:"manifest,omitempty"`
	// Description is the first version's description, which names it.
	// Required: an empty or blank one is refused with invalid_request, with
	// details {"field": "description"}. It is stored trimmed and is not
	// written to pixi.toml; a [workspace].description in manifest is kept
	// as it is.
	Description string `json:"description" example:"First version"`
	// Tags are applied to the first version when the create job records it.
	Tags []string `json:"tags,omitempty" example:"first"`
	// Install also installs the environment once the first version is
	// recorded.
	Install bool `json:"install,omitempty"`
	// Adopt makes a project of path, a directory that already is a pixi
	// project: its pixi.toml and pixi.lock are recorded as they are, in
	// place, as the first version (origin resolved), after a check that
	// pixi.lock matches pixi.toml. Neither file is changed and nothing is
	// solved; the create job only reports the version, and installs it
	// with install. path is required, and spec and manifest must not be
	// set (invalid_manifest). Refused before anything is recorded:
	// invalid_path when path is missing, is not a directory or has no
	// pixi.toml; invalid_manifest when pixi.toml does not parse;
	// lock_stale when there is no pixi.lock or it does not match
	// pixi.toml; lock_check_failed when the check fails otherwise;
	// working_copy_changed when the files changed during the check;
	// path_taken when a project already tracks the directory, a directory
	// inside it or one that contains it; protected_path. After adopting,
	// nebi owns the directory: a delete with delete_files removes it with
	// everything in it.
	Adopt bool `json:"adopt,omitempty" example:"false"`
}

// InstallRequest is the body of POST /projects/{id}/install.
type InstallRequest struct {
	// VersionID is the full ID of the version to install. Empty installs
	// the version installed last; when none was, the version whose install
	// did not finish, or else the latest version.
	VersionID string `json:"version_id,omitempty" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Force installs even when pixi.toml or pixi.lock in the project
	// directory hold changes that are in no version, and overwrites them.
	Force bool `json:"force,omitempty" example:"false"`
}

// RenameProjectRequest is the body of PATCH /projects/{id}.
type RenameProjectRequest struct {
	Name string `json:"name" example:"data-science-2"`
}

// Project is a project's record: the payload of create and rename.
type Project struct {
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	Name string `json:"name" example:"data-science"`
	// Path is the absolute project directory.
	Path string `json:"path" example:"/home/me/nebi-projects/data-science"`
	// InstalledVersionID is the ID of the version installed in the
	// directory: the version's hash, 64 lowercase hex characters. Null when
	// nothing is installed.
	InstalledVersionID *string `json:"installed_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	// LastInstalledVersionID is the ID of the version most recently
	// installed with success. An uninstall keeps it. Null when none was.
	LastInstalledVersionID *string   `json:"last_installed_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	CreatedAt              time.Time `json:"created_at" example:"2026-11-30T10:00:00Z"`
}

// ProjectSummary is one project in the projects list.
type ProjectSummary struct {
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	Name string `json:"name" example:"data-science"`
	Path string `json:"path" example:"/home/me/nebi-projects/data-science"`
	// State is what the project is doing or how its last job ended.
	State string `json:"state" swaggertype:"string" enums:"creating,lock_failed,installing,uninstalling,install_failed,installed,not_installed" example:"installed"`
	// JobID is the job behind State: the active job, or the failed one
	// while the serving process keeps it. Null when there is none.
	JobID *string `json:"job_id" swaggertype:"string" format:"uuid" extensions:"x-nullable"`
	// InstalledVersionID is the ID of the version nebi last installed: the
	// version's hash, 64 lowercase hex characters. Null when none is
	// recorded. Check State to know whether it is on disk now.
	InstalledVersionID *string `json:"installed_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	// LastInstalledVersionID is the ID of the version most recently
	// installed with success, kept by an uninstall and a failed install.
	// Null when none was.
	LastInstalledVersionID *string `json:"last_installed_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	// LatestVersionID is the ID of the latest version, the one no other
	// version of the project is based on; null with no versions.
	LatestVersionID *string `json:"latest_version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a" extensions:"x-nullable"`
	// InstalledVersion is the version installed_version_id names, with its
	// description, tags and creation time; null when installed_version_id
	// is null.
	InstalledVersion *VersionBrief `json:"installed_version" extensions:"x-nullable"`
	// LatestVersion is the version latest_version_id names, with its
	// description, tags and creation time; null when the project has no
	// versions.
	LatestVersion *VersionBrief `json:"latest_version" extensions:"x-nullable"`
	// OfferInstallLatest is true when the projects list offers Install
	// latest in place of Uninstall: state is installed, latest_version_id
	// is not installed_version_id, and the latest version is not one the
	// user passed over by installing an older version on purpose. An
	// install of a version that is not the latest when it starts passes
	// the latest over; an install of the latest clears that, and a version
	// recorded after it, pulled or made on this machine, is offered again.
	// A version that is on the server only does not count until it is
	// pulled.
	OfferInstallLatest bool `json:"offer_install_latest" example:"false"`
	// SizeBytes is the cached size on disk; null until it is computed.
	SizeBytes *int64 `json:"size_bytes" example:"734003200" extensions:"x-nullable"`
	// ServerLinks are the project's links to projects on nebi servers,
	// ordered by server URL; empty, never null, when it has none. GET
	// /projects/{id}/server-links has the details of each.
	ServerLinks []ProjectServerLink `json:"server_links"`
	CreatedAt   time.Time           `json:"created_at" example:"2026-11-30T10:00:00Z"`
	// SyncState is where the project is relative to the connected server,
	// read from this machine's copy of the server's line: no server call
	// is made. It is unknown when the state could not be read, such as
	// for a broken copy: the list and the project are still answered, and
	// GET /projects/{id}/sync answers with the error.
	SyncState string `json:"sync_state" enums:"not_linked,in_sync,ahead,behind,diverged,gone,denied,unknown" example:"not_linked"`
	// TagConflict is true when a tag of the project is in the conflict
	// state on the connected server: changed here and on the server, to
	// different versions, since the two last agreed (state conflict in GET
	// /projects/{id}/sync). A tag changed here only (changed_here) is not a
	// conflict. It is read with sync_state, from this machine's copy of
	// the server's line, with no server call, so it is as old as the last
	// refresh. False when the project is not linked, or when sync_state is
	// unknown.
	TagConflict bool `json:"tag_conflict" example:"false"`
}

// VersionBrief is a version as the projects list shows it.
type VersionBrief struct {
	// ID is the version's full ID, 64 lowercase hex characters.
	ID          string `json:"id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	Description string `json:"description" example:"Added seaborn"`
	// Tags are the version's tags ordered by name, with latest first on the
	// latest version, as GET /projects/{id}/versions has them. Never null.
	Tags      []string  `json:"tags" example:"latest,v2"`
	CreatedAt time.Time `json:"created_at" example:"2026-11-30T10:00:00Z"`
}

// ProjectDetail is one project with everything the list shows and more.
type ProjectDetail struct {
	ProjectSummary
	VersionCount int `json:"version_count" example:"4"`
}

// ProjectList is the body of GET /projects.
type ProjectList struct {
	// Projects are ordered by name.
	Projects []ProjectSummary `json:"projects"`
}

// CreatedProject is the body of POST /projects.
type CreatedProject struct {
	Project Project `json:"project"`
	// Job is the create job, which solves the lock file and records the
	// first version. Follow it through the job routes.
	Job Job `json:"job"`
}

// ProjectName is the body of GET /projects/validate-name.
type ProjectName struct {
	Name string `json:"name" example:"data-science"`
}

// ProjectPath is the body of GET /projects/default-path.
type ProjectPath struct {
	Path string `json:"path" example:"/home/me/nebi-projects/data-science"`
}
