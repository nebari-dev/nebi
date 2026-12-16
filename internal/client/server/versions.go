package server

import (
	"net/http"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// versionList godoc
//
//	@Summary		List the versions of a project
//	@Description	Returns the project's versions in the order of the chain, newest first: the latest version, then the version it is recorded on, and so on back to the first version. Each comes with its tags (latest on the latest version), its origin and whether it is installed, without its pixi.toml and pixi.lock, which GET /projects/{id}/versions/{version}/pixi.toml and /pixi.lock serve.
//	@Description
//	@Description	On a project linked to the connected server, each version also carries its sync_state, whether it is the server's newest, the server's tags on it, the server's publication records of it, and who pushed it and when; and the versions that are on the server only are listed too, with sync_state server_only, no origin and no tags here: the unpushed versions first, then the server-only ones, then those both sides have. It is read from this machine's copy of the server's line and makes no server call.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.VersionList
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Router			/projects/{id}/versions [get]
func (s *server) versionList(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	rows, err := s.opts.Server.ListVersions(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.VersionSyncList(id, rows))
	return nil
}

// versionGet godoc
//
//	@Summary		Get a version of a project
//	@Description	Returns one version of the project, without its pixi.toml and pixi.lock: its full ID, base, content hash, origin, author, description, tags and whether it is installed. version is latest, a tag, a full version ID or a unique prefix of one, in that order, so a tag that looks like a prefix names its own version. A client that names a version by a tag, latest or a prefix reads its full ID here. On a project linked to the connected server, version also names a version that is on the server only, by a server tag, its ID or a prefix (latest is this machine's latest), and the version carries its sync state as in GET /projects/{id}/versions. No server call is made.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string	true	"Project ID"	format(uuid)
//	@Param			version	path		string	true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200		{object}	api.Version
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{version} [get]
func (s *server) versionGet(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	row, err := s.opts.Server.GetVersion(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.VersionSync(id, row))
	return nil
}

// versionManifest godoc
//
//	@Summary		Get the pixi.toml of a version
//	@Description	Returns the version's pixi.toml as it was recorded. version names the version as for GET /projects/{id}/versions/{version}, so also one on the server only, whose file is read from this machine's copy of the server's line.
//	@Tags			versions
//	@Produce		plain
//	@Security		SessionToken
//	@Param			id		path		string	true	"Project ID"	format(uuid)
//	@Param			version	path		string	true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200		{string}	string	"The pixi.toml"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions; files_not_fetched: a version on the server only whose files no refresh has fetched"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{version}/pixi.toml [get]
func (s *server) versionManifest(w http.ResponseWriter, r *http.Request) error {
	return s.versionFile(w, r, local.FileManifest)
}

// versionLock godoc
//
//	@Summary		Get the pixi.lock of a version
//	@Description	Returns the version's pixi.lock as it was recorded. It can be several MB. version names the version as for GET /projects/{id}/versions/{version}, so also one on the server only, whose file is read from this machine's copy of the server's line.
//	@Tags			versions
//	@Produce		plain
//	@Security		SessionToken
//	@Param			id		path		string	true	"Project ID"	format(uuid)
//	@Param			version	path		string	true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200		{string}	string	"The pixi.lock"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions; files_not_fetched: a version on the server only whose files no refresh has fetched"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{version}/pixi.lock [get]
func (s *server) versionLock(w http.ResponseWriter, r *http.Request) error {
	return s.versionFile(w, r, local.FileLock)
}

// versionFile writes one of a version's files as plain text.
func (s *server) versionFile(w http.ResponseWriter, r *http.Request, file local.VersionFile) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	f, err := s.opts.Server.GetVersionFiles(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	content := f.Manifest
	if file == local.FileLock {
		content = f.Lock
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte(content))
	return nil
}

// versionCreate godoc
//
//	@Summary		Create a version of a project
//	@Description	Makes a new version from the version from_version_id names, with the pixi.toml spec or manifest gives, or as an unchanged copy of it with neither. Whatever version it starts from, the new version is recorded on the project's latest version and becomes the latest.
//	@Description
//	@Description	An unchanged copy is recorded at once, with the from version's pixi.lock: 201 with the version. This is how an older version becomes the latest again, and it needs no confirmation. A changed pixi.toml is solved by a create_version job, which starts from the from version's pixi.lock, runs pixi lock in the project directory, puts the files there back, and records the version when it succeeds: 202 with the job, whose version_id names the version once it is recorded. Changing a version that is not the latest needs allow_older_base, because the new version leaves out what later versions changed.
//	@Description
//	@Description	The solve writes pixi.toml and pixi.lock in the project directory, so it is refused when they hold changes that are in no version; record them first with POST /projects/{id}/working-copy/record. With install the recorded version is then installed, which is refused the same way: 202 with the job, and with the version too when it was recorded at once.
//	@Tags			versions
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string						true	"Project ID"	format(uuid)
//	@Param			body	body		api.CreateVersionRequest	true	"The new version"
//	@Success		201		{object}	api.CreatedVersion			"The version is recorded; install_error says why an install asked for could not start"
//	@Success		202		{object}	api.CreatedVersion			"A job solves the version, or installs the recorded version"
//	@Failure		400		{object}	api.ErrorResponse			"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project or the from version"
//	@Failure		409		{object}	api.ErrorResponse	"older_base when the from version is not the latest, the new pixi.toml changes it and allow_older_base is false; tag_exists when a tag is on another version; working_copy_modified, with the files in details when they are known, when pixi.toml or pixi.lock hold changes that are in no version; working_copy_missing when the project directory or its pixi.toml is gone; project_retired when the project is being deleted; version_server_only when the from version is on the server only, so pull it first"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request when from_version_id is missing, or with details field description when the description is empty or blank; invalid_manifest when the pixi.toml does not parse or validate, or both spec and manifest are set; no_platform; invalid_tag"
//	@Failure		503		{object}	api.ErrorResponse	"runner_closed: the process is shutting down"
//	@Router			/projects/{id}/versions [post]
func (s *server) versionCreate(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.CreateVersionRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	res, err := s.opts.Service.CreateVersion(r.Context(), local.CreateVersionRequest{
		ProjectID: id, FromVersionID: req.FromVersionID, AllowOlderBase: req.AllowOlderBase,
		Spec: localSpec(req.Spec), Manifest: req.Manifest,
		Description: req.Description, Tags: req.Tags, Install: req.Install,
	})
	if err != nil {
		return s.idHere(r, id, req.FromVersionID, err)
	}
	s.writeCreatedVersion(w, r, id, res)
	return nil
}

// versionRecordWorkingCopy godoc
//
//	@Summary		Record the project directory as a version
//	@Description	Records pixi.toml and pixi.lock as they are in the project directory as a new version, with origin resolved, for a pixi.toml edited by hand and solved with pixi outside nebi. Nothing is solved: pixi.lock must already match pixi.toml. The version is recorded on the project's latest version and becomes the latest, also when the files came from an older version, with no confirmation. It is not installed: install it with POST /projects/{id}/install.
//	@Tags			versions
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string							true	"Project ID"	format(uuid)
//	@Param			body	body		api.RecordWorkingCopyRequest	true	"The description and tags of the new version; the description is required"
//	@Success		201		{object}	api.CreatedVersion				"The recorded version"
//	@Failure		400		{object}	api.ErrorResponse				"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found"
//	@Failure		409		{object}	api.ErrorResponse	"lock_stale when pixi.lock is missing or does not match pixi.toml; working_copy_missing when there is no pixi.toml; project_busy, with project_id and job_ids in details, while a job for the project is pending or running; tag_exists when a tag is on another version; working_copy_changed when pixi.toml or pixi.lock changed while they were checked, which is safe to try again"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_manifest when pixi.toml does not parse; invalid_tag; invalid_request with details field description when the description is empty or blank"
//	@Failure		500		{object}	api.ErrorResponse	"lock_check_failed when pixi could not check pixi.lock for another reason than a stale lock; the message carries pixi's error and output"
//	@Router			/projects/{id}/working-copy/record [post]
func (s *server) versionRecordWorkingCopy(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.RecordWorkingCopyRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	res, err := s.opts.Service.CreateResolvedVersion(r.Context(), id, req.Description, req.Tags)
	if err != nil {
		return err
	}
	s.writeCreatedVersion(w, r, id, res)
	return nil
}

// writeCreatedVersion writes the result of a create: 202 when it started a
// job, 201 when it only recorded the version. An install that could not
// start is logged, as an error answer is, since an error with no code
// goes out with a generic message.
func (s *server) writeCreatedVersion(w http.ResponseWriter, r *http.Request, projectID uuid.UUID, res *local.CreateVersionResult) {
	if res.InstallError != nil {
		s.opts.Logger.Warn("the install of a recorded version could not start", "method", r.Method, "path", r.URL.Path, "error", res.InstallError)
	}
	body := apiconv.CreatedVersion(res,
		func(id string) (*local.ProjectVersionSummary, error) {
			return s.opts.Service.GetVersion(r.Context(), projectID, id)
		},
		func(j jobs.Job) api.Job { return apiconv.Job(j) })
	status := http.StatusCreated
	if body.Job != nil {
		status = http.StatusAccepted
	}
	writeJSON(w, status, body)
}

// workingCopyStatus godoc
//
//	@Summary		Say whether the project directory holds changes that are in no version
//	@Description	Reports whether pixi.toml and pixi.lock in the project directory hold the installed version or another version of the project (clean), hold changes that are in no version (modified), are gone (missing), or no version is installed (no_base).
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.WorkingCopy
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Router			/projects/{id}/working-copy [get]
func (s *server) workingCopyStatus(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	status, err := s.opts.Service.WorkingCopyStatus(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, api.WorkingCopy{Status: string(status)})
	return nil
}

// tagGet godoc
//
//	@Summary		Get the version a tag is on
//	@Description	Returns the tag and the full ID of the version it is on. latest names the latest version. tag is resolved as a version is (latest, a tag, a full version ID or a unique prefix of one, in that order), so a full ID or a prefix also answers, with the version it names.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Param			tag	path		string	true	"Tag"
//	@Success		200	{object}	api.ProjectTag
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches tag"
//	@Failure		409	{object}	api.ErrorResponse	"ambiguous_version: tag is no tag, and as a prefix it matches several versions"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_request: tag is no tag, and as a prefix it is shorter than 4 characters"
//	@Router			/projects/{id}/tags/{tag} [get]
func (s *server) tagGet(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	name := r.PathValue("tag")
	v, err := s.opts.Service.ResolveVersion(r.Context(), id, name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, api.ProjectTag{Name: name, VersionID: v.ID})
	return nil
}

// tagSet godoc
//
//	@Summary		Put a tag on a version
//	@Description	Creates the tag on the version, or with move moves it there from another version. Putting a tag on the version it is on changes nothing. Tags are this machine's: the write makes no server call. Tag names follow the OCI tag grammar; latest and names starting with sha- are reserved.
//	@Tags			versions
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string				true	"Project ID"	format(uuid)
//	@Param			tag		path		string				true	"Tag"
//	@Param			body	body		api.SetTagRequest	true	"The version to put the tag on"
//	@Success		200		{object}	api.ProjectTag
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project or the version"
//	@Failure		409		{object}	api.ErrorResponse	"tag_exists: the tag is on another version and move is false; version_server_only: the version is on the server only, so pull it first"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_tag: the name breaks the tag grammar or is reserved; invalid_request: version_id is missing"
//	@Router			/projects/{id}/tags/{tag} [put]
func (s *server) tagSet(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.SetTagRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	t, err := s.opts.Service.SetTag(r.Context(), local.SetTagRequest{
		ProjectID: id, Name: r.PathValue("tag"), VersionID: req.VersionID, Move: req.Move,
	})
	if err != nil {
		return s.idHere(r, id, req.VersionID, err)
	}
	writeJSON(w, http.StatusOK, api.ProjectTag{Name: t.Name, VersionID: t.VersionID})
	return nil
}

// tagDelete godoc
//
//	@Summary		Delete a tag
//	@Description	Removes the tag. The version it was on stays. latest is not stored and cannot be deleted. The delete makes no server call.
//	@Description
//	@Description	With version_id, the tag is deleted only when it is on that version, checked in the same transaction as the delete: a client that read where the tag is, and wants that tag removed from that version, is never made to remove it from a version another client moved it to since. A tag on another version is then not_found, and stays.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path	string	true	"Project ID"	format(uuid)
//	@Param			tag			path	string	true	"Tag"
//	@Param			version_id	query	string	false	"Full ID of the version the tag must be on"
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: the project or the tag, or with version_id, the tag is not on that version"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_tag: latest"
//	@Router			/projects/{id}/tags/{tag} [delete]
func (s *server) tagDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	if err := s.opts.Service.DeleteTag(r.Context(), local.DeleteTagRequest{
		ProjectID: id, Name: r.PathValue("tag"), VersionID: r.URL.Query().Get("version_id"),
	}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
