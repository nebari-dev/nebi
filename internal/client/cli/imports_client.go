package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// InspectBundle calls GET /registry-bundles/inspect.
func (c *Client) InspectBundle(ctx context.Context, reference string, registryID *uuid.UUID) (api.BundleInfo, error) {
	q := url.Values{"reference": {reference}}
	if registryID != nil {
		q.Set("registry_id", registryID.String())
	}

	var out api.BundleInfo
	_, err := c.doJSON(ctx, http.MethodGet, "/registry-bundles/inspect?"+q.Encode(), nil, &out)
	return out, err
}

// ImportProject calls POST /projects/import-from-registry.
func (c *Client) ImportProject(ctx context.Context, req api.ImportProjectRequest) (api.CreatedProject, error) {
	var out api.CreatedProject
	_, err := c.doJSON(ctx, http.MethodPost, "/projects/import-from-registry", req, &out)
	return out, err
}

// ListRepositories calls GET /registries/{id}/repositories.
func (c *Client) ListRepositories(ctx context.Context, registryID uuid.UUID) (api.RepositoryList, error) {
	var out api.RepositoryList
	_, err := c.doJSON(ctx, http.MethodGet, "/registries/"+registryID.String()+"/repositories", nil, &out)
	return out, err
}

// ListTags calls GET /registries/{id}/tags. The repository goes in the
// query, escaped, because its name holds slashes.
func (c *Client) ListTags(ctx context.Context, registryID uuid.UUID, repository string) (api.TagList, error) {
	q := url.Values{"repository": {repository}}

	var out api.TagList
	_, err := c.doJSON(ctx, http.MethodGet, "/registries/"+registryID.String()+"/tags?"+q.Encode(), nil, &out)
	return out, err
}
