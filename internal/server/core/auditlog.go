package core

import (
	"context"
	"encoding/json"
	"time"

	"github.com/google/uuid"
)

// AuditRecord is an audit entry as the log is read: its actor is a
// UserRef.
type AuditRecord struct {
	ID         uuid.UUID
	At         time.Time
	Actor      UserRef
	Action     Action
	TargetKind string
	TargetID   string
	TargetName string
	// Details is the entry's details, a JSON object.
	Details json.RawMessage
}

// auditList names the cursors of AuditLog.
const auditList = "audit_log"

// AuditLog returns a page of the audit log, newest first. It is for
// admins only: ErrForbidden for anyone else.
func (s *Service) AuditLog(ctx context.Context, caller Caller, req PageRequest) (Page[AuditRecord], error) {
	if err := requireAdmin(caller); err != nil {
		return Page[AuditRecord]{}, err
	}
	q, err := parsePage(auditList, 2, req)
	if err != nil {
		return Page[AuditRecord]{}, err
	}
	db := s.db.WithContext(ctx)
	id := byteSort(db, "audit_entries.id")
	query := db.Table("audit_entries").
		Select("audit_entries.*, users.username AS actor_username").
		Joins("LEFT JOIN users ON users.id = audit_entries.actor_id")
	if q.after != nil {
		at, err := time.Parse(time.RFC3339Nano, q.after[0])
		if err != nil || !inTimeRange(at.UTC()) {
			return Page[AuditRecord]{}, q.invalidCursor()
		}
		afterID, err := uuid.Parse(q.after[1])
		if err != nil {
			return Page[AuditRecord]{}, q.invalidCursor()
		}
		at = utcMicro(at)
		// A row comparison, which the index on at answers as a range of
		// times; an OR of the two cases is a filter on every newer entry.
		query = query.Where("(audit_entries.at, "+id+") < (?, ?)", at, afterID.String())
	}
	var rows []struct {
		AuditEntry    `gorm:"embedded"`
		ActorUsername string
	}
	if err := query.Order("audit_entries.at DESC, " + id + " DESC").Limit(q.limit + 1).Scan(&rows).Error; err != nil {
		return Page[AuditRecord]{}, err
	}
	out := make([]AuditRecord, len(rows))
	for i, r := range rows {
		details := json.RawMessage(r.Details)
		if len(details) == 0 {
			details = json.RawMessage("{}")
		}
		out[i] = AuditRecord{
			ID:         r.ID,
			At:         r.At,
			Actor:      UserRef{ID: r.ActorID, Username: r.ActorUsername},
			Action:     Action(r.Action),
			TargetKind: r.TargetKind,
			TargetID:   r.TargetID,
			TargetName: r.TargetName,
			Details:    details,
		}
	}
	return page(q, out, func(r AuditRecord) []string {
		return []string{r.At.UTC().Format(time.RFC3339Nano), r.ID.String()}
	}), nil
}
