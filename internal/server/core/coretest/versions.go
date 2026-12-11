package coretest

import (
	"context"
	"fmt"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/contenthash"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// VersionTime is the creation time PushLine and AddVersions give the i-th
// version when they are given no times: one second apart from
// 2025-01-01, well before any clock a test sets, so the five-minute rule
// never refuses them.
func VersionTime(i int) time.Time {
	return time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC).Add(time.Duration(i) * time.Second)
}

// Manifest returns a pixi.toml core accepts, for a project named name. i
// makes it differ.
func Manifest(name string, i int) string {
	return fmt.Sprintf("[workspace]\nname = %q\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\npython = \"3.%d.*\"\n", name, i)
}

// Lock returns a pixi.lock core accepts. i makes it differ. Core does not
// read a pixi.lock, so it is not a real one.
func Lock(i int) string {
	return fmt.Sprintf("version: 6\nenvironments: {}\npackages: []\n# %d\n", i)
}

// NewVersion returns the version on base with the files, author and
// creation time, with the ID and the content hash a client computes for
// it, so core accepts it. A nil base makes a first version.
func NewVersion(base *string, manifest, lock, author string, createdAt time.Time) core.PushedVersion {
	createdAt = createdAt.UTC().Truncate(time.Microsecond)
	return core.PushedVersion{
		ID: artifact.VersionID(artifact.VersionInputs{
			Base: base, Manifest: manifest, Lock: lock, Author: author, CreatedAt: createdAt,
		}),
		BaseVersionID: base,
		ContentHash:   contenthash.Hash(manifest, lock),
		Author:        author,
		Description:   fmt.Sprintf("version made at %s", createdAt.Format(time.RFC3339Nano)),
		CreatedAt:     createdAt,
		Manifest:      manifest,
		Lock:          lock,
	}
}

// VersionOn returns a valid version on base whose files are made from i,
// by "ada", created at VersionTime(i).
func VersionOn(base *string, i int) core.PushedVersion {
	return NewVersion(base, Manifest("demo", i), Lock(i), "ada", VersionTime(i))
}

// PushLine creates a project named name as the caller, through
// CreateProject, and pushes n-1 more versions through PushVersion, each on
// the one before. The i-th version is VersionOn's, with the project's name
// in its pixi.toml, so two projects' lines share no version ID. It returns
// the project as created and the line, first version first. n is at least
// 1.
func PushLine(t testing.TB, svc *core.Service, caller core.Caller, name string, n int) (core.Project, []core.VersionSummary) {
	t.Helper()
	ctx := context.Background()
	created, err := svc.CreateProject(ctx, caller, core.CreateProjectRequest{Name: name, Version: lineVersion(name, nil, 0)})
	if err != nil {
		t.Fatalf("first push of %s: %v", name, err)
	}
	line := []core.VersionSummary{created.Version}
	for i := 1; i < n; i++ {
		base := line[len(line)-1].ID
		res, err := svc.PushVersion(ctx, caller, created.Project.ID, lineVersion(name, &base, i))
		if err != nil {
			t.Fatalf("push %d of %s: %v", i, name, err)
		}
		line = append(line, res.Version)
	}
	return created.Project, line
}

func lineVersion(name string, base *string, i int) core.PushedVersion {
	return NewVersion(base, Manifest(name, i), Lock(i), "ada", VersionTime(i))
}

// AddVersions inserts n versions directly, without core's checks and
// without audit entries, each on the one before, starting on the project's
// latest version (or as its first versions when it has none), pushed by
// the user, and moves the project's latest version to the last of them.
// at gives the i-th version's creation time; nil means VersionTime. It is
// for a test that needs a long line fast. The IDs are the ones a client
// computes.
func AddVersions(t testing.TB, db *gorm.DB, p core.Project, pushedBy core.User, n int, at func(i int) time.Time) []core.ProjectVersion {
	t.Helper()
	if at == nil {
		at = VersionTime
	}
	var latest core.Project
	if err := db.Select("latest_version_id").Take(&latest, "id = ?", p.ID).Error; err != nil {
		t.Fatalf("reading project %s: %v", p.Name, err)
	}
	base := latest.LatestVersionID
	rows := make([]core.ProjectVersion, n)
	for i := range n {
		v := NewVersion(base, Manifest(p.Name, i), Lock(i), "ada", at(i))
		rows[i] = core.ProjectVersion{
			ProjectID:     p.ID,
			ID:            v.ID,
			BaseVersionID: base,
			ContentHash:   v.ContentHash,
			Author:        v.Author,
			Description:   v.Description,
			CreatedAt:     v.CreatedAt,
			PushedBy:      pushedBy.ID,
			PushedAt:      VersionTime(i),
			Manifest:      v.Manifest,
			Lock:          v.Lock,
		}
		base = &rows[i].ID
	}
	if err := db.CreateInBatches(rows, 200).Error; err != nil {
		t.Fatalf("inserting %d versions: %v", n, err)
	}
	if n > 0 {
		if err := db.Model(&core.Project{}).Where("id = ?", p.ID).Update("latest_version_id", rows[n-1].ID).Error; err != nil {
			t.Fatalf("moving the latest version of %s: %v", p.Name, err)
		}
	}
	return rows
}

// Ptr returns a pointer to s, for a base or an expected version.
func Ptr(s string) *string { return &s }

// IntPtr returns a pointer to n, for core.PageRequest.Limit.
func IntPtr(n int) *int { return &n }
