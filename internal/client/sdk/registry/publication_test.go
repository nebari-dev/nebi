package registry

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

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

// copyLatest records an unchanged copy of the project's latest version, so
// the copy is the new head, and returns it.
func (e *testEnv) copyLatest(projectID uuid.UUID, from string) *local.ProjectVersion {
	e.t.Helper()
	res, err := e.local.CreateVersion(context.Background(), local.CreateVersionRequest{ProjectID: projectID, FromVersionID: from})
	if err != nil || res.Version == nil {
		e.t.Fatalf("copying version %s: %+v, %v", local.ShortID(from), res, err)
	}
	return res.Version
}

// TestDeleteVersionOfAPublishedVersion checks CheckVersionDelete and
// MovePublications as the check and hook of sdk/local's DeleteVersion: a
// published version is refused with the publications it has, and with
// ForgetPublications it is deleted with its records, while the registry
// keeps what was published and is not contacted.
func TestDeleteVersionOfAPublishedVersion(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v1 := e.createProject("published-delete")
	v2 := e.copyLatest(p.ID, v1.ID)
	reg, mem := e.addMemRegistry("ghcr", "ghcr.io", "team")
	for _, v := range []string{v1.ID, v2.ID} {
		tag := "v1"
		if v == v2.ID {
			tag = "v2"
		}
		if done := e.publish(p.ID, v, PublishTarget{RegistryID: reg.ID, Repository: "team/env", Tag: tag}); done.Status != jobs.StatusCompleted {
			t.Fatalf("publish of %s: %+v\n%s", local.ShortID(v), done, e.logs(done.ID))
		}
	}
	// A failed publish to another reference holds nothing in a registry.
	failed := newPublication(p.ID, v2.ID, nil, "quay.io", "team/env", "v2")
	failed.Status, failed.Digest = PublicationFailed, ""
	if err := e.db.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	published := e.row(p.ID, v2.ID, reg.ID)
	calls := len(mem.Calls())

	req := local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}
	err := e.local.DeleteVersion(ctx, req)
	var pubErr *local.VersionPublishedError
	if !errors.As(err, &pubErr) || !errors.Is(err, local.ErrVersionPublished) {
		t.Fatalf("want a VersionPublishedError, got %v", err)
	}
	want := []local.VersionPublication{{
		ID: published.ID, Host: "ghcr.io", Repository: "team/env", Tag: "v2",
		Digest: published.Digest, Status: string(PublicationPublished),
	}}
	if !reflect.DeepEqual(pubErr.Publications, want) || pubErr.VersionID != v2.ID || pubErr.ProjectID != p.ID {
		t.Fatalf("the error carries %+v, want %+v", pubErr, want)
	}
	if !strings.Contains(err.Error(), "ghcr.io/team/env:v2") {
		t.Fatalf("the error must name the reference: %v", err)
	}
	if n := len(e.rows()); n != 3 {
		t.Fatalf("a refused delete must keep every record, %d left", n)
	}
	if v, err := e.local.ResolveVersion(ctx, p.ID, "latest"); err != nil || v.ID != v2.ID {
		t.Fatalf("a refused delete must keep the version: %v, %v", v, err)
	}

	req.ForgetPublications = true
	if err := e.local.DeleteVersion(ctx, req); err != nil {
		t.Fatalf("DeleteVersion with ForgetPublications: %v", err)
	}
	left := e.rows()
	if len(left) != 1 || left[0].VersionID != v1.ID {
		t.Fatalf("only version 1's record must be left, got %+v", left)
	}
	if got := len(mem.Calls()); got != calls {
		t.Fatalf("the delete must send nothing to the registry, saw %v", mem.Calls()[calls:])
	}
	if _, err := mem.Stat(ctx, Ref{Repository: "team/env", Tag: "v2"}); err != nil {
		t.Fatalf("the registry must keep what was published: %v", err)
	}
}

// A version whose only record is a failed publish is deleted without
// ForgetPublications, and the record goes with it.
func TestDeleteVersionWithOnlyAFailedPublication(t *testing.T) {
	e := newTestEnv(t)
	p, v1 := e.createProject("failed-delete")
	v2 := e.copyLatest(p.ID, v1.ID)
	failed := newPublication(p.ID, v2.ID, nil, "quay.io", "team/env", "v2")
	failed.Status, failed.Digest = PublicationFailed, ""
	if err := e.db.Create(&failed).Error; err != nil {
		t.Fatal(err)
	}
	if err := e.local.DeleteVersion(context.Background(), local.DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}); err != nil {
		t.Fatalf("DeleteVersion: %v", err)
	}
	if left := e.rows(); len(left) != 0 {
		t.Fatalf("the failed record must go with the version, left %+v", left)
	}
}

// MovePublications moves the records of a replaced version to its new ID,
// and leaves the records of other versions and projects alone.
func TestMovePublicationsMovesTheRecordsOfAVersion(t *testing.T) {
	e := newTestEnv(t)
	project, other, registry := uuid.New(), uuid.New(), uuid.New()
	rows := []Publication{
		newPublication(project, "old", &registry, "ghcr.io", "team/env", "a"),
		newPublication(project, "old", nil, "quay.io", "team/env", "a"),
		newPublication(project, "kept", &registry, "ghcr.io", "team/env", "b"),
		newPublication(other, "old", &registry, "ghcr.io", "team/other", "a"),
	}
	for i := range rows {
		if err := e.db.Create(&rows[i]).Error; err != nil {
			t.Fatal(err)
		}
	}
	if err := e.db.Transaction(func(tx *gorm.DB) error { return MovePublications(tx, project, "old", "new") }); err != nil {
		t.Fatalf("MovePublications: %v", err)
	}
	got := map[uuid.UUID]string{}
	for _, r := range e.rows() {
		got[r.ID] = r.VersionID
	}
	want := map[uuid.UUID]string{rows[0].ID: "new", rows[1].ID: "new", rows[2].ID: "kept", rows[3].ID: "old"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("versions of the records = %v, want %v", got, want)
	}
}
