package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// imports are the actions of a handle that import a project from a
// registry and browse one (#722). service runs them with the registry SDK
// (imports_service.go), ownerAPI through the owner's client API
// (imports_owner.go). They name a registry by its ID: a command resolves
// the name it is given with findRegistry.
type imports interface {
	// InspectBundle reads what a bundle holds and creates nothing. A nil
	// registryID means the saved registry that matches the reference, or
	// anonymous access.
	InspectBundle(ctx context.Context, reference string, registryID *uuid.UUID) (api.BundleInfo, error)
	// ImportProject reserves the project and starts the registry_import
	// job that fills it.
	ImportProject(ctx context.Context, req registry.ImportProjectRequest) (api.Project, api.Job, error)
	ListRepositories(ctx context.Context, registryID uuid.UUID) (api.RepositoryList, error)
	ListTags(ctx context.Context, registryID uuid.UUID, repository string) (api.TagList, error)
}
