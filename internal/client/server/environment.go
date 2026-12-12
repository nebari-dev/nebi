package server

import (
	"context"
	"errors"
	"mime"
	"net/http"
	"slices"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
)

// The handlers of a version's environment specification, resolved packages
// and download archive (https://github.com/nebari-dev/nebi/issues/733,
// "Rows that need no server"). Each reads the version's files with the
// server SDK's GetVersionFiles: from this machine, or, for a version on the
// server only, from the copy of the server's line. None contacts the
// server.

// versionSpec godoc
//
//	@Summary		Get the environment specification of a version
//	@Description	Returns what the version's pixi.toml requests: the [workspace] name and description, the platforms, the channels and the requested packages of the default feature, conda and PyPI, each with its version constraint, and unread_tables, the tables it leaves out (other features, per-platform dependencies, tasks and so on), so a screen can say what it does not show.
//	@Description
//	@Description	version is latest, a tag, a full version ID or a unique prefix of one. On a project linked to the connected server it can also name a version that is on the server only, by its ID, a prefix or a server tag; its pixi.toml is read from this machine's copy of the server's line, which a refresh keeps. Nothing contacts the server.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string	true	"Project ID"	format(uuid)
//	@Param			version	path		string	true	"Version: latest, a tag, a server tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200		{object}	api.VersionSpec
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions; files_not_fetched: the version is on the server only and no refresh has fetched its files yet"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters; invalid_manifest: the version's pixi.toml cannot be read"
//	@Router			/projects/{id}/versions/{version}/spec [get]
func (s *server) versionSpec(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	f, err := s.opts.Server.GetVersionFiles(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	spec, err := apiconv.VersionSpec(f)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, spec)
	return nil
}

// versionPackages godoc
//
//	@Summary		Get the resolved packages of a version
//	@Description	Returns the packages the version's pixi.lock resolved, for each environment and platform: name, version, build, kind (conda or pypi), channel or index, location, and the download size where the lock records one (null where it does not; PyPI packages usually have none). Each environment and platform also carries the sum of the recorded sizes, the number of packages without one, and download_size_is_lower_bound, true when that number is not 0. Nothing is solved or fetched. The answer is not paged: a large lock gives a large answer.
//	@Description
//	@Description	With platform, only that platform's entries are returned; environments and platforms still list all of the lock's. A platform the lock does not hold is not_found. A lock in a format nebi does not read is unsupported_lock_version, never an empty list.
//	@Description
//	@Description	version names the version as for GET /projects/{id}/versions/{version}/spec, also one on the server only, whose pixi.lock is read from this machine's copy of the server's line.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path		string	true	"Project ID"	format(uuid)
//	@Param			version		path		string	true	"Version: latest, a tag, a server tag, a full version ID or a unique prefix of at least 4 characters"
//	@Param			platform	query		string	false	"Only this platform, such as linux-64"
//	@Success		200			{object}	api.VersionPackages
//	@Failure		401			{object}	api.ErrorResponse
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404			{object}	api.ErrorResponse	"not_found: the project, no version or tag matches version, or the lock has no such platform"
//	@Failure		409			{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions; files_not_fetched: the version is on the server only and no refresh has fetched its files yet"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters; invalid_lock: the version's pixi.lock cannot be read or is empty; unsupported_lock_version, with lock_version and supported_lock_versions in details: the lock is in a format nebi does not read"
//	@Router			/projects/{id}/versions/{version}/packages [get]
func (s *server) versionPackages(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	f, err := s.opts.Server.GetVersionFiles(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	pkgs, err := apiconv.VersionPackages(f, r.URL.Query().Get("platform"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, pkgs)
	return nil
}

// versionArchive godoc
//
//	@Summary		Download the archive of a version
//	@Description	Returns a zip with the version's pixi.toml and pixi.lock at the top level, named <project>-<short version ID>.zip in Content-Disposition. It is not the installed environment. The same version always gives the same bytes from the same nebi build. The full ID of the version is in the Nebi-Version-Id header.
//	@Description
//	@Description	version names the version as for GET /projects/{id}/versions/{version}/spec, also one on the server only, whose files are read from this machine's copy of the server's line.
//	@Tags			versions
//	@Produce		application/zip
//	@Security		SessionToken
//	@Param			id		path		string	true	"Project ID"	format(uuid)
//	@Param			version	path		string	true	"Version: latest, a tag, a server tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200		{file}		file	"The zip"
//	@Header			200		{string}	Content-Disposition	"attachment; filename=<project>-<short version ID>.zip"
//	@Header			200		{string}	Nebi-Version-Id		"The full ID of the version"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions; files_not_fetched: the version is on the server only and no refresh has fetched its files yet"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{version}/archive [get]
func (s *server) versionArchive(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	f, err := s.opts.Server.GetVersionFiles(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	h := w.Header()
	h.Set("Content-Type", artifact.ArchiveContentType)
	h.Set("Content-Disposition", mime.FormatMediaType("attachment", map[string]string{"filename": apiconv.VersionArchiveName(f)}))
	h.Set(api.HeaderVersionID, f.VersionID)
	w.WriteHeader(http.StatusOK)
	// The status is sent: a failure now can only cut the body short, which
	// the client sees as a zip that does not end. It is a write to a client
	// that went away, unless the request is still live.
	if err := artifact.WriteArchive(w, f.Manifest, f.Lock, f.CreatedAt); err != nil && !errors.Is(r.Context().Err(), context.Canceled) {
		s.opts.Logger.Error("writing a version archive failed", "path", r.URL.Path, "error", err)
	}
	return nil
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
