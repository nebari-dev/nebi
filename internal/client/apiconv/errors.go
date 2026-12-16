package apiconv

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// ErrorMapping maps one typed error, matched with errors.Is, to an HTTP
// status and a code of the client API.
type ErrorMapping struct {
	// Err is the error to match, usually an SDK sentinel such as
	// local.ErrNameTaken. Required.
	Err error
	// Status is the HTTP status, 400 to 599. Required.
	Status int
	// Code is the stable code, in snake_case. Required.
	Code string
	// Details returns the details of a matched error, such as the job IDs
	// of a *local.BusyError, found with errors.As. Optional.
	Details func(err error) map[string]any
	// Match, when set, decides whether err matches in place of
	// errors.Is(err, Err), for an error matched by its type with errors.As,
	// such as *sdkserver.ServerError. Err then only names the mapping.
	// Optional.
	Match func(err error) bool
}

// Matches reports whether err is mp's error.
func (mp ErrorMapping) Matches(err error) bool {
	if mp.Match != nil {
		return mp.Match(err)
	}
	return errors.Is(err, mp.Err)
}

// ErrorMappings returns the mapping of every SDK and runner error to its
// status and code, in order: the first that matches an error wins. The
// client API's handlers answer with it, and the job runner gives a failed
// job its code and details with it (JobError), so a code means the same in
// a response and in a job (assumption 55 of
// https://github.com/nebari-dev/nebi/issues/734). The result is a copy.
func ErrorMappings() []ErrorMapping { return slices.Clone(errorTable) }

// JobError returns the code and the details, as a JSON object, of the
// error a failed job returned: those of the first mapping that matches it,
// as a request that failed the same way answers. It returns "" and nil for
// an error no mapping matches. It is the job runner's
// jobs.Options.ErrorCode.
func JobError(err error) (string, json.RawMessage) {
	for _, mp := range errorTable {
		if !mp.Matches(err) {
			continue
		}
		if mp.Details == nil {
			return mp.Code, nil
		}
		details := mp.Details(err)
		if len(details) == 0 {
			return mp.Code, nil
		}
		raw, jerr := json.Marshal(details)
		if jerr != nil {
			return mp.Code, nil
		}
		return mp.Code, raw
	}
	return "", nil
}

// ErrorBody returns the status and the body of the client API's answer to
// err, as the handlers send it, and false when no mapping matches err: the
// handlers then answer 500 internal_error, with no detail.
func ErrorBody(err error) (int, api.ErrorBody, bool) {
	for _, mp := range errorTable {
		if !mp.Matches(err) {
			continue
		}
		var details map[string]any
		if mp.Details != nil {
			details = mp.Details(err)
		}
		if details == nil {
			details = map[string]any{}
		}
		return mp.Status, api.ErrorBody{Code: mp.Code, Message: err.Error(), Details: details}, true
	}
	return 0, api.ErrorBody{}, false
}

// errServerAnswered names the mapping of an *sdkserver.ServerError. The SDK
// never returns it: the mapping matches the type.
var errServerAnswered = errors.New("the server answered with an error")

// errFieldRefused names the mapping of a *local.FieldError. The SDK never
// returns it: the mapping matches the type.
var errFieldRefused = errors.New("a field of the request is refused")

// errorTable maps every SDK error the handlers and the jobs return to a
// status and a code. Several resources return the same errors, such as
// local.ErrNotFound, so each error is listed once, here. The first entry
// that matches wins: list a more specific error before one it wraps.
var errorTable = []ErrorMapping{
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
	// Only jobs fail with these: pixi ran and failed. A 500, as for the
	// check, if a route ever returned one.
	{Err: local.ErrLockFailed, Status: http.StatusInternalServerError, Code: api.CodeLockFailed},
	{Err: local.ErrInstallFailed, Status: http.StatusInternalServerError, Code: api.CodeInstallFailed},
	{Err: local.ErrWorkingCopyChanged, Status: http.StatusConflict, Code: api.CodeWorkingCopyChanged},
	// Every route that submits a job can get these from the runner.
	{Err: jobs.ErrProjectRetired, Status: http.StatusConflict, Code: api.CodeProjectRetired},
	{Err: jobs.ErrClosed, Status: http.StatusServiceUnavailable, Code: api.CodeRunnerClosed},
	// A field of the request that is refused, such as a new version with
	// no description: details name the field.
	{Err: errFieldRefused, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidRequest, Details: fieldDetails,
		Match: func(err error) bool { var fe *local.FieldError; return errors.As(err, &fe) }},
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
	// A publish target whose tag holds other content: the publication's
	// code, tag_exists, which a tag here on another version has too.
	{Err: registry.ErrTagExists, Status: http.StatusConflict, Code: api.CodeTagExists},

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
	// The server project list, the import from a server and a project's
	// server links (https://github.com/nebari-dev/nebi/issues/734). A
	// server project the user cannot view is ErrForbidden, below.
	{Err: sdkserver.ErrServerProjectNotFound, Status: http.StatusNotFound, Code: api.CodeServerProjectNotFound},
	{Err: sdkserver.ErrLinkNotFound, Status: http.StatusNotFound, Code: api.CodeNotFound},

	// Syncing a project with the server
	// (https://github.com/nebari-dev/nebi/issues/733). A job that fails
	// with one of these carries the same code and details.
	{Err: sdkserver.ErrNotLinked, Status: http.StatusConflict, Code: api.CodeNotLinked},
	{Err: sdkserver.ErrNotLatest, Status: http.StatusConflict, Code: api.CodeNotLatest, Details: notLatestDetails},
	{Err: sdkserver.ErrDiverged, Status: http.StatusConflict, Code: api.CodeDiverged, Details: divergedDetails},
	{Err: sdkserver.ErrTagConflict, Status: http.StatusConflict, Code: api.CodeTagConflict, Details: tagConflictDetails},
	{Err: sdkserver.ErrNothingToPush, Status: http.StatusConflict, Code: api.CodeNothingToPush},
	{Err: sdkserver.ErrNothingToRebase, Status: http.StatusConflict, Code: api.CodeNothingToRebase},
	{Err: sdkserver.ErrVersionRejected, Status: http.StatusUnprocessableEntity, Code: api.CodeVersionRejected, Details: versionRejectedDetails},
	// A pulled or rebased version that does not hash to its ID is wrapped
	// with ErrVersionRejected, which comes first; on its own it means the
	// same.
	{Err: local.ErrVersionIDMismatch, Status: http.StatusUnprocessableEntity, Code: api.CodeVersionRejected, Details: versionRejectedDetails},
	{Err: sdkserver.ErrServerNameTaken, Status: http.StatusConflict, Code: api.CodeServerNameTaken},
	{Err: sdkserver.ErrServerProjectGone, Status: http.StatusConflict, Code: api.CodeServerProjectGone},
	// A 409, not a 403: 401 and 403 are about the caller's session with
	// this machine.
	{Err: sdkserver.ErrForbidden, Status: http.StatusConflict, Code: api.CodeServerDenied},
	{Err: sdkserver.ErrVersionServerOnly, Status: http.StatusConflict, Code: api.CodeVersionServerOnly, Details: serverOnlyDetails},
	// Another write got there first: the SDK's own, and those sdk/local
	// returns to a pull, a rebase or a reset that read the project before
	// another process changed it.
	{Err: sdkserver.ErrConcurrentChange, Status: http.StatusConflict, Code: api.CodeConcurrentChange},
	{Err: local.ErrTagChanged, Status: http.StatusConflict, Code: api.CodeConcurrentChange},
	{Err: local.ErrBaseNotLatest, Status: http.StatusConflict, Code: api.CodeConcurrentChange},
	{Err: local.ErrRebaseMismatch, Status: http.StatusConflict, Code: api.CodeConcurrentChange},
	// Deleting a version, and a reset to the server, which deletes the
	// unpushed versions.
	{Err: local.ErrVersionInstalled, Status: http.StatusConflict, Code: api.CodeVersionInstalled},
	{Err: local.ErrVersionOnServer, Status: http.StatusConflict, Code: api.CodeVersionOnServer},
	{Err: local.ErrVersionPublished, Status: http.StatusConflict, Code: api.CodeVersionPublished, Details: versionPublishedDetails},
	{Err: local.ErrVersionNotHead, Status: http.StatusConflict, Code: api.CodeVersionNotHead},
	{Err: local.ErrOnlyVersion, Status: http.StatusConflict, Code: api.CodeOnlyVersion},

	// Access to a server project
	// (https://github.com/nebari-dev/nebi/issues/742): the server's
	// refusals pass through with its codes. forbidden is a 409, as
	// server_denied is.
	{Err: sdkserver.ErrLastOwner, Status: http.StatusConflict, Code: api.CodeLastOwner},
	{Err: sdkserver.ErrAccessForbidden, Status: http.StatusConflict, Code: api.CodeForbidden},
	{Err: sdkserver.ErrAccessNotFound, Status: http.StatusNotFound, Code: api.CodeNotFound, Details: accessNotFoundDetails},
	{Err: sdkserver.ErrInvalidParameter, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidParameter, Details: invalidParameterDetails},

	// An error answer of the server that none of the errors above names,
	// such as a 500: the server's fault, as an unreachable server is. It
	// comes last, so a typed error that carries one is mapped by its type.
	{Err: errServerAnswered, Match: isServerError, Status: http.StatusBadGateway, Code: api.CodeServerError, Details: serverErrorDetails},
}

// notCancellableDetails names the job a *jobs.NotCancellableError refused
// to cancel.
func notCancellableDetails(err error) map[string]any {
	var nc *jobs.NotCancellableError
	if !errors.As(err, &nc) {
		return nil
	}
	return map[string]any{"job_id": nc.JobID.String(), "type": string(nc.Type)}
}

// busyDetails returns the project and the jobs a *local.BusyError names,
// so a client can offer to cancel those jobs.
func busyDetails(err error) map[string]any {
	var busy *local.BusyError
	if !errors.As(err, &busy) {
		return nil
	}
	ids := make([]string, len(busy.JobIDs))
	for i, id := range busy.JobIDs {
		ids[i] = id.String()
	}
	return map[string]any{"project_id": busy.ProjectID.String(), "job_ids": ids}
}

// fieldDetails names the field of the request a *local.FieldError refused.
func fieldDetails(err error) map[string]any {
	var fe *local.FieldError
	if !errors.As(err, &fe) {
		return nil
	}
	return map[string]any{"field": fe.Field}
}

// modifiedDetails names the files a *local.WorkingCopyModifiedError says
// hold changes that are in no version.
func modifiedDetails(err error) map[string]any {
	var modified *local.WorkingCopyModifiedError
	if !errors.As(err, &modified) {
		return nil
	}
	return map[string]any{"files": modified.Files}
}

// lockVersionDetails are the details of unsupported_lock_version: the
// format of the lock and the formats nebi reads.
func lockVersionDetails(err error) map[string]any {
	var lv *artifact.LockVersionError
	if !errors.As(err, &lv) {
		return nil
	}
	return map[string]any{"lock_version": lv.Version, "supported_lock_versions": slices.Clone(artifact.SupportedLockVersions)}
}

// targetDetails returns the index of the publish target a
// *registry.TargetError names, so a form can mark the right row. An error
// that is about no one target has no details.
func targetDetails(err error) map[string]any {
	var target *registry.TargetError
	if !errors.As(err, &target) {
		return nil
	}
	return map[string]any{"target": target.Index}
}

// ambiguousDetails returns the registries an *registry.AmbiguousRegistryError
// names, so a client can ask the user to pick one and send its ID.
func ambiguousDetails(err error) map[string]any {
	var amb *registry.AmbiguousRegistryError
	if !errors.As(err, &amb) {
		return nil
	}
	return map[string]any{"candidates": RegistryCandidates(amb.Candidates)}
}

// isServerError reports whether err is an answer of the server that no
// typed error of the SDK names.
func isServerError(err error) bool {
	var se *sdkserver.ServerError
	return errors.As(err, &se)
}

// serverErrorDetails are the details of CodeServerError: the server's
// normalized host, the status it answered and its error code. The
// server's own details are not passed on: they are the server's words, and
// nothing says they hold nothing secret.
func serverErrorDetails(err error) map[string]any {
	var se *sdkserver.ServerError
	if !errors.As(err, &se) {
		return nil
	}
	return map[string]any{"host": se.Host, "status": se.Status, "server_code": se.Code}
}

// detailsOf returns v, an API details type, as the map an error body
// carries, through its JSON: the same keys a client decodes.
func detailsOf(v any) map[string]any {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil
	}
	return out
}

// notLatestDetails are the details of not_latest: an api.NotLatestDetails.
func notLatestDetails(err error) map[string]any {
	var nl *sdkserver.NotLatestError
	if !errors.As(err, &nl) {
		return nil
	}
	return detailsOf(api.NotLatestDetails{
		Host: nl.Host, LatestVersionID: nl.LatestVersionID,
		Missing: MissingVersions(nl.Missing), MissingCount: max(nl.MissingCount, len(nl.Missing)),
	})
}

// divergedDetails are the details of diverged: an api.DivergedDetails.
func divergedDetails(err error) map[string]any {
	var d *sdkserver.DivergedError
	if !errors.As(err, &d) {
		return nil
	}
	return detailsOf(api.DivergedDetails{
		Host: d.Host, LatestVersionID: d.LatestVersionID, Unpushed: d.Unpushed,
		Missing: MissingVersions(d.Missing), MissingCount: len(d.Missing),
	})
}

// tagConflictDetails are the details of tag_conflict: an
// api.TagConflictDetails.
func tagConflictDetails(err error) map[string]any {
	var tc *sdkserver.TagConflictError
	if !errors.As(err, &tc) {
		return nil
	}
	return detailsOf(api.TagConflictDetails{Tags: TagSyncs(tc.Tags)})
}

// versionRejectedDetails are the details of version_rejected: an
// api.VersionRejectedDetails. A version that sdk/local found does not hash
// to its ID is id_mismatch, with the version's ID when the error carries
// it.
func versionRejectedDetails(err error) map[string]any {
	var vr *sdkserver.VersionRejectedError
	if errors.As(err, &vr) {
		return detailsOf(api.VersionRejectedDetails{VersionID: vr.VersionID, Reason: vr.Reason, Host: vr.Host, ServerTime: vr.ServerTime})
	}
	var mismatch *local.VersionIDMismatchError
	if errors.As(err, &mismatch) {
		return detailsOf(api.VersionRejectedDetails{VersionID: mismatch.VersionID, Reason: sdkserver.RejectedIDMismatch})
	}
	if errors.Is(err, local.ErrVersionIDMismatch) {
		return detailsOf(api.VersionRejectedDetails{Reason: sdkserver.RejectedIDMismatch})
	}
	return nil
}

// versionPublishedDetails are the details of version_published: an
// api.VersionPublishedDetails.
func versionPublishedDetails(err error) map[string]any {
	var vp *local.VersionPublishedError
	if !errors.As(err, &vp) {
		return nil
	}
	out := api.VersionPublishedDetails{VersionID: vp.VersionID, Publications: make([]api.VersionPublication, len(vp.Publications))}
	for i, p := range vp.Publications {
		out.Publications[i] = api.VersionPublication{
			ID: p.ID.String(), Host: p.Host, Repository: p.Repository, Tag: p.Tag, Digest: p.Digest, Status: p.Status,
		}
	}
	return detailsOf(out)
}

// serverOnlyDetails are the details of version_server_only: the version's
// ID.
func serverOnlyDetails(err error) map[string]any {
	var so *sdkserver.VersionServerOnlyError
	if !errors.As(err, &so) {
		return nil
	}
	return map[string]any{"version_id": so.VersionID}
}
