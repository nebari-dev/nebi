package api

import (
	"context"
	"fmt"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// ListProjects returns a page of the projects the caller can view. core
// decides which, and the caller's role on each.
func (h *handlers) ListProjects(ctx context.Context, req apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	page, err := h.core.ListProjects(ctx, caller, pageRequest(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	projects, err := pageItems(page, projectResponse)
	if err != nil {
		return nil, err
	}
	return apigen.ListProjects200JSONResponse{Projects: projects, NextCursor: page.NextCursor}, nil
}

// GetProject returns one project, in the shape of a list entry. core
// refuses a caller who cannot view it.
func (h *handlers) GetProject(ctx context.Context, req apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	entry, err := h.core.GetProject(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	p, err := projectResponse(*entry)
	if err != nil {
		return nil, err
	}
	return apigen.GetProject200JSONResponse(p), nil
}

// DeleteProject deletes a project for good. core refuses a caller who is
// neither an owner nor an admin.
func (h *handlers) DeleteProject(ctx context.Context, req apigen.DeleteProjectRequestObject) (apigen.DeleteProjectResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	if err := h.core.DeleteProject(ctx, caller, id); err != nil {
		return nil, err
	}
	return apigen.DeleteProject204Response{}, nil
}

// projectResponse is a project as the list and GET /projects/{id} return
// it. Its users are UserRefs, with no email, and its owners users and
// groups (https://github.com/nebari-dev/nebi/issues/742).
func projectResponse(e core.ProjectEntry) (apigen.Project, error) {
	role := apigen.Role(e.Role)
	if !role.Valid() {
		return apigen.Project{}, fmt.Errorf("project %s: the role %q is not one of the spec", e.Project.ID, e.Role)
	}
	owners, err := ownerSubjects(e.Owners)
	if err != nil {
		return apigen.Project{}, fmt.Errorf("project %s: %w", e.Project.ID, err)
	}
	return apigen.Project{
		ID:     e.Project.ID.String(),
		Name:   e.Project.Name,
		Owners: owners,
		Role:   role,
		LatestVersion: apigen.VersionRef{
			ID:          e.LatestVersion.ID,
			Description: e.LatestVersion.Description,
			PushedBy:    userRef(e.LatestVersion.PushedBy),
			PushedAt:    e.LatestVersion.PushedAt.UTC(),
		},
		VersionCount: e.VersionCount,
		CreatedAt:    e.Project.CreatedAt.UTC(),
	}, nil
}
