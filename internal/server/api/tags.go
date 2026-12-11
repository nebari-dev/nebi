package api

import (
	"context"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The tags of a project (https://github.com/nebari-dev/nebi/issues/733,
// "Tags"): each write is a compare and set in core.

// ListTags returns a page of the project's tags, in name order.
func (h *handlers) ListTags(ctx context.Context, req apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	page, err := h.core.ListTags(ctx, caller, id, pageRequest(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	tags, err := pageItems(page, func(t core.Tag) (apigen.Tag, error) { return toTag(t), nil })
	if err != nil {
		return nil, err
	}
	return apigen.ListTags200JSONResponse{Tags: tags, NextCursor: page.NextCursor}, nil
}

// SetTag sets the tag on a version, or moves it there.
func (h *handlers) SetTag(ctx context.Context, req apigen.SetTagRequestObject) (apigen.SetTagResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	w, err := h.core.SetTag(ctx, caller, id, core.SetTagRequest{
		Name:              req.Tag,
		VersionID:         req.Body.VersionID,
		ExpectedVersionID: req.Body.ExpectedVersionID,
		Overwrite:         req.Body.Overwrite,
	})
	if err != nil {
		return nil, err
	}
	t := toTag(w.Tag)
	return apigen.SetTag200JSONResponse{
		Name:              t.Name,
		VersionID:         t.VersionID,
		UpdatedBy:         t.UpdatedBy,
		UpdatedAt:         t.UpdatedAt,
		Changed:           w.Changed,
		PreviousVersionID: w.PreviousVersionID,
	}, nil
}

// DeleteTag removes the tag. It answers 204 also when there is no such
// tag.
func (h *handlers) DeleteTag(ctx context.Context, req apigen.DeleteTagRequestObject) (apigen.DeleteTagResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	rr := core.RemoveTagRequest{Name: req.Tag, ExpectedVersionID: req.Params.ExpectedVersionID}
	if rr.ExpectedVersionID != nil {
		if err := checkVersionID("expected_version_id", *rr.ExpectedVersionID); err != nil {
			return nil, err
		}
	}
	if req.Params.Overwrite != nil {
		rr.Overwrite = *req.Params.Overwrite
	}
	if _, err := h.core.RemoveTag(ctx, caller, id, rr); err != nil {
		return nil, err
	}
	return apigen.DeleteTag204Response{}, nil
}

// toTag is a tag as a response names it.
func toTag(t core.Tag) apigen.Tag {
	return apigen.Tag{Name: t.Name, VersionID: t.VersionID, UpdatedBy: userRef(t.UpdatedBy), UpdatedAt: t.UpdatedAt}
}
