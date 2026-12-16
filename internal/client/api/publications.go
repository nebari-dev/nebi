package api

// Codes of the publish and unpublish errors. A project, version, registry
// or publication that does not exist is CodeNotFound, a project with a
// pending or running job is CodeProjectBusy, and a repository or tag that
// breaks the OCI grammar is CodeInvalidReference.
const (
	// CodeAmbiguousVersion: the version prefix matches several versions of
	// the project. Use more characters.
	CodeAmbiguousVersion = "ambiguous_version"
	// CodeInvalidRequest: the version ref is malformed, such as a prefix of
	// fewer than four characters, or a required field of the request is
	// missing, such as from_version_id or version_id. When the refusal is
	// about one field that a form shows, such as the description of a new
	// version, details carry field, its name in the request.
	CodeInvalidRequest = "invalid_request"
	// CodeInvalidTarget: a publish names no target, one registry twice, or
	// one reference twice. Details carry target, the index of the target,
	// when the error is about one.
	CodeInvalidTarget = "invalid_target"
	// CodeReferenceTaken: another version's publication already holds the
	// reference. Details carry target.
	CodeReferenceTaken = "reference_taken"
	// CodeAlreadyPublished: the version is published to that registry under
	// another reference. Details carry target.
	CodeAlreadyPublished = "already_published"
	// CodeNotPublished: unpublish of a publication that is not published.
	CodeNotPublished = "not_published"
	// CodeRegistryRemoved: unpublish of a publication with no saved
	// registry, so there are no credentials to delete with: its registry
	// was removed, or it was imported from a registry that is not saved.
	// Forget it instead.
	CodeRegistryRemoved = "registry_removed"
	// CodeUnpublishUnsupported: the registry is known not to delete
	// published content. Forget the publication instead.
	CodeUnpublishUnsupported = "unpublish_unsupported"
)

// PublishTarget is one registry a version is published to, and the
// reference it is published under there.
type PublishTarget struct {
	RegistryID string `json:"registry_id" format:"uuid" example:"5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f"`
	// Repository has no host.
	Repository string `json:"repository" example:"nebari-dev/data-science"`
	Tag        string `json:"tag" example:"9f2c1e7"`
}

// PublishDefaults is the body of GET
// /projects/{id}/versions/{ref}/publish-defaults.
type PublishDefaults struct {
	// VersionID is the full ID of the version the ref names, so a client
	// that named it by a tag, latest or a prefix knows which version the
	// targets are for.
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Targets has one target per registry, ordered by registry name. For a
	// registry the version already has a publication in, it is that
	// publication's reference. Otherwise the repository is
	// <namespace>/<project name>, or the project name for a registry with no
	// namespace, and the tag is the version's short ID.
	Targets []PublishTarget `json:"targets"`
}

// PublishRequest is the body of POST /projects/{id}/versions/{ref}/publish.
type PublishRequest struct {
	// Targets has at least one entry and names no registry twice. Each
	// carries its own reference.
	Targets []PublishTarget `json:"targets"`
}

// Publication records that one version was sent to one reference. There
// is at most one per version and registry.
type Publication struct {
	ID        string `json:"id" format:"uuid" example:"0c6a3d4e-8b1f-4a2c-9e7d-5f6a7b8c9d0e"`
	VersionID string `json:"version_id" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// RegistryID is null once the registry has been removed, and for a
	// version imported from a registry that is not saved. The reference
	// still reads correctly: Host, Repository and Tag are kept.
	RegistryID *string `json:"registry_id" format:"uuid" example:"5b9d6c1e-2f3a-4b8c-9d0e-1a2b3c4d5e6f" extensions:"x-nullable"`
	// Host is the registry host, host[:port].
	Host       string `json:"host" example:"ghcr.io"`
	Repository string `json:"repository" example:"nebari-dev/data-science"`
	Tag        string `json:"tag" example:"9f2c1e7"`
	// Digest is the registry's ID of the published content, for OCI the
	// manifest digest. It is set when Status is published.
	Digest string `json:"digest" example:"sha256:4f6c2b1e8d9a7c5b3e1f0a2d4c6b8e9f1a3c5d7e9b0a2c4e6f8a1b3c5d7e9f0a"`
	// Status is where the publication is in its life cycle.
	Status string `json:"status" enums:"publishing,published,failed,unpublishing" example:"published"`
	// ErrorCode and Error say why the last publish or unpublish failed, and
	// are empty when it did not. A published publication has them when a
	// later publish again or unpublish of it failed. The codes are auth_failed, denied,
	// unreachable, tag_exists, registry_removed, cancelled, interrupted,
	// unpublish_unsupported and failed, which has the text in Error.
	ErrorCode string `json:"error_code" example:""`
	Error     string `json:"error" example:""`
	// JobID is the job that last wrote the publication. Jobs are kept in
	// memory, so it may name one the runner no longer knows.
	JobID *string `json:"job_id" format:"uuid" example:"8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21" extensions:"x-nullable"`
}

// PublicationList is the body of GET /projects/{id}/publications.
type PublicationList struct {
	// Publications are those of every version of the project, oldest
	// first.
	Publications []Publication `json:"publications"`
}
