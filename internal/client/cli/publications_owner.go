package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// The publication actions of ownerAPI: each one is a call to the owner's
// client API, which runs the SDK there.

func (o *ownerAPI) PublishDefaults(ctx context.Context, projectID uuid.UUID, ref string) (api.PublishDefaults, error) {
	return o.c.PublishDefaults(ctx, projectID, ref)
}

func (o *ownerAPI) Publish(ctx context.Context, req registry.PublishRequest) (api.Job, error) {
	targets := make([]api.PublishTarget, len(req.Targets))
	for i, t := range req.Targets {
		targets[i] = api.PublishTarget{RegistryID: t.RegistryID.String(), Repository: t.Repository, Tag: t.Tag}
	}

	return o.c.Publish(ctx, req.ProjectID, req.VersionID, api.PublishRequest{Targets: targets})
}

func (o *ownerAPI) ListPublications(ctx context.Context, projectID uuid.UUID) ([]api.Publication, error) {
	return o.c.ListPublications(ctx, projectID)
}

func (o *ownerAPI) Unpublish(ctx context.Context, id uuid.UUID) (api.Job, error) {
	return o.c.Unpublish(ctx, id)
}

func (o *ownerAPI) ForgetPublication(ctx context.Context, id uuid.UUID) error {
	return o.c.ForgetPublication(ctx, id)
}
