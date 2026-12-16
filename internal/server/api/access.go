package api

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// Access to a project, and finding someone to give it to
// (https://github.com/nebari-dev/nebi/issues/742, "Sharing on the
// server"). core checks who may do what ("Checks in core"): these handlers
// read the request, call one function of core and map its answer.

// ListAccess returns the project's shares and the caller's role on it.
func (h *handlers) ListAccess(ctx context.Context, req apigen.ListAccessRequestObject) (apigen.ListAccessResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	list, err := h.core.ListAccess(ctx, caller, id)
	if err != nil {
		return nil, err
	}
	out, err := toAccessList(id, list)
	if err != nil {
		return nil, err
	}
	return apigen.ListAccess200JSONResponse(out), nil
}

// toAccessList is the body of GET /projects/{id}/access.
func toAccessList(id uuid.UUID, list *core.AccessList) (apigen.AccessList, error) {
	role, err := specRole(list.Role)
	if err != nil {
		return apigen.AccessList{}, fmt.Errorf("project %s: the caller's %w", id, err)
	}
	shares := make([]apigen.Share, 0, len(list.Shares))
	for _, s := range list.Shares {
		sh, err := toShare(s)
		if err != nil {
			return apigen.AccessList{}, fmt.Errorf("project %s: %w", id, err)
		}
		shares = append(shares, sh)
	}
	return apigen.AccessList{Role: role, Shares: shares}, nil
}

// toAccessWrite is the body of a PUT or a DELETE of a share: share is
// false for a DELETE, whose answer names none.
func toAccessWrite(id uuid.UUID, w *core.AccessWrite, share bool) (apigen.AccessWriteResult, error) {
	out := apigen.AccessWriteResult{Changed: w.Changed}
	if share {
		sh, err := toShare(w.Share)
		if err != nil {
			return out, fmt.Errorf("project %s: %w", id, err)
		}
		out.Share = &sh
	}
	if w.PreviousRole != "" {
		previous, err := specRole(w.PreviousRole)
		if err != nil {
			return out, fmt.Errorf("project %s: the previous %w", id, err)
		}
		out.PreviousRole = &previous
	}
	if w.Access != nil {
		access, err := toAccessList(id, w.Access)
		if err != nil {
			return out, err
		}
		out.Access = &access
	}
	return out, nil
}

// SetAccess gives the subject a role, or changes it.
func (h *handlers) SetAccess(ctx context.Context, req apigen.SetAccessRequestObject) (apigen.SetAccessResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	subjectID, err := parseID("subject_id", req.SubjectID)
	if err != nil {
		return nil, err
	}
	w, err := h.core.SetAccess(ctx, caller, id, string(req.Kind), subjectID, core.Role(req.Body.Role))
	if err != nil {
		return nil, err
	}
	out, err := toAccessWrite(id, w, true)
	if err != nil {
		return nil, err
	}
	return apigen.SetAccess200JSONResponse(out), nil
}

// RemoveAccess removes the subject's share, and answers the project's
// access after it. A subject with no share is no error.
func (h *handlers) RemoveAccess(ctx context.Context, req apigen.RemoveAccessRequestObject) (apigen.RemoveAccessResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	id, err := parseID("id", req.ID)
	if err != nil {
		return nil, err
	}
	subjectID, err := parseID("subject_id", req.SubjectID)
	if err != nil {
		return nil, err
	}
	w, err := h.core.RemoveAccess(ctx, caller, id, string(req.Kind), subjectID)
	if err != nil {
		return nil, err
	}
	out, err := toAccessWrite(id, w, false)
	if err != nil {
		return nil, err
	}
	return apigen.RemoveAccess200JSONResponse(out), nil
}

// SearchUsers returns a page of the users whose username holds the search.
func (h *handlers) SearchUsers(ctx context.Context, req apigen.SearchUsersRequestObject) (apigen.SearchUsersResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	page, err := h.core.SearchUsers(ctx, caller, searchRequest(req.Params.Search, req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	users, err := pageItems(page, func(u core.UserRef) (apigen.UserRef, error) { return userRef(u), nil })
	if err != nil {
		return nil, err
	}
	return apigen.SearchUsers200JSONResponse{Users: users, NextCursor: page.NextCursor}, nil
}

// SearchGroups returns a page of the groups whose name holds the search.
func (h *handlers) SearchGroups(ctx context.Context, req apigen.SearchGroupsRequestObject) (apigen.SearchGroupsResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	page, err := h.core.SearchGroups(ctx, caller, searchRequest(req.Params.Search, req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	groups, err := pageItems(page, func(g core.GroupRef) (apigen.GroupRef, error) {
		return apigen.GroupRef{ID: g.ID.String(), Name: g.Name}, nil
	})
	if err != nil {
		return nil, err
	}
	return apigen.SearchGroups200JSONResponse{Groups: groups, NextCursor: page.NextCursor}, nil
}

// searchRequest is the core.SearchRequest of a search's parameters.
func searchRequest(search *apigen.Search, limit *apigen.Limit, cursor *apigen.Cursor) core.SearchRequest {
	req := core.SearchRequest{Page: pageRequest(limit, cursor)}
	if search != nil {
		req.Search = *search
	}
	return req
}

// specRole is a role of core as the spec names it. A role the spec does
// not have is a server bug.
func specRole(r core.Role) (apigen.Role, error) {
	role := apigen.Role(r)
	if !role.Valid() {
		return "", fmt.Errorf("role %q is not one of the spec", r)
	}
	return role, nil
}

// toSubject is a user or a group as a share or the owners of a project
// name it. A kind the spec does not have is a server bug.
func toSubject(s core.Subject) (apigen.Subject, error) {
	kind := apigen.SubjectKind(s.Kind)
	if !kind.Valid() {
		return apigen.Subject{}, fmt.Errorf("the subject %s has the kind %q, which is not one of the spec", s.ID, s.Kind)
	}
	return apigen.Subject{Kind: kind, ID: s.ID.String(), Name: s.Name}, nil
}

// toShare is a share as a response names it.
func toShare(s core.Share) (apigen.Share, error) {
	subject, err := toSubject(s.Subject)
	if err != nil {
		return apigen.Share{}, err
	}
	role, err := specRole(s.Role)
	if err != nil {
		return apigen.Share{}, fmt.Errorf("the share of %s %s: %w", s.Subject.Kind, s.Subject.ID, err)
	}
	return apigen.Share{Subject: subject, Role: role, GivenBy: userRef(s.GivenBy), GivenAt: s.GivenAt.UTC()}, nil
}

// ownerSubjects are a project's owners, users and groups, as a response
// names them.
func ownerSubjects(owners []core.Subject) ([]apigen.Subject, error) {
	out := make([]apigen.Subject, len(owners))
	for i, o := range owners {
		s, err := toSubject(o)
		if err != nil {
			return nil, err
		}
		out[i] = s
	}
	return out, nil
}

// subjectNotFoundDetails are the details of a 404 not_found for a user or
// a group the server does not have: a SubjectNotFoundDetails.
func subjectNotFoundDetails(err error) (map[string]any, error) {
	var s *core.SubjectNotFoundError
	if !errors.As(err, &s) {
		return nil, nil
	}
	return detailsOf(apigen.SubjectNotFoundDetails{SubjectKind: apigen.SubjectKind(s.Kind), SubjectID: s.ID.String()})
}
