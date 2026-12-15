package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The tests here cover adopting a directory that already is a pixi project
// (https://github.com/nebari-dev/nebi/issues/743 assumption 21 and part 4).

const adoptManifest = `[workspace]
name = "mine"
description = "kept as it is"
channels = ["conda-forge"]
platforms = ["linux-64"]

[dependencies]
python = "3.12.*"
`

// pixiDir makes a directory with a pixi.toml, the pixi.lock the fake pixi
// solves for it, and a file of the user's, and returns its path.
func pixiDir(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "mine")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		artifact.ManifestFile: adoptManifest,
		artifact.LockFile:     fakeLockFor(adoptManifest),
		"analysis.py":         "print('mine')\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func adoptRequest(name, dir string) AdoptProjectRequest {
	return AdoptProjectRequest{Name: name, Path: dir, Description: "First version"}
}

func TestAdoptProject(t *testing.T) {
	h := newHarness(t)
	dir := pixiDir(t)
	req := adoptRequest("mine", dir)
	req.Description = " Adopted \n"
	req.Tags = []string{"v1"}

	p, job, err := h.svc.AdoptProject(context.Background(), req)
	if err != nil {
		t.Fatalf("AdoptProject: %v", err)
	}
	if p.Path != h.resolved(dir) || p.Name != "mine" || p.InstalledVersionID != nil {
		t.Fatalf("project %+v, want it at %s, not installed", p, h.resolved(dir))
	}
	if job == nil || job.Type != jobs.TypeCreate || job.ProjectID != p.ID {
		t.Fatalf("want a create job for the project, got %+v", job)
	}
	done := h.wait(job)
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("create job: %+v", done)
	}

	versions := h.versions.versionsOf(t, p.ID)
	if len(versions) != 1 {
		t.Fatalf("%d versions, want 1", len(versions))
	}
	v := versions[0]
	if v.Origin != OriginResolved || v.BaseVersionID != nil || v.Description != "Adopted" || v.Author != "tester" {
		t.Fatalf("version %+v, want origin resolved, no base, the description trimmed", v)
	}
	if v.Manifest != adoptManifest || v.Lock != fakeLockFor(adoptManifest) {
		t.Fatal("the version must hold the directory's pixi.toml and pixi.lock as they are")
	}
	if tags := h.versions.tagsOf(t, p.ID); len(tags) != 1 || tags["v1"] != v.ID {
		t.Fatalf("tags %v, want v1 on the version", tags)
	}
	if done.VersionID == nil || *done.VersionID != v.ID {
		t.Fatalf("job VersionID %v, want %s", done.VersionID, v.ID)
	}

	// In place: nothing in the directory changed, nothing was solved or
	// installed, and the lock was checked once.
	if got := readFile(t, filepath.Join(dir, artifact.ManifestFile)); got != adoptManifest {
		t.Fatalf("pixi.toml changed:\n%s", got)
	}
	if got := readFile(t, filepath.Join(dir, "analysis.py")); got != "print('mine')\n" {
		t.Fatal("the user's file changed")
	}
	lock, install := h.pixi.calls()
	if len(lock) != 0 || len(install) != 0 {
		t.Fatalf("pixi lock %v, install %v; want neither", lock, install)
	}
	h.pixi.mu.Lock()
	checks := len(h.pixi.checkCalls)
	h.pixi.mu.Unlock()
	if checks != 1 {
		t.Fatalf("%d lock checks, want 1", checks)
	}

	d := h.detail(p.ID)
	if d.State != StateNotInstalled || d.LatestVersionID == nil || *d.LatestVersionID != v.ID {
		t.Fatalf("after adopt: %+v", d.ProjectSummary)
	}
	var row Project
	if err := h.db.First(&row, "id = ?", p.ID).Error; err != nil {
		t.Fatal(err)
	}
	if row.WorkingCopyVersionID == nil || *row.WorkingCopyVersionID != v.ID {
		t.Fatalf("working copy version %v, want %s", row.WorkingCopyVersionID, v.ID)
	}
}

func TestAdoptProjectAndInstall(t *testing.T) {
	h := newHarness(t)
	dir := pixiDir(t)
	req := adoptRequest("mine", dir)
	req.Install = true
	p, job, err := h.svc.AdoptProject(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("create job: %+v", done)
	}
	if _, install := h.pixi.calls(); len(install) != 1 || install[0] != h.resolved(dir) {
		t.Fatalf("install calls %v, want one in the directory", install)
	}
	d := h.detail(p.ID)
	if d.State != StateInstalled || d.InstalledVersionID == nil || *d.InstalledVersionID != *d.LatestVersionID {
		t.Fatalf("after adopt and install: %+v", d.ProjectSummary)
	}
}

// A directory Nebi adopted is owned: deleting the project with its files
// removes the directory, the user's own files with it.
func TestAnAdoptedDirectoryIsOwned(t *testing.T) {
	h := newHarness(t)
	dir := pixiDir(t)
	p, job, err := h.svc.AdoptProject(context.Background(), adoptRequest("mine", dir))
	if err != nil {
		t.Fatal(err)
	}
	h.wait(job)
	removal, err := h.svc.DeleteProject(context.Background(), p.ID, DeleteProjectOptions{DeleteFiles: true})
	if err != nil {
		t.Fatal(err)
	}
	if removal != nil {
		h.wait(removal)
	}
	if exists(dir) {
		t.Fatal("the adopted directory is still there")
	}
}

func TestAdoptProjectRefusals(t *testing.T) {
	h := newHarness(t)
	tracked, _ := h.mustCreate(specRequest("tracked"))

	write := func(t *testing.T, dir, name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	file := filepath.Join(t.TempDir(), "file")
	write(t, filepath.Dir(file), "file", "")

	for _, tc := range []struct {
		name string
		req  func(t *testing.T) AdoptProjectRequest
		want error
	}{
		{"no description", func(t *testing.T) AdoptProjectRequest {
			r := adoptRequest("mine", pixiDir(t))
			r.Description = "  "
			return r
		}, ErrInvalidRequest},
		{"bad name", func(t *testing.T) AdoptProjectRequest { return adoptRequest("Not valid", pixiDir(t)) }, ErrInvalidName},
		{"name taken", func(t *testing.T) AdoptProjectRequest { return adoptRequest("tracked", pixiDir(t)) }, ErrNameTaken},
		{"reserved tag", func(t *testing.T) AdoptProjectRequest {
			r := adoptRequest("mine", pixiDir(t))
			r.Tags = []string{"latest"}
			return r
		}, ErrInvalidTag},
		{"no path", func(t *testing.T) AdoptProjectRequest { return adoptRequest("mine", "") }, ErrInvalidPath},
		{"no directory", func(t *testing.T) AdoptProjectRequest {
			return adoptRequest("mine", filepath.Join(t.TempDir(), "nosuch"))
		}, ErrInvalidPath},
		{"a file", func(t *testing.T) AdoptProjectRequest { return adoptRequest("mine", file) }, ErrInvalidPath},
		{"no pixi.toml", func(t *testing.T) AdoptProjectRequest { return adoptRequest("mine", t.TempDir()) }, ErrInvalidPath},
		{"pixi.toml does not parse", func(t *testing.T) AdoptProjectRequest {
			dir := pixiDir(t)
			write(t, dir, artifact.ManifestFile, "[workspace")
			return adoptRequest("mine", dir)
		}, ErrInvalidManifest},
		{"no pixi.lock", func(t *testing.T) AdoptProjectRequest {
			dir := pixiDir(t)
			if err := os.Remove(filepath.Join(dir, artifact.LockFile)); err != nil {
				t.Fatal(err)
			}
			return adoptRequest("mine", dir)
		}, ErrLockStale},
		{"a lock that does not match", func(t *testing.T) AdoptProjectRequest {
			dir := pixiDir(t)
			write(t, dir, artifact.ManifestFile, adoptManifest+"numpy = \"*\"\n")
			return adoptRequest("mine", dir)
		}, ErrLockStale},
		{"already a project", func(t *testing.T) AdoptProjectRequest { return adoptRequest("mine", tracked.Path) }, ErrPathTaken},
		{"inside a project", func(t *testing.T) AdoptProjectRequest {
			dir := filepath.Join(tracked.Path, "sub")
			if err := os.MkdirAll(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			write(t, dir, artifact.ManifestFile, adoptManifest)
			write(t, dir, artifact.LockFile, fakeLockFor(adoptManifest))
			return adoptRequest("mine", dir)
		}, ErrPathTaken},
		{"the projects directory", func(t *testing.T) AdoptProjectRequest { return adoptRequest("mine", h.projectsDir) }, ErrProtectedPath},
	} {
		t.Run(tc.name, func(t *testing.T) {
			req := tc.req(t)
			var before string
			if req.Path != "" && exists(filepath.Join(req.Path, artifact.ManifestFile)) {
				before = readFile(t, filepath.Join(req.Path, artifact.ManifestFile))
			}
			p, job, err := h.svc.AdoptProject(context.Background(), req)
			if !errors.Is(err, tc.want) || p != nil || job != nil {
				t.Fatalf("AdoptProject: %v, %v, %v; want %v", p, job, err, tc.want)
			}
			if before != "" && readFile(t, filepath.Join(req.Path, artifact.ManifestFile)) != before {
				t.Fatal("a refused adopt changed pixi.toml")
			}
		})
	}
	if n := h.projectCount(); n != 1 {
		t.Fatalf("%d projects, want only the tracked one", n)
	}
}

func TestAdoptProjectLockCheckFails(t *testing.T) {
	h := newHarness(t)
	h.pixi.mu.Lock()
	h.pixi.checkErr = errors.New("pixi crashed")
	h.pixi.mu.Unlock()
	if _, _, err := h.svc.AdoptProject(context.Background(), adoptRequest("mine", pixiDir(t))); !errors.Is(err, ErrLockCheckFailed) {
		t.Fatalf("AdoptProject: %v, want ErrLockCheckFailed", err)
	}
	if n := h.projectCount(); n != 0 {
		t.Fatalf("%d projects, want none", n)
	}
}
