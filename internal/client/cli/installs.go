package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// installs are the actions of a handle that read a version and install or
// uninstall a project (issue 685). service runs them with the project SDK
// (installs_service.go), ownerAPI through the owner's client API
// (installs_owner.go).
type installs interface {
	// GetVersion returns the version ref names: latest, a tag, a full
	// version ID or a unique prefix of one, as GET
	// /projects/{id}/versions/{version} does. Use resolveVersion, which
	// refuses a ref the API path cannot carry first.
	GetVersion(ctx context.Context, projectID uuid.UUID, ref string) (api.Version, error)
	// InstallVersion starts the job that installs the version with the
	// full ID versionID, or with a nil versionID the last installed
	// version, or the latest.
	InstallVersion(ctx context.Context, projectID uuid.UUID, versionID *string, force bool) (api.Job, error)
	// Uninstall starts the job that removes the project's environment.
	Uninstall(ctx context.Context, projectID uuid.UUID) (api.Job, error)
}

// resolveVersion returns the version of project p, with ID projectID, that
// ref names: latest, a tag, a full version ID or a unique prefix of one. It
// is how a command that takes --version <version> turns it into a full
// version ID, the same on both paths. A ref the API path cannot carry is
// refused first, as checkVersionRef does.
func resolveVersion(ctx context.Context, s installs, p api.ProjectSummary, projectID uuid.UUID, ref string) (api.Version, error) {
	if err := checkVersionRef(p, ref); err != nil {
		return api.Version{}, err
	}

	return s.GetVersion(ctx, projectID, ref)
}
