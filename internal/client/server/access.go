package server

import (
	"net/http"
	"strconv"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The handlers of access to a project on the connected server
// (https://github.com/nebari-dev/nebi/issues/742, "Sharing from the
// client"). Each asks the server and stores nothing. The routes under
// /projects/{id} name a local project, whose link to the connected server
// names the server project; those under /server/projects/{id} name the
// server project by its ID, for one that is not imported. Both go through
// the same functions (listAccess, setAccess, removeAccess), which take the
// target.

// localAccessTarget is the server project of the local project the path
// names.
func localAccessTarget(r *http.Request) (sdkserver.AccessTarget, error) {
	id, err := projectID(r)
	if err != nil {
		return sdkserver.AccessTarget{}, err
	}
	return sdkserver.AccessTarget{ProjectID: id}, nil
}

// serverAccessTarget is the server project the path names by its ID.
func serverAccessTarget(r *http.Request) (sdkserver.AccessTarget, error) {
	return sdkserver.AccessTarget{ServerProjectID: r.PathValue("id")}, nil
}

// accessList godoc
//
//	@Summary		List who has access to a project on the server
//	@Description	Asks the connected server who has access to the server project the local project is linked to: each share, users first and then groups, with its role, who gave it and when; the signed-in user's role, which is owner for a server admin; and can_manage, true when the user can give, change and remove access (an owner or a server admin). It needs Can view on the project. Nothing is stored: each call asks the server.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Local project ID"	format(uuid)
//	@Success		200	{object}	api.ServerAccess
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: no local project has that ID (no details), or the server has no such project (details server_project_id)"
//	@Failure		409	{object}	api.ErrorResponse	"not_linked (no link to the connected server), forbidden (the server refused: the user cannot view the project), not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/projects/{id}/access [get]
func (s *server) accessList(w http.ResponseWriter, r *http.Request) error {
	return s.listAccess(w, r, localAccessTarget)
}

// serverProjectAccessList godoc
//
//	@Summary		List who has access to a server project
//	@Description	As GET /projects/{id}/access, for the server project with that ID on the connected server, imported here or not.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"The project's ID on the server"	format(uuid)
//	@Success		200	{object}	api.ServerAccess
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: the server has no such project, or id is not a UUID (details server_project_id)"
//	@Failure		409	{object}	api.ErrorResponse	"forbidden (the server refused: the user cannot view the project), not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/projects/{id}/access [get]
func (s *server) serverProjectAccessList(w http.ResponseWriter, r *http.Request) error {
	return s.listAccess(w, r, serverAccessTarget)
}

// accessSet godoc
//
//	@Summary		Give a user or a group a role on a project on the server
//	@Description	Asks the connected server to give the user or the group subject_id a role on the server project the local project is linked to, or to change the role it has: owner (Owner), edit (Can edit) or view (Can view). It needs Owner on the project, or a server admin. Giving the role the subject has changes nothing, and changed is false. The answer holds the share, what changed, and access: who has access to the project after the write, the body of GET /projects/{id}/access, so no second request is needed. Lowering the project's last owner, a user or a group, is refused with last_owner. Find the subject's ID with GET /server/users or GET /server/groups. Nothing is stored here.
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path		string						true	"Local project ID"				format(uuid)
//	@Param			kind		path		string						true	"Whose share"					Enums(user, group)
//	@Param			subject_id	path		string						true	"The user's or the group's ID"	format(uuid)
//	@Param			body		body		api.SetServerAccessRequest	true	"The role"
//	@Success		200			{object}	api.ServerAccessWrite
//	@Failure		400			{object}	api.ErrorResponse	"invalid_body, with details field role for a role that is not owner, edit or view"
//	@Failure		401			{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404			{object}	api.ErrorResponse	"not_found: no local project has that ID (no details), the server has no such project (details server_project_id), or no such user or group (details subject_kind and subject_id)"
//	@Failure		409			{object}	api.ErrorResponse	"last_owner, forbidden (the server refused: the user is not an owner or an admin), not_linked, not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		413			{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_parameter: kind is not user or group, or subject_id is not a UUID (details parameter and value)"
//	@Failure		500			{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502			{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/projects/{id}/access/{kind}/{subject_id} [put]
func (s *server) accessSet(w http.ResponseWriter, r *http.Request) error {
	return s.setAccess(w, r, localAccessTarget)
}

// serverProjectAccessSet godoc
//
//	@Summary		Give a user or a group a role on a server project
//	@Description	As PUT /projects/{id}/access/{kind}/{subject_id}, for the server project with that ID on the connected server, imported here or not.
//	@Tags			server
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path		string						true	"The project's ID on the server"	format(uuid)
//	@Param			kind		path		string						true	"Whose share"						Enums(user, group)
//	@Param			subject_id	path		string						true	"The user's or the group's ID"		format(uuid)
//	@Param			body		body		api.SetServerAccessRequest	true	"The role"
//	@Success		200			{object}	api.ServerAccessWrite
//	@Failure		400			{object}	api.ErrorResponse	"invalid_body, with details field role for a role that is not owner, edit or view"
//	@Failure		401			{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404			{object}	api.ErrorResponse	"not_found: the server has no such project (details server_project_id), or no such user or group (details subject_kind and subject_id)"
//	@Failure		409			{object}	api.ErrorResponse	"last_owner, forbidden (the server refused: the user is not an owner or an admin), not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		413			{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_parameter: kind is not user or group, or subject_id is not a UUID (details parameter and value)"
//	@Failure		500			{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502			{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/projects/{id}/access/{kind}/{subject_id} [put]
func (s *server) serverProjectAccessSet(w http.ResponseWriter, r *http.Request) error {
	return s.setAccess(w, r, serverAccessTarget)
}

// accessRemove godoc
//
//	@Summary		Remove a user's or a group's access to a project on the server
//	@Description	Asks the connected server to remove the share of the user or the group subject_id from the server project the local project is linked to. It needs Owner on the project, or a server admin, except for the signed-in user's own share, which anyone can remove. A subject with no share is no error: changed is false. The answer holds previous_role, the role removed, and access: who has access to the project after the write, or null when the signed-in user removed the share that let them view the project (a 200, not a 403: the removal succeeded, and the list is theirs no more). Removing the project's last owner is refused with last_owner. The API does not ask for confirmation. Nothing is stored here: the local project keeps its link, and the next sync says when the user can no longer view the project.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path	string	true	"Local project ID"				format(uuid)
//	@Param			kind		path	string	true	"Whose share"					Enums(user, group)
//	@Param			subject_id	path	string	true	"The user's or the group's ID"	format(uuid)
//	@Success		200	{object}	api.ServerAccessWrite
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: no local project has that ID (no details), or the server has no such project (details server_project_id)"
//	@Failure		409	{object}	api.ErrorResponse	"last_owner, forbidden (the server refused: the user is not an owner or an admin), not_linked, not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_parameter: kind is not user or group, or subject_id is not a UUID (details parameter and value)"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/projects/{id}/access/{kind}/{subject_id} [delete]
func (s *server) accessRemove(w http.ResponseWriter, r *http.Request) error {
	return s.removeAccess(w, r, localAccessTarget)
}

// serverProjectAccessRemove godoc
//
//	@Summary		Remove a user's or a group's access to a server project
//	@Description	As DELETE /projects/{id}/access/{kind}/{subject_id}, for the server project with that ID on the connected server, imported here or not.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			id			path	string	true	"The project's ID on the server"	format(uuid)
//	@Param			kind		path	string	true	"Whose share"						Enums(user, group)
//	@Param			subject_id	path	string	true	"The user's or the group's ID"		format(uuid)
//	@Success		200	{object}	api.ServerAccessWrite
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: the server has no such project, or id is not a UUID (details server_project_id)"
//	@Failure		409	{object}	api.ErrorResponse	"last_owner, forbidden (the server refused: the user is not an owner or an admin), not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		422	{object}	api.ErrorResponse	"invalid_parameter: kind is not user or group, or subject_id is not a UUID (details parameter and value)"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/projects/{id}/access/{kind}/{subject_id} [delete]
func (s *server) serverProjectAccessRemove(w http.ResponseWriter, r *http.Request) error {
	return s.removeAccess(w, r, serverAccessTarget)
}

// serverUserSearch godoc
//
//	@Summary		Search the server's users
//	@Description	Asks the connected server for a page of the users whose username contains search, ignoring case, ordered by username, to give one access. Only users who have signed in to the server once are there. Any signed-in user may search. A user has an ID and a username, never an email. next_cursor is the cursor of the next page, empty on the last.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			search	query		string	false	"Text the username contains, ignoring case"
//	@Param			limit	query		int		false	"The most users of the page, 1 to 500; the server's default is 100"
//	@Param			cursor	query		string	false	"next_cursor of the page before"
//	@Success		200		{object}	api.ServerUserList
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_parameter: limit is not 1 to 500, or the server refused search or cursor (details parameter)"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/users [get]
func (s *server) serverUserSearch(w http.ResponseWriter, r *http.Request) error {
	req, err := searchRequest(r)
	if err != nil {
		return err
	}
	page, err := s.opts.Server.SearchUsers(r.Context(), req)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerUserList(page))
	return nil
}

// serverGroupSearch godoc
//
//	@Summary		Search the server's groups
//	@Description	Asks the connected server for a page of the groups whose name contains search, ignoring the case of the ASCII letters A to Z only, ordered by name, to give one access. Only groups that a sign-in to the server has listed are there. Any signed-in user may search. next_cursor is the cursor of the next page, empty on the last.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			search	query		string	false	"Text the group name contains, ignoring the case of ASCII letters"
//	@Param			limit	query		int		false	"The most groups of the page, 1 to 500; the server's default is 100"
//	@Param			cursor	query		string	false	"next_cursor of the page before"
//	@Success		200		{object}	api.ServerGroupList
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_parameter: limit is not 1 to 500, or the server refused search or cursor (details parameter)"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502		{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/groups [get]
func (s *server) serverGroupSearch(w http.ResponseWriter, r *http.Request) error {
	req, err := searchRequest(r)
	if err != nil {
		return err
	}
	page, err := s.opts.Server.SearchGroups(r.Context(), req)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerGroupList(page))
	return nil
}

// accessTargetOf returns the server project the request names.
type accessTargetOf func(r *http.Request) (sdkserver.AccessTarget, error)

func (s *server) listAccess(w http.ResponseWriter, r *http.Request, targetOf accessTargetOf) error {
	t, err := targetOf(r)
	if err != nil {
		return err
	}
	a, err := s.opts.Server.ListAccess(r.Context(), t)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerAccess(a))
	return nil
}

func (s *server) setAccess(w http.ResponseWriter, r *http.Request, targetOf accessTargetOf) error {
	t, err := targetOf(r)
	if err != nil {
		return err
	}
	var req api.SetServerAccessRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	if !sdkserver.Role(req.Role).Valid() {
		return &Error{Status: http.StatusBadRequest, Code: api.CodeInvalidBody,
			Message: "role must be owner, edit or view", Details: map[string]any{"field": "role"}}
	}
	out, err := s.opts.Server.SetAccess(r.Context(), t, sdkserver.SubjectKind(r.PathValue("kind")), r.PathValue("subject_id"), sdkserver.Role(req.Role))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerAccessWrite(out, true))
	return nil
}

func (s *server) removeAccess(w http.ResponseWriter, r *http.Request, targetOf accessTargetOf) error {
	t, err := targetOf(r)
	if err != nil {
		return err
	}
	out, err := s.opts.Server.RemoveAccess(r.Context(), t, sdkserver.SubjectKind(r.PathValue("kind")), r.PathValue("subject_id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerAccessWrite(out, false))
	return nil
}

// searchRequest reads the query of a user or a group search. A limit that
// is not a whole number is refused here; the SDK checks its range.
func searchRequest(r *http.Request) (sdkserver.SearchRequest, error) {
	q := r.URL.Query()
	req := sdkserver.SearchRequest{Search: q.Get("search"), Cursor: q.Get("cursor")}
	if raw := q.Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return req, invalidParameter("limit", raw, "the most entries of a page, 1 to 500")
		}
		req.Limit = n
	}
	return req, nil
}
