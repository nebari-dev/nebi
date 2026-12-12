package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// ListServerProjects calls GET /server/projects, with search when it is
// not empty.
func (c *Client) ListServerProjects(ctx context.Context, search string) (api.ServerProjectList, error) {
	path := "/server/projects"
	if search != "" {
		path += "?" + url.Values{"search": {search}}.Encode()
	}

	var out api.ServerProjectList
	_, err := c.doJSON(ctx, http.MethodGet, path, nil, &out)
	return out, err
}

// RefreshServerProjects calls POST /server/projects/refresh.
func (c *Client) RefreshServerProjects(ctx context.Context) (api.ServerProjectList, error) {
	var out api.ServerProjectList
	_, err := c.doJSON(ctx, http.MethodPost, "/server/projects/refresh", nil, &out)
	return out, err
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
