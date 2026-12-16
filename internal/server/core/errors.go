package core

import (
	"errors"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// The errors core returns for the HTTP layer to map with errors.Is. Every
// refusal core makes is one of these, or wraps one: nothing maps a status
// from an error's text. An error that is none of them is an internal error.
var (
	// ErrNotFound: nothing has that ID. A 404 not_found.
	ErrNotFound = errors.New("not found")
	// ErrForbidden: the caller's role is lower than the operation needs, or
	// the caller is not an admin. A 403 forbidden. An admin never gets it
	// for a project.
	ErrForbidden = errors.New("forbidden")
	// ErrInvalidParameter: a query or path parameter is not valid. A 422
	// invalid_parameter. Returned as an *InvalidParameterError, which says
	// which parameter.
	ErrInvalidParameter = errors.New("invalid parameter")
	// ErrInvalidField: a field of what the caller sent is not valid, such
	// as a publication record with no digest. A 400 invalid_body: the body
	// is not what the operation takes. Returned as an *InvalidFieldError,
	// which says which field. A query or path parameter that is not valid
	// is an ErrInvalidParameter instead.
	ErrInvalidField = errors.New("invalid field")
	// ErrLastOwner: the write would remove or lower the project's last
	// share with Owner, of a user or of a group
	// (https://github.com/nebari-dev/nebi/issues/742, assumptions 4 and
	// 21). A 409 last_owner.
	ErrLastOwner = errors.New("the project's last owner cannot be removed or lowered")
	// ErrInvalidClaims: the verified claims of a token cannot name a user,
	// because the issuer or the subject is empty or does not fit the limits
	// of Claims. A 401 unauthorized.
	ErrInvalidClaims = errors.New("the token has no valid issuer or subject")
	// ErrOldServerDatabase is returned by Migrate for a database that has
	// the old team server's tables. The reworked server needs a new, empty
	// database: nothing is migrated from the old one (assumptions 10 and 18
	// of https://github.com/nebari-dev/nebi/issues/737).
	ErrOldServerDatabase = errors.New("the database belongs to an older nebi server: use a new, empty database")
	// ErrDatabaseBusy: on SQLite, a write waited for other writes longer
	// than the busy timeout (DatabaseOptions.BusyTimeout) and was not made.
	// SQLite runs one write at a time for the whole server. A 503
	// database_unavailable with Retry-After: the write can be sent again.
	ErrDatabaseBusy = errors.New("the database is busy with other writes")
)

// InvalidParameterError is an ErrInvalidParameter for one parameter.
type InvalidParameterError struct {
	// Name is the parameter's name, as the API spells it, such as "limit".
	Name string
	// Value is the value that was given.
	Value string
	// Reason says what is wrong with it, for people.
	Reason string
}

func (e *InvalidParameterError) Error() string {
	return fmt.Sprintf("invalid parameter %s=%q: %s", e.Name, e.Value, e.Reason)
}

// Is makes errors.Is(err, ErrInvalidParameter) true.
func (e *InvalidParameterError) Is(target error) bool { return target == ErrInvalidParameter }

func invalidParameter(name, value, reason string) error {
	return &InvalidParameterError{Name: name, Value: value, Reason: reason}
}

// InvalidFieldError is an ErrInvalidField for one field.
type InvalidFieldError struct {
	// Name is the field's name, as the API spells it, such as
	// "publications[0].digest".
	Name string
	// Reason says what is wrong with it, for people.
	Reason string
}

func (e *InvalidFieldError) Error() string {
	return fmt.Sprintf("invalid field %s: %s", e.Name, e.Reason)
}

// Is makes errors.Is(err, ErrInvalidField) true.
func (e *InvalidFieldError) Is(target error) bool { return target == ErrInvalidField }

func invalidField(name, reason string) error {
	return &InvalidFieldError{Name: name, Reason: reason}
}

// VersionNotFoundError is the ErrNotFound of a version that is not in the
// line of a project that exists. It names the version, so the HTTP layer
// can tell it from a project that does not exist.
type VersionNotFoundError struct {
	ProjectID uuid.UUID
	VersionID string
}

func (e *VersionNotFoundError) Error() string {
	return fmt.Sprintf("version %s is not in the line of project %s: %v", e.VersionID, e.ProjectID, ErrNotFound)
}

// Is makes errors.Is(err, ErrNotFound) true.
func (e *VersionNotFoundError) Is(target error) bool { return target == ErrNotFound }

func versionNotFound(projectID uuid.UUID, versionID string) error {
	return &VersionNotFoundError{ProjectID: projectID, VersionID: versionID}
}

// SubjectNotFoundError is the ErrNotFound of a share given to a user or a
// group the server has not seen. It names the subject, so the HTTP layer
// can tell it from a project that does not exist.
type SubjectNotFoundError struct {
	Kind string
	ID   uuid.UUID
}

func (e *SubjectNotFoundError) Error() string {
	return fmt.Sprintf("no %s has the ID %s: %v", e.Kind, e.ID, ErrNotFound)
}

// Is makes errors.Is(err, ErrNotFound) true.
func (e *SubjectNotFoundError) Is(target error) bool { return target == ErrNotFound }

// The refusals of the version, tag and publication endpoints of
// https://github.com/nebari-dev/nebi/issues/733. The status and code each
// stands for is the one of its refusals table.
var (
	// ErrNotLatest: the pushed version's base is not the project's latest
	// version. A 409 not_latest. Returned as a *NotLatestError, which
	// carries the latest version and the versions the pusher is missing.
	ErrNotLatest = errors.New("the version is not based on the server's latest version")
	// ErrTagConflict: the tag is not where expected_version_id says, and
	// overwrite is false. A 409 tag_conflict. Returned as a
	// *TagConflictError, which carries the version the tag is on.
	ErrTagConflict = errors.New("the tag is not on the version the request expects")
	// ErrVersionIDMismatch: the version hash or the content hash a pushed
	// version carries is not the one its fields hash to. A 422
	// version_id_mismatch.
	ErrVersionIDMismatch = errors.New("the version's IDs do not match its content")
	// ErrInvalidCreationTime: a pushed version's creation time is more
	// than MaxCreationTimeAhead after the server's clock. A 422
	// invalid_creation_time. Returned as a *CreationTimeError, which
	// carries the server's time.
	ErrInvalidCreationTime = errors.New("the version's creation time is too far ahead of the server's clock")
	// ErrInvalidVersion: a pushed version's pixi.toml does not parse, its
	// pixi.lock is empty, or the first version of a project has a base. A
	// 422 invalid_version.
	ErrInvalidVersion = errors.New("invalid version")
	// ErrNameTaken: a first push names a project that exists on the
	// server, whether or not the caller can see it. A 409 name_taken. It
	// names no owner and no ID.
	ErrNameTaken = errors.New("a project with that name exists on the server")
	// ErrInvalidName: a first push names its project with a name that
	// breaks the project name rule (artifact.CheckProjectName). A 422
	// invalid_name.
	ErrInvalidName = errors.New("the project name is not valid")
)

// NotLatestError is the ErrNotLatest of a push.
type NotLatestError struct {
	// LatestVersionID is the project's latest version when the push was
	// refused.
	LatestVersionID string
	// BaseInLine says whether the pushed version's base is a version of
	// the line. It is false for a version with no base, pushed to a project
	// that has versions, and for a base the server does not have.
	BaseInLine bool
	// Missing are the versions after the pushed version's base, first
	// first, without files: at most MaxMissing of them, the ones right
	// after the base. When BaseInLine is false they are the line from its
	// first version, since the pushed version shares none of it. The rest
	// are read with ListVersions, after the last one here.
	Missing []VersionSummary
	// MissingCount is how many versions follow the base (or make up the
	// line, when BaseInLine is false): len(Missing) when it is MaxMissing
	// or fewer.
	MissingCount int
}

func (e *NotLatestError) Error() string {
	return fmt.Sprintf("%v: the latest version is %s, and %d version(s) are missing", ErrNotLatest, e.LatestVersionID, e.MissingCount)
}

// Is makes errors.Is(err, ErrNotLatest) true.
func (e *NotLatestError) Is(target error) bool { return target == ErrNotLatest }

// TagConflictError is the ErrTagConflict of a tag write.
type TagConflictError struct {
	// Tag is the tag's name.
	Tag string
	// VersionID is the version the tag is on, or nil when the project has
	// no tag of that name.
	VersionID *string
	// Current is the tag as the project has it, or nil when it has no tag
	// of that name. Its VersionID is VersionID.
	Current *Tag
}

func (e *TagConflictError) Error() string {
	on := "on no version"
	if e.VersionID != nil {
		on = "on version " + *e.VersionID
	}
	return fmt.Sprintf("%v: tag %q is %s", ErrTagConflict, e.Tag, on)
}

// Is makes errors.Is(err, ErrTagConflict) true.
func (e *TagConflictError) Is(target error) bool { return target == ErrTagConflict }

// CreationTimeError is the ErrInvalidCreationTime of a push.
type CreationTimeError struct {
	// CreatedAt is the version's creation time, and ServerTime the
	// server's clock when it was refused, both in UTC with microseconds.
	CreatedAt  time.Time
	ServerTime time.Time
}

func (e *CreationTimeError) Error() string {
	return fmt.Sprintf("%v: it was created at %s, and the server's time is %s",
		ErrInvalidCreationTime, e.CreatedAt.Format(time.RFC3339Nano), e.ServerTime.Format(time.RFC3339Nano))
}

// Is makes errors.Is(err, ErrInvalidCreationTime) true.
func (e *CreationTimeError) Is(target error) bool { return target == ErrInvalidCreationTime }
