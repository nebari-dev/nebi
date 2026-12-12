package server

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// A not_latest refusal whose base is not in the server's line lists the
// line from its first version, which this machine may have. When the copy
// cannot be refreshed after the refusal, the NotLatestError lists only the
// versions that are not here, and counts the others out; the count is an
// upper bound, and the message says so, when the refusal counted versions
// it did not list. A refusal that lists none that are missing here is
// ErrNotLatest with no list.
func TestPushNotLatestLeavesOutVersionsHere(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		// listed is how many of the server's line (v1, b2, b3) the refusal
		// lists, and count its missing_count.
		listed, count int
		missing       int // versions in NotLatestError.Missing; 0 for no NotLatestError
		wantCount     int
		atMost        bool
		message       string
	}{
		{"every version listed", 3, 3, 2, 2, false, "has 2 versions this machine does not have"},
		{"more counted than listed", 2, 5, 1, 4, true, "has up to 4 versions this machine does not have"},
		{"only versions here listed", 1, 3, 0, 0, false, "has no version this machine lacks among those it named"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newPushHarness(t)
			p, v1, serverID := h.linkedProject("demo", "python >=3.12")
			h.createVersion(p, "python >=3.12", "numpy >=2")
			var line []apigen.Version
			h.onPush(http.MethodPost, "/versions", 1, func(*http.Request) {
				b2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "")
				b3 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.14"), "")
				h.fake.mu.Lock()
				first := h.fake.projects[serverID].line[0].Version
				h.fake.mu.Unlock()
				line = []apigen.Version{first, b2.Version, b3.Version}
				// The refresh after the refusal fails.
				h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
					if op == "listTags" {
						return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
					}
					return nil
				})
			})
			h.ts.stub.PushVersionFunc = func(context.Context, apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error) {
				r := refusal{status: http.StatusConflict, code: apigen.ErrorCodeNotLatest, details: map[string]any{
					"latest_version_id": line[2].ID, "base_in_line": false, "missing": line[:tc.listed], "missing_count": tc.count,
				}}
				return apigen.PushVersiondefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
			}
			err := h.pushNow(PushRequest{ProjectID: p.ID}, nil)
			h.net.onRequest(nil)
			if line[0].ID != v1.ID {
				t.Fatal("the line does not start with v1")
			}
			if !errors.Is(err, ErrNotLatest) || !strings.Contains(err.Error(), tc.message) {
				t.Fatalf("push = %v, want ErrNotLatest saying %q", err, tc.message)
			}
			var nl *NotLatestError
			if tc.missing == 0 {
				if errors.As(err, &nl) {
					t.Fatalf("a NotLatestError %+v with no version missing here", nl)
				}
				return
			}
			if !errors.As(err, &nl) || len(nl.Missing) != tc.missing || nl.MissingCount != tc.wantCount || nl.MissingCountAtMost != tc.atMost {
				t.Fatalf("NotLatestError %+v", nl)
			}
			for _, m := range nl.Missing {
				if m.ID == v1.ID {
					t.Fatal("the error lists v1, which is here")
				}
			}
		})
	}
}
