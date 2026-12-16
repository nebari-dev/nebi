package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/apiconv"
)

// The handler of the comparison of two versions of a project
// (https://github.com/nebari-dev/nebi/issues/741). It reads both versions'
// files with the server SDK's GetVersionFiles, as the handlers of a
// version's specification and packages do, and compares them with
// artifact.Compare. It is not a job: nothing is solved, fetched or sent to
// the server.

// versionCompare godoc
//
//	@Summary		Compare two versions of a project
//	@Description	Returns what the version to has that the version base does not, in two parts. requested compares what the two pixi.toml files request, as GET /projects/{id}/versions/{version}/spec reads them: the requested packages of the default feature added, removed and changed, each with its kind and the requirement on each side, the channels and platforms added and removed, the counts, and other_changes, true when the files also differ in what is not compared (other features, environments, per-platform dependencies, tasks and so on). resolved compares what the two pixi.lock files pin, per environment and platform: the packages added, removed and changed (version, or build only), the counts of added, removed, changed and unchanged, and the change in download size, with unknown_sizes counting the packages a lock records no size for, which the change leaves out, and download_size_change_is_lower_bound when every package left out was added, so the real change can only be larger.
//	@Description
//	@Description	base and to each name a version as for GET /projects/{id}/versions/{version}/spec: latest, a tag, a full version ID or a unique prefix of one, and on a project linked to the connected server also a version on the server only, whose files are read from this machine's copy of the server's line. The body names the full ID of each. The two can be any versions of the project, in either order, or the same version, which reports no change. Nothing contacts the server.
//	@Description
//	@Description	A pixi.lock that is missing, cannot be read or is in a format nebi does not read is not a refusal: resolved.problems names the side and why, resolved.platforms is then empty, and the requested part is still compared. With platform, resolved.platforms keeps that platform's entries only; a platform that one side's lock does not hold is not a refusal: its entry has status added or removed and no packages, and a platform neither holds leaves no entry.
//	@Tags			versions
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path		string	true	"Project ID"	format(uuid)
//	@Param			base		query		string	true	"The version compared from: latest, a tag, a server tag, a full version ID or a unique prefix of at least 4 characters"
//	@Param			to			query		string	true	"The version compared to, named as base"
//	@Param			platform	query		string	false	"Only this platform in resolved, such as linux-64"
//	@Success		200			{object}	api.VersionComparison
//	@Failure		401			{object}	api.ErrorResponse
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404			{object}	api.ErrorResponse	"not_found: the project, or no version or tag matches base or to"
//	@Failure		409			{object}	api.ErrorResponse	"ambiguous_version: a prefix matches several versions; files_not_fetched: a version is on the server only and no refresh has fetched its files yet"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_parameter: base or to is missing; invalid_request: a prefix is shorter than 4 characters; invalid_manifest: a version's pixi.toml cannot be read"
//	@Router			/projects/{id}/compare [get]
func (s *server) versionCompare(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	q := r.URL.Query()
	base, to := q.Get("base"), q.Get("to")
	for _, p := range []struct{ name, value string }{{"base", base}, {"to", to}} {
		if p.value == "" {
			return invalidParameter(p.name, p.value, "name a version: latest, a tag, a full version ID or a prefix of one")
		}
	}
	baseFiles, err := s.opts.Server.GetVersionFiles(r.Context(), id, base)
	if err != nil {
		return err
	}
	toFiles, err := s.opts.Server.GetVersionFiles(r.Context(), id, to)
	if err != nil {
		return err
	}
	c, err := apiconv.VersionComparison(baseFiles, toFiles, q.Get("platform"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, c)
	return nil
}
