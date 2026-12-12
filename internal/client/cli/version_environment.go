package cli

import (
	"context"
	"io"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// versionEnvironment are the actions of a handle that read a version's
// environment specification, resolved packages and download archive
// (https://github.com/nebari-dev/nebi/issues/733, "Rows that need no
// server"). service runs them with the server SDK's GetVersionFiles
// (version_environment_service.go), ownerAPI through the owner's client
// API (version_environment_owner.go). None contacts a nebi server: a
// version on the server only is read from the copy of the server's line.
//
// ref is latest, a tag, a server tag, a full version ID or a unique prefix
// of one. Check it with checkVersionRef first.
type versionEnvironment interface {
	// GetVersionSpec returns the version's environment specification, as
	// GET /projects/{id}/versions/{version}/spec does.
	GetVersionSpec(ctx context.Context, projectID uuid.UUID, ref string) (api.VersionSpec, error)
	// GetVersionPackages returns the version's resolved packages, of one
	// platform when platform is not empty, as GET
	// /projects/{id}/versions/{version}/packages does.
	GetVersionPackages(ctx context.Context, projectID uuid.UUID, ref, platform string) (api.VersionPackages, error)
	// WriteVersionArchive writes the version's download archive to w, as
	// GET /projects/{id}/versions/{version}/archive serves it, and returns
	// its file name and the version's full ID.
	WriteVersionArchive(ctx context.Context, projectID uuid.UUID, ref string, w io.Writer) (versionArchive, error)
}

// versionArchive is what WriteVersionArchive wrote.
type versionArchive struct {
	// Name is the archive's file name, <project>-<short version ID>.zip.
	Name string
	// VersionID is the full ID of the version.
	VersionID string
}
