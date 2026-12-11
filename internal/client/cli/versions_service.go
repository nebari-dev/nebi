package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The version and tag actions of service: each one calls the project SDK
// in this process and returns what the client API would.

func (s *service) ListVersions(ctx context.Context, projectID uuid.UUID) ([]api.Version, error) {
	list, err := s.sdk.ListVersions(ctx, projectID)
	if err != nil {
		return nil, err
	}

	return apiconv.VersionList(list).Versions, nil
}

func (s *service) GetVersionFile(ctx context.Context, projectID uuid.UUID, ref string, file local.VersionFile) (string, error) {
	return s.sdk.GetVersionFile(ctx, projectID, ref, file)
}

func (s *service) WorkingCopyStatus(ctx context.Context, projectID uuid.UUID) (api.WorkingCopy, error) {
	status, err := s.sdk.WorkingCopyStatus(ctx, projectID)
	if err != nil {
		return api.WorkingCopy{}, err
	}

	return api.WorkingCopy{Status: string(status)}, nil
}

func (s *service) CreateVersion(ctx context.Context, req local.CreateVersionRequest) (api.CreatedVersion, error) {
	res, err := s.sdk.CreateVersion(ctx, req)
	if err != nil {
		return api.CreatedVersion{}, err
	}

	return s.createdVersion(ctx, req.ProjectID, res), nil
}

func (s *service) CreateResolvedVersion(ctx context.Context, projectID uuid.UUID, description string, tags []string) (api.CreatedVersion, error) {
	res, err := s.sdk.CreateResolvedVersion(ctx, projectID, description, tags)
	if err != nil {
		return api.CreatedVersion{}, err
	}

	return s.createdVersion(ctx, projectID, res), nil
}

// createdVersion is res as the client API's server returns it.
func (s *service) createdVersion(ctx context.Context, projectID uuid.UUID, res *local.CreateVersionResult) api.CreatedVersion {
	return apiconv.CreatedVersion(res,
		func(id string) (*local.ProjectVersionSummary, error) { return s.sdk.GetVersion(ctx, projectID, id) },
		func(j jobs.Job) api.Job { return s.withNames(ctx, j)[0] })
}

func (s *service) SetTag(ctx context.Context, req local.SetTagRequest) (api.ProjectTag, error) {
	t, err := s.sdk.SetTag(ctx, req)
	if err != nil {
		return api.ProjectTag{}, err
	}

	return api.ProjectTag{Name: t.Name, VersionID: t.VersionID}, nil
}

func (s *service) DeleteTag(ctx context.Context, projectID uuid.UUID, name string) error {
	return s.sdk.DeleteTag(ctx, projectID, name)
}
