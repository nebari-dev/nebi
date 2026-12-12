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

func (s *service) PublishDefaults(ctx context.Context, projectID uuid.UUID, ref string) (api.PublishDefaults, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return api.PublishDefaults{}, err
	}
	versionID, err := s.versionHere(ctx, projectID, ref)
	if err != nil {
		return api.PublishDefaults{}, err
	}
	defaults, err := regs.PublishDefaults(ctx, projectID, versionID)
	if err != nil {
		return api.PublishDefaults{}, err
	}
	return apiconv.PublishDefaults(defaults), nil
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
