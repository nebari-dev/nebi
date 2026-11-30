package server

import (
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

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

func newProject(p *local.Project) api.Project {
	out := api.Project{
		ID:         p.ID.String(),
		Name:       p.Name,
		Path:       p.Path,
		ManagedDir: p.ManagedDir,
		CreatedAt:  p.CreatedAt,
	}

	if p.InstalledVersionID != nil {
		out.InstalledVersionID = p.InstalledVersionID.String()
	}

	if p.LastInstalledVersionID != nil {
		out.LastInstalledVersionID = p.LastInstalledVersionID.String()
	}

	return out
}

func newProjectSummary(p local.ProjectSummary) api.ProjectSummary {
	remotes := make([]api.RemoteRef, len(p.Remotes))
	for i, r := range p.Remotes {
		remotes[i] = api.RemoteRef{ServerURL: r.ServerURL, RemoteProjectID: r.RemoteProjectID}
	}

	out := api.ProjectSummary{
		ID:                   p.ID.String(),
		Name:                 p.Name,
		Path:                 p.Path,
		State:                string(p.State),
		InstalledVersion:     p.InstalledVersion,
		LastInstalledVersion: p.LastInstalledVersion,
		LatestVersion:        p.LatestVersion,
		SizeBytes:            p.SizeBytes,
		Remotes:              remotes,
		CreatedAt:            p.CreatedAt,
	}

	if p.JobID != nil {
		out.JobID = p.JobID.String()
	}

	return out
}

func newProjectDetail(p *local.ProjectDetail) api.ProjectDetail {
	out := api.ProjectDetail{
		ProjectSummary: newProjectSummary(p.ProjectSummary),
		ManagedDir:     p.ManagedDir,
		VersionCount:   p.VersionCount,
	}

	if p.InstalledVersionID != nil {
		out.InstalledVersionID = p.InstalledVersionID.String()
	}

	if p.LastInstalledVersionID != nil {
		out.LastInstalledVersionID = p.LastInstalledVersionID.String()
	}

	return out
}

// projectID returns the project ID in the path. An ID that is not a UUID
// names no project.
func projectID(r *http.Request) (uuid.UUID, error) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: project %q", local.ErrNotFound, raw)
	}
	return id, nil
}

func apiToLocalCreateProjectRequest(req api.CreateProjectRequest) local.CreateProjectRequest {
	out := local.CreateProjectRequest{
		Name: req.Name, Path: req.Path, Manifest: req.Manifest,
		Description: req.Description, Tags: req.Tags, Install: req.Install,
	}
	if req.Spec != nil {
		spec := &artifact.Spec{Platforms: req.Spec.Platforms, Channels: req.Spec.Channels}
		for _, p := range req.Spec.Packages {
			spec.Packages = append(spec.Packages, artifact.Package{Name: p.Name, Operator: p.Operator, Constraint: p.Constraint})
		}
		out.Spec = spec
	}
	return out
}

// projectCreate godoc
//
//	@Summary		Create a project
//	@Description	Writes the project directory and pixi.toml, records the project and starts its create job, which solves the lock file and records version 1 (and installs it with install). Set exactly one of spec and manifest. The project is listed at once, in state creating; when the create job fails it stays, in state lock_failed.
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.CreateProjectRequest	true	"The new project"
//	@Success		202		{object}	api.CreatedProject
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		409		{object}	api.ErrorResponse	"name_taken, path_taken or path_not_empty"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name, no_platform, invalid_manifest or invalid_tag"
//	@Router			/projects [post]
func (s *server) projectCreate(w http.ResponseWriter, r *http.Request) error {
	var req api.CreateProjectRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	p, j, err := s.opts.Service.CreateProject(r.Context(), apiToLocalCreateProjectRequest(req))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.CreatedProject{Project: newProject(p), Job: newJob(*j, p.Name)})
	return nil
}

// projectList godoc
//
//	@Summary		List projects
//	@Description	Returns every local project, ordered by name. Sizes come from a cache that is refreshed in the background, so a project's first listing has no size.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.ProjectList
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Router			/projects [get]
func (s *server) projectList(w http.ResponseWriter, r *http.Request) error {
	projects, err := s.opts.Service.ListProjects(r.Context())
	if err != nil {
		return err
	}
	out := api.ProjectList{Projects: make([]api.ProjectSummary, len(projects))}
	for i, p := range projects {
		out.Projects[i] = newProjectSummary(p)
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// projectGet godoc
//
//	@Summary		Get a project
//	@Description	Returns one project with everything the list shows, and its managed_dir, installed version IDs and version count.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.ProjectDetail
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Router			/projects/{id} [get]
func (s *server) projectGet(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	p, err := s.opts.Service.GetProject(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newProjectDetail(p))
	return nil
}

// projectRename godoc
//
//	@Summary		Rename a project
//	@Description	Changes the project's name and returns the project's record. Only the record changes: the directory and the name in pixi.toml stay as they are. GET /projects/{id} returns the project with its state.
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string					true	"Project ID"	format(uuid)
//	@Param			body	body		api.RenameProjectRequest	true	"The new name"
//	@Success		200		{object}	api.Project
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404		{object}	api.ErrorResponse	"not_found"
//	@Failure		409		{object}	api.ErrorResponse	"name_taken"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name"
//	@Router			/projects/{id} [patch]
func (s *server) projectRename(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.RenameProjectRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	p, err := s.opts.Service.RenameProject(r.Context(), id, req.Name)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, newProject(p))
	return nil
}

// projectDelete godoc
//
//	@Summary		Delete a project
//	@Description	Deletes the project's records and answers 204; its files stay on disk. With delete_files=true it also removes the project directory, which only a directory nebi created allows, and answers 202 with the job that removes it. A project with a pending or running job is refused with 409 project_busy, whose details carry project_id and the job_ids to cancel first.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id				path		string	true	"Project ID"	format(uuid)
//	@Param			delete_files	query		bool	false	"Also remove the project directory"
//	@Success		202				{object}	api.JobResponse
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"project_busy, with details project_id and job_ids; files_not_managed; or path_taken when the directory holds another project"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_parameter"
//	@Router			/projects/{id} [delete]
func (s *server) projectDelete(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var opts local.DeleteProjectOptions
	if v := r.URL.Query().Get("delete_files"); v != "" {
		if opts.DeleteFiles, err = strconv.ParseBool(v); err != nil {
			return invalidParameter("delete_files", v, "not true or false")
		}
	}
	j, err := s.opts.Service.DeleteProject(r.Context(), id, opts)
	if err != nil {
		return err
	}
	if j == nil {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: newJob(*j, "")})
	return nil
}

// projectValidateName godoc
//
//	@Summary		Check a project name
//	@Description	Checks name against the project name rule and the names in use, ignoring case, so a client can check a name as the user types. Pass the project's own ID as exclude_id when renaming. Writes nothing.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			name		query		string	true	"The name to check"
//	@Param			exclude_id	query		string	false	"A project whose name does not count"	format(uuid)
//	@Success		200			{object}	api.ProjectName
//	@Failure		401			{object}	api.ErrorResponse
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		409			{object}	api.ErrorResponse	"name_taken"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_name, or invalid_parameter for exclude_id"
//	@Router			/projects/validate-name [get]
func (s *server) projectValidateName(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	var exclude *uuid.UUID
	if v := q.Get("exclude_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return invalidParameter("exclude_id", v, "not a UUID")
		}
		exclude = &id
	}
	name := q.Get("name")
	if err := s.opts.Service.ValidateProjectName(r.Context(), name, exclude); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, api.ProjectName{Name: name})
	return nil
}

// projectDefaultPath godoc
//
//	@Summary		Get the default project path
//	@Description	Returns the directory a project named name gets when it is created without a path. Writes nothing and does not check whether the directory exists.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			name	query		string	true	"The project name"
//	@Success		200		{object}	api.ProjectPath
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name"
//	@Router			/projects/default-path [get]
func (s *server) projectDefaultPath(w http.ResponseWriter, r *http.Request) error {
	path, err := s.opts.Service.DefaultProjectPath(r.URL.Query().Get("name"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, api.ProjectPath{Path: path})
	return nil
}
