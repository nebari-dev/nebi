package cli

import (
	"context"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// ListServerProjects reads every page of GET /server/projects, with search
// when it is not empty, in the default sort, by name.
func (c *Client) ListServerProjects(ctx context.Context, search string) (api.ServerProjectList, error) {
	var out api.ServerProjectList
	if _, err := c.doJSON(ctx, http.MethodGet, serverProjectsPath(search, ""), nil, &out); err != nil {
		return out, err
	}
	return c.restOfServerProjects(ctx, out, search)
}

// RefreshServerProjects calls POST /server/projects/refresh, which answers
// the first page of the copy it stored, and reads the other pages with GET
// /server/projects.
func (c *Client) RefreshServerProjects(ctx context.Context) (api.ServerProjectList, error) {
	var out api.ServerProjectList
	if _, err := c.doJSON(ctx, http.MethodPost, "/server/projects/refresh", nil, &out); err != nil {
		return out, err
	}
	return c.restOfServerProjects(ctx, out, "")
}

// restOfServerProjects adds to first the pages after it, read with its
// next_cursor until a page has none. The answer has no next_cursor.
func (c *Client) restOfServerProjects(ctx context.Context, first api.ServerProjectList, search string) (api.ServerProjectList, error) {
	out := first
	for cursor := first.NextCursor; cursor != ""; {
		var page api.ServerProjectList
		if _, err := c.doJSON(ctx, http.MethodGet, serverProjectsPath(search, cursor), nil, &page); err != nil {
			return api.ServerProjectList{}, err
		}
		out.Projects = append(out.Projects, page.Projects...)
		out.SyncedAt = page.SyncedAt
		cursor = page.NextCursor
	}
	out.NextCursor = ""
	return out, nil
}

// serverProjectsPath is the path of a page of GET /server/projects, of the
// largest size the client API allows.
func serverProjectsPath(search, cursor string) string {
	q := url.Values{"limit": {strconv.Itoa(api.ServerProjectListMaxLimit)}}
	if search != "" {
		q.Set("search", search)
	}
	if cursor != "" {
		q.Set("cursor", cursor)
	}
	return "/server/projects?" + q.Encode()
}

// GetServerProject calls GET /server/projects/{id}. The ID is escaped: the
// owner answers an ID that is not one as not found.
func (c *Client) GetServerProject(ctx context.Context, id string) (api.ServerProject, error) {
	var out api.ServerProject
	_, err := c.doJSON(ctx, http.MethodGet, "/server/projects/"+url.PathEscape(id), nil, &out)
	return out, err
}

// ImportServerProject calls POST /projects/import-from-server.
func (c *Client) ImportServerProject(ctx context.Context, req api.ImportServerProjectRequest) (api.CreatedProject, error) {
	var out api.CreatedProject
	_, err := c.doJSON(ctx, http.MethodPost, "/projects/import-from-server", req, &out)
	return out, err
}

// ListServerLinks calls GET /projects/{id}/server-links.
func (c *Client) ListServerLinks(ctx context.Context, projectID uuid.UUID) ([]api.ServerLink, error) {
	var out api.ServerLinkList
	_, err := c.doJSON(ctx, http.MethodGet, "/projects/"+projectID.String()+"/server-links", nil, &out)
	return out.ServerLinks, err
}

// RemoveServerLink calls DELETE /projects/{id}/server-links/{link_id}.
func (c *Client) RemoveServerLink(ctx context.Context, projectID, linkID uuid.UUID) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/projects/"+projectID.String()+"/server-links/"+linkID.String(), nil, nil)
	return err
}
