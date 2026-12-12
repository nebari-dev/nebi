package api

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// ListAuditEntries returns a page of the audit log, newest first. core
// refuses a caller who is not an admin.
func (h *handlers) ListAuditEntries(ctx context.Context, req apigen.ListAuditEntriesRequestObject) (apigen.ListAuditEntriesResponseObject, error) {
	caller, err := callerFrom(ctx)
	if err != nil {
		return nil, err
	}
	page, err := h.core.AuditLog(ctx, caller, pageRequest(req.Params.Limit, req.Params.Cursor))
	if err != nil {
		return nil, err
	}
	entries, err := pageItems(page, auditEntry)
	if err != nil {
		return nil, err
	}
	return apigen.ListAuditEntries200JSONResponse{Entries: entries, NextCursor: page.NextCursor}, nil
}

func auditEntry(r core.AuditRecord) (apigen.AuditEntry, error) {
	details := map[string]any{}
	if err := json.Unmarshal(r.Details, &details); err != nil {
		return apigen.AuditEntry{}, fmt.Errorf("the details of audit entry %s: %w", r.ID, err)
	}
	if details == nil {
		details = map[string]any{}
	}
	return apigen.AuditEntry{
		ID:         r.ID.String(),
		At:         r.At,
		Actor:      userRef(r.Actor),
		Action:     string(r.Action),
		TargetKind: r.TargetKind,
		TargetID:   r.TargetID,
		TargetName: r.TargetName,
		Details:    details,
	}, nil
}
