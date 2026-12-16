package cli

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The server project, import and server link actions of service: each one
// is a call to the server SDK in this process, converted to the client
// API's types as the server converts it.

func (s *service) ListServerProjects(ctx context.Context, search string) (api.ServerProjectList, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerProjectList{}, err
	}

	list, err := conn.ListServerProjects(ctx, sdkserver.ListServerProjectsOptions{Search: search})
	if err != nil {
		return api.ServerProjectList{}, err
	}

	return apiconv.ServerProjectList(list), nil
}

func (s *service) RefreshServerProjects(ctx context.Context) (api.ServerProjectList, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerProjectList{}, err
	}

	// The whole copy, as the routed path reads every page of it.
	list, err := conn.RefreshServerProjects(ctx, sdkserver.ListServerProjectsOptions{})
	if err != nil {
		return api.ServerProjectList{}, err
	}

	return apiconv.ServerProjectList(list), nil
}

func (s *service) GetServerProject(ctx context.Context, id string) (api.ServerProject, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerProject{}, err
	}

	p, err := conn.GetServerProject(ctx, id)
	if err != nil {
		return api.ServerProject{}, err
	}

	return apiconv.ServerProject(*p), nil
}

func (s *service) ImportServerProject(ctx context.Context, req sdkserver.ImportServerProjectRequest) (api.Project, api.Job, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	p, j, err := conn.ImportServerProject(ctx, req)
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return apiconv.Project(p), apiconv.Job(*j, p.Name), nil
}

func (s *service) ListServerLinks(ctx context.Context, projectID uuid.UUID) ([]api.ServerLink, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return nil, err
	}

	links, err := conn.ListLinks(ctx, projectID)
	if err != nil {
		return nil, err
	}

	return apiconv.ServerLinkList(links).ServerLinks, nil
}

// RemoveServerLink removes the link as DELETE
// /projects/{id}/server-links/{link_id} does: a link of another project is
// not found.
func (s *service) RemoveServerLink(ctx context.Context, projectID, linkID uuid.UUID) error {
	conn, err := s.serverSDK()
	if err != nil {
		return err
	}

	// GetLink reads the link's row only, not the sync state, so a link
	// whose copy of the server's line cannot be read can still be removed.
	if _, err := conn.GetLink(ctx, projectID, linkID); err != nil {
		return err
	}

	return conn.Unlink(ctx, linkID)
}

// withServerLinks sets the server links of each project, as the server's
// handlers do for GET /projects and GET /projects/{id}.
func (s *service) withServerLinks(ctx context.Context, projects ...*api.ProjectSummary) error {
	conn, err := s.serverSDK()
	if err != nil {
		return err
	}

	ids := make([]uuid.UUID, len(projects))
	for i, p := range projects {
		if ids[i], err = uuid.Parse(p.ID); err != nil {
			return fmt.Errorf("project id %q: %w", p.ID, err)
		}
	}

	links, err := conn.ProjectLinks(ctx, ids)
	if err != nil {
		return err
	}

	for i, p := range projects {
		p.ServerLinks = apiconv.ProjectServerLinks(links[ids[i]])
	}

	return nil
}
