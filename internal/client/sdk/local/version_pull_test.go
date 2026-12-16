package local

import (
	"context"
	"errors"
	"io"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/contenthash"
	"gorm.io/gorm"
)

// The tests here cover recording a pulled version, a part of
// https://github.com/nebari-dev/nebi/issues/733.

// pulledOn returns a version as a server would hold it: based on base,
// with files made from name, made by author at at, and the ID that hashes
// from them.
func pulledOn(base *string, name, author string, at time.Time) PulledVersion {
	manifest := "[workspace]\nname = \"" + name + "\"\nplatforms = [\"linux-64\"]\n"
	pv := PulledVersion{
		BaseVersionID:            base,
		EnvironmentSpecification: spec(manifest, fakeLockFor(manifest)),
		Author:                   author,
		Description:              "made by " + author + ": " + name,
		CreatedAt:                at,
	}
	pv.ID = artifact.VersionID(artifact.VersionInputs{Base: base, Manifest: pv.Manifest, Lock: pv.Lock, Author: author, CreatedAt: at})
	return pv
}

// wantPulled checks that the stored version is pv as it was given, with
// origin pulled and the content hash of its files.
func (h *harness) wantPulled(p *Project, pv PulledVersion) {
	h.t.Helper()
	got, err := versionByID(h.db, p.ID, pv.ID)
	if err != nil {
		h.t.Fatalf("version %s: %v", ShortID(pv.ID), err)
	}
	if !reflect.DeepEqual(got.BaseVersionID, pv.BaseVersionID) || got.Author != pv.Author || got.Description != pv.Description ||
		!got.CreatedAt.Equal(pv.CreatedAt) || got.EnvironmentSpecification != pv.EnvironmentSpecification {
		h.t.Fatalf("version %s is stored as %+v, want it as it was given: %+v", ShortID(pv.ID), got, pv)
	}
	if got.Origin != OriginPulled || got.ContentHash != contenthash.Hash(pv.Manifest, pv.Lock) {
		h.t.Fatalf("version %s: origin %s, content hash %s", ShortID(pv.ID), got.Origin, got.ContentHash)
	}
}

// Pulled versions are recorded with exactly the identity they were given,
// oldest first, each on the latest version, and then runs in the version's
// transaction.
func TestRecordPulledVersionKeepsItsIdentity(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("pulled", false)
	before := snapshotDir(t, p.Path)

	// Creation times out of order, and one in another time zone.
	east := time.FixedZone("east", 5*3600)
	first := pulledOn(&v1.ID, "first", "alice", time.Date(2026, 12, 3, 9, 30, 0, 123456000, time.UTC))
	second := pulledOn(&first.ID, "second", "bob", time.Date(2026, 11, 1, 8, 0, 0, 0, east))
	second.ContentHash = second.Hash()

	var thenSaw []string
	for _, pv := range []PulledVersion{first, second} {
		got, err := h.svc.RecordPulledVersion(ctx, p.ID, pv, func(tx *gorm.DB, v *ProjectVersion) error {
			thenSaw = append(thenSaw, v.ID)
			return tx.Create(&ProjectTag{ProjectID: p.ID, Name: "then-" + ShortID(v.ID), VersionID: v.ID}).Error
		})
		if err != nil {
			t.Fatalf("RecordPulledVersion(%s): %v", ShortID(pv.ID), err)
		}
		if got.ID != pv.ID || got.Origin != OriginPulled {
			t.Fatalf("returned %+v", got)
		}
		h.wantPulled(p, pv)
	}
	if !reflect.DeepEqual(thenSaw, []string{first.ID, second.ID}) {
		t.Fatalf("then saw %v", thenSaw)
	}
	tags := h.versions.tagsOf(t, p.ID)
	if tags["then-"+ShortID(first.ID)] != first.ID || tags["then-"+ShortID(second.ID)] != second.ID {
		t.Fatalf("what then wrote must be committed with the version: %v", tags)
	}
	h.wantLatest(p, second.ID)
	wantDirUnchanged(t, p.Path, before)

	// An error from then undoes the record.
	third := pulledOn(&second.ID, "third", "carol", time.Date(2026, 12, 4, 0, 0, 0, 0, time.UTC))
	boom := errors.New("copy could not be updated")
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, third, func(*gorm.DB, *ProjectVersion) error { return boom }); !errors.Is(err, boom) {
		t.Fatalf("want then's error, got %v", err)
	}
	h.wantLatest(p, second.ID)
}

// A project with no versions takes the first version of a line, with no
// base, as the import of a server project's line records it.
func TestRecordPulledVersionOnAProjectWithNoVersions(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p := &Project{Name: "empty", Path: filepath.Join(t.TempDir(), "empty")}
	h.insertRow(p)
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	root := pulledOn(nil, "root", "alice", at)

	// Not the first version of the line: its base is not here.
	orphan := pulledOn(&root.ID, "orphan", "alice", at)
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, orphan, nil); !errors.Is(err, ErrBaseNotLatest) {
		t.Fatalf("a version whose base is missing: want ErrBaseNotLatest, got %v", err)
	}
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, root, nil); err != nil {
		t.Fatalf("the first version: %v", err)
	}
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, orphan, nil); err != nil {
		t.Fatalf("the second version: %v", err)
	}
	h.wantPulled(p, root)
	h.wantPulled(p, orphan)
	if list := h.versions.versionsOf(t, p.ID); len(list) != 2 || list[1].ID != orphan.ID {
		t.Fatalf("want the two versions in a chain, got %d", len(list))
	}
}

// Every refusal records nothing.
func TestRecordPulledVersionRefusals(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("pulled-refused", false)
	v2 := h.copyOf(p, v1.ID, "copy")
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	good := pulledOn(&v2.ID, "good", "alice", at)

	wrongID := good
	wrongID.ID = strings.Repeat("0", 64)
	tamperedLock := good
	tamperedLock.Lock += "# tampered\n"
	tamperedManifest := good
	tamperedManifest.Manifest += "# tampered\n"
	otherAuthor := good
	otherAuthor.Author = "mallory"
	otherTime := good
	otherTime.CreatedAt = at.Add(time.Microsecond)
	wrongHash := good
	wrongHash.ContentHash = contenthash.Hash("x", "y")
	noLock := pulledOn(&v2.ID, "no-lock", "alice", at)
	noLock.Lock = ""
	noLock.ID = artifact.VersionID(artifact.VersionInputs{Base: &v2.ID, Manifest: noLock.Manifest, Author: "alice", CreatedAt: at})
	// No server stores an author or a description over the bounds.
	longAuthor := pulledOn(&v2.ID, "long-author", strings.Repeat("é", artifact.MaxAuthorLen+1), at)
	longDescription := pulledOn(&v2.ID, "long-description", "alice", at)
	longDescription.Description = strings.Repeat("é", artifact.MaxDescriptionLen+1)

	for _, c := range []struct {
		name string
		pv   PulledVersion
		want error
	}{
		{"a wrong ID", wrongID, ErrVersionIDMismatch},
		{"a tampered pixi.lock", tamperedLock, ErrVersionIDMismatch},
		{"a tampered pixi.toml", tamperedManifest, ErrVersionIDMismatch},
		{"another author", otherAuthor, ErrVersionIDMismatch},
		{"another creation time", otherTime, ErrVersionIDMismatch},
		{"a wrong content hash", wrongHash, ErrVersionIDMismatch},
		{"a base that is not the latest", pulledOn(&v1.ID, "old-base", "alice", at), ErrBaseNotLatest},
		{"no base on a project with versions", pulledOn(nil, "no-base", "alice", at), ErrBaseNotLatest},
		{"no pixi.lock", noLock, ErrInvalidRequest},
		{"an author over the bound", longAuthor, ErrInvalidRequest},
		{"a description over the bound", longDescription, ErrInvalidRequest},
	} {
		called := false
		_, err := h.svc.RecordPulledVersion(ctx, p.ID, c.pv, func(*gorm.DB, *ProjectVersion) error { called = true; return nil })
		if !errors.Is(err, c.want) {
			t.Fatalf("%s: want %v, got %v", c.name, c.want, err)
		}
		if called {
			t.Fatalf("%s: then must not run", c.name)
		}
		if n := len(h.versions.versionsOf(t, p.ID)); n != 2 {
			t.Fatalf("%s: a refused version must record nothing, %d versions", c.name, n)
		}
	}
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, good, nil); err != nil {
		t.Fatalf("the version as given: %v", err)
	}
	h.wantLatest(p, good.ID)
}

// A pull records from the project's running job; outside a job it waits for
// none and is refused while one is active.
func TestRecordPulledVersionAndTheProjectsJobs(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("pulled-jobs", false)
	pv := pulledOn(&v1.ID, "in-job", "alice", time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC))

	release, started := make(chan struct{}), make(chan struct{})
	job, err := h.runner.Submit(ctx, p.ID, jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
		close(started)
		<-release
		_, err := h.svc.RecordPulledVersion(ctx, p.ID, pv, nil)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	var busy *BusyError
	if _, err := h.svc.RecordPulledVersion(ctx, p.ID, pv, nil); !errors.As(err, &busy) {
		t.Fatalf("outside the job: want a BusyError, got %v", err)
	}
	close(release)
	if done := h.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("in the job: %+v", done)
	}
	h.wantLatest(p, pv.ID)
}
