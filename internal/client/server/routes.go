package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// routes registers every route of the client API, relative to Prefix. A
// resource puts its handlers in a file of its own and lists its routes
// here.
func (s *server) routes(r *router) {
	r.handle(http.MethodGet, "/version", s.getVersion)
	r.handle(http.MethodGet, "/capabilities", s.getCapabilities)
	r.handle(http.MethodPost, "/desktop/pick-folder", s.pickFolder)
	r.handle(http.MethodPost, "/desktop/show-window", s.showWindow)
	r.handle(http.MethodGet, "/jobs", s.listJobs)
	r.handle(http.MethodGet, "/jobs/{id}", s.getJob)
	r.handle(http.MethodPost, "/jobs/{id}/cancel", s.cancelJob)
	r.handle(http.MethodGet, "/jobs/{id}/logs", s.jobLogs)
	r.handle(http.MethodGet, "/jobs/{id}/logs/stream", s.streamJobLogs)

	r.handle(http.MethodPost, "/projects", s.projectCreate)
	r.handle(http.MethodGet, "/projects", s.projectList)
	r.handle(http.MethodGet, "/projects/validate-name", s.projectValidateName)
	r.handle(http.MethodGet, "/projects/default-path", s.projectDefaultPath)
	r.handle(http.MethodGet, "/projects/{id}", s.projectGet)
	r.handle(http.MethodPatch, "/projects/{id}", s.projectRename)
	r.handle(http.MethodDelete, "/projects/{id}", s.projectDelete)

	r.handle(http.MethodGet, "/projects/{id}/versions", s.versionList)
	r.handle(http.MethodPost, "/projects/{id}/versions", s.versionCreate)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}", s.versionGet)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/pixi.toml", s.versionManifest)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/pixi.lock", s.versionLock)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/spec", s.versionSpec)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/packages", s.versionPackages)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/archive", s.versionArchive)
	r.handle(http.MethodGet, "/projects/{id}/working-copy", s.workingCopyStatus)
	// Recording the project directory is not under /versions/: a literal
	// there, such as /versions/resolved, would take the place of
	// /versions/{version} for a tag with that name.
	r.handle(http.MethodPost, "/projects/{id}/working-copy/record", s.versionRecordWorkingCopy)
	r.handle(http.MethodGet, "/projects/{id}/tags/{tag}", s.tagGet)
	r.handle(http.MethodPut, "/projects/{id}/tags/{tag}", s.tagSet)
	r.handle(http.MethodDelete, "/projects/{id}/tags/{tag}", s.tagDelete)
	r.handle(http.MethodPost, "/projects/{id}/install", s.projectInstall)
	r.handle(http.MethodPost, "/projects/{id}/uninstall", s.projectUninstall)

	r.handle(http.MethodGet, "/registries", s.registryList)
	r.handle(http.MethodPost, "/registries", s.registryAdd)
	r.handle(http.MethodGet, "/registries/{id}", s.registryGet)
	r.handle(http.MethodPatch, "/registries/{id}", s.registryUpdate)
	r.handle(http.MethodDelete, "/registries/{id}", s.registryRemove)
	r.handle(http.MethodPost, "/registries/{id}/check", s.registryCheck)

	r.handle(http.MethodGet, "/projects/{id}/versions/{ref}/publish-defaults", s.publishDefaults)
	r.handle(http.MethodPost, "/projects/{id}/versions/{ref}/publish", s.publish)
	r.handle(http.MethodGet, "/projects/{id}/publications", s.publicationList)
	r.handle(http.MethodPost, "/publications/{id}/unpublish", s.unpublish)
	r.handle(http.MethodDelete, "/publications/{id}", s.publicationForget)

	r.handle(http.MethodGet, "/registry-bundles/inspect", s.bundleInspect)
	r.handle(http.MethodPost, "/projects/import-from-registry", s.projectImportFromRegistry)
	r.handle(http.MethodGet, "/registries/{id}/repositories", s.registryRepositories)
	r.handle(http.MethodGet, "/registries/{id}/tags", s.registryTags)

	r.handle(http.MethodPost, "/server/probe", s.serverProbe)
	r.handle(http.MethodPost, "/server/connect", s.serverConnect)
	r.handle(http.MethodPost, "/server/sign-ins", s.signInStart)
	r.handle(http.MethodGet, "/server/sign-ins/{id}", s.signInGet)
	r.handle(http.MethodDelete, "/server/sign-ins/{id}", s.signInCancel)
	r.handle(http.MethodGet, "/server", s.serverGet)
	r.handle(http.MethodPost, "/server/verify", s.serverVerify)
	r.handle(http.MethodDelete, "/server", s.serverDisconnect)
}

// errorTable maps every SDK error the handlers return to a status and a
// code. Several resources return the same errors, such as local.ErrNotFound,
// so each error is listed once, here. The first entry that matches wins:
// list a more specific error before one it wraps.
var errorTable = []errorMapping{
	{Err: local.ErrNotFound, Status: http.StatusNotFound, Code: api.CodeNotFound},
	{Err: jobs.ErrUnknownJob, Status: http.StatusNotFound, Code: api.CodeUnknownJob},
	{Err: jobs.ErrNotCancellable, Status: http.StatusConflict, Code: api.CodeNotCancellable, Details: notCancellableDetails},
	{Err: local.ErrInvalidName, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidName},
	{Err: local.ErrNoPlatform, Status: http.StatusUnprocessableEntity, Code: api.CodeNoPlatform},
	{Err: local.ErrInvalidManifest, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidManifest},
	{Err: local.ErrInvalidTag, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidTag},
	{Err: local.ErrInvalidPath, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidPath},
	{Err: local.ErrNameTaken, Status: http.StatusConflict, Code: api.CodeNameTaken},
	{Err: local.ErrPathTaken, Status: http.StatusConflict, Code: api.CodePathTaken},
	{Err: local.ErrPathNotEmpty, Status: http.StatusConflict, Code: api.CodePathNotEmpty},
	{Err: local.ErrProtectedPath, Status: http.StatusConflict, Code: api.CodeProtectedPath},
	{Err: local.ErrProjectBusy, Status: http.StatusConflict, Code: api.CodeProjectBusy, Details: busyDetails},
	{Err: local.ErrAmbiguousVersion, Status: http.StatusConflict, Code: api.CodeAmbiguousVersion},
	{Err: local.ErrNoVersions, Status: http.StatusConflict, Code: api.CodeNoVersions},
	{Err: local.ErrWorkingCopyModified, Status: http.StatusConflict, Code: api.CodeWorkingCopyModified, Details: modifiedDetails},
	{Err: local.ErrWorkingCopyMissing, Status: http.StatusConflict, Code: api.CodeWorkingCopyMissing},
	{Err: local.ErrNotInstalled, Status: http.StatusConflict, Code: api.CodeNotInstalled},
	{Err: local.ErrOlderBase, Status: http.StatusConflict, Code: api.CodeOlderBase},
	{Err: local.ErrTagExists, Status: http.StatusConflict, Code: api.CodeTagExists},
	{Err: local.ErrLockStale, Status: http.StatusConflict, Code: api.CodeLockStale},
	// The request was valid and pixi failed: a 500, with the message, which
	// carries pixi's error and output.
	{Err: local.ErrLockCheckFailed, Status: http.StatusInternalServerError, Code: api.CodeLockCheckFailed},
	{Err: local.ErrWorkingCopyChanged, Status: http.StatusConflict, Code: api.CodeWorkingCopyChanged},
	// Every route that submits a job can get these from the runner.
	{Err: jobs.ErrProjectRetired, Status: http.StatusConflict, Code: api.CodeProjectRetired},
	{Err: jobs.ErrClosed, Status: http.StatusServiceUnavailable, Code: api.CodeRunnerClosed},
	// A malformed version ref, such as a prefix too short to look up.
	{Err: local.ErrInvalidRequest, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidRequest},
	// A version's files that its specification and packages are read
	// from. A stored pixi.toml can be one that the parser's bounds refuse
	// today; it is the same invalid_manifest as one in a request.
	{Err: artifact.ErrInvalid, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidManifest},
	{Err: artifact.ErrUnsupportedLockVersion, Status: http.StatusUnprocessableEntity, Code: api.CodeUnsupportedLockVersion, Details: lockVersionDetails},
	{Err: artifact.ErrInvalidLock, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidLock},
	{Err: sdkserver.ErrFilesNotFetched, Status: http.StatusConflict, Code: api.CodeFilesNotFetched},

	// A publish target naming a registry that does not exist carries its
	// index, as the errors about one target below do.
	{Err: registry.ErrNotFound, Status: http.StatusNotFound, Code: api.CodeNotFound, Details: targetDetails},
	{Err: registry.ErrNameTaken, Status: http.StatusConflict, Code: api.CodeNameTaken},
	{Err: registry.ErrInvalidRegistry, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidRegistry},
	// The two errors the user fixes by setting NEBI_SECRETS_KEY come before
	// ErrSecretStore: a failed write that could not be undone joins the
	// store's error to the first one, and the key is what to fix.
	{Err: secrets.ErrNoSecretStore, Status: http.StatusConflict, Code: api.CodeSecretStoreNotConfigured},
	{Err: secrets.ErrSecretKey, Status: http.StatusConflict, Code: api.CodeSecretKeyInvalid},
	{Err: secrets.ErrSecretStore, Status: http.StatusInternalServerError, Code: api.CodeSecretStoreUnavailable},
	// A registry that refuses the credentials is a 409, not a 401: a 401
	// means the caller's session token is bad.
	{Err: registry.ErrAuthFailed, Status: http.StatusConflict, Code: api.CodeRegistryAuthFailed},
	{Err: registry.ErrUnreachable, Status: http.StatusBadGateway, Code: api.CodeRegistryUnreachable},
	{Err: registry.ErrInvalidReference, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidReference, Details: targetDetails},
	// The errors about one target of a publish carry its index, so a form
	// can mark the right row.
	{Err: registry.ErrInvalidTarget, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidTarget, Details: targetDetails},
	{Err: registry.ErrReferenceTaken, Status: http.StatusConflict, Code: api.CodeReferenceTaken, Details: targetDetails},
	{Err: registry.ErrAlreadyPublished, Status: http.StatusConflict, Code: api.CodeAlreadyPublished, Details: targetDetails},
	{Err: registry.ErrNotPublished, Status: http.StatusConflict, Code: api.CodeNotPublished},
	{Err: registry.ErrRegistryRemoved, Status: http.StatusConflict, Code: api.CodeRegistryRemoved},
	{Err: registry.ErrUnpublishUnsupported, Status: http.StatusConflict, Code: api.CodeUnpublishUnsupported},

	{Err: registry.ErrAmbiguousRegistry, Status: http.StatusConflict, Code: api.CodeAmbiguousRegistry, Details: ambiguousDetails},
	{Err: registry.ErrReferenceNotFound, Status: http.StatusNotFound, Code: api.CodeReferenceNotFound},
	// A registry that refuses access is a 409, as one that refuses the
	// credentials is.
	{Err: registry.ErrDenied, Status: http.StatusConflict, Code: api.CodeRegistryDenied},
	{Err: registry.ErrNotNebiBundle, Status: http.StatusUnprocessableEntity, Code: api.CodeNotNebiBundle},
	{Err: registry.ErrBundleTooLarge, Status: http.StatusUnprocessableEntity, Code: api.CodeBundleTooLarge},
	// A bundle whose bytes do not match their hashes is the registry's
	// fault, as an unreachable registry is.
	{Err: registry.ErrBundleCorrupt, Status: http.StatusBadGateway, Code: api.CodeBundleCorrupt},
	{Err: registry.ErrBrowseUnsupported, Status: http.StatusConflict, Code: api.CodeBrowseUnsupported},

	// The server connection. A server that refuses credentials is a 409,
	// as a registry that does is: a 401 means the caller's session token
	// is bad.
	{Err: sdkserver.ErrNotConnected, Status: http.StatusConflict, Code: api.CodeNotConnected},
	{Err: sdkserver.ErrInvalidURL, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidServerURL},
	{Err: sdkserver.ErrUnreachable, Status: http.StatusBadGateway, Code: api.CodeServerUnreachable},
	// The SDK reports most error answers of a server as unsupported, with
	// the answer: the details then name it, as for server_error.
	{Err: sdkserver.ErrUnsupportedServer, Status: http.StatusBadGateway, Code: api.CodeUnsupportedServer, Details: serverErrorDetails},
	{Err: sdkserver.ErrAuthRequired, Status: http.StatusConflict, Code: api.CodeServerAuthRequired},
	{Err: sdkserver.ErrAuthNotSupported, Status: http.StatusConflict, Code: api.CodeServerAuthNotSupported},
	{Err: sdkserver.ErrAuthFailed, Status: http.StatusConflict, Code: api.CodeServerAuthFailed},
	{Err: sdkserver.ErrAuthExpired, Status: http.StatusConflict, Code: api.CodeServerAuthExpired},
	{Err: sdkserver.ErrSignInNotFound, Status: http.StatusNotFound, Code: api.CodeSignInNotFound},
	{Err: sdkserver.ErrSignInDenied, Status: http.StatusConflict, Code: api.CodeSignInDenied},
	{Err: sdkserver.ErrSignInExpired, Status: http.StatusConflict, Code: api.CodeSignInExpired},
	{Err: sdkserver.ErrSignInApproved, Status: http.StatusConflict, Code: api.CodeSignInApproved},
	// A held wait for a sign-in that the app's shutdown ended.
	{Err: errAppStopping, Status: http.StatusServiceUnavailable, Code: api.CodeAppStopping},
	// An error answer of the server that none of the errors above names,
	// such as a 500: the server's fault, as an unreachable server is. It
	// comes last, so a typed error that carries one is mapped by its type.
	{Err: errServerAnswered, Match: isServerError, Status: http.StatusBadGateway, Code: api.CodeServerError, Details: serverErrorDetails},
}
