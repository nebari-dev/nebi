package core_test

import (
	"encoding/json"
	"testing"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/server/core"
)

// entries returns the audit entries, oldest first, and among entries of
// the same time in action and target order.
func entries(t *testing.T, db *gorm.DB) []core.AuditEntry {
	t.Helper()
	var es []core.AuditEntry
	if err := db.Order("at, action, target_name").Find(&es).Error; err != nil {
		t.Fatal(err)
	}
	return es
}

// actions returns the actions of es, in order.
func actions(es []core.AuditEntry) []string {
	out := make([]string, len(es))
	for i, e := range es {
		out[i] = e.Action + " " + e.TargetName
	}
	return out
}

// detailsOf decodes an entry's details, which must be a JSON object.
func detailsOf(t *testing.T, e core.AuditEntry) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Details), &m); err != nil || m == nil {
		t.Fatalf("details of %s are not a JSON object: %q (%v)", e.Action, e.Details, err)
	}
	return m
}

// count counts the rows of model's table that match where.
func count(t *testing.T, db *gorm.DB, model any, where ...any) int64 {
	t.Helper()
	q := db.Model(model)
	if len(where) > 0 {
		q = q.Where(where[0], where[1:]...)
	}
	var n int64
	if err := q.Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}
