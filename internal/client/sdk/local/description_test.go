package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// The tests here cover backend change 2 of
// https://github.com/nebari-dev/nebi/issues/740: a new version needs a
// description.

// wantDescriptionRefused checks that err is the refusal of a missing
// description: a *FieldError for "description" that matches
// ErrInvalidRequest.
func wantDescriptionRefused(t *testing.T, what string, err error) {
	t.Helper()
	var fe *FieldError
	if !errors.As(err, &fe) || fe.Field != "description" || !errors.Is(err, ErrInvalidRequest) {
		t.Fatalf("%s: %v, want a refusal of the description", what, err)
	}
}

func TestCreateProjectNeedsADescription(t *testing.T) {
	h := newHarness(t)
	for _, d := range []string{"", "  \n\t"} {
		req := specRequest("undescribed")
		req.Description = d
		_, _, err := h.svc.CreateProject(context.Background(), req)
		wantDescriptionRefused(t, "CreateProject", err)
	}
	// Nothing was created.
	if n := h.projectCount(); n != 0 {
		t.Fatalf("%d projects, want none", n)
	}
	if exists(filepath.Join(h.projectsDir, "undescribed")) {
		t.Fatal("the project directory was created")
	}
}

func TestCreateVersionNeedsADescription(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("undescribed", false)
	for _, req := range []CreateVersionRequest{
		{ProjectID: p.ID, FromVersionID: v1.ID},                                      // a copy
		{ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec(), Description: " "}, // a solve
	} {
		_, err := h.svc.CreateVersion(context.Background(), req)
		wantDescriptionRefused(t, "CreateVersion", err)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 1 {
		t.Fatalf("%d versions, want only version 1", n)
	}
	if lock, _ := h.pixi.calls(); len(lock) != 1 {
		t.Fatalf("pixi lock ran %d times, want only for the create", len(lock))
	}
}

func TestCreateResolvedVersionNeedsADescription(t *testing.T) {
	h := newHarness(t)
	p, _ := h.newProject("undescribed", false)
	manifest := readFile(t, filepath.Join(p.Path, artifact.ManifestFile)) + "\n# by hand\n"
	if err := os.WriteFile(filepath.Join(p.Path, artifact.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte(fakeLockFor(manifest)), 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, "\n", nil)
	wantDescriptionRefused(t, "CreateResolvedVersion", err)

	res, err := h.svc.CreateResolvedVersion(context.Background(), p.ID, " Edited by hand ", nil)
	if err != nil {
		t.Fatal(err)
	}
	if res.Version.Description != "Edited by hand" {
		t.Fatalf("description = %q, want it trimmed", res.Version.Description)
	}
}

// A pulled version is recorded as it comes, also with no description.
func TestAPulledVersionNeedsNoDescription(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("pulled", false)
	pv := pulledOn(&v1.ID, "server", "alice", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	pv.Description = ""
	if _, err := h.svc.RecordPulledVersion(context.Background(), p.ID, pv, nil); err != nil {
		t.Fatalf("RecordPulledVersion with no description: %v", err)
	}
}
