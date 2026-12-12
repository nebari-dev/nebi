package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// The sync actions of ownerAPI: each one is a call to the owner's client
// API, which runs the SDKs there.

func (o *ownerAPI) GetSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error) {
	return o.c.GetSync(ctx, projectID)
}

func (o *ownerAPI) RefreshSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error) {
	return o.c.RefreshSync(ctx, projectID)
}

func (o *ownerAPI) CheckPush(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.PushCheck, error) {
	return o.c.CheckPush(ctx, projectID, req)
}

func (o *ownerAPI) Push(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.Job, error) {
	return o.c.Push(ctx, projectID, req)
}

func (o *ownerAPI) Pull(ctx context.Context, projectID uuid.UUID, req api.PullRequest) (api.Job, error) {
	return o.c.Pull(ctx, projectID, req)
}

func (o *ownerAPI) Rebase(ctx context.Context, projectID uuid.UUID) (api.Job, error) {
	return o.c.Rebase(ctx, projectID)
}

func (o *ownerAPI) ResetToServer(ctx context.Context, projectID uuid.UUID, req api.ResetToServerRequest) (api.Job, error) {
	return o.c.ResetToServer(ctx, projectID, req)
}

func (o *ownerAPI) DeleteVersion(ctx context.Context, projectID uuid.UUID, ref string, forgetPublications bool) error {
	return o.c.DeleteVersion(ctx, projectID, ref, forgetPublications)
}
