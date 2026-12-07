package local

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
)

var fullVersionID = regexp.MustCompile(`^[0-9a-f]{64}$`)

func TestVersionIDChangesWithEveryInput(t *testing.T) {
	base := strings.Repeat("a", 64)
	other := strings.Repeat("b", 64)
	at := time.Date(2026, 12, 1, 10, 0, 0, 123456000, time.UTC)
	s := spec("[workspace]\n", "version: 6\n")
	ref := newVersionID(&base, s, "alice", at)
	if !fullVersionID.MatchString(ref) {
		t.Fatalf("newVersionID = %q, want 64 lowercase hex characters", ref)
	}
	if again := newVersionID(&base, s, "alice", at.In(time.FixedZone("x", 3600))); again != ref {
		t.Fatal("the same instant in another time zone must give the same ID")
	}
	cases := map[string]string{
		"no base":       newVersionID(nil, s, "alice", at),
		"other base":    newVersionID(&other, s, "alice", at),
		"other toml":    newVersionID(&base, spec("[workspace]\n# x\n", "version: 6\n"), "alice", at),
		"other lock":    newVersionID(&base, spec("[workspace]\n", "version: 6\n# x\n"), "alice", at),
		"other author":  newVersionID(&base, s, "bob", at),
		"other time":    newVersionID(&base, s, "alice", at.Add(time.Microsecond)),
		"shifted field": newVersionID(&base, spec("[workspace]\nversion: 6\n", ""), "alice", at),
	}
	for name, id := range cases {
		if id == ref {
			t.Errorf("%s: want a different ID", name)
		}
	}
}

func TestRecordedVersionIDIsTheHashOfItsInputs(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("hashed", false)
	if !fullVersionID.MatchString(v1.ID) {
		t.Fatalf("version 1 ID = %q, want 64 lowercase hex characters", v1.ID)
	}
	if want := newVersionID(nil, v1.EnvironmentSpecification, v1.Author, v1.CreatedAt); v1.ID != want {
		t.Fatalf("version 1 ID = %s, want the hash of its inputs %s", v1.ID, want)
	}
	h.createVersion(CreateVersionRequest{ProjectID: p.ID, BaseVersionID: v1.ID, Spec: newerSpec()})
	v2 := h.versions.versionsOf(t, p.ID)[1]
	if want := newVersionID(&v1.ID, v2.EnvironmentSpecification, v2.Author, v2.CreatedAt); v2.ID != want {
		t.Fatalf("version 2 ID = %s, want the hash of its inputs with base %s", v2.ID, ShortID(v1.ID))
	}
}

func TestUnchangedCopyGetsItsOwnID(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("copied", false)
	res, err := h.svc.CreateVersion(context.Background(), CreateVersionRequest{ProjectID: p.ID, BaseVersionID: v1.ID})
	if err != nil || res.Version == nil {
		t.Fatalf("copy = %+v, %v", res, err)
	}
	if res.Version.ID == v1.ID || res.Version.ContentHash != v1.ContentHash {
		t.Fatalf("a copy keeps the content hash (%s) and gets a new ID, got ID %s", v1.ContentHash, res.Version.ID)
	}
}

func TestCreationTimeStepsPastAClockThatWentBack(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("rewound", false)
	h.svc.now = func() time.Time { return v1.CreatedAt.Add(-time.Hour) }
	h.createVersion(CreateVersionRequest{ProjectID: p.ID, BaseVersionID: v1.ID})
	h.createVersion(CreateVersionRequest{ProjectID: p.ID, BaseVersionID: h.versions.nth(t, p.ID, 2).ID})
	list := h.versions.versionsOf(t, p.ID)
	for i := 1; i < len(list); i++ {
		if want := list[i-1].CreatedAt.Add(time.Microsecond); !list[i].CreatedAt.Equal(want) {
			t.Fatalf("version %d created at %s, want %s, one microsecond after the newest", i+1, list[i].CreatedAt, want)
		}
	}
	latest, err := h.svc.ResolveVersion(context.Background(), p.ID, LatestTag)
	if err != nil || latest.ID != list[2].ID {
		t.Fatalf("latest = %v, %v; want the last recorded version", latest, err)
	}
}

func TestSameVersionIDInTwoProjects(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("linked-a", false)
	q, qv1 := h.newProject("linked-b", false)
	pulled := v1
	pulled.ProjectID = q.ID
	pulled.Origin = OriginPulled
	if err := h.db.Create(&pulled).Error; err != nil {
		t.Fatalf("the same version must be storable in another project: %v", err)
	}
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: q.ID, Name: "shared", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{p.ID, q.ID} {
		if got, err := h.svc.GetVersion(context.Background(), id, ShortID(v1.ID)); err != nil || got.ID != v1.ID || got.ProjectID != id {
			t.Fatalf("GetVersion in project %s = %v, %v", id, got, err)
		}
	}
	if err := h.db.Create(&ProjectTag{ProjectID: p.ID, Name: "dangling", VersionID: qv1.ID}).Error; err == nil {
		t.Fatal("a tag must point at a version of its own project")
	}
}

func TestShortID(t *testing.T) {
	id := strings.Repeat("0123456789abcdef", 4)
	if got := ShortID(id); got != "0123456" {
		t.Fatalf("ShortID = %q", got)
	}
	if got := ShortID("abc"); got != "abc" {
		t.Fatalf("ShortID of a short string = %q, want it unchanged", got)
	}
}

func TestGetVersionByReference(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("refs", false)
	h.createVersion(CreateVersionRequest{ProjectID: p.ID, BaseVersionID: v1.ID, Spec: newerSpec(), Tags: []string{"beta"}})
	v2 := h.versions.versionsOf(t, p.ID)[1]
	ctx := context.Background()

	for ref, want := range map[string]string{
		v1.ID:                           v1.ID,
		ShortID(v1.ID):                  v1.ID,
		v1.ID[:8]:                       v1.ID,
		strings.ToUpper(ShortID(v2.ID)): v2.ID,
		"beta":                          v2.ID,
		LatestTag:                       v2.ID,
	} {
		got, err := h.svc.GetVersion(ctx, p.ID, ref)
		if err != nil || got.ID != want {
			t.Errorf("GetVersion(%q) = %v, %v; want %s", ref, got, err, ShortID(want))
		}
		if file, err := h.svc.GetVersionFile(ctx, p.ID, ref, FileManifest); err != nil || file == "" {
			t.Errorf("GetVersionFile(%q) = %q, %v", ref, file, err)
		}
		if v, err := h.svc.ResolveVersion(ctx, p.ID, ref); err != nil || v.ID != want || v.Manifest == "" {
			t.Errorf("ResolveVersion(%q) = %v, %v; want %s", ref, v, err, ShortID(want))
		}
	}
	for ref, wantErr := range map[string]error{
		"":                      ErrInvalidRequest,
		v1.ID[:3]:               ErrInvalidRequest,
		"nope":                  ErrNotFound,
		strings.Repeat("f", 64): ErrNotFound,
		"a%":                    ErrNotFound,
	} {
		if _, err := h.svc.GetVersion(ctx, p.ID, ref); !errors.Is(err, wantErr) {
			t.Errorf("GetVersion(%q): want %v, got %v", ref, wantErr, err)
		}
		if _, err := h.svc.GetVersionFile(ctx, p.ID, ref, FileLock); !errors.Is(err, wantErr) {
			t.Errorf("GetVersionFile(%q): want %v, got %v", ref, wantErr, err)
		}
		if _, err := h.svc.ResolveVersion(ctx, p.ID, ref); !errors.Is(err, wantErr) {
			t.Errorf("ResolveVersion(%q): want %v, got %v", ref, wantErr, err)
		}
	}
	_, q1 := h.newProject("refs-other", false)
	if _, err := h.svc.GetVersion(ctx, p.ID, q1.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("a version of another project: want ErrNotFound, got %v", err)
	}
}

func TestAmbiguousPrefixAndTagPrecedence(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("ambiguous", false)
	ctx := context.Background()
	// Two versions whose IDs share a prefix, written directly: recorded IDs
	// are hashes, so a shared prefix can't be arranged through the SDK.
	ids := []string{"abcd" + strings.Repeat("1", 60), "abcd" + strings.Repeat("2", 60)}
	for i, id := range ids {
		v := ProjectVersion{
			ID: id, ProjectID: p.ID, EnvironmentSpecification: v1.EnvironmentSpecification,
			ContentHash: v1.ContentHash, Origin: OriginPulled, Author: "remote",
			CreatedAt: v1.CreatedAt.Add(time.Duration(i+1) * time.Second),
		}
		if err := h.db.Create(&v).Error; err != nil {
			t.Fatal(err)
		}
	}
	if _, err := h.svc.GetVersion(ctx, p.ID, "abcd"); !errors.Is(err, ErrAmbiguousVersion) {
		t.Fatalf("shared prefix: want ErrAmbiguousVersion, got %v", err)
	}
	if got, err := h.svc.GetVersion(ctx, p.ID, "abcd2"); err != nil || got.ID != ids[1] {
		t.Fatalf("longer prefix = %v, %v; want %s", got, err, ShortID(ids[1]))
	}
	// A tag that looks like a prefix names its version, as a git ref would.
	if _, err := h.svc.SetTag(ctx, SetTagRequest{ProjectID: p.ID, Name: "abcd", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	if got, err := h.svc.GetVersion(ctx, p.ID, "abcd"); err != nil || got.ID != v1.ID {
		t.Fatalf("tag abcd = %v, %v; want version 1", got, err)
	}
}
