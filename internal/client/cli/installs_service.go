package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The version, install and uninstall actions of service: each one calls
// the project SDK in this process and returns what the client API would.

func (s *service) GetVersion(ctx context.Context, projectID uuid.UUID, ref string) (api.Version, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.Version{}, err
	}

	row, err := conn.GetVersion(ctx, projectID, ref)
	if err != nil {
		return api.Version{}, err
	}

	return apiconv.VersionSync(projectID, row), nil
}

func (s *service) InstallVersion(ctx context.Context, projectID uuid.UUID, versionID *string, force bool) (api.Job, error) {
	j, err := s.sdk.InstallVersion(ctx, local.InstallRequest{ProjectID: projectID, VersionID: versionID, Force: force})
	if err != nil {
		return api.Job{}, err
	}

	return s.withNames(ctx, *j)[0], nil
}

func (s *service) Uninstall(ctx context.Context, projectID uuid.UUID) (api.Job, error) {
	j, err := s.sdk.Uninstall(ctx, projectID)
	if err != nil {
		return api.Job{}, err
	}

	return s.withNames(ctx, *j)[0], nil
}
