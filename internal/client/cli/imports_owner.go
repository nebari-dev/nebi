package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// The import and browse actions of ownerAPI: each one is a call to the
// owner's client API, which runs the SDK there.

func (o *ownerAPI) InspectBundle(ctx context.Context, reference string, registryID *uuid.UUID) (api.BundleInfo, error) {
	return o.c.InspectBundle(ctx, reference, registryID)
}

func (o *ownerAPI) ImportProject(ctx context.Context, req registry.ImportProjectRequest) (api.Project, api.Job, error) {
	body := api.ImportProjectRequest{Reference: req.Reference, Name: req.Name, Path: req.Path, Install: req.Install}
	if req.RegistryID != nil {
		id := req.RegistryID.String()
		body.RegistryID = &id
	}

	out, err := o.c.ImportProject(ctx, body)
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return out.Project, out.Job, nil
}

func (o *ownerAPI) ListRepositories(ctx context.Context, registryID uuid.UUID) (api.RepositoryList, error) {
	return o.c.ListRepositories(ctx, registryID)
}

func (o *ownerAPI) ListTags(ctx context.Context, registryID uuid.UUID, repository string) (api.TagList, error) {
	return o.c.ListTags(ctx, registryID, repository)
}
