package server

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

// A request whose client went away is not a server error, whichever of the
// two errors its database work ends with. The same errors on a live request
// are.
func TestCancelled(t *testing.T) {
	live := httptest.NewRequest(http.MethodGet, "/api/v1/projects", nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	gone := live.WithContext(ctx)

	txDone := fmt.Errorf("listing projects: %w", sql.ErrTxDone)
	ctxDone := fmt.Errorf("listing projects: %w", context.Canceled)
	for _, tc := range []struct {
		name string
		req  *http.Request
		err  error
		want bool
	}{
		{"gone, context error", gone, ctxDone, true},
		{"gone, transaction rolled back", gone, txDone, true},
		{"gone, another error", gone, errors.New("disk full"), false},
		{"live, context error", live, ctxDone, false},
		{"live, transaction rolled back", live, txDone, false},
	} {
		if got := cancelled(tc.req, tc.err); got != tc.want {
			t.Errorf("%s: cancelled = %v, want %v", tc.name, got, tc.want)
		}
	}
}
