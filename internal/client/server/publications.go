package server

import (
	"fmt"
	"net/http"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// publicationRoutes registers the routes of publish, publications and
// unpublish (#721).
func (s *server) publicationRoutes(r *router) {
	r.handle(http.MethodGet, "/projects/{id}/versions/{ref}/publish-defaults", s.publishDefaults)
	r.handle(http.MethodPost, "/projects/{id}/versions/{ref}/publish", s.publish)
	r.handle(http.MethodGet, "/projects/{id}/publications", s.publicationList)
	r.handle(http.MethodPost, "/publications/{id}/unpublish", s.unpublish)
	r.handle(http.MethodDelete, "/publications/{id}", s.publicationForget)
}

// publicationID returns the publication ID in the path. An ID that is not
// a UUID names no publication.
func publicationID(r *http.Request) (uuid.UUID, error) {
	raw := r.PathValue("id")
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: publication %q", registry.ErrNotFound, raw)
	}
	return id, nil
}

// publishTargets returns the targets of a publish request as the SDK takes
// them. A registry ID that is not a UUID names no registry, and the error
// says which target has it, as the SDK's errors about one target do.
func publishTargets(in []api.PublishTarget) ([]registry.PublishTarget, error) {
	out := make([]registry.PublishTarget, len(in))
	for i, t := range in {
		id, err := uuid.Parse(t.RegistryID)
		if err != nil {
			return nil, &registry.TargetError{Index: i, Err: fmt.Errorf("%w: registry %q", registry.ErrNotFound, t.RegistryID)}
		}
		out[i] = registry.PublishTarget{RegistryID: id, Repository: t.Repository, Tag: t.Tag}
	}
	return out, nil
}

// publishDefaults godoc
//
//	@Summary		Get the publish defaults of a version
//	@Description	Returns the full ID of the version ref names, and one target per registry, ordered by registry name, to fill a publish form with. For a registry the version already has a publication in, the target is that publication's reference, so a retry publishes under the same one. Otherwise the repository is <namespace>/<project name>, or the project name for a registry with no namespace, and the tag is the version's short ID. ref is latest, a tag, a full version ID or a unique prefix of one. Writes nothing.
//	@Tags			publications
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Param			ref	path		string	true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200	{object}	api.PublishDefaults
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: the project or the version"
//	@Failure		409	{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{ref}/publish-defaults [get]
func (s *server) publishDefaults(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	// The ref is resolved here, not only inside PublishDefaults, because
	// the response names the version it resolved to: a client that names
	// a version by latest, a tag or a prefix, such as nebi unpublish, needs
	// its full ID to find the version's publications. Passing the full ID
	// on resolves to the same version.
	v, err := s.opts.Service.ResolveVersion(r.Context(), id, r.PathValue("ref"))
	if err != nil {
		return err
	}
	targets, err := s.opts.Registries.PublishDefaults(r.Context(), id, v.ID)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.PublishDefaults(v.ID, targets))
	return nil
}

// publish godoc
//
//	@Summary		Publish a version
//	@Description	Starts a publish job that sends the version's pixi.toml and pixi.lock, as recorded, to each target's registry under the target's repository and tag. Every check runs first, so a refused request writes nothing. A registry that refuses the push is not an HTTP error: its publication ends failed with an error_code, and the job fails, after the other targets were tried. Read the outcome from the job and from GET /projects/{id}/publications. An error about one target carries its index in details.target.
//	@Tags			publications
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string				true	"Project ID"	format(uuid)
//	@Param			ref		path		string				true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Param			body	body		api.PublishRequest	true	"The registries and references to publish to"
//	@Success		202		{object}	api.JobResponse
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, the version or a target's registry"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version; reference_taken when another version's publication holds a target's reference; already_published when the version is published to a target's registry under another reference; project_busy, with the project_id and job_ids in details, while a job for the project is pending or running"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_target when there is no target or a registry or reference is named twice; invalid_reference when a repository or tag breaks the OCI grammar; invalid_request when the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{ref}/publish [post]
func (s *server) publish(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	var req api.PublishRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	targets, err := publishTargets(req.Targets)
	if err != nil {
		return err
	}
	j, err := s.opts.Registries.Publish(r.Context(), registry.PublishRequest{ProjectID: id, VersionID: r.PathValue("ref"), Targets: targets})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: apiconv.Job(*j, "")})
	return nil
}

// publicationList godoc
//
//	@Summary		List a project's publications
//	@Description	Returns the publications of every version of the project, oldest first, so a version list needs one request to show which versions are published. Match them to versions by version_id. A publication whose registry was removed is kept, with registry_id null.
//	@Tags			publications
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.PublicationList
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Router			/projects/{id}/publications [get]
func (s *server) publicationList(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	pubs, err := s.opts.Registries.ListPublications(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.PublicationList(pubs))
	return nil
}

// unpublish godoc
//
//	@Summary		Unpublish a publication
//	@Description	Starts an unpublish job that deletes the published content from the registry by its digest, so every tag on it and every pull by its digest stop working, and then deletes the publication. The API does not ask for confirmation. A registry that refuses the delete is not an HTTP error: the job fails, and the publication stays published with an error_code. A registry that refuses it as unsupported is then marked unsupported, and later unpublishes there are refused with unpublish_unsupported without asking it; DELETE /publications/{id} forgets the publication instead.
//	@Tags			publications
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Publication ID"	format(uuid)
//	@Success		202	{object}	api.JobResponse
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"not_published when the publication is not published; registry_removed when its registry was removed; unpublish_unsupported when the registry is known not to delete; project_busy, with the project_id and job_ids in details"
//	@Router			/publications/{id}/unpublish [post]
func (s *server) unpublish(w http.ResponseWriter, r *http.Request) error {
	id, err := publicationID(r)
	if err != nil {
		return err
	}
	j, err := s.opts.Registries.Unpublish(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.JobResponse{Job: apiconv.Job(*j, "")})
	return nil
}

// publicationForget godoc
//
//	@Summary		Forget a publication
//	@Description	Deletes the publication on this machine and does not contact the registry: what was published stays there. It is the way out when the registry was removed or cannot unpublish.
//	@Tags			publications
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path	string	true	"Publication ID"	format(uuid)
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Failure		409	{object}	api.ErrorResponse	"project_busy, with the project_id and job_ids in details"
//	@Router			/publications/{id} [delete]
func (s *server) publicationForget(w http.ResponseWriter, r *http.Request) error {
	id, err := publicationID(r)
	if err != nil {
		return err
	}
	if err := s.opts.Registries.ForgetPublication(r.Context(), id); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
