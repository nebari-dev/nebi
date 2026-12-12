package server

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
)

// TestVersionRejectedCarriesReason: each refusal of a pushed version by the
// server is a *VersionRejectedError naming the version, the reason and, for
// a creation time, the server's clock, and still matches
// ErrVersionRejected.
func TestVersionRejectedCarriesReason(t *testing.T) {
	id := strings.Repeat("ab", 32)
	for code, want := range map[serverapi.ErrorCode]string{
		serverapi.ErrorCodeVersionIDMismatch:   RejectedIDMismatch,
		serverapi.ErrorCodeInvalidVersion:      RejectedInvalidFiles,
		serverapi.ErrorCodeInvalidCreationTime: RejectedCreationTime,
	} {
		se := &ServerError{Host: "nebi.example", Status: http.StatusUnprocessableEntity, Code: string(code),
			Details: map[string]any{"server_time": "2026-12-11T10:00:00Z"}}
		err := versionRejected(fmt.Errorf("push: %w", se), id)
		var vr *VersionRejectedError
		if !errors.As(err, &vr) || !errors.Is(err, ErrVersionRejected) {
			t.Fatalf("%s: %v is no *VersionRejectedError", code, err)
		}
		if vr.VersionID != id || vr.Reason != want || vr.Host != "nebi.example" {
			t.Errorf("%s: %+v", code, vr)
		}
		if (want == RejectedCreationTime) != (vr.ServerTime == "2026-12-11T10:00:00Z") {
			t.Errorf("%s: server time %q", code, vr.ServerTime)
		}
		if !strings.HasPrefix(err.Error(), ErrVersionRejected.Error()+": nebi.example refused version abababa") {
			t.Errorf("%s: message %q", code, err)
		}
	}
	// The server's time is kept only when it is a time: an escape
	// sequence in it reaches no message.
	se := &ServerError{Host: "nebi.example", Status: http.StatusUnprocessableEntity, Code: string(serverapi.ErrorCodeInvalidCreationTime),
		Details: map[string]any{"server_time": "\x1b]0;pwned\x07"}}
	var vr *VersionRejectedError
	if err := versionRejected(se, id); !errors.As(err, &vr) || vr.ServerTime != "" || strings.ContainsAny(err.Error(), "\x1b\x07") ||
		!strings.Contains(err.Error(), "five minutes after the server's clock; correct") {
		t.Errorf("a server time that is no time: %v", err)
	}
	if err := versionRejected(&ServerError{Status: http.StatusConflict, Code: "not_latest"}, id); err != nil {
		t.Errorf("a 409 is no rejected version: %v", err)
	}
}

// TestConcurrentErrorsMatchErrConcurrentChange: the internal errors that
// mean another write got there first match ErrConcurrentChange, keep their
// own message and still match themselves.
func TestConcurrentErrorsMatchErrConcurrentChange(t *testing.T) {
	for _, e := range []error{errLinkExists, errCopyChanged, errLineChanged, errRebaseLineChanged} {
		err := fmt.Errorf("%w: detail", e)
		if !errors.Is(err, ErrConcurrentChange) || !errors.Is(err, e) {
			t.Errorf("%v does not match ErrConcurrentChange and itself", err)
		}
		if errors.Is(err, ErrNotLinked) {
			t.Errorf("%v matches ErrNotLinked", err)
		}
	}
	if errors.Is(errCopyChanged, errLineChanged) {
		t.Error("errCopyChanged matches errLineChanged")
	}
}

// rejectedHere turns sdk/local's refusal of a version from the server
// into the rejected-version error with the version's ID, as a pull, a
// rebase and an import return it, and leaves any other error as it is.
func TestRejectedHere(t *testing.T) {
	id := strings.Repeat("ab", 32)
	var vr *VersionRejectedError
	err := rejectedHere(fmt.Errorf("recording: %w", &local.VersionIDMismatchError{VersionID: id}))
	if !errors.As(err, &vr) || vr.VersionID != id || vr.Reason != RejectedIDMismatch || vr.Host != "" || !strings.Contains(err.Error(), local.ShortID(id)) {
		t.Fatalf("rejectedHere = %v", err)
	}
	other := fmt.Errorf("recording: %w", local.ErrBaseNotLatest)
	if got := rejectedHere(other); got != other {
		t.Fatalf("rejectedHere(other) = %v", got)
	}
}
