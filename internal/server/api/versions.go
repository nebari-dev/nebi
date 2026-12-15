package api

import (
	"context"
	"fmt"
	"regexp"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The first push and the line of versions of a project
// (https://github.com/nebari-dev/nebi/issues/733, "Server endpoints").

// CreateProject is the first push: it creates the project with its first
// version. It answers 201 with the project, or 200 when the same first
// push was sent before and changed nothing.
func (h *handlers) CreateProject(ctx context.Context, req apigen.CreateProjectRequestObject) (apigen.CreateProjectResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	res, err := h.core.CreateProject(ctx, caller, core.CreateProjectRequest{
		Name:    req.Body.Name,
		Version: pushedVersion(req.Body.Version),
	})
	if err != nil {
		return nil, err
	}
	p, err := projectOfFirstPush(res)
	if err != nil {
		return nil, err
	}
	if !res.Created {
		return apigen.CreateProject200JSONResponse(p), nil
	}
	return apigen.CreateProject201JSONResponse(p), nil
}

// ListVersions returns a page of the project's line, first version first,
// optionally only the versions after one.
func (h *handlers) ListVersions(ctx context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	lr := core.ListVersionsRequest{Page: pageRequest(req.Params.Limit, req.Params.Cursor)}
	if req.Params.After != nil {
		if err := checkVersionID("after", *req.Params.After); err != nil {
			return nil, err
		}
		lr.After = *req.Params.After
	}
	page, err := h.core.ListVersions(ctx, caller, id, lr)
	if err != nil {
		return nil, err
	}
	versions, err := pageItems(page, func(v core.VersionSummary) (apigen.Version, error) { return toVersion(v), nil })
	if err != nil {
		return nil, err
	}
	return apigen.ListVersions200JSONResponse{Versions: versions, NextCursor: page.NextCursor}, nil
}

// GetVersion returns one version of the line with its files.
func (h *handlers) GetVersion(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	if err := checkVersionID("version", req.Version); err != nil {
		return nil, err
	}
	v, err := h.core.GetVersion(ctx, caller, id, req.Version)
	if err != nil {
		return nil, err
	}
	s := toVersion(v.VersionSummary)
	return apigen.GetVersion200JSONResponse{
		ID:            s.ID,
		BaseVersionID: s.BaseVersionID,
		ContentHash:   s.ContentHash,
		Author:        s.Author,
		Description:   s.Description,
		CreatedAt:     s.CreatedAt,
		PushedBy:      s.PushedBy,
		PushedAt:      s.PushedAt,
		Manifest:      v.Manifest,
		Lock:          v.Lock,
	}, nil
}

// PushVersion pushes one version onto the line. It answers 201 with the
// version, or 200 when the version was already in the line.
func (h *handlers) PushVersion(ctx context.Context, req apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	res, err := h.core.PushVersion(ctx, caller, id, pushedVersion(*req.Body))
	if err != nil {
		return nil, err
	}
	if !res.Created {
		return apigen.PushVersion200JSONResponse(toVersion(res.Version)), nil
	}
	return apigen.PushVersion201JSONResponse(toVersion(res.Version)), nil
}

// versionIDPattern is the form of a version ID: the spec's VersionID.
var versionIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// checkVersionID refuses a path or query parameter that is not a version
// ID with a 422 invalid_parameter for name. The generated code does not
// check the spec's patterns.
func checkVersionID(name, value string) error {
	if !versionIDPattern.MatchString(value) {
		return &core.InvalidParameterError{Name: name, Value: value, Reason: "not a version ID, 64 lowercase hex characters"}
	}
	return nil
}

// pushedVersion is the version a push or a first push sends.
func pushedVersion(v apigen.PushVersionRequest) core.PushedVersion {
	pubs := make([]core.ReportedPublication, len(v.Publications))
	for i, p := range v.Publications {
		pubs[i] = core.ReportedPublication{
			PublicationRef: core.PublicationRef{Host: p.Host, Repository: p.Repository, Tag: p.Tag},
			Digest:         p.Digest,
		}
	}
	return core.PushedVersion{
		ID:            v.ID,
		BaseVersionID: v.BaseVersionID,
		ContentHash:   v.ContentHash,
		Author:        v.Author,
		Description:   v.Description,
		CreatedAt:     v.CreatedAt,
		Manifest:      v.Manifest,
		Lock:          v.Lock,
		Publications:  pubs,
	}
}

// toVersion is a version as a response names it, without its files.
func toVersion(v core.VersionSummary) apigen.Version {
	return apigen.Version{
		ID:            v.ID,
		BaseVersionID: v.BaseVersionID,
		ContentHash:   v.ContentHash,
		Author:        v.Author,
		Description:   v.Description,
		CreatedAt:     v.CreatedAt,
		PushedBy:      userRef(v.PushedBy),
		PushedAt:      v.PushedAt,
	}
}

// projectOfFirstPush is the project a first push answers.
func projectOfFirstPush(res *core.CreatedProject) (apigen.Project, error) {
	owners, err := ownerSubjects(res.Owners)
	if err != nil {
		return apigen.Project{}, fmt.Errorf("project %s: %w", res.Project.ID, err)
	}
	return apigen.Project{
		ID:     res.Project.ID.String(),
		Name:   res.Project.Name,
		Owners: owners,
		Role:   apigen.Role(res.Role),
		LatestVersion: apigen.VersionRef{
			ID:          res.Latest.ID,
			Description: res.Latest.Description,
			PushedBy:    userRef(res.Latest.PushedBy),
			PushedAt:    res.Latest.PushedAt,
		},
		VersionCount: res.VersionCount,
		CreatedAt:    res.Project.CreatedAt.UTC(),
	}, nil
}
