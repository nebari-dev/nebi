package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// The registry actions of ownerAPI: each one is a call to the owner's
// client API, which runs the SDK there.

func (o *ownerAPI) ListRegistries(ctx context.Context) (api.RegistryList, error) {
	return o.c.ListRegistries(ctx)
}

// RegistryID lists the registries: the owner has opened its secret store
// already.
func (o *ownerAPI) RegistryID(ctx context.Context, name string) (uuid.UUID, error) {
	_, id, err := findRegistry(ctx, o, name)
	return id, err
}

func (o *ownerAPI) AddRegistry(ctx context.Context, req registry.AddRegistryRequest) (api.Registry, error) {
	return o.c.AddRegistry(ctx, api.AddRegistryRequest{
		Name: req.Name, URL: req.URL, Namespace: req.Namespace, Username: req.Username, Secret: req.Secret,
	})
}

func (o *ownerAPI) UpdateRegistry(ctx context.Context, req registry.UpdateRegistryRequest) (api.Registry, error) {
	return o.c.UpdateRegistry(ctx, req.ID, api.UpdateRegistryRequest{
		Name: req.Name, Namespace: req.Namespace, Username: req.Username, Secret: req.Secret,
		ResetUnpublish: req.ResetUnpublish,
	})
}

func (o *ownerAPI) RemoveRegistry(ctx context.Context, id uuid.UUID) error {
	return o.c.RemoveRegistry(ctx, id)
}

func (o *ownerAPI) CheckRegistry(ctx context.Context, id uuid.UUID) error {
	return o.c.CheckRegistry(ctx, id)
}
