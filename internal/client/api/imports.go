package api

// Codes of the errors of inspect, import and browse. A registry ID that
// names no registry is CodeNotFound, a reference that breaks the OCI
// grammar is CodeInvalidReference, and a bad project name or path has the
// codes of project create.
const (
	// CodeAmbiguousRegistry: several saved registries match the
	// reference's host and none was named. Details carry candidates, a
	// list of {id, name} of the registries to pick from; send the pick's
	// ID as registry_id.
	CodeAmbiguousRegistry = "ambiguous_registry"
	// CodeReferenceNotFound: the repository, tag or digest is not in the
	// registry.
	CodeReferenceNotFound = "reference_not_found"
	// CodeRegistryDenied: the registry accepted the credentials but may
	// not let them read the repository. Some registries answer a
	// repository that does not exist the same way.
	CodeRegistryDenied = "registry_denied"
	// CodeNotNebiBundle: the artifact has no pixi.toml or no pixi.lock
	// layer, or its pixi.toml does not parse.
	CodeNotNebiBundle = "not_nebi_bundle"
	// CodeBundleTooLarge: a file of the bundle is over the size limits.
	CodeBundleTooLarge = "bundle_too_large"
	// CodeBundleCorrupt: the bytes the registry served do not match the
	// hashes recorded for them, or a layer the manifest lists is missing.
	// It is a 502: the fault is the registry's, not the request's.
	CodeBundleCorrupt = "bundle_corrupt"
	// CodeBrowseUnsupported: the registry does not list its repositories,
	// or does not page its tags in a way that can be read. A repository
	// can still be imported by its reference.
	CodeBrowseUnsupported = "browse_unsupported"
)

// BundleInfo is the body of GET /registry-bundles/inspect: what a bundle
// holds, read before anything is created, so a client can show it and
// offer its name as the project name.
type BundleInfo struct {
	// Name and Description are [workspace].name and description from the
	// bundle's pixi.toml. Either may be empty.
	Name        string `json:"name" example:"my-env"`
	Description string `json:"description" example:"Analysis notebooks"`
	// Platforms are the bundle's platforms; empty, never null, when its
	// pixi.toml names none.
	Platforms []string `json:"platforms" example:"linux-64,osx-arm64"`
	// Digest is the manifest digest the reference resolved to.
	Digest string `json:"digest" example:"sha256:3b4f1c0e9a8d7f6e5d4c3b2a1908f7e6d5c4b3a291807f6e5d4c3b2a19087f6e"`
}

// ImportProjectRequest is the body of POST /projects/import-from-registry.
type ImportProjectRequest struct {
	// Reference is host/repository:tag or host/repository@sha256:<digest>.
	// With registry_id the host may be left out: the reference is then
	// read in that registry, under its namespace.
	Reference string `json:"reference" example:"ghcr.io/nebari-dev/my-env:a3f9c1b"`
	// RegistryID names the saved registry whose credentials read the
	// bundle. Missing or null means the saved registry that matches the
	// reference's host, or anonymous access when none does.
	RegistryID *string `json:"registry_id,omitempty" swaggertype:"string" format:"uuid" example:"5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f" extensions:"x-nullable"`
	// Name is the project name, which is required. The API never takes it
	// from the bundle: offer BundleInfo.name as the default and check the
	// pick with GET /projects/validate-name. The name in the imported
	// pixi.toml is not rewritten.
	Name string `json:"name" example:"my-env"`
	// Path is the project directory, with the rules of POST /projects: it
	// must be absolute, and empty means the default path. A directory that
	// already holds a pixi.toml or a pixi.lock is refused.
	Path string `json:"path,omitempty" example:"/home/me/nebi-projects/my-env"`
	// Install also installs the environment once the version is recorded.
	Install bool `json:"install,omitempty"`
}

// Repository is one entry of a repository listing.
type Repository struct {
	// Name is the whole repository path, namespace included, ready to put
	// in a reference.
	Name string `json:"name" example:"nebari-dev/my-env"`
}

// RepositoryList is the body of GET /registries/{id}/repositories.
type RepositoryList struct {
	// Repositories are the first 1,000 at most, ordered by name.
	Repositories []Repository `json:"repositories"`
	// Truncated is true when the registry holds more than were returned.
	// Those can still be imported by their reference.
	Truncated bool `json:"truncated" example:"false"`
}

// Tag is one entry of a tag listing: a tag and the digest it names.
type Tag struct {
	Name   string `json:"name" example:"a3f9c1b"`
	Digest string `json:"digest" example:"sha256:3b4f1c0e9a8d7f6e5d4c3b2a1908f7e6d5c4b3a291807f6e5d4c3b2a19087f6e"`
}

// TagList is the body of GET /registries/{id}/tags.
type TagList struct {
	// Tags are the first 1,000 at most, ordered by name.
	Tags []Tag `json:"tags"`
	// Truncated is true when the repository has more tags than were
	// returned.
	Truncated bool `json:"truncated" example:"false"`
}

// AmbiguousRegistryDetails is the details of an ambiguous_registry error.
// The spec gives it as the details of the 409 of the routes that can answer
// ambiguous_registry; the other codes of those 409s carry no candidates.
type AmbiguousRegistryDetails struct {
	// Candidates are the saved registries that match the reference's
	// host. Send the pick's ID as registry_id.
	Candidates []RegistryCandidate `json:"candidates,omitempty"`
}

// RegistryCandidate is one entry of the candidates in the details of an
// ambiguous_registry error.
type RegistryCandidate struct {
	ID   string `json:"id" swaggertype:"string" format:"uuid" example:"5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f"`
	Name string `json:"name" example:"GitHub Container Registry"`
}
