package local

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The tests here cover issue 735: the versions of a project are one chain
// ordered by base, and creation time orders nothing.

// setClock makes the service date new versions with at, and returns a
// function that moves the clock.
func (h *harness) setClock(at time.Time) func(time.Time) {
	var mu sync.Mutex
	h.svc.now = func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return at
	}
	return func(next time.Time) {
		mu.Lock()
		at = next
		mu.Unlock()
	}
}

// writeResolvable writes a hand edit of pixi.toml and the pixi.lock the
// fake pixi accepts for it, ready for CreateResolvedVersion.
func writeResolvable(t *testing.T, p *Project, edit string) {
	t.Helper()
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)
	edited := readFile(t, manifestPath) + edit
	if err := os.WriteFile(manifestPath, []byte(edited), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte(fakeLockFor(edited)), 0o644); err != nil {
		t.Fatal(err)
	}
}

// wantLatest checks that the latest reference, the latest tag in the
// version list, the project's LatestVersionID in the project list and in
// GetProject, and the head of the chain (the version no other version is
// based on) are all want.
func (h *harness) wantLatest(p *Project, want string) {
	h.t.Helper()
	ctx := context.Background()
	list := h.versions.versionsOf(h.t, p.ID)
	if head := list[len(list)-1].ID; head != want {
		h.t.Fatalf("head of the chain = %s, want %s", ShortID(head), ShortID(want))
	}
	v, err := h.svc.ResolveVersion(ctx, p.ID, LatestTag)
	if err != nil || v.ID != want {
		h.t.Fatalf("latest reference = %v, %v; want %s", v, err, ShortID(want))
	}
	sums, err := h.svc.ListVersions(ctx, p.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range sums {
		tagged := len(s.Tags) > 0 && s.Tags[0] == LatestTag
		if tagged != (s.ID == want) {
			h.t.Fatalf("version %s has tags %v; the latest tag must be on %s only", ShortID(s.ID), s.Tags, ShortID(want))
		}
	}
	if d := h.detail(p.ID); d.LatestVersionID == nil || *d.LatestVersionID != want {
		h.t.Fatalf("GetProject latest = %v, want %s", deref(d.LatestVersionID), ShortID(want))
	}
	projects, err := h.svc.ListProjects(ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range projects {
		if s.ID == p.ID && (s.LatestVersionID == nil || *s.LatestVersionID != want) {
			h.t.Fatalf("ListProjects latest = %v, want %s", deref(s.LatestVersionID), ShortID(want))
		}
	}
}

// After creates, copies of the latest and of older versions, a changed
// version made from an older one and resolved versions, every version but
// the first has a base, no two share one, and the bases lead from the
// latest to every version (versionsOf checks all three).
func TestVersionsStayOneChain(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("one-chain", true)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.nth(t, p.ID, 2)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID})                      // copy of the latest
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID})                      // copy of an older version
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, AllowOlderBase: true, // changed, from an older version
		Manifest: new(strings.Replace(v2.Manifest, "pandas", "polars", 1))})
	writeResolvable(t, p, "# resolved on version 1's files\n")
	if _, err := h.svc.CreateResolvedVersion(ctx, p.ID, "Recorded by hand", nil); err != nil {
		t.Fatal(err)
	}
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, Install: true, AllowOlderBase: true,
		Spec: &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}, Packages: []artifact.Package{{Name: "scipy"}}}})
	writeResolvable(t, p, "# resolved on version 7's files\n")
	if _, err := h.svc.CreateResolvedVersion(ctx, p.ID, "Recorded by hand", nil); err != nil {
		t.Fatal(err)
	}

	list := h.versions.versionsOf(t, p.ID)
	if len(list) != 8 {
		t.Fatalf("want 8 versions, got %d", len(list))
	}
	for i, v := range list[1:] {
		if v.BaseVersionID == nil || *v.BaseVersionID != list[i].ID {
			t.Fatalf("version %d must be recorded on version %d", i+2, i+1)
		}
	}
	h.wantLatest(p, list[7].ID)
}

// The unique index on the project and the base refuses a second version on
// a base, so the chain cannot fork even past recordVersion.
func TestTheIndexRefusesASecondVersionOnABase(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("forked", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	fork := ProjectVersion{
		ID: strings.Repeat("f", 64), ProjectID: p.ID, BaseVersionID: &v1.ID,
		EnvironmentSpecification: spec("[workspace]\n# fork\n", "version: 6\n"), ContentHash: "h", Origin: OriginPulled, Author: "a",
	}
	err := h.db.Create(&fork).Error
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "unique") {
		t.Fatalf("a second version on version 1 must be refused by the unique index, got %v", err)
	}
	// The same base in another project is a different chain.
	q, _ := h.newProject("forked-other", false)
	fork.ProjectID = q.ID
	fork.BaseVersionID = nil
	if err := h.db.Create(&fork).Error; err != nil {
		t.Fatalf("the index is per project: %v", err)
	}
	if !h.db.Migrator().HasIndex(&ProjectVersion{}, "idx_client_version_base") {
		t.Fatal("want the unique index idx_client_version_base")
	}
	if h.db.Migrator().HasIndex(&ProjectVersion{}, "idx_client_version_created") {
		t.Fatal("the creation time index must be gone")
	}
}

// A changed version created from an older version needs AllowOlderBase,
// an unchanged copy of one does not, and both are recorded on the latest.
func TestCreateFromAnOlderVersionIsRecordedOnTheLatest(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("from-older", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.nth(t, p.ID, 2)

	changed := CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Manifest: new(v1.Manifest + "# changed\n")}
	if _, err := h.svc.CreateVersion(ctx, changed); !errors.Is(err, ErrOlderBase) {
		t.Fatalf("changed, from an older version, unconfirmed: want ErrOlderBase, got %v", err)
	}
	if n := len(h.versions.versionsOf(t, p.ID)); n != 2 {
		t.Fatalf("a refused create must record nothing, %d versions", n)
	}
	changed.AllowOlderBase = true
	_, done := h.createVersion(changed)
	v3 := h.versions.nth(t, p.ID, 3)
	if *done.VersionID != v3.ID || *v3.BaseVersionID != v2.ID || v3.Manifest != *changed.Manifest {
		t.Fatalf("the changed version must be version 3, on the latest version 2: %+v", v3)
	}
	h.pixi.mu.Lock()
	lockInput := h.pixi.lockInputs[len(h.pixi.lockInputs)-1]
	h.pixi.mu.Unlock()
	if lockInput != v1.Lock {
		t.Fatal("the solve must start from the pixi.lock of the version it was created from")
	}

	// An unchanged copy of version 1, without the confirmation.
	res, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID})
	if err != nil || res.Version == nil {
		t.Fatalf("an unchanged copy of an older version needs no confirmation: %+v, %v", res, err)
	}
	if *res.Version.BaseVersionID != v3.ID || res.Version.ContentHash != v1.ContentHash {
		t.Fatalf("the copy must hold version 1's files, on the latest version 3: %+v", res.Version)
	}
	h.wantLatest(p, res.Version.ID)

	// A Spec that leaves pixi.toml as it is makes an unchanged copy too.
	same, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v2.ID, Spec: newerSpec()})
	if err != nil || same.Version == nil || same.Version.ContentHash != v2.ContentHash {
		t.Fatalf("a Spec that changes nothing is an unchanged copy, no confirmation: %+v, %v", same, err)
	}
}

// The latest reference, the latest tag, a project's LatestVersionID and
// the version an install falls back to (none named, none installed
// before) are the same version, the head of the chain, and ListVersions
// returns the chain newest first, even when the creation times are out of
// order.
func TestLatestAndOrderFollowTheChainNotTheClock(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	move := h.setClock(start)
	p, v1 := h.newProject("clockless", false)
	// Each later version is dated earlier than the one before, and one
	// shares a creation time with another.
	for i, at := range []time.Time{start.Add(-time.Hour), start.Add(-2 * time.Hour), start.Add(-2 * time.Hour), start.Add(time.Minute)} {
		move(at)
		h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, AllowOlderBase: true,
			Manifest: new(v1.Manifest + strings.Repeat("#\n", i+1))})
	}
	chain := h.versions.versionsOf(t, p.ID)
	if len(chain) != 5 {
		t.Fatalf("want 5 versions, got %d", len(chain))
	}
	if !chain[1].CreatedAt.Before(chain[0].CreatedAt) || !chain[2].CreatedAt.Before(chain[1].CreatedAt) {
		t.Fatal("the test needs creation times out of order")
	}
	head := chain[4].ID
	h.wantLatest(p, head)

	sums, err := h.svc.ListVersions(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(sums) != len(chain) {
		t.Fatalf("ListVersions returned %d versions, want %d", len(sums), len(chain))
	}
	for i, s := range sums {
		if want := chain[len(chain)-1-i].ID; s.ID != want {
			t.Fatalf("ListVersions[%d] = %s, want %s: the chain, newest first", i, ShortID(s.ID), ShortID(want))
		}
	}

	// Nothing was installed: an install that names no version installs
	// the latest.
	if done := h.install(InstallRequest{ProjectID: p.ID}); done.Status != jobs.StatusCompleted {
		t.Fatalf("install: %+v", done)
	}
	if d := h.detail(p.ID); d.InstalledVersionID == nil || *d.InstalledVersionID != head {
		t.Fatalf("the install must fall back to the latest version %s, got %v", ShortID(head), deref(d.InstalledVersionID))
	}
}

// With the clock set back an hour, a new version is still the latest and
// listed first, dated with the clock as it is.
func TestANewVersionIsLatestWhenTheClockWentBack(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	p, v1 := h.newProject("rewound", false)
	back := v1.CreatedAt.Add(-time.Hour)
	h.setClock(back)
	res, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID})
	if err != nil {
		t.Fatal(err)
	}
	v2 := res.Version
	if !v2.CreatedAt.Equal(back.UTC().Truncate(time.Microsecond)) {
		t.Fatalf("version 2 created at %s, want the clock's %s", v2.CreatedAt, back)
	}
	h.wantLatest(p, v2.ID)
	sums, err := h.svc.ListVersions(ctx, p.ID)
	if err != nil || len(sums) != 2 || sums[0].ID != v2.ID {
		t.Fatalf("ListVersions must list version 2 first: %+v, %v", sums, err)
	}
}

// recordedVersionID picks, among versions with the same content, the one
// nearest the latest in the chain, not the newest by creation time.
func TestRecordedVersionIsTheMatchNearestTheLatest(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	start := time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)
	move := h.setClock(start)
	p, v1 := h.newProject("nearest", false)
	h.createVersion(CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID, Spec: newerSpec()})
	move(start.Add(-time.Hour)) // the copy is dated before version 1
	res, err := h.svc.CreateVersion(ctx, CreateVersionRequest{Description: "New version", ProjectID: p.ID, FromVersionID: v1.ID})
	if err != nil {
		t.Fatal(err)
	}
	wc, err := readWorkingCopy(p.Path) // version 1's files
	if err != nil {
		t.Fatal(err)
	}
	got, err := h.svc.recordedVersionID(ctx, p.ID, wc)
	if err != nil || got != res.Version.ID {
		t.Fatalf("recordedVersionID = %s, %v; want the copy %s, nearest the latest", ShortID(got), err, ShortID(res.Version.ID))
	}
}
