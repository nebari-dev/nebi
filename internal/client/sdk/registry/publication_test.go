package registry

import (
	"context"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// newPublication returns a published publication of the version to
// host/repository:tag.
func newPublication(projectID uuid.UUID, versionID string, registryID *uuid.UUID, host, repository, tag string) Publication {
	return Publication{
		ID: uuid.New(), ProjectID: projectID, VersionID: versionID, RegistryID: registryID,
		Host: host, Repository: repository, Tag: tag,
		Digest: "sha256:" + sha256Hex([]byte(repository+tag)), Status: PublicationPublished,
	}
}

// TestPublicationKeys checks the two rules the table enforces: one
// publication per project, version and registry, and one per reference.
func TestPublicationKeys(t *testing.T) {
	e := newTestEnv(t)
	project, registryA, registryB := uuid.New(), uuid.New(), uuid.New()
	first := newPublication(project, "v1", &registryA, "ghcr.io", "team/env", "a")
	if err := e.db.Create(&first).Error; err != nil {
		t.Fatalf("first publication: %v", err)
	}

	for name, p := range map[string]Publication{
		"the same version and registry under another reference": newPublication(project, "v1", &registryA, "ghcr.io", "team/env", "b"),
		"another version under the same reference":              newPublication(project, "v2", &registryB, "ghcr.io", "team/env", "a"),
	} {
		if err := e.db.Create(&p).Error; err == nil {
			t.Errorf("%s: created, want a unique-index error", name)
		}
	}

	for name, p := range map[string]Publication{
		"the same version to another registry":     newPublication(project, "v1", &registryB, "quay.io", "team/env", "a"),
		"the same version ID in another project":   newPublication(uuid.New(), "v1", &registryA, "ghcr.io", "team/env", "c"),
		"a publication whose registry was removed": newPublication(project, "v1", nil, "old.example", "team/env", "a"),
		"a second one whose registry was removed":  newPublication(project, "v1", nil, "old.example", "team/env", "b"),
	} {
		if err := e.db.Create(&p).Error; err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}

// TestDeleteProjectDeletesItsPublications checks DeletePublications as the
// delete hook of sdk/local: a deleted project's publications go with it, and
// another project's stay.
func TestDeleteProjectDeletesItsPublications(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	gone, goneVersion := e.createProject("gone")
	kept, keptVersion := e.createProject("kept")
	registry := uuid.New()
	for _, p := range []Publication{
		newPublication(gone.ID, goneVersion.ID, &registry, "ghcr.io", "team/gone", "a"),
		newPublication(kept.ID, keptVersion.ID, &registry, "ghcr.io", "team/kept", "a"),
	} {
		if err := e.db.Create(&p).Error; err != nil {
			t.Fatalf("creating publication: %v", err)
		}
	}

	job, err := e.local.DeleteProject(ctx, gone.ID, local.DeleteProjectOptions{})
	if err != nil {
		t.Fatalf("DeleteProject: %v", err)
	}
	if job != nil {
		if done := e.wait(job); done.Status != jobs.StatusCompleted {
			t.Fatalf("delete job ended %s: %s", done.Status, done.Error)
		}
	}

	var left []Publication
	if err := e.db.Find(&left).Error; err != nil {
		t.Fatal(err)
	}
	if len(left) != 1 || left[0].ProjectID != kept.ID {
		t.Errorf("publications after the delete: %+v, want only the one of %s", left, kept.ID)
	}
}
