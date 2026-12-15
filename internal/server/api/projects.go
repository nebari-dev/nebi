package api

import (
	"context"
	"fmt"

	"github.com/google/uuid"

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

// ownerRefs are a project's owners as the spec has them today: a list of
// UserRef. core gives a group Owner too
// (https://github.com/nebari-dev/nebi/issues/742, part 1), and the spec
// names it in part 2. Until then a project owned by a group is an
// internal error rather than a list that leaves the group out.
func ownerRefs(projectID uuid.UUID, owners []core.Subject) ([]apigen.UserRef, error) {
	out := make([]apigen.UserRef, len(owners))
	for i, o := range owners {
		if o.Kind != core.SubjectUser {
			return nil, fmt.Errorf("project %s: the owner %s %s cannot be named in the spec's owners yet", projectID, o.Kind, o.ID)
		}
		out[i] = userRef(core.UserRef{ID: o.ID, Username: o.Name})
	}
	return out, nil
}

// projectResponse is a project as the list and GET /projects/{id} return
// it. Its users are UserRefs, with no email.
func projectResponse(e core.ProjectEntry) (apigen.Project, error) {
	role := apigen.Role(e.Role)
	if !role.Valid() {
		return apigen.Project{}, fmt.Errorf("project %s: the role %q is not one of the spec", e.Project.ID, e.Role)
	}
	owners, err := ownerRefs(e.Project.ID, e.Owners)
	if err != nil {
		return apigen.Project{}, err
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
