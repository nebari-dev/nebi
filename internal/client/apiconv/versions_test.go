package apiconv

import (
	"errors"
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
	got = CreatedVersion(&local.CreateVersionResult{Version: v, InstallError: "no install"}, failed, job)
	if got.Version == nil || got.Version.Description != "d" || got.Version.Tags == nil || len(got.Version.Tags) != 0 || got.InstallError != "no install" {
		t.Errorf("recorded version that cannot be read: %+v", got)
	}

	id := uuid.New()
	got = CreatedVersion(&local.CreateVersionResult{Job: &jobs.Job{ID: id}}, failed, job)
	if got.Version != nil || got.Job == nil || got.Job.ID != id.String() || got.Job.ProjectName != "p" {
		t.Errorf("job: %+v", got)
	}
}
