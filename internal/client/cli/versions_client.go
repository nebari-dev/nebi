package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

func versionsPath(projectID uuid.UUID) string {
	return "/projects/" + projectID.String() + "/versions"
}

func tagPath(projectID uuid.UUID, name string) string {
	return "/projects/" + projectID.String() + "/tags/" + url.PathEscape(name)
}

// ListVersions calls GET /projects/{id}/versions.
func (c *Client) ListVersions(ctx context.Context, projectID uuid.UUID) ([]api.Version, error) {
	var out api.VersionList
	_, err := c.doJSON(ctx, http.MethodGet, versionsPath(projectID), nil, &out)
	return out.Versions, err
}

// GetVersionFile calls GET /projects/{id}/versions/{version}/{file}, where
// file is pixi.toml or pixi.lock, and returns the file.
func (c *Client) GetVersionFile(ctx context.Context, projectID uuid.UUID, ref, file string) (string, error) {
	path := versionPath(projectID, ref) + "/" + file
	resp, err := c.do(ctx, http.MethodGet, path, http.Header{"Accept": {"text/plain"}}, nil)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return "", fmt.Errorf("reading the response of GET %s: %w", path, err)
	}
	return string(data), nil
}

// WorkingCopyStatus calls GET /projects/{id}/working-copy.
func (c *Client) WorkingCopyStatus(ctx context.Context, projectID uuid.UUID) (api.WorkingCopy, error) {
	var out api.WorkingCopy
	_, err := c.doJSON(ctx, http.MethodGet, "/projects/"+projectID.String()+"/working-copy", nil, &out)
	return out, err
}

// CreateVersion calls POST /projects/{id}/versions.
func (c *Client) CreateVersion(ctx context.Context, projectID uuid.UUID, req api.CreateVersionRequest) (api.CreatedVersion, error) {
	var out api.CreatedVersion
	_, err := c.doJSON(ctx, http.MethodPost, versionsPath(projectID), req, &out)
	return out, err
}

// RecordWorkingCopy calls POST /projects/{id}/working-copy/record.
func (c *Client) RecordWorkingCopy(ctx context.Context, projectID uuid.UUID, req api.RecordWorkingCopyRequest) (api.CreatedVersion, error) {
	var out api.CreatedVersion
	_, err := c.doJSON(ctx, http.MethodPost, "/projects/"+projectID.String()+"/working-copy/record", req, &out)
	return out, err
}

// SetTag calls PUT /projects/{id}/tags/{tag}.
func (c *Client) SetTag(ctx context.Context, projectID uuid.UUID, name string, req api.SetTagRequest) (api.ProjectTag, error) {
	var out api.ProjectTag
	_, err := c.doJSON(ctx, http.MethodPut, tagPath(projectID, name), req, &out)
	return out, err
}

// DeleteTag calls DELETE /projects/{id}/tags/{tag}, with the query
// parameter version_id when versionID is not empty.
func (c *Client) DeleteTag(ctx context.Context, projectID uuid.UUID, name, versionID string) error {
	path := tagPath(projectID, name)
	if versionID != "" {
		path += "?" + url.Values{"version_id": {versionID}}.Encode()
	}

	_, err := c.doJSON(ctx, http.MethodDelete, path, nil, nil)
	return err
}
