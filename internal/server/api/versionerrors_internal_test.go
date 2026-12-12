package api

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// TestUnwritableDetailsAreAnInternalError checks that a refusal whose
// details cannot be written as JSON is answered as a 500 whose cause is
// logged, and not as the refusal with its details dropped.
func TestUnwritableDetailsAreAnInternalError(t *testing.T) {
	yearMinusOne := time.Date(-1, time.December, 31, 23, 0, 0, 0, time.UTC)
	id := strings.Repeat("a", 64)
	for _, err := range []error{
		&core.NotLatestError{
			LatestVersionID: id,
			Missing:         []core.VersionSummary{{ID: id, CreatedAt: yearMinusOne, PushedAt: time.Now()}},
			MissingCount:    1,
		},
		&core.CreationTimeError{CreatedAt: time.Now(), ServerTime: yearMinusOne},
	} {
		e := toAPIError(err)
		if e.status != http.StatusInternalServerError || e.code != apigen.ErrorCodeInternalError {
			t.Errorf("%T: %d %s, want 500 internal_error", err, e.status, e.code)
		}
		if !errors.Is(e.cause, err) {
			t.Errorf("%T: the cause %v does not hold the refusal", err, e.cause)
		}
	}
}
