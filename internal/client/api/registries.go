package api

import "time"

// Codes of the registry errors. A registry that does not exist is
// CodeNotFound, and a name another registry has is CodeNameTaken, as for
// projects.
const (
	// CodeInvalidRegistry: the name is empty, the URL has no valid host, or
	// the namespace is not a valid repository path.
	CodeInvalidRegistry = "invalid_registry"
	// CodeSecretStoreUnavailable: the secret store could not be read or
	// written.
	CodeSecretStoreUnavailable = "secret_store_unavailable"
	// CodeSecretStoreNotConfigured: a secret was given, and the machine has
	// no OS keyring and NEBI_SECRETS_KEY is not set. The registry can still
	// be added without one.
	CodeSecretStoreNotConfigured = "secret_store_not_configured"
	// CodeSecretKeyInvalid: NEBI_SECRETS_KEY is too short or otherwise
	// unusable, or is not the key the secrets were written with.
	CodeSecretKeyInvalid = "secret_key_invalid"
	// CodeRegistryAuthFailed: the registry refused the stored credentials.
	// It is a 409, not a 401: a 401 means the caller's session token is
	// bad.
	CodeRegistryAuthFailed = "registry_auth_failed"
	// CodeRegistryUnreachable: the registry could not be reached, or did
	// not answer as a registry.
	CodeRegistryUnreachable = "registry_unreachable"
	// CodeInvalidReference: a repository, a tag or a whole reference such
	// as ghcr.io/nebari-dev/my-env:a3f9c1b breaks the OCI grammar. For a
	// publish, details carry target, the index of the target it is in.
	CodeInvalidReference = "invalid_reference"
)

// What RegistryList.SecretStore reports.
const (
	// SecretStoreKeyring: secrets are kept in the OS keyring.
	SecretStoreKeyring = "keyring"
	// SecretStoreEncryptedFile: secrets are kept in a file in the data
	// directory, encrypted with NEBI_SECRETS_KEY.
	SecretStoreEncryptedFile = "encrypted_file"
	// SecretStoreNone: secrets cannot be saved until NEBI_SECRETS_KEY is
	// set. Registries without one still work.
	SecretStoreNone = "none"
)

// Registry is a saved registry: the payload of every registry route. Its
// secret is never returned; HasSecret tells whether one is stored.
type Registry struct {
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f"`
	Name string `json:"name" example:"GitHub Container Registry"`
	// Host is host[:port] with no scheme.
	Host string `json:"host" example:"ghcr.io"`
	// PlainHTTP is true for a registry added with an http:// URL.
	PlainHTTP bool `json:"plain_http" example:"false"`
	// Namespace is where repositories go by default. It may be empty.
	Namespace string `json:"namespace" example:"nebari-dev"`
	// Username is empty for anonymous access.
	Username string `json:"username" example:"octocat"`
	// HasSecret reports whether a password or token is stored. It is also
	// false when one is stored but cannot be read because its entry is
	// damaged: the registry then needs it entered again.
	HasSecret bool `json:"has_secret" example:"true"`
	// Unpublish says whether the registry can delete published content.
	// It starts unknown for most registries, and the first unpublish
	// settles it. With unsupported, an unpublish is refused without asking
	// the registry; reset_unpublish on PATCH sets it back to unknown.
	Unpublish string    `json:"unpublish" enums:"supported,unsupported,unknown" example:"unknown"`
	CreatedAt time.Time `json:"created_at" example:"2026-12-01T10:00:00Z"`
	UpdatedAt time.Time `json:"updated_at" example:"2026-12-01T10:00:00Z"`
}

// RegistryList is the body of GET /registries.
type RegistryList struct {
	// Registries are ordered by name.
	Registries []Registry `json:"registries"`
	// SecretStore is where secrets are kept. With none, a registry can be
	// added, but not with a secret, until NEBI_SECRETS_KEY is set.
	SecretStore string `json:"secret_store" enums:"keyring,encrypted_file,none" example:"keyring"`
}

// AddRegistryRequest is the body of POST /registries.
type AddRegistryRequest struct {
	Name string `json:"name" example:"GitHub Container Registry"`
	// URL is a host with an optional scheme and path: "ghcr.io",
	// "https://quay.io/nebari" or "http://localhost:5000". Only http://
	// means plain HTTP. The path is the namespace.
	URL string `json:"url" example:"https://ghcr.io/nebari-dev"`
	// Namespace overrides the path in URL when both are given.
	Namespace string `json:"namespace,omitempty" example:"nebari-dev"`
	Username  string `json:"username,omitempty" example:"octocat"`
	// Secret is the password or token. It is write-only: no response
	// returns it. Empty stores none.
	Secret string `json:"secret,omitempty" format:"password"`
}

// UpdateRegistryRequest is the body of PATCH /registries/{id}. A field
// that is missing, or null, is left as it is. The host cannot be changed:
// remove the registry and add it again.
type UpdateRegistryRequest struct {
	Name      *string `json:"name,omitempty" example:"GitHub" extensions:"x-nullable"`
	Namespace *string `json:"namespace,omitempty" example:"nebari-dev" extensions:"x-nullable"`
	Username  *string `json:"username,omitempty" example:"octocat" extensions:"x-nullable"`
	// Secret is the new password or token. It is write-only: no response
	// returns it. Missing keeps the stored one, and "" deletes it.
	Secret *string `json:"secret,omitempty" format:"password" extensions:"x-nullable"`
	// ResetUnpublish sets unpublish back to unknown, so the next unpublish
	// asks the registry again, as after its settings changed.
	ResetUnpublish bool `json:"reset_unpublish,omitempty" example:"false"`
}
