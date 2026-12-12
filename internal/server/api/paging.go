package api

import (
	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The paging rule of https://github.com/nebari-dev/nebi/issues/737: a list
// takes the spec's shared Limit and Cursor parameters and returns
// next_cursor, empty on the last page. core checks the limit and the
// cursor, and its *core.InvalidParameterError is a 422 invalid_parameter
// with the parameter and its value in details (coreErrors). A limit that
// is not a number is refused the same way before the handler runs
// (errorWriter.paramError).
//
// A list handler is:
//
//	page, err := h.core.Something(ctx, caller, pageRequest(req.Params.Limit, req.Params.Cursor))
//	if err != nil {
//		return nil, err
//	}
//	items, err := pageItems(page, toSomething)
//	...
//	return apigen.ListSomething200JSONResponse{Things: items, NextCursor: page.NextCursor}, nil

// pageRequest is the core.PageRequest of a list's limit and cursor. No
// limit is core.DefaultLimit, and no cursor the first page.
func pageRequest(limit *apigen.Limit, cursor *apigen.Cursor) core.PageRequest {
	req := core.PageRequest{Limit: limit}
	if cursor != nil {
		req.Cursor = *cursor
	}
	return req
}

// pageItems converts the items of a page with conv. The result is never
// nil, so an empty page is [] in the response, not null.
func pageItems[T, U any](p core.Page[T], conv func(T) (U, error)) ([]U, error) {
	out := make([]U, 0, len(p.Items))
	for _, item := range p.Items {
		u, err := conv(item)
		if err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, nil
}

// parseID parses a path or query parameter that is a UUID, such as a
// project ID. One that is not is a 422 invalid_parameter for name.
func parseID(name, value string) (uuid.UUID, error) {
	id, err := uuid.Parse(value)
	if err != nil {
		return uuid.Nil, &core.InvalidParameterError{Name: name, Value: value, Reason: "not a UUID"}
	}
	return id, nil
}

// userRef is a user as every response names one.
func userRef(u core.UserRef) apigen.UserRef {
	return apigen.UserRef{ID: u.ID.String(), Username: u.Username}
}
