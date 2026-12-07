package registry

import "errors"

// Errors returned by the SDK. Callers match them with errors.Is; the
// returned error usually wraps one of them with detail. No error message
// contains a secret.
var (
	// ErrNotFound: the registry doesn't exist.
	ErrNotFound = errors.New("registry not found")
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
	// ErrAuthFailed: CheckRegistry: the registry refused the credentials.
	ErrAuthFailed = errors.New("registry refused the credentials")
	// ErrUnreachable: CheckRegistry: the registry could not be reached.
	ErrUnreachable = errors.New("registry could not be reached")
)
