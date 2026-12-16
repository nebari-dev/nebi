package local

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

// Errors returned by the SDK. Callers match them with errors.Is; the
// returned error usually wraps one of them with detail.
var (
	// ErrInvalidName: the name fails validation.
	ErrInvalidName = errors.New("invalid project name")
	// ErrNoPlatform: no platform given.
	ErrNoPlatform = errors.New("at least one platform is required")
	// ErrInvalidManifest: pixi.toml doesn't parse or validate.
	ErrInvalidManifest = errors.New("invalid pixi.toml")
	// ErrInvalidPath: the path cannot be a project directory: it is a file,
	// a directory on the way to it is a file or cannot be read, or the
	// directory or its pixi.toml cannot be created there. The returned
	// error also wraps the cause.
	ErrInvalidPath = errors.New("project path cannot be used")
	// ErrNameTaken: the name is already used.
	ErrNameTaken = errors.New("project name is already taken")
	// ErrPathTaken: the path is already tracked, or is inside or contains
	// a tracked project's directory. DeleteProject also returns it when
	// removing files would remove another project's directory. When
	// another project's directory cannot be checked, DeleteProject refuses
	// with an error that does not match ErrPathTaken; see DeleteProject.
	ErrPathTaken = errors.New("path is already used by another project")
	// ErrPathNotEmpty: the directory already has a pixi.toml.
	ErrPathNotEmpty = errors.New("directory already contains a pixi.toml")
	// ErrProtectedPath: the project directory is one nebi must not own,
	// because deleting it with its files would remove too much: a
	// filesystem root, or a directory that is or contains the home
	// directory, the projects directory or the nebi data directory.
	// CreateProject and ImportProject refuse such a path, and
	// DeleteProject refuses to delete its files.
	ErrProtectedPath = errors.New("project directory is protected")
	// ErrProjectBusy: a job for the project is pending or running. The
	// returned error is a *BusyError carrying the job IDs.
	ErrProjectBusy = errors.New("project has a job in progress")
	// ErrInvalidRequest: a required field of the request is missing, such
	// as CreateVersionRequest.FromVersionID, or a version to record has no
	// pixi.lock. Not in #661's error table; the client API maps it to 422,
	// like the other validation errors.
	ErrInvalidRequest = errors.New("invalid request")
	// ErrNotFound: the project, version or tag doesn't exist.
	ErrNotFound = errors.New("not found")
	// ErrInvalidTag: the tag fails the OCI tag grammar, or is reserved
	// ("latest" or the "sha-" prefix).
	ErrInvalidTag = errors.New("invalid tag")
	// ErrAmbiguousVersion: a version ID prefix matches more than one
	// version of the project.
	ErrAmbiguousVersion = errors.New("version ID prefix matches more than one version")
	// ErrOlderBase: CreateVersion was asked for a changed version made from
	// a version that is not the latest, and AllowOlderBase is false. The
	// new version would be recorded on the latest version but start from
	// the older version's files, leaving out what later versions changed.
	// An unchanged copy of an older version does not need the
	// confirmation.
	ErrOlderBase = errors.New("the version to create from is not the latest version")
	// ErrTagExists: the tag is on another version and Move is false.
	ErrTagExists = errors.New("tag is already on another version")
	// ErrTagChanged: ChangeTag found the tag somewhere other than where
	// the caller read it: another call set, moved or removed it since.
	ErrTagChanged = errors.New("tag is not where it was read")
	// ErrLockStale: the pixi.lock given to CreateResolvedVersion doesn't
	// match pixi.toml on disk, or is missing.
	ErrLockStale = errors.New("pixi.lock is out of date")
	// ErrLockCheckFailed: CreateResolvedVersion could not check pixi.lock
	// against pixi.toml for another reason than a stale lock, such as pixi
	// failing to run. The error carries pixi's error and output.
	ErrLockCheckFailed = errors.New("unable to check pixi.lock")
	// ErrLockFailed: pixi ran to solve a new project or version and
	// failed, such as for a package that no channel has. The job's log
	// carries pixi's output.
	ErrLockFailed = errors.New("pixi lock failed")
	// ErrInstallFailed: pixi ran to install a version and failed, such as
	// for a package download that failed. The job's log carries pixi's
	// output.
	ErrInstallFailed = errors.New("pixi install failed")
	// ErrWorkingCopyChanged: pixi.toml or pixi.lock in the project
	// directory changed while CreateResolvedVersion checked them, so what
	// was checked is not what would be recorded. Trying again is safe.
	ErrWorkingCopyChanged = errors.New("pixi.toml or pixi.lock changed while being checked")
	// ErrWorkingCopyMissing: there is no pixi.toml at the project path, or
	// no project directory.
	ErrWorkingCopyMissing = errors.New("working copy is missing")
	// ErrWorkingCopyModified: pixi.toml or pixi.lock in the project
	// directory hold changes that are in no recorded version, and an
	// operation would overwrite them.
	ErrWorkingCopyModified = errors.New("working copy has changes that are in no version")
	// ErrNoVersions: InstallVersion was given no version, and the project
	// has none to install; or the FetchLine of an import recorded no
	// version.
	ErrNoVersions = errors.New("project has no versions")
	// ErrNotInstalled: Uninstall found nothing to remove: no installed
	// version, no failed install and no .pixi/envs.
	ErrNotInstalled = errors.New("project is not installed")
	// ErrVersionNotHead: DeleteVersion was asked for a version that another
	// version is based on, or DeleteVersions for a list that is not the
	// newest versions of the project, newest first, with no gap. Delete the
	// newest first.
	ErrVersionNotHead = errors.New("another version is based on this version")
	// ErrVersionInstalled: DeleteVersion or DeleteVersions was asked for the
	// installed version, or for the version an install started and did not
	// finish (Project.InstallingVersionID). Uninstall it first.
	ErrVersionInstalled = errors.New("version is installed")
	// ErrOnlyVersion: DeleteVersion was asked for the project's only
	// version, or DeleteVersions for every version of the project. A
	// project keeps at least one version.
	ErrOnlyVersion = errors.New("version is the project's only version")
	// ErrVersionOnServer: a VersionDeleteCheck refused the delete because
	// the version is in the server's line of one of the project's links.
	// The automatic pull would bring it back. sdk/server declares the check
	// and wraps this error with detail.
	ErrVersionOnServer = errors.New("version is on the server")
	// ErrVersionPublished: a VersionDeleteCheck refused the delete because
	// the version has publication records and
	// DeleteVersionRequest.ForgetPublications is false. The returned error is
	// a *VersionPublishedError carrying the publications.
	ErrVersionPublished = errors.New("version is published")
	// ErrVersionIDMismatch: a version given with its ID, such as a pulled
	// one, does not hash to that ID (artifact.VersionID over its base,
	// files, author and creation time), or its content hash does not match
	// its files. Its files or fields were changed on the way.
	ErrVersionIDMismatch = errors.New("version ID does not match the version")
	// ErrBaseNotLatest: a pulled version is not based on the project's
	// latest version: it has another base, no base on a project that has
	// versions, or a base on a project that has none. A pull can only make
	// the project's chain longer.
	ErrBaseNotLatest = errors.New("version is not based on the project's latest version")
	// ErrRebaseMismatch: a RebaseRequest does not match the project's
	// versions: the versions to move are not the head of its chain in
	// order, the server's versions do not chain from the version they are
	// based on, or the chain would not end on RebaseRequest.Onto. The
	// project's versions changed since the caller read them, or the caller
	// read them wrong; read them again.
	ErrRebaseMismatch = errors.New("rebase does not match the project's versions")
)

// BusyError is returned by DeleteProject, CreateResolvedVersion,
// InstallVersion, Uninstall, DeleteVersion, DeleteVersions,
// RecordPulledVersion and RebaseVersions while jobs for the project are
// pending or running (the last four only when they are not called from the
// project's running job). It matches ErrProjectBusy
// with errors.Is. For CreateResolvedVersion it is an addition to #661's
// error table; the client API maps it to 409, as for delete.
//
// Every call that writes to an existing project, DeleteProject excepted,
// also returns it, with ImportUnfinished set, while the project's import
// has not ended, also when no job is active (see checkNotImporting):
// CreateVersion, CreateResolvedVersion, SetTag, DeleteTag, DeleteVersion,
// DeleteVersions, RecordPulledVersion, RebaseVersions, InstallVersion,
// Uninstall, RenameProject, WhenIdle and SubmitWhenIdle.
type BusyError struct {
	ProjectID uuid.UUID
	JobIDs    []uuid.UUID
	// ImportUnfinished is set when the project is being imported: it has an
	// import whose last transaction has not committed. Its import job is
	// then among JobIDs; when JobIDs is empty, the import failed or was
	// interrupted and was not undone. Such a project reads as
	// StateLockFailed, can only be deleted, and RecoverImports removes it
	// at the next start.
	ImportUnfinished bool
}

func (e *BusyError) Error() string {
	if e.ImportUnfinished && len(e.JobIDs) == 0 {
		return fmt.Sprintf("%v: project %s: its import did not finish and was not undone; delete the project, or start nebi again to undo the import", ErrProjectBusy, e.ProjectID)
	}
	ids := make([]string, len(e.JobIDs))
	for i, id := range e.JobIDs {
		ids[i] = id.String()
	}
	return fmt.Sprintf("%v: project %s, jobs %s", ErrProjectBusy, e.ProjectID, strings.Join(ids, ", "))
}

// Unwrap makes errors.Is(err, ErrProjectBusy) true.
func (e *BusyError) Unwrap() error { return ErrProjectBusy }

// FieldError is an ErrInvalidRequest about one field of a request, such as
// a new version with no description. It matches ErrInvalidRequest with
// errors.Is, and names the field so a client can show the refusal there.
type FieldError struct {
	// Field is the field's name in the client API, such as "description".
	Field string
	// Reason says what is wrong with it.
	Reason string
}

func (e *FieldError) Error() string {
	return fmt.Sprintf("%v: %s", ErrInvalidRequest, e.Reason)
}

// Unwrap makes errors.Is(err, ErrInvalidRequest) true.
func (e *FieldError) Unwrap() error { return ErrInvalidRequest }

// WorkingCopyModifiedError is the ErrWorkingCopyModified of a check before
// pixi.toml and pixi.lock in a project directory are replaced, as an
// install does. It matches ErrWorkingCopyModified with errors.Is, and names
// the files that hold the changes, so a client can say which.
type WorkingCopyModifiedError struct {
	// Dir is the project directory.
	Dir string
	// Files are the files that differ from the version nebi last put in
	// Dir (Project.WorkingCopyVersionID), pixi.toml before pixi.lock. When
	// there is no such version, they are the files there are.
	Files []string
}

func (e *WorkingCopyModifiedError) Error() string {
	return fmt.Sprintf("%v: %s in %s", ErrWorkingCopyModified, strings.Join(e.Files, " and "), e.Dir)
}

// Unwrap makes errors.Is(err, ErrWorkingCopyModified) true.
func (e *WorkingCopyModifiedError) Unwrap() error { return ErrWorkingCopyModified }

// VersionPublication is one publication record of a version: the reference
// it was published under. sdk/registry owns the records; this is the copy a
// VersionDeleteCheck puts in a *VersionPublishedError, so this package needs
// no import of sdk/registry.
type VersionPublication struct {
	// ID is the publication record's ID.
	ID         uuid.UUID `json:"id"`
	Host       string    `json:"host"`
	Repository string    `json:"repository"`
	Tag        string    `json:"tag"`
	// Digest is the registry's ID of the published object, for OCI the
	// manifest digest.
	Digest string `json:"digest,omitempty"`
	// Status is the record's status, such as "published".
	Status string `json:"status"`
}

// Reference returns host/repository:tag.
func (p VersionPublication) Reference() string {
	return p.Host + "/" + p.Repository + ":" + p.Tag
}

// VersionPublishedError is the ErrVersionPublished of a delete: the version
// has publication records, and the request did not set ForgetPublications.
// It matches ErrVersionPublished with errors.Is, and carries the records so
// a client can name them and ask whether to unpublish first.
type VersionPublishedError struct {
	ProjectID    uuid.UUID
	VersionID    string
	Publications []VersionPublication
}

func (e *VersionPublishedError) Error() string {
	refs := make([]string, len(e.Publications))
	for i, p := range e.Publications {
		refs[i] = p.Reference()
	}
	return fmt.Sprintf("%v: version %s is published as %s; unpublish it first, or forget its publications to delete it and keep what is in the registry",
		ErrVersionPublished, ShortID(e.VersionID), strings.Join(refs, ", "))
}

// Unwrap makes errors.Is(err, ErrVersionPublished) true.
func (e *VersionPublishedError) Unwrap() error { return ErrVersionPublished }

// VersionIDMismatchError is ErrVersionIDMismatch with the version: a
// pulled version that does not hash to its ID, or whose files do not have
// its content hash.
type VersionIDMismatchError struct {
	// VersionID is the full ID the version came with.
	VersionID string
	msg       string
}

func (e *VersionIDMismatchError) Error() string {
	return fmt.Sprintf("%v: version %s: %s", ErrVersionIDMismatch, ShortID(e.VersionID), e.msg)
}

// Unwrap makes errors.Is(err, ErrVersionIDMismatch) true.
func (e *VersionIDMismatchError) Unwrap() error { return ErrVersionIDMismatch }
