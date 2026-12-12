package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
)

// GetVersionSpec calls GET /projects/{id}/versions/{version}/spec.
func (c *Client) GetVersionSpec(ctx context.Context, projectID uuid.UUID, ref string) (api.VersionSpec, error) {
	var out api.VersionSpec
	_, err := c.doJSON(ctx, http.MethodGet, versionPath(projectID, ref)+"/spec", nil, &out)

	return out, err
}

// GetVersionPackages calls GET /projects/{id}/versions/{version}/packages,
// with the query parameter platform when it is not empty.
func (c *Client) GetVersionPackages(ctx context.Context, projectID uuid.UUID, ref, platform string) (api.VersionPackages, error) {
	path := versionPath(projectID, ref) + "/packages"
	if platform != "" {
		path += "?" + url.Values{"platform": {platform}}.Encode()
	}

	var out api.VersionPackages
	_, err := c.doJSON(ctx, http.MethodGet, path, nil, &out)

	return out, err
}

// errBadArchiveName: the archive's Content-Disposition names no file, or a
// name that is not a plain file name.
var errBadArchiveName = errors.New("the archive's file name is missing or not a plain file name")

// DownloadVersionArchive calls GET
// /projects/{id}/versions/{version}/archive and copies the zip to w as it
// arrives. It returns the file name from Content-Disposition and the
// version's full ID from Nebi-Version-Id.
func (c *Client) DownloadVersionArchive(ctx context.Context, projectID uuid.UUID, ref string, w io.Writer) (name, versionID string, err error) {
	path := versionPath(projectID, ref) + "/archive"

	resp, err := c.do(ctx, http.MethodGet, path, http.Header{"Accept": {artifact.ArchiveContentType}}, nil)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	_, params, err := mime.ParseMediaType(resp.Header.Get("Content-Disposition"))
	name = params["filename"]
	if err != nil || name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return "", "", fmt.Errorf("GET %s: %w: %q", path, errBadArchiveName, resp.Header.Get("Content-Disposition"))
	}

	if _, err := io.Copy(w, resp.Body); err != nil {
		return "", "", fmt.Errorf("reading the response of GET %s: %w", path, err)
	}

	return name, resp.Header.Get(api.HeaderVersionID), nil
}
