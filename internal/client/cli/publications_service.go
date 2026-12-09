package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// The publication actions of service: each one calls the registry SDK in
// this process and returns what the client API would.

// PublishDefaults resolves the ref first, as the client API's handler
// does, so the result names the version on both paths.
func (s *service) PublishDefaults(ctx context.Context, projectID uuid.UUID, ref string) (api.PublishDefaults, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.PublishDefaults{}, err
	}

	v, err := s.sdk.ResolveVersion(ctx, projectID, ref)
	if err != nil {
		return api.PublishDefaults{}, err
	}

	targets, err := regs.PublishDefaults(ctx, projectID, v.ID)
	if err != nil {
		return api.PublishDefaults{}, err
	}

	return apiconv.PublishDefaults(v.ID, targets), nil
}

func (s *service) Publish(ctx context.Context, req registry.PublishRequest) (api.Job, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.Job{}, err
	}

	j, err := regs.Publish(ctx, req)
	if err != nil {
		return api.Job{}, err
	}

	return apiconv.Job(*j, ""), nil
}

func (s *service) ListPublications(ctx context.Context, projectID uuid.UUID) ([]api.Publication, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return nil, err
	}

	pubs, err := regs.ListPublications(ctx, projectID)
	if err != nil {
		return nil, err
	}

	return apiconv.PublicationList(pubs).Publications, nil
}

func (s *service) Unpublish(ctx context.Context, id uuid.UUID) (api.Job, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.Job{}, err
	}

	j, err := regs.Unpublish(ctx, id)
	if err != nil {
		return api.Job{}, err
	}

	return apiconv.Job(*j, ""), nil
}

func (s *service) ForgetPublication(ctx context.Context, id uuid.UUID) error {
	regs, err := s.registrySDK()
	if err != nil {
		return err
	}

	return regs.ForgetPublication(ctx, id)
}
