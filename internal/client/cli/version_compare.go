package cli

import (
	"context"
	"net/http"
	"net/url"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
)

// versionComparisons is the action of a handle that compares two versions
// of a project (https://github.com/nebari-dev/nebi/issues/741). service
// reads both versions' files with the server SDK's GetVersionFiles and
// compares them with the apiconv function the client API's handler calls;
// ownerAPI calls the owner's client API. Neither contacts a nebi server.
//
// base and to are each latest, a tag, a server tag, a full version ID or a
// unique prefix of one. Check them with checkVersionRef first.
type versionComparisons interface {
	// CompareVersions returns what to has that base does not, with the
	// resolved part of one platform when platform is not empty, as GET
	// /projects/{id}/compare does.
	CompareVersions(ctx context.Context, projectID uuid.UUID, base, to, platform string) (api.VersionComparison, error)
}

func (s *service) CompareVersions(ctx context.Context, projectID uuid.UUID, base, to, platform string) (api.VersionComparison, error) {
	baseFiles, err := s.versionFiles(ctx, projectID, base)
	if err != nil {
		return api.VersionComparison{}, err
	}

	toFiles, err := s.versionFiles(ctx, projectID, to)
	if err != nil {
		return api.VersionComparison{}, err
	}

	return apiconv.VersionComparison(baseFiles, toFiles, platform)
}

func (o *ownerAPI) CompareVersions(ctx context.Context, projectID uuid.UUID, base, to, platform string) (api.VersionComparison, error) {
	return o.c.CompareVersions(ctx, projectID, base, to, platform)
}

// CompareVersions calls GET /projects/{id}/compare, with the query
// parameter platform when it is not empty.
func (c *Client) CompareVersions(ctx context.Context, projectID uuid.UUID, base, to, platform string) (api.VersionComparison, error) {
	q := url.Values{"base": {base}, "to": {to}}
	if platform != "" {
		q.Set("platform", platform)
	}

	var out api.VersionComparison
	_, err := c.doJSON(ctx, http.MethodGet, projectPath(projectID)+"/compare?"+q.Encode(), nil, &out)

	return out, err
}
