package cli

import (
	"context"
	"net/http"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// GetVersion calls GET /projects/{id}/versions/{version}.
func (c *Client) GetVersion(ctx context.Context, projectID uuid.UUID, ref string) (api.Version, error) {
	var out api.Version
	_, err := c.doJSON(ctx, http.MethodGet, versionPath(projectID, ref), nil, &out)
	return out, err
}

// InstallProject calls POST /projects/{id}/install.
func (c *Client) InstallProject(ctx context.Context, projectID uuid.UUID, req api.InstallRequest) (api.Job, error) {
	var out api.JobResponse
	_, err := c.doJSON(ctx, http.MethodPost, "/projects/"+projectID.String()+"/install", req, &out)
	return out.Job, err
}

// UninstallProject calls POST /projects/{id}/uninstall.
func (c *Client) UninstallProject(ctx context.Context, projectID uuid.UUID) (api.Job, error) {
	var out api.JobResponse
	_, err := c.doJSON(ctx, http.MethodPost, "/projects/"+projectID.String()+"/uninstall", nil, &out)
	return out.Job, err
}
