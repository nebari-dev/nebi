package registry

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"oras.land/oras-go/v2/registry/remote"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/oci"
)

// Publish and unpublish through the OCI implementation, end to end: the
// first against go-containerregistry's registry, the RealRegistry ones
// against the registry:2 processes CI runs (see realRegistryEnv and
// realRegistryNoDeleteEnv).

func TestPublishOCIRoundTrip(t *testing.T) {
	testPublishRoundTrip(t, newTestRegistry(t))
}

func TestRealRegistryPublishRoundTrip(t *testing.T) {
	testPublishRoundTrip(t, newRealTestRegistry(t))
}

func TestUnpublishOCIDeletesDisabled(t *testing.T) {
	reg := newTestRegistry(t)
	reg.set(func(r *testRegistry) { r.deletesDisabled = true })
	testUnpublishRefused(t, reg)
}

func TestRealRegistryUnpublishDeletesDisabled(t *testing.T) {
	testUnpublishRefused(t, newRealTestRegistryFrom(t, realRegistryNoDeleteEnv))
}

// publishToOCI publishes a new project's version to reg under team/env:v1
// through a Service that uses the OCI implementation, and returns the
// environment, the saved registry and the publication.
func publishToOCI(t *testing.T, reg *testRegistry) (*testEnv, *RegistrySummary, Publication) {
	t.Helper()
	e := newTestEnv(t, realRegistries)
	p, v := e.createProject("env")
	saved := e.addRegistry(AddRegistryRequest{Name: "r", URL: "http://" + reg.host + "/team"})
	if saved.Unpublish != Unknown {
		t.Errorf("a host that is not in the table starts %s, want unknown", saved.Unpublish)
	}
	done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: saved.ID, Repository: "team/env", Tag: "v1"})
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("publish ended %s: %s\n%s", done.Status, done.Error, e.logs(done.ID))
	}
	pub := e.row(p.ID, v.ID, saved.ID)
	if pub.Status != PublicationPublished || !strings.HasPrefix(pub.Digest, "sha256:") {
		t.Fatalf("publication = %+v", pub)
	}
	return e, saved, pub
}

// testPublishRoundTrip publishes, reads the bundle back with the OCI
// implementation and with today's nebi import (internal/oci), gives the
// manifest a second tag as another client would, unpublishes, and checks
// that neither tag nor the digest resolves any more.
func testPublishRoundTrip(t *testing.T, reg *testRegistry) {
	ctx := context.Background()
	e, saved, pub := publishToOCI(t, reg)
	var version struct{ Manifest, Lock string }
	if err := e.db.Table("client_project_versions").Select("manifest", "lock").Where("id = ?", pub.VersionID).Take(&version).Error; err != nil {
		t.Fatal(err)
	}
	impl := reg.open("", "")

	for _, ref := range []Ref{{Repository: "team/env", Tag: "v1"}, {Repository: "team/env", ID: pub.Digest}} {
		got, obj, err := impl.Get(ctx, ref)
		if err != nil {
			t.Fatalf("Get %s: %v", refString(ref), err)
		}
		if string(got.Manifest) != version.Manifest || string(got.Lock) != version.Lock || obj.ID != pub.Digest {
			t.Errorf("Get %s returned other bytes than the version's, or object %s", refString(ref), obj.ID)
		}
	}
	tags, _, err := impl.ListTags(ctx, "team/env", Page{})
	if err != nil || len(tags) != 1 || tags[0].Name != "v1" || tags[0].ID != pub.Digest {
		t.Errorf("tags = %+v, %v; want only v1", tags, err)
	}

	t.Run("today's import reads it", func(t *testing.T) {
		dir := t.TempDir()
		res, err := oci.ExtractBundle(ctx, reg.host+"/team/env", "v1", dir, oci.PullOptions{PlainHTTP: true})
		if err != nil {
			t.Fatalf("ExtractBundle: %v", err)
		}
		if res.Digest != pub.Digest || len(res.Assets) != 0 {
			t.Errorf("import result = %+v, want digest %s and no assets", res, pub.Digest)
		}
		for name, want := range map[string]string{"pixi.toml": version.Manifest, "pixi.lock": version.Lock} {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || string(got) != want {
				t.Errorf("imported %s = %q, %v", name, got, err)
			}
		}
	})

	// Another client adds its own tag to the same manifest.
	repo, err := remote.NewRepository(reg.host + "/team/env")
	if err != nil {
		t.Fatal(err)
	}
	repo.PlainHTTP = true
	desc, err := repo.Resolve(ctx, pub.Digest)
	if err != nil {
		t.Fatal(err)
	}
	if err := repo.Tag(ctx, desc, "extra"); err != nil {
		t.Fatalf("adding a second tag: %v", err)
	}

	reg.resetLog()
	done := e.unpublish(pub.ID)
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("unpublish ended %s: %s\n%s", done.Status, done.Error, e.logs(done.ID))
	}
	for _, ref := range []Ref{
		{Repository: "team/env", Tag: "v1"},
		{Repository: "team/env", Tag: "extra"},
		{Repository: "team/env", ID: pub.Digest},
	} {
		if _, _, err := impl.Get(ctx, ref); !errors.Is(err, ErrReferenceNotFound) {
			t.Errorf("Get %s after unpublish = %v, want ErrReferenceNotFound", refString(ref), err)
		}
	}
	if _, err := oci.PullBundle(ctx, reg.host+"/team/env", "v1", oci.PullOptions{PlainHTTP: true}); err == nil {
		t.Error("today's import still pulls the tag")
	}
	if n := len(e.rows()); n != 0 {
		t.Errorf("%d publication rows left", n)
	}
	if got := e.record(saved.ID).Unpublish; got != Supported {
		t.Errorf("registry Unpublish = %s, want supported", got)
	}
	checkDeletesByDigest(t, reg, 1)
}

// testUnpublishRefused unpublishes from a registry that refuses deletes:
// the registry becomes unsupported, the job fails with
// unpublish_unsupported, the row is published again and the bundle is
// still there.
func testUnpublishRefused(t *testing.T, reg *testRegistry) {
	ctx := context.Background()
	e, saved, pub := publishToOCI(t, reg)

	reg.resetLog()
	done := e.unpublish(pub.ID)
	if done.Status != jobs.StatusFailed || !strings.HasPrefix(done.Error, CodeUnpublishUnsupported+":") {
		t.Fatalf("unpublish = %s: %q, want failed with unpublish_unsupported\n%s", done.Status, done.Error, e.logs(done.ID))
	}
	t.Logf("the registry's refusal: %s", done.Error)
	if got := e.record(saved.ID).Unpublish; got != Unsupported {
		t.Errorf("registry Unpublish = %s, want unsupported", got)
	}
	row := e.row(pub.ProjectID, pub.VersionID, saved.ID)
	if row.Status != PublicationPublished || row.ErrorCode != CodeUnpublishUnsupported || row.Digest != pub.Digest {
		t.Errorf("row = %+v", row)
	}
	if _, _, err := reg.open("", "").Get(ctx, Ref{Repository: "team/env", Tag: "v1"}); err != nil {
		t.Errorf("the bundle is gone after a refused unpublish: %v", err)
	}
	checkDeletesByDigest(t, reg, 1)

	reg.resetLog()
	if _, err := e.svc.Unpublish(ctx, pub.ID); !errors.Is(err, ErrUnpublishUnsupported) {
		t.Errorf("a second Unpublish = %v, want ErrUnpublishUnsupported", err)
	}
	if got := reg.requestLog(); len(got) != 0 {
		t.Errorf("a refused Unpublish asked the registry: %q", got)
	}
}

// checkDeletesByDigest checks that the registry received want DELETE
// requests since its log was reset, each for a manifest by digest.
func checkDeletesByDigest(t *testing.T, reg *testRegistry, want int) {
	t.Helper()
	var deletes []string
	for _, line := range reg.requestLog() {
		if strings.HasPrefix(line, "DELETE ") {
			deletes = append(deletes, line)
		}
	}
	if len(deletes) != want {
		t.Errorf("DELETE requests = %q, want %d", deletes, want)
	}
	for _, d := range deletes {
		if !strings.Contains(d, "/manifests/sha256:") {
			t.Errorf("a DELETE that is not by digest: %s", d)
		}
	}
}
