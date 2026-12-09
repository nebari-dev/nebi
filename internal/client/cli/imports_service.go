package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// The import and browse actions of service: each one is a call to the
// registry SDK in this process, converted to the client API's types as
// the server converts it.

func (s *service) InspectBundle(ctx context.Context, reference string, registryID *uuid.UUID) (api.BundleInfo, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.BundleInfo{}, err
	}

	info, err := regs.InspectBundle(ctx, reference, registryID)
	if err != nil {
		return api.BundleInfo{}, err
	}

	return apiconv.BundleInfo(info), nil
}

func (s *service) ImportProject(ctx context.Context, req registry.ImportProjectRequest) (api.Project, api.Job, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	p, j, err := regs.ImportProject(ctx, req)
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return apiconv.Project(p), apiconv.Job(*j, p.Name), nil
}

func (s *service) ListRepositories(ctx context.Context, registryID uuid.UUID) (api.RepositoryList, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.RepositoryList{}, err
	}

	list, err := regs.ListRepositories(ctx, registryID)
	if err != nil {
		return api.RepositoryList{}, err
	}

	return apiconv.RepositoryList(list), nil
}

func (s *service) ListTags(ctx context.Context, registryID uuid.UUID, repository string) (api.TagList, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.TagList{}, err
	}

	list, err := regs.ListTags(ctx, registryID, repository)
	if err != nil {
		return api.TagList{}, err
	}

	return apiconv.TagList(list), nil
}
