package server

import (
	"errors"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The handlers of syncing a project with the connected nebi server
// (https://github.com/nebari-dev/nebi/issues/733, "Client API and CLI"):
// the sync state, a refresh, push, pull, rebase and reset to the server,
// and deleting a version. The errors they return are in the error table of
// apiconv, which gives a failed push, pull, rebase or reset job the same
// code and details.

// versionHere resolves ref, the version reference of a route that needs
// the version on this machine, to its full ID, among the versions here and
// those on the server as GET /projects/{id}/versions/{version} resolves
// it: a version on the server only is refused with version_server_only,
// and a prefix of one version here and one on the server only is
// ambiguous_version. An empty ref stays empty, for the route's default.
func (s *server) versionHere(r *http.Request, projectID uuid.UUID, ref string) (string, error) {
	if ref == "" {
		return "", nil
	}
	return s.opts.Server.ResolveHere(r.Context(), projectID, ref)
}

// idHere returns err, or, when err is local.ErrNotFound and versionID, the
// full version ID a route takes, names a version of the project that is on
// the server only, the *sdkserver.VersionServerOnlyError that says so.
func (s *server) idHere(r *http.Request, projectID uuid.UUID, versionID string, err error) error {
	if versionID == "" || !errors.Is(err, local.ErrNotFound) {
		return err
	}
	if so := s.opts.Server.CheckHere(r.Context(), projectID, versionID); so != nil {
		return so
	}
	return err
}

// projectSync is the sync_state and tag_conflict of a project in GET
// /projects and GET /projects/{id}.
type projectSync struct {
	state       string
	tagConflict bool
}

// set writes the two fields on a project.
func (ps projectSync) set(p *api.ProjectSummary) {
	p.SyncState, p.TagConflict = ps.state, ps.tagConflict
}

// syncStates returns the sync state of each project, read from this
// machine's copy of the server's line. A project deleted since the list
// was read is left out; any other error fails the request.
func (s *server) syncStates(r *http.Request, ids []uuid.UUID) map[uuid.UUID]projectSync {
	out := make(map[uuid.UUID]projectSync, len(ids))
	for _, id := range ids {
		ps, err := s.syncState(r, id)
		if errors.Is(err, local.ErrNotFound) {
			continue
		}
		out[id] = ps
	}
	return out
}

// syncState is the sync_state and tag_conflict of a project in GET
// /projects and GET /projects/{id}, from one read of this machine's copy of
// the server's line: unknown and no conflict, with the reason logged, when
// it cannot be read, so one project's broken copy of the server's line
// fails neither answer. It returns local.ErrNotFound for a project deleted
// meanwhile.
func (s *server) syncState(r *http.Request, id uuid.UUID) (projectSync, error) {
	st, err := s.opts.Server.ProjectStatus(r.Context(), id)
	switch {
	case errors.Is(err, local.ErrNotFound):
		return projectSync{}, err
	case err != nil:
		s.opts.Logger.Warn("reading a project's sync state", "project_id", id, "error", err)
		return projectSync{state: api.StateUnknown}, nil
	}
	return projectSync{state: string(st.State), tagConflict: st.TagConflict}, nil
}

// syncGet godoc
//
//	@Summary		Get a project's sync state
//	@Description	Returns where the project is relative to the connected server: its state, how many versions are not on the server, the server's versions that are not on this machine with who pushed each, when and what changed in it, the tags that are not in sync, and how many publication records a push would send. It is read from this machine's copy of the server's line and makes no server call, so it is as old as link.synced_at; POST /projects/{id}/sync/refresh reads the server first. A project with no link on the connected server, or with no connection, is not_linked.
//	@Tags			sync
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.ProjectSync
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Router			/projects/{id}/sync [get]
func (s *server) syncGet(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	ps, err := s.opts.Server.GetSync(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ProjectSync(ps))
	return nil
}

// syncRefresh godoc
//
//	@Summary		Refresh a project's copy of the server's line
//	@Description	Reads the server's versions after the last one this machine knows, its tags and its publication records, fetches the pixi.toml and pixi.lock of each server version that is not on this machine, and returns the sync state as GET /projects/{id}/sync does. It records no version here and changes no tag: a pull does that. A server project that was deleted, or is no longer shared with the user, marks the link gone or denied and answers server_project_gone or server_denied.
//	@Tags			sync
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.ProjectSync
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"not_connected, not_linked, server_auth_expired, server_project_gone, server_denied, or concurrent_change when another write changed the copy meanwhile"
//	@Failure		422	{object}	api.ErrorResponse	"version_rejected: a server version does not match its ID; details carry version_id and reason"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server or server_error"
//	@Router			/projects/{id}/sync/refresh [post]
func (s *server) syncRefresh(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	ps, err := s.opts.Server.Refresh(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ProjectSync(ps))
	return nil
}

// pushRequest returns the SDK's request for the body of a push.
func pushRequest(id uuid.UUID, req api.PushRequest) sdkserver.PushRequest {
	return sdkserver.PushRequest{ProjectID: id, VersionID: req.VersionID, ServerName: req.ServerName,
		OverwriteTags: req.OverwriteTags, OverwriteTagsSeen: apiconv.TagsSeen(req.OverwriteTagsSeen)}
}

// pushCheck godoc
//
//	@Summary		Check what a push would do
//	@Description	Refreshes the project's copy of the server's line and reports what POST /projects/{id}/push would do with the same body: whether it creates the server project, the versions it would send, the tag changes, those of them that conflict with a change on the server, how many publication records it would set or remove, and, when the push would be refused as not_latest, the versions this machine is missing. It changes nothing on the server. A client calls it to ask the user about each tag conflict, and pushes with overwrite_tags on a yes. A project with no link on the connected server is not refreshed: its push creates the server project.
//	@Tags			sync
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string				true	"Project ID"	format(uuid)
//	@Param			body	body		api.PushRequest		true	"The push to check; {} for the newest version"
//	@Success		200		{object}	api.PushCheck
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project or the version"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected, server_auth_expired, ambiguous_version, no_versions, version_server_only, server_project_gone, server_denied or concurrent_change"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name: server_name breaks the project name rule; invalid_request: server_name on a project that is linked already, or a prefix that is too short; version_rejected"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable, unsupported_server or server_error"
//	@Router			/projects/{id}/push/check [post]
func (s *server) pushCheck(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.PushRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	check, err := s.opts.Server.CheckPush(r.Context(), pushRequest(id, req))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.PushCheck(check))
	return nil
}

// push godoc
//
//	@Summary		Push a project's versions to the server
//	@Description	Starts a push job: it refreshes the copy of the server's line, then sends the version asked for (or the newest when the push is asked for, which the job's version_id names from the start) and every unpushed version it is based on, oldest first, then the tag changes, then the publication records that changed, also when there is no version to send. A project with no link on the connected server gets a server project, named server_name or the project's name, and the link. A push that stops halfway is not undone. The job fails with error_code not_latest, with the missing versions in error_details, when the versions do not build on the server's latest; with tag_conflict, naming the tags, when a tag changed here and on the server and overwrite_tags is false; and with nothing_to_push, server_name_taken, version_rejected, server_project_gone, server_denied, server_unreachable or server_auth_expired. A job that completes has a result, an api.PushResult: whether it created the server project or linked to one that has the project's first version, the versions the server took, the tag changes it took, and how many publication records it set and removed. A client reports that, not what POST /projects/{id}/push/check expected. The request itself makes no server call.
//	@Tags			sync
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string				true	"Project ID"	format(uuid)
//	@Param			body	body		api.PushRequest		true	"The push; {} for the newest version"
//	@Success		202		{object}	api.JobResponse		"The push job"
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project or the version"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected, server_auth_expired, ambiguous_version, version_server_only, project_retired, or project_busy, with project_id and job_ids in details, while a push, pull, rebase or reset of the project is pending or running"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name: server_name breaks the project name rule; invalid_request: server_name on a project that is linked already, or a prefix that is too short"
//	@Failure		503		{object}	api.ErrorResponse	"runner_closed"
//	@Router			/projects/{id}/push [post]
func (s *server) push(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.PushRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	j, err := s.opts.Server.Push(r.Context(), pushRequest(id, req))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: s.withName(r, *j)})
	return nil
}

// pull godoc
//
//	@Summary		Pull a project's versions from the server
//	@Description	Starts a pull job: it refreshes the copy of the server's line, then records the version asked for (or the server's latest) and every version before it that is not on this machine, oldest first, and brings the server's tag changes down. A tag that was changed here is left alone unless reset_tags is set; GET /projects/{id}/sync reports tags_diverged, so a client can ask first. Nothing is installed and no file is written. The job fails with error_code diverged, with the missing versions in error_details, when the project has unpushed versions that are not based on the server's latest: nothing is pulled, and the ways out are POST /projects/{id}/rebase and POST /projects/{id}/reset-to-server. It also fails with not_found for a version that is not in the server's line, version_rejected, server_project_gone, server_denied, server_unreachable or server_auth_expired.
//	@Tags			sync
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string				true	"Project ID"	format(uuid)
//	@Param			body	body		api.PullRequest		true	"The pull; {} for the server's latest"
//	@Success		202		{object}	api.JobResponse		"The pull job"
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected, not_linked, server_auth_expired, project_retired, or project_busy while a push, pull, rebase or reset of the project is pending or running"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		503		{object}	api.ErrorResponse	"runner_closed"
//	@Router			/projects/{id}/pull [post]
func (s *server) pull(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.PullRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	j, err := s.opts.Server.Pull(r.Context(), sdkserver.PullRequest{
		ProjectID: id, VersionID: req.VersionID, ResetTags: req.ResetTags, ResetTagsSeen: apiconv.TagsSeen(req.ResetTagsSeen),
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: s.withName(r, *j)})
	return nil
}

// rebase godoc
//
//	@Summary		Rebase a project's unpushed versions onto the server's
//	@Description	Starts a rebase job: it refreshes the copy of the server's line, then, in one transaction, records the server's versions that are not on this machine and records every unpushed version again on top of the server's latest, in the order of their chain, with the same files, author and description and a new creation time, so a new ID. Tags, the installed marker and publication records follow to the new IDs. No file is written and nothing is pushed. The job's result is the list of moved versions, each old ID with its new ID, oldest first. It fails with error_code nothing_to_rebase when no unpushed version needs a rebase, and with version_rejected, version_on_server, concurrent_change, server_project_gone, server_denied, server_unreachable or server_auth_expired; a rebase that fails changes nothing.
//	@Tags			sync
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string				true	"Project ID"	format(uuid)
//	@Success		202	{object}	api.JobResponse		"The rebase job"
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"not_connected, not_linked, server_auth_expired, project_retired, or project_busy while a push, pull, rebase or reset of the project is pending or running"
//	@Failure		503	{object}	api.ErrorResponse	"runner_closed"
//	@Router			/projects/{id}/rebase [post]
func (s *server) rebase(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	j, err := s.opts.Server.Rebase(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: s.withName(r, *j)})
	return nil
}

// resetToServer godoc
//
//	@Summary		Discard the unpushed versions and pull the server's
//	@Description	Starts a reset_to_server job ("take theirs"): it refreshes the copy of the server's line, deletes the unpushed versions named in unpushed_version_ids, newest first, in one transaction, and pulls the server's versions. Tags on the deleted versions go with them. Nothing is installed and no file is written. It is the only sync operation that loses work, so a client shows the unpushed versions, confirms, and sends the ones it showed. The job fails, changing nothing, with error_code concurrent_change when the project's unpushed versions are not exactly those when it deletes; version_installed while an unpushed version is installed (uninstall first); version_on_server; only_version when the project shares no version with the server; and version_published, with the publications in error_details, while an unpushed version is published and forget_publications is false, which comes only when nothing else refuses the delete, so a client can ask about unpublishing then. A job that completes has a result: {"deleted": [the deleted IDs, newest first], "pulled": the number of versions pulled}.
//	@Tags			sync
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string						true	"Project ID"	format(uuid)
//	@Param			body	body		api.ResetToServerRequest	true	"The unpushed versions the user agreed to discard"
//	@Success		202		{object}	api.JobResponse				"The reset_to_server job"
//	@Failure		400		{object}	api.ErrorResponse			"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected, not_linked, server_auth_expired, project_retired, or project_busy while a push, pull, rebase or reset of the project is pending or running"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		503		{object}	api.ErrorResponse	"runner_closed"
//	@Router			/projects/{id}/reset-to-server [post]
func (s *server) resetToServer(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.ResetToServerRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	j, err := s.opts.Server.ResetToServer(r.Context(), sdkserver.ResetToServerRequest{
		ProjectID: id, UnpushedVersionIDs: req.UnpushedVersionIDs, ForgetPublications: req.ForgetPublications,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: s.withName(r, *j)})
	return nil
}

// versionDelete godoc
//
//	@Summary		Delete a version
//	@Description	Deletes a head version of the project, one that no other version is based on, with its tags. No file is touched and nothing is sent to a server or a registry. version names the version as for GET /projects/{id}/versions/{version}. A version that is in the server's line of one of the project's links is refused with version_on_server: the automatic pull would bring it back. A published version is refused with version_published, with its publications in details, unless forget_publications is true: its publication records are then deleted with it, and the registry keeps what was published. A client asks whether to unpublish first, and does that with POST /publications/{id}/unpublish.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id					path	string	true	"Project ID"	format(uuid)
//	@Param			version				path	string	true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Param			forget_publications	query	bool	false	"Delete a published version, and its publication records with it"
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409	{object}	api.ErrorResponse	"version_not_head, version_installed, only_version, version_on_server, version_published, version_server_only, ambiguous_version, or project_busy while a job of the project is pending or running"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters; invalid_parameter: forget_publications is not a boolean"
//	@Router			/projects/{id}/versions/{version} [delete]
func (s *server) versionDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	forget := false
	if raw := r.URL.Query().Get("forget_publications"); raw != "" {
		if forget, err = strconv.ParseBool(raw); err != nil {
			return invalidParameter("forget_publications", raw, "not a boolean")
		}
	}
	versionID, err := s.versionHere(r, id, r.PathValue("version"))
	if err != nil {
		return err
	}
	if err := s.opts.Service.DeleteVersion(r.Context(), local.DeleteVersionRequest{ProjectID: id, VersionID: versionID, ForgetPublications: forget}); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
