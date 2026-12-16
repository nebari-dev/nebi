package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// projectInstall godoc
//
//	@Summary		Install a version of a project
//	@Description	Starts the install job, which writes the version's pixi.toml and pixi.lock into the project directory and runs pixi install. One version is installed at a time: installing another replaces it, and installing the installed one again repairs it. Without version_id it installs the version installed last; when none was, the version whose install did not finish, or else the latest version. version_id is a full version ID; GET /projects/{id}/versions/{version} turns a tag, latest or a prefix into one. The job's version_id names the version it installs from the start, while it is pending too, and still does when it fails or is cancelled.
//	@Description
//	@Description	The install overwrites pixi.toml and pixi.lock, so without force it is refused when they hold changes that are in no version. The job checks the files again when it starts, and fails with the same reason, changing nothing, when they were edited while it waited: read the job's error.
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string				true	"Project ID"	format(uuid)
//	@Param			body	body		api.InstallRequest	true	"The version to install; {} for the default"
//	@Success		202		{object}	api.JobResponse
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project or the version"
//	@Failure		409		{object}	api.ErrorResponse	"no_versions when no version_id is given and the project has none; project_busy, with project_id and job_ids in details, while a job for the project is pending or running; working_copy_modified, with the files in details, when pixi.toml or pixi.lock hold changes that are in no version and force is false; working_copy_missing when the project directory is gone; project_retired when the project is being deleted; version_server_only when the version is on the server only, so pull it first"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		503		{object}	api.ErrorResponse	"runner_closed: the process is shutting down"
//	@Router			/projects/{id}/install [post]
func (s *server) projectInstall(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.InstallRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	in := local.InstallRequest{ProjectID: id, Force: req.Force}
	if req.VersionID != "" {
		in.VersionID = &req.VersionID
	}
	j, err := s.opts.Service.InstallVersion(r.Context(), in)
	if err != nil {
		return s.idHere(r, id, req.VersionID, err)
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: apiconv.Job(*j)})
	return nil
}

// projectUninstall godoc
//
//	@Summary		Uninstall a project
//	@Description	Starts the uninstall job, which removes the project's environment (.pixi/envs). pixi.toml and pixi.lock stay, so the project can be installed again. An environment a failed install left behind is removed too. The job's version_id names the version whose environment it removes from the start: the installed one, or else the one whose install did not finish; it is absent for an environment nebi did not install.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		202	{object}	api.JobResponse
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"project_busy, with project_id and job_ids in details, while a job for the project is pending or running; not_installed when there is nothing to remove; project_retired when the project is being deleted"
//	@Failure		503	{object}	api.ErrorResponse	"runner_closed: the process is shutting down"
//	@Router			/projects/{id}/uninstall [post]
func (s *server) projectUninstall(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	j, err := s.opts.Service.Uninstall(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: apiconv.Job(*j)})
	return nil
}
