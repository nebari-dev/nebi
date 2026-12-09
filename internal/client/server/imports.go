package server

import (
	"errors"
	"fmt"
	"net/http"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// importRoutes registers the routes of inspect, import and browse (#722).
func (s *server) importRoutes(r *router) {
	r.handle(http.MethodGet, "/registry-bundles/inspect", s.bundleInspect)
	r.handle(http.MethodPost, "/projects/import-from-registry", s.projectImportFromRegistry)
	r.handle(http.MethodGet, "/registries/{id}/repositories", s.registryRepositories)
	r.handle(http.MethodGet, "/registries/{id}/tags", s.registryTags)
}

// ambiguousDetails returns the registries an *registry.AmbiguousRegistryError
// names, so a client can ask the user to pick one and send its ID.
func ambiguousDetails(err error) map[string]any {
	var amb *registry.AmbiguousRegistryError
	if !errors.As(err, &amb) {
		return nil
	}
	return map[string]any{"candidates": apiconv.RegistryCandidates(amb.Candidates)}
}

// optionalRegistryID parses the registry ID a request may carry, in its
// query or its body. Empty means none. As in a path, an ID that is not a
// UUID names no registry.
func optionalRegistryID(raw string) (*uuid.UUID, error) {
	if raw == "" {
		return nil, nil
	}
	id, err := uuid.Parse(raw)
	if err != nil {
		return nil, fmt.Errorf("%w: registry %q", registry.ErrNotFound, raw)
	}
	return &id, nil
}

// bundleInspect godoc
//
//	@Summary		Inspect a bundle in a registry
//	@Description	Reads the manifest and pixi.toml of a reference and returns the bundle's name, description, platforms and the digest the reference resolved to. It creates nothing and is safe to repeat. A client calls it before an import to show what the bundle is and to offer its name as the project name. Without registry_id, the saved registry that matches the reference's host reads it (of several on one host, the one whose namespace is the longest prefix of the repository), or it is read anonymously when none matches. With registry_id, that registry's credentials are used, and the reference may leave out the host: it is then read in that registry, under its namespace. A registry that refuses the credentials is a 409, not a 401, which would mean the session token is bad.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Param			reference	query		string	true	"host/repository:tag or host/repository@sha256:<digest>; the host may be left out with registry_id"
//	@Param			registry_id	query		string	false	"The saved registry whose credentials read the bundle"	format(uuid)
//	@Success		200			{object}	api.BundleInfo
//	@Failure		401			{object}	api.ErrorResponse	"unauthorized: the session token, never the registry's credentials"
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404			{object}	api.ErrorResponse	"not_found when registry_id names no registry; reference_not_found when the repository, tag or digest is not in the registry"
//	@Failure		409			{object}	api.ErrorResponse	"ambiguous_registry, whose details carry candidates, a list of {id, name}; registry_auth_failed; registry_denied, which some registries also answer for a repository that does not exist; secret_key_invalid"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_reference: the reference does not parse, has no tag or digest, has no host and no registry_id, or names a host other than the registry's; not_nebi_bundle; bundle_too_large"
//	@Failure		500			{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502			{object}	api.ErrorResponse	"registry_unreachable or bundle_corrupt"
//	@Router			/registry-bundles/inspect [get]
func (s *server) bundleInspect(w http.ResponseWriter, r *http.Request) error {
	q := r.URL.Query()
	regID, err := optionalRegistryID(q.Get("registry_id"))
	if err != nil {
		return err
	}
	info, err := s.opts.Registries.InspectBundle(r.Context(), q.Get("reference"), regID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.BundleInfo(info))
	return nil
}

// projectImportFromRegistry godoc
//
//	@Summary		Import a project from a registry
//	@Description	Creates a project whose first version is the pixi.toml and pixi.lock of a bundle in a registry, byte for byte, with origin registry. name is required: the API never takes it from the bundle, and the name in the imported pixi.toml is not rewritten. registry_id and the reference are resolved as by GET /registry-bundles/inspect, and the name and path are checked with the rules of POST /projects, before anything is created and with no request to the registry. The project is then listed at once, in state creating, and the registry_import job fetches the files, checks that the lock matches the manifest without solving, records the version and installs it with install. A failure inside the job, such as a stale lock or a failed fetch, fails the job rather than this request; a failed or cancelled import removes the project and the directory it created. An install that fails afterwards keeps the project, in state install_failed. Call inspect first to report reference, credential and bundle errors before a project exists.
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.ImportProjectRequest	true	"The bundle and the new project"
//	@Success		202		{object}	api.CreatedProject
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token, never the registry's credentials"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404		{object}	api.ErrorResponse	"not_found when registry_id names no registry"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_registry, whose details carry candidates, a list of {id, name}; name_taken, path_taken, path_not_empty (the directory holds a pixi.toml or a pixi.lock) or protected_path; secret_key_invalid"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_reference; invalid_name, also for a missing name; or invalid_path when path is not absolute, is a file, or the directory cannot be created there"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/projects/import-from-registry [post]
func (s *server) projectImportFromRegistry(w http.ResponseWriter, r *http.Request) error {
	var req api.ImportProjectRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	var rawID string
	if req.RegistryID != nil {
		rawID = *req.RegistryID
	}
	regID, err := optionalRegistryID(rawID)
	if err != nil {
		return err
	}
	// As in projectCreate: a relative path would be resolved against this
	// process's working directory, not the client's.
	if req.Path != "" && !filepath.IsAbs(req.Path) {
		return fmt.Errorf("%w: path %q must be absolute", local.ErrInvalidPath, req.Path)
	}
	p, j, err := s.opts.Registries.ImportProject(r.Context(), registry.ImportProjectRequest{
		Reference: req.Reference, RegistryID: regID, Name: req.Name, Path: req.Path, Install: req.Install,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.CreatedProject{Project: apiconv.Project(p), Job: apiconv.Job(*j, p.Name)})
	return nil
}

// registryRepositories godoc
//
//	@Summary		List a registry's repositories
//	@Description	Lists the repositories under the registry's namespace, at most 1,000, with truncated set when the registry holds more; those can still be imported by their reference. The listing is not filtered down to nebi bundles: inspect reports one that is not. A registry that does not list its repositories, as ghcr.io and Docker Hub do not, is a 409 browse_unsupported; its repositories' tags can still be listed one repository at a time.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Registry ID"	format(uuid)
//	@Success		200	{object}	api.RepositoryList
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the registry's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"browse_unsupported, registry_auth_failed, registry_denied or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"registry_unreachable"
//	@Router			/registries/{id}/repositories [get]
func (s *server) registryRepositories(w http.ResponseWriter, r *http.Request) error {
	id, err := registryID(r)
	if err != nil {
		return err
	}
	list, err := s.opts.Registries.ListRepositories(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.RepositoryList(list))
	return nil
}

// registryTags godoc
//
//	@Summary		List a repository's tags
//	@Description	Lists the tags of a repository in the registry, with the digest each names, at most 1,000, ordered by name, with truncated set when the repository has more. The repository is a query parameter, not part of the path, because its name holds slashes; it is the whole path, namespace included, as the repositories route lists it.
//	@Tags			registries
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path		string	true	"Registry ID"	format(uuid)
//	@Param			repository	query		string	true	"The repository, such as nebari-dev/my-env"
//	@Success		200			{object}	api.TagList
//	@Failure		401			{object}	api.ErrorResponse	"unauthorized: the session token, never the registry's credentials"
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404			{object}	api.ErrorResponse	"not_found when the registry does not exist; reference_not_found when the repository is not in it"
//	@Failure		409			{object}	api.ErrorResponse	"browse_unsupported when the registry's tag listing cannot be paged, registry_auth_failed, registry_denied or secret_key_invalid"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_reference: the repository is missing or not a valid repository name"
//	@Failure		500			{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502			{object}	api.ErrorResponse	"registry_unreachable"
//	@Router			/registries/{id}/tags [get]
func (s *server) registryTags(w http.ResponseWriter, r *http.Request) error {
	id, err := registryID(r)
	if err != nil {
		return err
	}
	list, err := s.opts.Registries.ListTags(r.Context(), id, r.URL.Query().Get("repository"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.TagList(list))
	return nil
}
