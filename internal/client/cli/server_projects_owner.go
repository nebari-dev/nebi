package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The server project, import and server link actions of ownerAPI: each one
// is a call to the owner's client API, which runs the SDK there and holds
// the connection.

func (o *ownerAPI) ListServerProjects(ctx context.Context, search string) (api.ServerProjectList, error) {
	return o.c.ListServerProjects(ctx, search)
}

func (o *ownerAPI) RefreshServerProjects(ctx context.Context) (api.ServerProjectList, error) {
	return o.c.RefreshServerProjects(ctx)
}

func (o *ownerAPI) GetServerProject(ctx context.Context, id string) (api.ServerProject, error) {
	return o.c.GetServerProject(ctx, id)
}

func (o *ownerAPI) ImportServerProject(ctx context.Context, req sdkserver.ImportServerProjectRequest) (api.Project, api.Job, error) {
	out, err := o.c.ImportServerProject(ctx, api.ImportServerProjectRequest{
		ServerProjectID: req.ServerProjectID, Name: req.Name, Path: req.Path, Version: req.Version, Install: req.Install,
	})
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return out.Project, out.Job, nil
}

func (o *ownerAPI) ListServerLinks(ctx context.Context, projectID uuid.UUID) ([]api.ServerLink, error) {
	return o.c.ListServerLinks(ctx, projectID)
}

func (o *ownerAPI) RemoveServerLink(ctx context.Context, projectID, linkID uuid.UUID) error {
	return o.c.RemoveServerLink(ctx, projectID, linkID)
}
