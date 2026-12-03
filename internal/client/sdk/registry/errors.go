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
	// ErrAuthFailed: CheckRegistry: the registry refused the credentials.
	ErrAuthFailed = errors.New("registry refused the credentials")
	// ErrUnreachable: CheckRegistry: the registry could not be reached.
	ErrUnreachable = errors.New("registry could not be reached")
)
