package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/apiconv"
)

// versionGet godoc
//
//	@Summary		Get a version of a project
//	@Description	Returns one version of the project, without its pixi.toml and pixi.lock: its full ID, base, content hash, origin, author, description, tags and whether it is installed. version is latest, a tag, a full version ID or a unique prefix of one, in that order, so a tag that looks like a prefix names its own version. A client that names a version by a tag, latest or a prefix reads its full ID here.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path		string	true	"Project ID"	format(uuid)
//	@Param			version	path		string	true	"Version: latest, a tag, a full version ID or a unique prefix of at least 4 characters"
//	@Success		200		{object}	api.Version
//	@Failure		401		{object}	api.ErrorResponse
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host"
//	@Failure		404		{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches version"
//	@Failure		409		{object}	api.ErrorResponse	"ambiguous_version: the prefix matches several versions"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_request: the prefix is shorter than 4 characters"
//	@Router			/projects/{id}/versions/{version} [get]
func (s *server) versionGet(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	v, err := s.opts.Service.GetVersion(r.Context(), id, r.PathValue("version"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.Version(v))
	return nil
}
