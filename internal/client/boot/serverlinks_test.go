package boot

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// createProject creates a project through the API and waits for its job.
func createProject(t *testing.T, inst *Instance, name string) uuid.UUID {
	t.Helper()
	var created api.CreatedProject
	if code := callAPI(t, inst, http.MethodPost, "/projects",
		`{"name": "`+name+`", "description": "First version", "spec": {"platforms": ["linux-64"], "channels": ["conda-forge"], "packages": []}}`, &created); code != http.StatusAccepted {
		t.Fatalf("POST /projects = %d %+v", code, created)
	}
	if _, err := inst.runner.Wait(context.Background(), uuid.MustParse(created.Job.ID)); err != nil {
		t.Fatal(err)
	}
	return uuid.MustParse(created.Project.ID)
}

// Deleting a project deletes its server links and their copies, in the
// same transaction: the app passes sdkserver.DeleteLinks to the project SDK.
func TestProjectDeleteRemovesServerLinks(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	inst := start(t, testOptions(t, jobs.OwnerWeb, t.TempDir()))
	projectID := createProject(t, inst, "demo")
	link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: projectID, ServerURL: "https://nebi.example.com", ServerProjectID: uuid.NewString(), Status: "ok"}
	if err := inst.db.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
	if err := inst.db.Create(&sdkserver.ServerVersion{LinkID: link.ID, ID: "v", ContentHash: "sha-0"}).Error; err != nil {
		t.Fatal(err)
	}

	if code := callAPI(t, inst, http.MethodDelete, "/projects/"+projectID.String(), "", nil); code != http.StatusNoContent {
		t.Fatalf("DELETE /projects/{id} = %d", code)
	}
	var links, versions int64
	inst.db.Model(&sdkserver.ProjectLink{}).Count(&links)
	inst.db.Model(&sdkserver.ServerVersion{}).Count(&versions)
	if links != 0 || versions != 0 {
		t.Fatalf("%d links and %d copied versions left after the project was deleted", links, versions)
	}
}

// The server SDK reads the publications that are published on this
// machine through the registry SDK.
func TestPublishedRefs(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	inst := start(t, testOptions(t, jobs.OwnerWeb, t.TempDir()))
	projectID := createProject(t, inst, "demo")
	for _, pub := range []registry.Publication{
		{ID: uuid.New(), ProjectID: projectID, VersionID: "v1", Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1", Status: registry.PublicationPublished},
		{ID: uuid.New(), ProjectID: projectID, VersionID: "v2", Host: "ghcr.io", Repository: "acme/demo", Tag: "2", Status: registry.PublicationFailed},
	} {
		if err := inst.db.Create(&pub).Error; err != nil {
			t.Fatal(err)
		}
	}
	refs, err := publishedRefs(inst.regs)(context.Background(), projectID)
	if err != nil {
		t.Fatal(err)
	}
	want := sdkserver.PublishedRef{VersionID: "v1", Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}
	if len(refs) != 1 || refs[0] != want {
		t.Fatalf("publishedRefs = %+v, want %+v", refs, want)
	}
}

// TestDeleteChecksServerFirst: a version that is on a server and
// published is refused as on the server, with or without
// ForgetPublications, so the user is never asked to unpublish a version
// that then cannot be deleted. The app runs sdkserver.CheckVersionDelete
// before registry.CheckVersionDelete.
func TestDeleteChecksServerFirst(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	inst := start(t, testOptions(t, jobs.OwnerWeb, t.TempDir()))
	ctx := context.Background()
	projectID := createProject(t, inst, "demo")
	p, err := inst.svc.GetProject(ctx, projectID)
	if err != nil {
		t.Fatal(err)
	}
	// The fake pixi of these tests writes no lock and accepts any, so the
	// project has no version yet: record two from the project directory.
	var res *local.CreateVersionResult
	for _, line := range []string{"# first\n", "# second\n"} {
		manifest := filepath.Join(p.Path, artifact.ManifestFile)
		data, err := os.ReadFile(manifest)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(manifest, append(data, line...), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(p.Path, artifact.LockFile), []byte("version: 6\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if res, err = inst.svc.CreateResolvedVersion(ctx, projectID, line, nil); err != nil {
			t.Fatal(err)
		}
	}
	v2 := res.Version.ID
	link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: projectID, ServerURL: "https://nebi.example.com", ServerProjectID: uuid.NewString(), Status: "ok"}
	for _, row := range []any{
		&link,
		&sdkserver.ServerVersion{LinkID: link.ID, ID: v2, ContentHash: res.Version.ContentHash},
		&registry.Publication{ID: uuid.New(), ProjectID: projectID, VersionID: v2, Host: "ghcr.io", Repository: "acme/demo", Tag: "2", Digest: "sha256:2", Status: registry.PublicationPublished},
	} {
		if err := inst.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	for _, forget := range []bool{false, true} {
		err := inst.svc.DeleteVersion(ctx, local.DeleteVersionRequest{ProjectID: projectID, VersionID: v2, ForgetPublications: forget})
		var published *local.VersionPublishedError
		if !errors.Is(err, local.ErrVersionOnServer) || errors.As(err, &published) {
			t.Fatalf("delete with ForgetPublications %v: %v, want ErrVersionOnServer", forget, err)
		}
	}
}
