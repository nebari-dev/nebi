package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// The version, install and uninstall actions of ownerAPI: each one is a
// call to the owner's client API, which runs the SDK there.

func (o *ownerAPI) GetVersion(ctx context.Context, projectID uuid.UUID, ref string) (api.Version, error) {
	return o.c.GetVersion(ctx, projectID, ref)
}

func (o *ownerAPI) InstallVersion(ctx context.Context, projectID uuid.UUID, versionID *string, force bool) (api.Job, error) {
	req := api.InstallRequest{Force: force}
	if versionID != nil {
		req.VersionID = *versionID
	}

	return o.c.InstallProject(ctx, projectID, req)
}

func (o *ownerAPI) Uninstall(ctx context.Context, projectID uuid.UUID) (api.Job, error) {
	return o.c.UninstallProject(ctx, projectID)
}
