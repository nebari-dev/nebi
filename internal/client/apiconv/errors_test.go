package apiconv

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

var (
	idA = strings.Repeat("a", 64)
	idB = strings.Repeat("b", 64)
)

func missing() []sdkserver.MissingVersion {
	at := time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	return []sdkserver.MissingVersion{{
		ServerVersion: sdkserver.ServerVersion{ID: idB, BaseVersionID: &idA, ContentHash: "sha-1", Author: "bob", Description: "Added seaborn",
			CreatedAt: at, PushedBy: "bob", PushedAt: at.Add(time.Minute)},
		Added: []string{"seaborn"},
	}}
}

// TestSyncErrorTable: every error of syncing a project maps to the status
// and code of the error table of https://github.com/nebari-dev/nebi/issues/733,
// and a failed job gets the same code and details as the response.
func TestSyncErrorTable(t *testing.T) {
	published := &local.VersionPublishedError{ProjectID: uuid.New(), VersionID: idA, Publications: []local.VersionPublication{
		{ID: uuid.New(), Host: "ghcr.io", Repository: "acme/demo", Tag: "v1", Digest: "sha256:00", Status: "published"},
	}}
	tests := []struct {
		err     error
		status  int
		code    string
		details any
	}{
		{fmt.Errorf("pull: %w", sdkserver.ErrNotLinked), http.StatusConflict, api.CodeNotLinked, nil},
		{&sdkserver.NotLatestError{Host: "nebi.example", LatestVersionID: idB, Missing: missing(), MissingCount: 3}, http.StatusConflict, api.CodeNotLatest,
			api.NotLatestDetails{Host: "nebi.example", LatestVersionID: idB, Missing: MissingVersions(missing()), MissingCount: 3}},
		{&sdkserver.DivergedError{Host: "nebi.example", LatestVersionID: idB, Unpushed: 2, Missing: missing()}, http.StatusConflict, api.CodeDiverged,
			api.DivergedDetails{Host: "nebi.example", LatestVersionID: idB, Unpushed: 2, Missing: MissingVersions(missing()), MissingCount: 1}},
		{&sdkserver.TagConflictError{Tags: []sdkserver.TagSync{{Name: "stable", State: sdkserver.TagConflict, VersionID: idA, ServerVersionID: idB}}},
			http.StatusConflict, api.CodeTagConflict,
			api.TagConflictDetails{Tags: []api.TagSync{{Name: "stable", State: "conflict", VersionID: idA, ServerVersionID: idB}}}},
		{sdkserver.ErrNothingToPush, http.StatusConflict, api.CodeNothingToPush, nil},
		{fmt.Errorf("%w: none", sdkserver.ErrNothingToRebase), http.StatusConflict, api.CodeNothingToRebase, nil},
		{fmt.Errorf("reset: %w", local.ErrVersionInstalled), http.StatusConflict, api.CodeVersionInstalled, nil},
		{&sdkserver.VersionRejectedError{VersionID: idA, Reason: sdkserver.RejectedCreationTime, Host: "nebi.example", ServerTime: "2026-12-11T10:00:00Z"},
			http.StatusUnprocessableEntity, api.CodeVersionRejected,
			api.VersionRejectedDetails{VersionID: idA, Reason: "creation_time", Host: "nebi.example", ServerTime: "2026-12-11T10:00:00Z"}},
		{fmt.Errorf("%w: %w", sdkserver.ErrVersionRejected, local.ErrVersionIDMismatch), http.StatusUnprocessableEntity, api.CodeVersionRejected,
			api.VersionRejectedDetails{Reason: "id_mismatch"}},
		{fmt.Errorf("pull: %w", &local.VersionIDMismatchError{VersionID: idA}), http.StatusUnprocessableEntity, api.CodeVersionRejected,
			api.VersionRejectedDetails{VersionID: idA, Reason: "id_mismatch"}},
		{fmt.Errorf("%w: name", sdkserver.ErrServerNameTaken), http.StatusConflict, api.CodeServerNameTaken, nil},
		{sdkserver.ErrServerProjectGone, http.StatusConflict, api.CodeServerProjectGone, nil},
		{sdkserver.ErrForbidden, http.StatusConflict, api.CodeServerDenied, nil},
		{&local.BusyError{ProjectID: uuid.Nil}, http.StatusConflict, api.CodeProjectBusy, map[string]any{"project_id": uuid.Nil.String(), "job_ids": []string{}}},
		{fmt.Errorf("delete: %w", local.ErrVersionOnServer), http.StatusConflict, api.CodeVersionOnServer, nil},
		{published, http.StatusConflict, api.CodeVersionPublished, api.VersionPublishedDetails{VersionID: idA, Publications: []api.VersionPublication{{
			ID: published.Publications[0].ID.String(), Host: "ghcr.io", Repository: "acme/demo", Tag: "v1", Digest: "sha256:00", Status: "published"}}}},
		{local.ErrVersionNotHead, http.StatusConflict, api.CodeVersionNotHead, nil},
		{local.ErrOnlyVersion, http.StatusConflict, api.CodeOnlyVersion, nil},
		{&sdkserver.VersionServerOnlyError{VersionID: idB}, http.StatusConflict, api.CodeVersionServerOnly, map[string]any{"version_id": idB}},
		{sdkserver.ErrConcurrentChange, http.StatusConflict, api.CodeConcurrentChange, nil},
		{fmt.Errorf("tag: %w", local.ErrTagChanged), http.StatusConflict, api.CodeConcurrentChange, nil},
		{fmt.Errorf("pull: %w", local.ErrBaseNotLatest), http.StatusConflict, api.CodeConcurrentChange, nil},
		{fmt.Errorf("rebase again: %w", local.ErrRebaseMismatch), http.StatusConflict, api.CodeConcurrentChange, nil},
		{fmt.Errorf("refresh: %w", sdkserver.ErrNotConnected), http.StatusConflict, api.CodeNotConnected, nil},
		{fmt.Errorf("refresh: %w", sdkserver.ErrUnreachable), http.StatusBadGateway, api.CodeServerUnreachable, nil},
		{fmt.Errorf("refresh: %w", sdkserver.ErrAuthExpired), http.StatusConflict, api.CodeServerAuthExpired, nil},
		{&sdkserver.ServerError{Host: "nebi.example", Status: 500, Code: "internal_error"}, http.StatusBadGateway, api.CodeServerError,
			map[string]any{"host": "nebi.example", "status": 500, "server_code": "internal_error"}},
	}
	for _, tt := range tests {
		t.Run(tt.code, func(t *testing.T) {
			status, body, ok := ErrorBody(tt.err)
			if !ok || status != tt.status || body.Code != tt.code || body.Message != tt.err.Error() {
				t.Fatalf("ErrorBody(%v) = %d %+v %v, want %d %s", tt.err, status, body, ok, tt.status, tt.code)
			}
			want := map[string]any{}
			if tt.details != nil {
				want = roundTrip(t, tt.details)
			}
			if got := roundTrip(t, body.Details); !reflect.DeepEqual(got, want) {
				t.Errorf("details %v, want %v", got, want)
			}
			code, raw := JobError(tt.err)
			if code != tt.code {
				t.Errorf("JobError code %q, want %q", code, tt.code)
			}
			if tt.details == nil != (raw == nil) {
				t.Fatalf("JobError details %s, want %v", raw, tt.details)
			}
			if raw != nil {
				var got map[string]any
				if err := json.Unmarshal(raw, &got); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("JobError details %s, want %v", raw, want)
				}
			}
		})
	}
}

// TestFieldError: a refused field of a request is invalid_request with the
// field in the details; any other invalid_request has no details.
func TestFieldError(t *testing.T) {
	status, body, ok := ErrorBody(fmt.Errorf("create: %w", &local.FieldError{Field: "description", Reason: "a new version needs a description"}))
	if !ok || status != http.StatusUnprocessableEntity || body.Code != api.CodeInvalidRequest ||
		!reflect.DeepEqual(body.Details, map[string]any{"field": "description"}) || !strings.Contains(body.Message, "needs a description") {
		t.Errorf("ErrorBody = %d %+v %t, want 422 invalid_request with field description", status, body, ok)
	}

	_, body, _ = ErrorBody(fmt.Errorf("%w: a version ID is required", local.ErrInvalidRequest))
	if body.Code != api.CodeInvalidRequest || len(body.Details) != 0 {
		t.Errorf("ErrorBody = %+v, want invalid_request with no details", body)
	}
}

// pixiFailure stands for the error sdk/exec returns when pixi ran and
// failed.
type pixiFailure struct{}

func (pixiFailure) Error() string    { return "No candidates were found for foo (exit status 1)" }
func (pixiFailure) PixiFailed() bool { return true }

// TestJobErrorCodes: the failures of jobs that have a known cause carry a
// code: pixi failing to lock or install, and each cause of a failed
// publish or unpublish target, which wraps the target's error.
func TestJobErrorCodes(t *testing.T) {
	tests := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: %w", local.ErrLockFailed, pixiFailure{}), api.CodeLockFailed},
		{fmt.Errorf("%w: %w", local.ErrInstallFailed, pixiFailure{}), api.CodeInstallFailed},
		{fmt.Errorf("%w: checking: %w", local.ErrLockCheckFailed, errors.New("boom")), api.CodeLockCheckFailed},
		{fmt.Errorf("publish failed for ghcr (auth_failed), quay (unreachable): %w", fmt.Errorf("%w: 401", registry.ErrAuthFailed)), api.CodeRegistryAuthFailed},
		{fmt.Errorf("publish failed for quay (unreachable): %w", registry.ErrUnreachable), api.CodeRegistryUnreachable},
		{fmt.Errorf("publish failed for quay (denied): %w", registry.ErrDenied), api.CodeRegistryDenied},
		{fmt.Errorf("publish failed for quay (tag_exists): %w (sha256:00)", registry.ErrTagExists), api.CodeTagExists},
		{fmt.Errorf("publish failed for quay (registry_removed): %w", registry.ErrRegistryRemoved), api.CodeRegistryRemoved},
		{fmt.Errorf("unpublish_unsupported: %w: %w", registry.ErrUnpublishUnsupported, registry.ErrDeleteUnsupported), api.CodeUnpublishUnsupported},
	}
	for _, tt := range tests {
		if code, _ := JobError(tt.err); code != tt.code {
			t.Errorf("JobError(%v) = %q, want %q", tt.err, code, tt.code)
		}
	}
}

// TestJobErrorUnknown: an error with no mapping has no code, in a job as in
// a response.
func TestJobErrorUnknown(t *testing.T) {
	if code, raw := JobError(errors.New("boom")); code != "" || raw != nil {
		t.Errorf("JobError = %q %s", code, raw)
	}
	if _, _, ok := ErrorBody(errors.New("boom")); ok {
		t.Error("ErrorBody matched an unknown error")
	}
}

func roundTrip(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
