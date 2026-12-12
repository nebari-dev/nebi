package cli

import (
	"context"
	"io"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// The version environment actions of ownerAPI: each one is a call to the
// owner's client API, which reads the version's files there.

func (o *ownerAPI) GetVersionSpec(ctx context.Context, projectID uuid.UUID, ref string) (api.VersionSpec, error) {
	return o.c.GetVersionSpec(ctx, projectID, ref)
}

func (o *ownerAPI) GetVersionPackages(ctx context.Context, projectID uuid.UUID, ref, platform string) (api.VersionPackages, error) {
	return o.c.GetVersionPackages(ctx, projectID, ref, platform)
}

func (o *ownerAPI) WriteVersionArchive(ctx context.Context, projectID uuid.UUID, ref string, w io.Writer) (versionArchive, error) {
	name, versionID, err := o.c.DownloadVersionArchive(ctx, projectID, ref, w)

	return versionArchive{Name: name, VersionID: versionID}, err
}
