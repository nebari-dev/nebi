package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// versionPath is the path of a project's version, named by ref.
func versionPath(projectID uuid.UUID, ref string) string {
	return "/projects/" + projectID.String() + "/versions/" + url.PathEscape(ref)
}

// PublishDefaults calls GET /projects/{id}/versions/{ref}/publish-defaults.
func (c *Client) PublishDefaults(ctx context.Context, projectID uuid.UUID, ref string) (api.PublishDefaults, error) {
	var out api.PublishDefaults
	_, err := c.doJSON(ctx, http.MethodGet, versionPath(projectID, ref)+"/publish-defaults", nil, &out)
	return out, err
}

// Publish calls POST /projects/{id}/versions/{ref}/publish.
func (c *Client) Publish(ctx context.Context, projectID uuid.UUID, ref string, req api.PublishRequest) (api.Job, error) {
	var out api.JobResponse
	_, err := c.doJSON(ctx, http.MethodPost, versionPath(projectID, ref)+"/publish", req, &out)
	return out.Job, err
}

// ListPublications calls GET /projects/{id}/publications.
func (c *Client) ListPublications(ctx context.Context, projectID uuid.UUID) ([]api.Publication, error) {
	var out api.PublicationList
	_, err := c.doJSON(ctx, http.MethodGet, "/projects/"+projectID.String()+"/publications", nil, &out)
	return out.Publications, err
}

// Unpublish calls POST /publications/{id}/unpublish.
func (c *Client) Unpublish(ctx context.Context, id uuid.UUID) (api.Job, error) {
	var out api.JobResponse
	_, err := c.doJSON(ctx, http.MethodPost, "/publications/"+id.String()+"/unpublish", nil, &out)
	return out.Job, err
}

// ForgetPublication calls DELETE /publications/{id}.
func (c *Client) ForgetPublication(ctx context.Context, id uuid.UUID) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/publications/"+id.String(), nil, nil)
	return err
}
