package apiconv

import (
	"errors"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// CreatedVersion shows a recorded version as GetVersion reads it, falls
// back to the recorded row without tags when that read fails, and converts
// the job and the install error as they are.
func TestCreatedVersion(t *testing.T) {
	v := &local.ProjectVersion{ID: "abc", ProjectID: uuid.New(), Description: "d"}
	job := func(j jobs.Job) api.Job { return api.Job{ID: j.ID.String(), ProjectName: "p"} }

	read := func(id string) (*local.ProjectVersionSummary, error) {
		return &local.ProjectVersionSummary{ProjectVersion: *v, Tags: []string{"latest", "t"}}, nil
	}
	got := CreatedVersion(&local.CreateVersionResult{Version: v}, read, job)
	if got.Version == nil || got.Version.ID != "abc" || !slices.Equal(got.Version.Tags, []string{"latest", "t"}) || got.Job != nil {
		t.Errorf("recorded version: %+v", got)
	}

	failed := func(string) (*local.ProjectVersionSummary, error) { return nil, errors.New("gone") }
	got = CreatedVersion(&local.CreateVersionResult{Version: v, InstallError: errors.New("no install")}, failed, job)
	if got.Version == nil || got.Version.Description != "d" || got.Version.Tags == nil || len(got.Version.Tags) != 0 ||
		got.InstallError == nil || got.InstallError.Code != api.CodeInternal || got.InstallError.Message != "internal error" {
		t.Errorf("recorded version that cannot be read: %+v", got)
	}

	// An install that could not start because the project is busy is
	// project_busy, as the answer to a refused request is.
	busy := fmt.Errorf("version abc is recorded, but its install could not be started: %w", local.ErrProjectBusy)
	got = CreatedVersion(&local.CreateVersionResult{Version: v, InstallError: busy}, read, job)
	if got.InstallError == nil || got.InstallError.Code != api.CodeProjectBusy || got.InstallError.Message != busy.Error() {
		t.Errorf("busy install: %+v", got.InstallError)
	}

	id := uuid.New()
	got = CreatedVersion(&local.CreateVersionResult{Job: &jobs.Job{ID: id}}, failed, job)
	if got.Version != nil || got.Job == nil || got.Job.ID != id.String() || got.Job.ProjectName != "p" {
		t.Errorf("job: %+v", got)
	}
}
