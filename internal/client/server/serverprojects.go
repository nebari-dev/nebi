package server

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The handlers of the server project list, the import from a server and a
// project's server links (https://github.com/nebari-dev/nebi/issues/734,
// "Client API and CLI"). The list and the links are read from this
// machine's database: only the refresh, a server project's read and the
// import job contact the server.

// serverProjectList godoc
//
//	@Summary		List the server's projects
//	@Description	Returns this machine's copy of the list of projects the signed-in user can view on the connected server, each with the user's role, its owners, its latest version and the local projects linked to it, one page at a time. It never contacts the server, also when the copy is old, the server is down or the credentials have expired: synced_at says how old the copy is, and is null, with no projects, until the first refresh. search keeps the projects whose name contains it, ignoring case and the spaces around it.
//	@Description
//	@Description	sort is name_asc (the default) or name_desc, by name ignoring case, or pushed_newest or pushed_oldest, by when the latest version was pushed (a project with none last either way); ties are ordered by ID. The server's own list takes no search or sort, so the copy is searched, sorted and paged here.
//	@Description
//	@Description	Paging, as GET /jobs pages: the first page is read without cursor. next_cursor asks for the page after it, and is empty on the last page; send it as cursor with the same search and sort. A cursor is the position, in the sort's order, of the last project of its page, and the next page starts right after it, whatever happened in between: a refresh that changes the copy between two pages lists no project twice and skips none, other than one whose name or push time changed. An unknown sort, a limit outside 1 to 500, a cursor this list did not issue or that was issued for another sort, or a search, sort, limit or cursor given more than once, is 422 invalid_parameter.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			search	query		string	false	"Text the project name contains, ignoring case"
//	@Param			sort	query		string	false	"The order of the list"	Enums(name_asc, name_desc, pushed_newest, pushed_oldest)	default(name_asc)
//	@Param			limit	query		int		false	"The most projects on the page"	minimum(1)	maximum(500)	default(100)
//	@Param			cursor	query		string	false	"Where the page starts: the next_cursor of the page before. Not given for the first page"
//	@Success		200		{object}	api.ServerProjectList
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_parameter: sort, limit or cursor (details parameter and value)"
//	@Router			/server/projects [get]
func (s *server) serverProjectList(w http.ResponseWriter, r *http.Request) error {
	opts, err := serverProjectPage(r)
	if err != nil {
		return err
	}
	list, err := s.opts.Server.ListServerProjects(r.Context(), opts)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, serverProjectListBody(list, opts.Sort))
	return nil
}

// serverProjectListBody is a page of the list, with the cursor of the
// next.
func serverProjectListBody(list *sdkserver.ServerProjectList, sort sdkserver.ServerProjectSort) api.ServerProjectList {
	out := apiconv.ServerProjectList(list)
	if list.Next != nil {
		out.NextCursor = encodeServerProjectCursor(sort, *list.Next)
	}
	return out
}

// serverProjectPage decodes the query of GET /server/projects. Each
// parameter takes one value.
func serverProjectPage(r *http.Request) (sdkserver.ListServerProjectsOptions, error) {
	q := r.URL.Query()
	opts := sdkserver.ListServerProjectsOptions{Sort: sdkserver.SortNameAsc, Limit: api.ServerProjectListDefaultLimit}
	for _, name := range []string{"search", "sort", "limit", "cursor"} {
		if v := q[name]; len(v) > 1 {
			return opts, invalidParameter(name, strings.Join(v, ","), "given more than once")
		}
	}
	opts.Search = q.Get("search")
	if v := q.Get("sort"); v != "" {
		if !sdkserver.ServerProjectSort(v).Valid() {
			return opts, invalidParameter("sort", v, "use name_asc, name_desc, pushed_newest or pushed_oldest")
		}
		opts.Sort = sdkserver.ServerProjectSort(v)
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > api.ServerProjectListMaxLimit {
			return opts, invalidParameter("limit", v, "the limit is 1 to "+strconv.Itoa(api.ServerProjectListMaxLimit))
		}
		opts.Limit = n
	}
	if v := q.Get("cursor"); v != "" {
		after, err := decodeServerProjectCursor(v, opts.Sort)
		if err != nil {
			return opts, err
		}
		opts.After = &after
	}
	return opts, nil
}

// A cursor of GET /server/projects is opaque to clients, as one of GET
// /jobs is. It holds the sort it was issued for and the position of the
// last project of its page. It is not signed: a client that crafts one
// can only choose where a list it may read anyway starts.
type serverProjectCursor struct {
	Sort     sdkserver.ServerProjectSort     `json:"s"`
	Position sdkserver.ServerProjectPosition `json:"p"`
}

func encodeServerProjectCursor(sort sdkserver.ServerProjectSort, p sdkserver.ServerProjectPosition) string {
	raw, _ := json.Marshal(serverProjectCursor{Sort: sort, Position: p})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeServerProjectCursor returns the position in cursor, which must
// have been issued for sort.
func decodeServerProjectCursor(cursor string, sort sdkserver.ServerProjectSort) (sdkserver.ServerProjectPosition, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c serverProjectCursor
	if err != nil || json.Unmarshal(raw, &c) != nil || !c.Sort.Valid() || c.Position.ID == "" {
		return sdkserver.ServerProjectPosition{}, invalidParameter("cursor", cursor, "not a cursor this list issued")
	}
	if c.Sort != sort {
		return sdkserver.ServerProjectPosition{}, invalidParameter("cursor", cursor, "issued for sort="+string(c.Sort)+": send the sort the cursor was issued for")
	}
	return c.Position, nil
}

// serverProjectRefresh godoc
//
//	@Summary		Refresh the server's project list
//	@Description	Verifies the connection, reads the whole list of projects the signed-in user can view from the server, every page of it, replaces this machine's copy with it and returns the first page of the copy, as GET /server/projects returns it with no parameters (next_cursor reads on with GET /server/projects). If any page fails, the copy and synced_at stay as they were. It also brings the links of this machine's projects on that server up to date: each link gets the server project's name, and a linked project whose server line changed, or that is no longer in the list, is refreshed, which marks it gone or denied when the server says so; those refreshes do not fail the request. It is a direct call, not a job.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.ServerProjectList
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		409	{object}	api.ErrorResponse	"not_connected, server_auth_expired or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, or unsupported_server, also for an error answer of the server"
//	@Router			/server/projects/refresh [post]
func (s *server) serverProjectRefresh(w http.ResponseWriter, r *http.Request) error {
	list, err := s.opts.Server.RefreshServerProjects(r.Context(), sdkserver.ListServerProjectsOptions{Sort: sdkserver.SortNameAsc, Limit: api.ServerProjectListDefaultLimit})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, serverProjectListBody(list, sdkserver.SortNameAsc))
	return nil
}

// serverProjectGet godoc
//
//	@Summary		Get a project from the server
//	@Description	Reads one project from the connected server, updates its row in this machine's copy of the list, and returns it with the local projects linked to it. It is for a client that has an ID and wants to check it before an import. When the server answers that the project does not exist, or that the user cannot view it, its row is removed from the copy.
//	@Tags			server
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"The project's ID on the server"	format(uuid)
//	@Success		200	{object}	api.ServerProject
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"server_project_not_found: no project on the server has that ID"
//	@Failure		409	{object}	api.ErrorResponse	"not_connected, server_denied (the signed-in user cannot view the project), server_auth_expired or secret_key_invalid"
//	@Failure		500	{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Failure		502	{object}	api.ErrorResponse	"server_unreachable, unsupported_server, or server_error for an error answer the client does not know"
//	@Router			/server/projects/{id} [get]
func (s *server) serverProjectGet(w http.ResponseWriter, r *http.Request) error {
	p, err := s.opts.Server.GetServerProject(r.Context(), r.PathValue("id"))
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerProject(*p))
	return nil
}

// projectImportFromServer godoc
//
//	@Summary		Import a project from the server
//	@Description	Creates a local project from a project on the connected server, linked to it: every version of the server's line is recorded with the IDs, bases, authors and creation times the server holds, with the server's tags and publication records, and the files of the latest version, or of version, are written to the project directory and their lock checked. name is required and need not be the server project's; the name and path are checked with the rules of POST /projects, before anything is created and with no request to the server. The project is then listed at once, in state creating, and the server_import job does the rest, and installs with install. A failure inside the job, such as a project that is gone or no longer shared, a version that names nothing in the line, or a stale lock, fails the job rather than this request; a failed or cancelled import leaves nothing behind. An install that fails afterwards keeps the project, linked, in state install_failed. The same server project can be imported any number of times, each under another name. Nothing is sent to the server. Call GET /server/projects/{id} first to report a project that is gone or not shared before a project exists.
//	@Tags			projects
//	@Accept			json
//	@Produce		json
//	@Security		SessionToken
//	@Param			body	body		api.ImportServerProjectRequest	true	"The server project and the new project"
//	@Success		202		{object}	api.CreatedProject
//	@Failure		400		{object}	api.ErrorResponse	"invalid_body"
//	@Failure		401		{object}	api.ErrorResponse	"unauthorized: the session token, never the server's credentials"
//	@Failure		403		{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404		{object}	api.ErrorResponse	"server_project_not_found: server_project_id is not a server project ID"
//	@Failure		409		{object}	api.ErrorResponse	"not_connected; name_taken, path_taken, path_not_empty (the directory holds a pixi.toml or a pixi.lock) or protected_path; secret_key_invalid"
//	@Failure		413		{object}	api.ErrorResponse	"body_too_large"
//	@Failure		422		{object}	api.ErrorResponse	"invalid_name, also for a missing name; or invalid_path when path is not absolute, is a file, or the directory cannot be created there"
//	@Failure		500		{object}	api.ErrorResponse	"secret_store_unavailable"
//	@Router			/projects/import-from-server [post]
func (s *server) projectImportFromServer(w http.ResponseWriter, r *http.Request) error {
	var req api.ImportServerProjectRequest
	if err := decodeBody(w, r, &req); err != nil {
		return err
	}
	// As in projectCreate: a relative path would be resolved against this
	// process's working directory, not the client's.
	if req.Path != "" && !filepath.IsAbs(req.Path) {
		return fmt.Errorf("%w: path %q must be absolute", local.ErrInvalidPath, req.Path)
	}
	p, j, err := s.opts.Server.ImportServerProject(r.Context(), sdkserver.ImportServerProjectRequest{
		ServerProjectID: req.ServerProjectID, Name: req.Name, Path: req.Path, Version: req.Version, Install: req.Install,
	})
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusAccepted, api.CreatedProject{Project: apiconv.Project(p), Job: apiconv.Job(*j, p.Name)})
	return nil
}

// serverLinkList godoc
//
//	@Summary		List a project's server links
//	@Description	Returns each link of the local project to a project on a nebi server: the server URL, the server project's ID and name (also after a disconnect and after the project is gone), whether it is gone or no longer shared and since when, when its line was last read and how many versions the copy holds; for the link to the connected server, active, also its owners and the user's role as the copy of the server project list has them, and the sync state. It reads this machine only and works with no connection. It returns server links only: what the project has in a registry is GET /projects/{id}/publications.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Project ID"	format(uuid)
//	@Success		200	{object}	api.ServerLinkList
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found"
//	@Router			/projects/{id}/server-links [get]
func (s *server) serverLinkList(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	links, err := s.opts.Server.ListLinks(r.Context(), id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, apiconv.ServerLinkList(links))
	return nil
}

// serverLinkRemove godoc
//
//	@Summary		Remove a project's server link
//	@Description	Removes the link and this machine's copy of the server's line, with its tags and publication records. No version, tag or file changes, here or on the server, and the server is not contacted; it works on a link that is not active, gone or denied. The project then reads as not linked to that server, and a later push creates a new server project. It is refused while a job of the project is pending or running. The API does not ask for confirmation.
//	@Tags			projects
//	@Produce		json
//	@Security		SessionToken
//	@Param			id		path	string	true	"Project ID"	format(uuid)
//	@Param			link_id	path	string	true	"Link ID"		format(uuid)
//	@Success		204
//	@Failure		401	{object}	api.ErrorResponse	"unauthorized: the session token"
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"not_found: no project has that ID, or it has no link with that ID"
//	@Failure		409	{object}	api.ErrorResponse	"project_busy, whose details carry project_id and job_ids"
//	@Router			/projects/{id}/server-links/{link_id} [delete]
func (s *server) serverLinkRemove(w http.ResponseWriter, r *http.Request) error {
	id, err := projectID(r)
	if err != nil {
		return err
	}
	linkID, err := parseID(r.PathValue("link_id"), sdkserver.ErrLinkNotFound, "server link")
	if err != nil {
		return err
	}
	// A link of another project is not found here: the path names the
	// project. A link does not move between projects, so the check holds
	// until Unlink runs. GetLink reads the link's row only, so a link whose
	// copy of the server's line cannot be read can still be removed.
	if _, err := s.opts.Server.GetLink(r.Context(), id, linkID); err != nil {
		return err
	}
	if err := s.opts.Server.Unlink(r.Context(), linkID); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}

// withServerLinks sets the server links of each project in projects, read
// with one query, so the projects list says which server projects each is
// linked to without a call to a server.
func (s *server) withServerLinks(r *http.Request, projects ...*api.ProjectSummary) error {
	ids := make([]uuid.UUID, 0, len(projects))
	for _, p := range projects {
		id, err := uuid.Parse(p.ID)
		if err != nil {
			return fmt.Errorf("project id %q: %w", p.ID, err)
		}
		ids = append(ids, id)
	}
	links, err := s.opts.Server.ProjectLinks(r.Context(), ids)
	if err != nil {
		return err
	}
	for i, p := range projects {
		p.ServerLinks = apiconv.ProjectServerLinks(links[ids[i]])
	}
	return nil
}
