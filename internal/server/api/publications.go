package api

import (
	"context"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The publication records of a project
// (https://github.com/nebari-dev/nebi/issues/733, "Publication records"):
// what clients report, stored as they report it.

// ListPublications returns a page of the project's publication records,
// in reference order.
func (h *handlers) ListPublications(ctx context.Context, req apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	page, err := h.core.ListPublications(ctx, caller, id, pageRequest(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	pubs, err := pageItems(page, func(p core.Publication) (apigen.Publication, error) { return toPublication(p), nil })
	if err != nil {
		return nil, err
	}
	return apigen.ListPublications200JSONResponse{Publications: pubs, NextCursor: page.NextCursor}, nil
}

// SetPublication sets the record of a reference on a version, or moves it
// there.
func (h *handlers) SetPublication(ctx context.Context, req apigen.SetPublicationRequestObject) (apigen.SetPublicationResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	w, err := h.core.SetPublication(ctx, caller, id, core.SetPublicationRequest{
		VersionID:      req.Body.VersionID,
		PublicationRef: core.PublicationRef{Host: req.Body.Host, Repository: req.Body.Repository, Tag: req.Body.Tag},
		Digest:         req.Body.Digest,
	})
	if err != nil {
		return nil, err
	}
	return apigen.SetPublication200JSONResponse(toPublication(w.Publication)), nil
}

// DeletePublication removes the record of a reference. It answers 204
// also when there is no such record.
func (h *handlers) DeletePublication(ctx context.Context, req apigen.DeletePublicationRequestObject) (apigen.DeletePublicationResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	ref := core.PublicationRef{Host: req.Params.Host, Repository: req.Params.Repository, Tag: req.Params.Tag}
	if _, err := h.core.RemovePublication(ctx, caller, id, ref); err != nil {
		return nil, err
	}
	return apigen.DeletePublication204Response{}, nil
}

// toPublication is a publication record as a response names it.
func toPublication(p core.Publication) apigen.Publication {
	return apigen.Publication{
		Host:       p.Host,
		Repository: p.Repository,
		Tag:        p.Tag,
		Digest:     p.Digest,
		VersionID:  p.VersionID,
		ReportedBy: userRef(p.ReportedBy),
		ReportedAt: p.ReportedAt,
	}
}
