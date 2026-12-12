package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The version and tag actions of ownerAPI: each one is a call to the
// owner's client API, which runs the SDK there.

func (o *ownerAPI) ListVersions(ctx context.Context, projectID uuid.UUID) ([]api.Version, error) {
	return o.c.ListVersions(ctx, projectID)
}

func (o *ownerAPI) GetVersionFile(ctx context.Context, projectID uuid.UUID, ref string, file local.VersionFile) (string, error) {
	return o.c.GetVersionFile(ctx, projectID, ref, string(file))
}

func (o *ownerAPI) WorkingCopyStatus(ctx context.Context, projectID uuid.UUID) (api.WorkingCopy, error) {
	return o.c.WorkingCopyStatus(ctx, projectID)
}

func (o *ownerAPI) CreateVersion(ctx context.Context, req local.CreateVersionRequest) (api.CreatedVersion, error) {
	return o.c.CreateVersion(ctx, req.ProjectID, api.CreateVersionRequest{
		FromVersionID: req.FromVersionID, AllowOlderBase: req.AllowOlderBase,
		Spec: apiProjectSpec(req.Spec), Manifest: req.Manifest,
		Description: req.Description, Tags: req.Tags, Install: req.Install,
	})
}

func (o *ownerAPI) CreateResolvedVersion(ctx context.Context, projectID uuid.UUID, description string, tags []string) (api.CreatedVersion, error) {
	return o.c.RecordWorkingCopy(ctx, projectID, api.RecordWorkingCopyRequest{Description: description, Tags: tags})
}

func (o *ownerAPI) SetTag(ctx context.Context, req local.SetTagRequest) (api.ProjectTag, error) {
	return o.c.SetTag(ctx, req.ProjectID, req.Name, api.SetTagRequest{VersionID: req.VersionID, Move: req.Move})
}

func (o *ownerAPI) DeleteTag(ctx context.Context, req local.DeleteTagRequest) error {
	return o.c.DeleteTag(ctx, req.ProjectID, req.Name, req.VersionID)
}
