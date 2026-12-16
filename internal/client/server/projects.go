package server

import (
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// projectID returns the project ID in the path. An ID that is not a UUID
// names no project.
func projectID(r *http.Request) (uuid.UUID, error) {
	return parseID(r.PathValue("id"), local.ErrNotFound, "project")
}

// parseID parses the ID of a resource, a project, registry or publication,
// as a request gives it. An ID that is not a UUID names no such resource:
// the error wraps notFound and names the resource and the ID.
func parseID(raw string, notFound error, what string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %s %q", notFound, what, raw)
	}
	return id, nil
}

func apiToLocalCreateProjectRequest(req api.CreateProjectRequest) local.CreateProjectRequest {
	out := local.CreateProjectRequest{
		Name: req.Name, Path: req.Path, Manifest: req.Manifest,
		Description: req.Description, Tags: req.Tags, Install: req.Install,
	}
	out.Spec = localSpec(req.Spec)
	return out
}

// localSpec returns spec as the SDK's spec, or nil when it is nil.
func localSpec(spec *api.ProjectSpec) *artifact.Spec {
	if spec == nil {
		return nil
	}
	out := &artifact.Spec{Platforms: spec.Platforms, Channels: spec.Channels}
	for _, p := range spec.Packages {
		out.Packages = append(out.Packages, artifact.Package{Name: p.Name, Operator: p.Operator, Constraint: p.Constraint})
	}
	return out
}

// projectCreate godoc
//
//	@Summary		Create a project
//	@Description	Writes the project directory and pixi.toml, records the project and starts its create job, which solves the lock file and records the first version with description (and installs it with install). Set exactly one of spec and manifest. description is required. path, when given, must be absolute. The project is listed at once, in state creating; when the create job fails it stays, in state lock_failed. With adopt, path is an existing pixi project: its pixi.toml and pixi.lock are checked and recorded in place as the first version before the answer, nothing is written to the directory, and the create job only reports the version (and installs it with install).
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.CreateProjectRequest	true	"The new project"
//	@Success		202		{object}	api.CreatedProject
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		409		{object}	api.ErrorResponse	"name_taken, path_taken, path_not_empty or protected_path; with adopt, lock_stale when there is no pixi.lock or it does not match pixi.toml, or working_copy_changed"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name, no_platform, invalid_manifest or invalid_tag; invalid_path when path is not absolute, is a file, or the directory or its pixi.toml cannot be created there, or with adopt is missing or has no pixi.toml; or invalid_request with details field description when the description is empty or blank"
//	@Failure		500		{object}	api.ErrorResponse	"lock_check_failed: with adopt, the check of pixi.lock failed for another reason than a stale lock"
//	@Router			/projects [post]
func (s *server) projectCreate(w http.ResponseWriter, r *http.Request) error {
	var req api.CreateProjectRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	// The SDK resolves a relative path against the working directory, and
	// a leading ~ against the home directory, of this process, which is
	// not where the client that sent the request means.
	if req.Path != "" && !filepath.IsAbs(req.Path) {
		return fmt.Errorf("%w: path %q must be absolute", local.ErrInvalidPath, req.Path)
	}
	var (
		p   *local.Project
		j   *jobs.Job
		err error
	)
	if req.Adopt {
		// The directory's own pixi.toml is the manifest.
		if req.Spec != nil || req.Manifest != "" {
			return fmt.Errorf("%w: adopt records the directory's pixi.toml: set neither spec nor manifest", local.ErrInvalidManifest)
		}
		p, j, err = s.opts.Service.AdoptProject(r.Context(), local.AdoptProjectRequest{
			Name: req.Name, Path: req.Path, Description: req.Description, Tags: req.Tags, Install: req.Install,
		})
	} else {
		p, j, err = s.opts.Service.CreateProject(r.Context(), apiToLocalCreateProjectRequest(req))
	}
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.CreatedProject{Project: apiconv.Project(p), Job: apiconv.Job(*j, p.Name)})
	return nil
}

// projectList godoc
//
//	@Summary		List projects
//	@Description	Returns every local project, ordered by name, with its links to projects on nebi servers. Sizes come from a cache that is refreshed in the background, so a project's first listing has no size. Each project carries its sync_state relative to the connected server and its tag_conflict, read from this machine's copy of the server's line: the list makes no server call.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.ProjectList
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Router			/projects [get]
func (s *server) projectList(w http.ResponseWriter, r *http.Request) error {
	projects, err := s.opts.Service.ListProjects(r.Context())
	if err != nil {
		return err
	}
	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		ids[i] = p.ID
	}
	states := s.syncStates(r, ids)
	out := api.ProjectList{Projects: make([]api.ProjectSummary, len(projects))}
	refs := make([]*api.ProjectSummary, len(projects))
	for i, p := range projects {
		out.Projects[i] = apiconv.ProjectSummary(p)
		if ps, ok := states[p.ID]; ok {
			ps.set(&out.Projects[i])
		}
		refs[i] = &out.Projects[i]
	}
	if err := s.withServerLinks(r, refs...); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
	return nil
}

// projectGet godoc
//
//	@Summary		Get a project
//	@Description	Returns one project with everything the list shows, its sync_state and server links included, and its version count. It never contacts a server.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.ProjectDetail
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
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
	out := apiconv.ProjectDetail(p)
	ps, err := s.syncState(r, id)
	if err != nil {
		return err
	}
	ps.set(&out.ProjectSummary)
	if err := s.withServerLinks(r, &out.ProjectSummary); err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, out)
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
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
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
	writeJSON(w, http.StatusOK, apiconv.Project(p))
	return nil
}

// projectDelete godoc
//
//	@Summary		Delete a project
//	@Description	Deletes the project's records and answers 204; its files stay on disk. With delete_files=true it also removes the whole project directory, including files nebi did not write, whether nebi created the directory or the project was created on an existing one, and answers 202 with the job that removes it. The API does not ask for confirmation. A directory that is a filesystem root, or that is or contains the home directory, the projects directory or the nebi data directory, is refused with 409 protected_path; the same request without delete_files deletes the records and leaves the files. A project with a pending or running job is refused with 409 project_busy, whose details carry project_id and the job_ids to cancel first.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id				path		string	true	"Project ID"	format(uuid)
//	@Param			delete_files	query		bool	false	"Also remove the project directory"
//	@Success		202				{object}	api.JobResponse
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"project_busy, with details project_id and job_ids; protected_path; or path_taken when the directory holds another project"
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
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: apiconv.Job(*j, "")})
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
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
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
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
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
