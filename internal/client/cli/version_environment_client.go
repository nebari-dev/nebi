package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"regexp"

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

// errBadArchiveName: the archive's Content-Disposition names no file, or
// a name that artifact.ArchiveName does not produce.
var errBadArchiveName = errors.New("the archive's file name is missing or not one nebi gives an archive")

// errBadArchiveVersionID: the archive's Nebi-Version-Id is not a version
// ID.
var errBadArchiveVersionID = errors.New("the archive's version ID is missing or not a version ID")

// archiveNamePattern is the form of the names artifact.ArchiveName gives:
// its characters (letters, digits, '.', '_' and '-'), starting with a
// letter or a digit, as a valid project name does, and ending in ".zip".
// So the file the download creates is a plain, visible file in the
// directory it names, and the name it prints holds no terminal control.
// maxArchiveNameLen bounds it: a project name has at most 63 characters,
// and the short ID and ".zip" add 12.
var archiveNamePattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*\.zip$`)

const maxArchiveNameLen = 255

// versionIDPattern is the form of a full version ID: a SHA-256 in hex.
var versionIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// DownloadVersionArchive calls GET
// /projects/{id}/versions/{version}/archive and copies the zip to w as it
// arrives. It returns the file name from Content-Disposition and the
// version's full ID from Nebi-Version-Id. Both are checked before anything
// is written to w: a name that is not of the form artifact.ArchiveName
// gives is errBadArchiveName, and a version ID that is not 64 lowercase
// hex digits is errBadArchiveVersionID.
func (c *Client) DownloadVersionArchive(ctx context.Context, projectID uuid.UUID, ref string, w io.Writer) (name, versionID string, err error) {
	path := versionPath(projectID, ref) + "/archive"

	resp, err := c.do(ctx, http.MethodGet, path, http.Header{"Accept": {artifact.ArchiveContentType}}, nil)
	if err != nil {
		return "", "", err
	}
	defer resp.Body.Close()

	disposition := resp.Header.Get("Content-Disposition")
	_, params, err := mime.ParseMediaType(disposition)
	name = params["filename"]

	if err != nil || len(name) > maxArchiveNameLen || !archiveNamePattern.MatchString(name) {
		return "", "", fmt.Errorf("GET %s: %w: Content-Disposition %q", path, errBadArchiveName, disposition)
	}

	versionID = resp.Header.Get(api.HeaderVersionID)
	if !versionIDPattern.MatchString(versionID) {
		return "", "", fmt.Errorf("GET %s: %w: %s %q", path, errBadArchiveVersionID, api.HeaderVersionID, versionID)
	}

	if _, err := io.Copy(w, resp.Body); err != nil {
		return "", "", fmt.Errorf("reading the response of GET %s: %w", path, err)
	}

	return name, versionID, nil
}
