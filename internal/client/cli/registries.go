package cli

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// registries are the registry actions of a handle. service runs them with
// the registry SDK (registry_service.go), ownerAPI through the owner's
// client API (registry_owner.go). They name a registry by its ID: a
// command resolves the name it is given with findRegistry.
type registries interface {
	// ListRegistries returns the registries, ordered by name, and the kind
	// of the secret store, as GET /registries does.
	ListRegistries(ctx context.Context) (api.RegistryList, error)
	// RegistryID returns the ID of the registry called name, or
	// registry.ErrNotFound. In-process it does not read the secret store,
	// so a command that needs no secret never opens it.
	RegistryID(ctx context.Context, name string) (uuid.UUID, error)
	AddRegistry(ctx context.Context, req registry.AddRegistryRequest) (api.Registry, error)
	UpdateRegistry(ctx context.Context, req registry.UpdateRegistryRequest) (api.Registry, error)
	RemoveRegistry(ctx context.Context, id uuid.UUID) error
	// CheckRegistry returns nil when the registry answered and accepted
	// the stored credentials.
	CheckRegistry(ctx context.Context, id uuid.UUID) error
}

// findRegistry returns the registry called name, and its ID. The CLI names
// a registry by its name and the API by its ID, so every command that is
// given a registry name, such as --registry <name>, resolves it here. Names
// are unique (registry.ErrNameTaken), so at most one registry matches. A
// name no registry has is registry.ErrNotFound.
func findRegistry(ctx context.Context, r registries, name string) (api.Registry, uuid.UUID, error) {
	list, err := r.ListRegistries(ctx)
	if err != nil {
		return api.Registry{}, uuid.Nil, err
	}

	return registryNamed(list.Registries, name)
}

// notFoundNamed is the error for a registry name no registry has, the
// same on both paths.
func notFoundNamed(name string) error {
	return fmt.Errorf("registry %q %w", name, registry.ErrNotFound)
}

// registryNamed returns the registry of all called name, and its ID, as
// findRegistry does without listing the registries.
func registryNamed(all []api.Registry, name string) (api.Registry, uuid.UUID, error) {
	for _, reg := range all {
		if reg.Name != name {
			continue
		}

		id, err := uuid.Parse(reg.ID)
		if err != nil {
			return api.Registry{}, uuid.Nil, fmt.Errorf("registry id %q: %w", reg.ID, err)
		}

		return reg, id, nil
	}

	return api.Registry{}, uuid.Nil, notFoundNamed(name)
}
