package registry

import "errors"

// Errors returned by the service. Callers match them with errors.Is; the
// returned error usually wraps one of them with detail. No error message
// contains a secret. CheckRegistry also returns ErrAuthFailed and
// ErrUnreachable, which are declared with the Registry interface.
var (
	// ErrNotFound: the registry or the publication doesn't exist. A project
	// or version that doesn't exist is local.ErrNotFound, from sdk/local.
	ErrNotFound = errors.New("not found")
	// ErrNameTaken: another registry already has the name.
	ErrNameTaken = errors.New("registry name is already taken")
	// ErrInvalidRegistry: the name is empty, the URL has no host, or the
	// namespace is not a valid repository path.
	ErrInvalidRegistry = errors.New("invalid registry")
	// ErrSecretStore: the secret store could not be read or written.
	ErrSecretStore = errors.New("registry secret store failed")
	// ErrNoSecretStore: a secret was given, and there is no OS keyring and
	// no NEBI_SECRETS_KEY.
	ErrNoSecretStore = errors.New("no secret store: this machine has no OS keyring and NEBI_SECRETS_KEY is not set")
	// ErrSecretKey: NEBI_SECRETS_KEY is shorter than 32 characters or
	// otherwise unusable, or is not the key the secrets file was written
	// with.
	ErrSecretKey = errors.New("NEBI_SECRETS_KEY cannot be used")
)

// Errors of publish and unpublish (issue #718). A project with a pending or
// running job is refused with a *local.BusyError, which matches
// local.ErrProjectBusy. An error about one target of a publish comes in a
// *TargetError, which says which target.
var (
	// ErrInvalidTarget: a publish names no target, one registry twice, or
	// one reference twice (through two registries of one host).
	ErrInvalidTarget = errors.New("invalid publish target")
	// ErrReferenceTaken: another version's publication already holds the
	// reference.
	ErrReferenceTaken = errors.New("the reference is already used by another version")
	// ErrAlreadyPublished: the version is published to that registry under
	// a different reference.
	ErrAlreadyPublished = errors.New("the version is already published to the registry")
	// ErrNotPublished: Unpublish: the publication's status is not
	// published.
	ErrNotPublished = errors.New("the publication is not published")
	// ErrRegistryRemoved: Unpublish: the publication has no saved registry,
	// so there are no credentials to delete with. Its registry was removed,
	// or it was imported from a registry that was never saved. Also the
	// error of a job target whose registry was removed while it ran.
	ErrRegistryRemoved = errors.New("the publication has no saved registry")
	// ErrUnpublishUnsupported: Unpublish: the registry is known not to
	// delete published objects.
	ErrUnpublishUnsupported = errors.New("the registry cannot unpublish")
)

// Errors of import from a registry (issue #719).
var (
	// ErrAmbiguousRegistry: several saved registries match the reference's
	// host and none was named.
	ErrAmbiguousRegistry = errors.New("several registries match the reference")
)
