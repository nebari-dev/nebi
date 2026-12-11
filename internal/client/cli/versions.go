package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// versions are the version and tag actions of a handle (issue 661).
// GetVersion is in installs, which needed it first. service runs them with
// the project SDK (versions_service.go), ownerAPI through the owner's
// client API (versions_owner.go).
type versions interface {
	// ListVersions returns the project's versions in the order of the
	// chain, newest first, as GET /projects/{id}/versions does.
	ListVersions(ctx context.Context, projectID uuid.UUID) ([]api.Version, error)
	// GetVersionFile returns the pixi.toml or pixi.lock of the version ref
	// names. Check ref with checkVersionRef first.
	GetVersionFile(ctx context.Context, projectID uuid.UUID, ref string, file local.VersionFile) (string, error)
	// WorkingCopyStatus compares the project directory with the installed
	// version, as GET /projects/{id}/working-copy does.
	WorkingCopyStatus(ctx context.Context, projectID uuid.UUID) (api.WorkingCopy, error)
	// CreateVersion makes a new version from req.FromVersionID, a full
	// version ID: recorded at once for an unchanged copy, or solved by the
	// job it returns.
	CreateVersion(ctx context.Context, req local.CreateVersionRequest) (api.CreatedVersion, error)
	// CreateResolvedVersion records pixi.toml and pixi.lock in the project
	// directory as a new version.
	CreateResolvedVersion(ctx context.Context, projectID uuid.UUID, description string, tags []string) (api.CreatedVersion, error)
	// SetTag puts a tag on the version with the full ID req.VersionID, or
	// moves it there with req.Move.
	SetTag(ctx context.Context, req local.SetTagRequest) (api.ProjectTag, error)
	// DeleteTag removes the tag req.Name of the project; with
	// req.VersionID, only when the tag is on that version.
	DeleteTag(ctx context.Context, req local.DeleteTagRequest) error
}
