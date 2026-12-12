package cli

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// TestDeleteChecksServerFirst: a version that is on a server and
// published is refused as on the server, with or without
// ForgetPublications, so the user is never asked to unpublish a version
// that then cannot be deleted. newService runs sdkserver.CheckVersionDelete
// before registry.CheckVersionDelete.
func TestDeleteChecksServerFirst(t *testing.T) {
	dataDir := setupCLI(t)
	p := createDemo(t, "demo")
	projectID := uuid.MustParse(p.ID)

	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := newService(t.Context(), owner)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.close() })

	appendToFile(t, filepath.Join(p.Path, artifact.ManifestFile), "# second\n")
	res, err := s.sdk.CreateResolvedVersion(t.Context(), projectID, "second", nil)
	if err != nil {
		t.Fatal(err)
	}
	v2 := res.Version.ID
	link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: projectID, ServerURL: "https://nebi.example.com", ServerProjectID: uuid.NewString(), Status: "ok"}
	for _, row := range []any{
		&link,
		&sdkserver.ServerVersion{LinkID: link.ID, ID: v2, ContentHash: res.Version.ContentHash},
		&registry.Publication{ID: uuid.New(), ProjectID: projectID, VersionID: v2, Host: "ghcr.io", Repository: "acme/demo", Tag: "2", Digest: "sha256:2", Status: registry.PublicationPublished},
	} {
		if err := s.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, forget := range []bool{false, true} {
		err := s.sdk.DeleteVersion(t.Context(), local.DeleteVersionRequest{ProjectID: projectID, VersionID: v2, ForgetPublications: forget})
		var published *local.VersionPublishedError
		if !errors.Is(err, local.ErrVersionOnServer) || errors.As(err, &published) {
			t.Fatalf("delete with ForgetPublications %v: %v, want ErrVersionOnServer", forget, err)
		}
	}
}
