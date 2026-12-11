package boot

import (
	"context"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// createProject creates a project through the API and waits for its job.
func createProject(t *testing.T, inst *Instance, name string) uuid.UUID {
	t.Helper()
	var created api.CreatedProject
	if code := callAPI(t, inst, http.MethodPost, "/projects",
		`{"name": "`+name+`", "spec": {"platforms": ["linux-64"], "channels": ["conda-forge"], "packages": []}}`, &created); code != http.StatusAccepted {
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
