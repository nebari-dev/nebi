package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

func projectPath(projectID uuid.UUID) string { return "/projects/" + projectID.String() }

// GetSync calls GET /projects/{id}/sync.
func (c *Client) GetSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error) {
	var out api.ProjectSync
	_, err := c.doJSON(ctx, http.MethodGet, projectPath(projectID)+"/sync", nil, &out)
	return out, err
}

// RefreshSync calls POST /projects/{id}/sync/refresh.
func (c *Client) RefreshSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error) {
	var out api.ProjectSync
	_, err := c.doJSON(ctx, http.MethodPost, projectPath(projectID)+"/sync/refresh", nil, &out)
	return out, err
}

// CheckPush calls POST /projects/{id}/push/check.
func (c *Client) CheckPush(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.PushCheck, error) {
	var out api.PushCheck
	_, err := c.doJSON(ctx, http.MethodPost, projectPath(projectID)+"/push/check", req, &out)
	return out, err
}

// syncJob calls a route that answers 202 with a job.
func (c *Client) syncJob(ctx context.Context, path string, req any) (api.Job, error) {
	var out api.JobResponse
	_, err := c.doJSON(ctx, http.MethodPost, path, req, &out)
	return out.Job, err
}

// Push calls POST /projects/{id}/push.
func (c *Client) Push(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.Job, error) {
	return c.syncJob(ctx, projectPath(projectID)+"/push", req)
}

// Pull calls POST /projects/{id}/pull.
func (c *Client) Pull(ctx context.Context, projectID uuid.UUID, req api.PullRequest) (api.Job, error) {
	return c.syncJob(ctx, projectPath(projectID)+"/pull", req)
}

// Rebase calls POST /projects/{id}/rebase.
func (c *Client) Rebase(ctx context.Context, projectID uuid.UUID) (api.Job, error) {
	return c.syncJob(ctx, projectPath(projectID)+"/rebase", nil)
}

// ResetToServer calls POST /projects/{id}/reset-to-server.
func (c *Client) ResetToServer(ctx context.Context, projectID uuid.UUID, req api.ResetToServerRequest) (api.Job, error) {
	return c.syncJob(ctx, projectPath(projectID)+"/reset-to-server", req)
}

// DeleteVersion calls DELETE /projects/{id}/versions/{version}, with
// forget_publications=true when forgetPublications is set.
func (c *Client) DeleteVersion(ctx context.Context, projectID uuid.UUID, ref string, forgetPublications bool) error {
	path := versionPath(projectID, ref)
	if forgetPublications {
		path += "?" + url.Values{"forget_publications": {"true"}}.Encode()
	}
	_, err := c.doJSON(ctx, http.MethodDelete, path, nil, nil)
	return err
}
