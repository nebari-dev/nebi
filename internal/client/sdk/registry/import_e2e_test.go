package registry

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/oci"
)

// The import end to end, through the OCI implementation and a registry
// process: the go-containerregistry one in this process, and the real one
// NEBI_TEST_REGISTRY names.
func TestImportEndToEnd(t *testing.T) {
	testImportEndToEnd(t, newTestRegistry(t))
}

func TestRealRegistryImportEndToEnd(t *testing.T) {
	testImportEndToEnd(t, newRealTestRegistry(t))
}

// storeForImport stores a bundle in reg as a publish does, with the given
// credentials, and returns the stored object.
func storeForImport(t *testing.T, reg *testRegistry, username, secret, repository, tag string, b Bundle) *Object {
	t.Helper()
	obj, err := reg.open(username, secret).Put(context.Background(), repository, tag, b, nil)
	if err != nil {
		t.Fatalf("storing %s:%s: %v", repository, tag, err)
	}
	return obj
}

func testImportEndToEnd(t *testing.T, reg *testRegistry) {
	ctx := context.Background()
	const user, secret = "bot", "e2e-secret-4b1d"
	reg.set(func(r *testRegistry) { r.user, r.pass = user, secret })
	e := newTestEnv(t, realRegistries)
	saved := e.addRegistry(AddRegistryRequest{Name: "private", URL: "http://" + reg.host + "/team", Username: user, Secret: secret})

	b := importBundle("upstream")
	obj := storeForImport(t, reg, user, secret, "team/env", "v1", b)

	// A bundle published by today's nebi publish, with an asset file.
	old := importBundle("old")
	project := t.TempDir()
	writeFile(t, filepath.Join(project, artifact.ManifestFile), old.Manifest)
	writeFile(t, filepath.Join(project, artifact.LockFile), old.Lock)
	writeFile(t, filepath.Join(project, "data", "points.csv"), []byte("x,y\n"))
	if _, err := oci.Publish(ctx, project, oci.Registry{Host: reg.host, Username: user, Password: secret, PlainHTTP: true}, "team/old", "v1"); err != nil {
		t.Fatalf("publishing with today's nebi publish: %v", err)
	}

	t.Run("inspect", func(t *testing.T) {
		info, err := e.svc.InspectBundle(ctx, reg.host+"/team/env:v1", nil)
		if err != nil {
			t.Fatal(err)
		}
		if info.Name != "upstream" || info.Digest != obj.ID || !slices.Equal(info.Platforms, []string{"linux-64", "osx-arm64"}) {
			t.Errorf("InspectBundle = %+v", info)
		}
		// Host-less, in the named registry's namespace.
		if info, err := e.svc.InspectBundle(ctx, "env:v1", &saved.ID); err != nil || info.Digest != obj.ID {
			t.Errorf("host-less InspectBundle = %+v, %v", info, err)
		}
	})

	t.Run("import by tag", func(t *testing.T) {
		p, job := e.importAndWait(ImportProjectRequest{Reference: reg.host + "/team/env:v1", Name: "by-tag", Install: true})
		if job.Status != jobs.StatusCompleted {
			t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
		}
		v, err := e.local.ResolveVersion(ctx, p.ID, "latest")
		if err != nil {
			t.Fatal(err)
		}
		if v.Manifest != string(b.Manifest) || v.Lock != string(b.Lock) || v.Origin != local.OriginRegistry {
			t.Errorf("version: origin %s, same files %v", v.Origin, v.Manifest == string(b.Manifest) && v.Lock == string(b.Lock))
		}
		if d, err := e.local.GetProject(ctx, p.ID); err != nil || d.State != local.StateInstalled {
			t.Errorf("project = %+v, %v", d, err)
		}
		var pub Publication
		if err := e.db.First(&pub, "project_id = ?", p.ID).Error; err != nil {
			t.Fatalf("no publication: %v", err)
		}
		if pub.Status != PublicationPublished || pub.Digest != obj.ID || pub.RegistryID == nil || *pub.RegistryID != saved.ID ||
			pub.Host != reg.host || pub.Repository != "team/env" || pub.Tag != "v1" {
			t.Errorf("publication = %+v", pub)
		}
	})

	t.Run("import by digest", func(t *testing.T) {
		p, job := e.importAndWait(ImportProjectRequest{Reference: reg.host + "/team/env@" + obj.ID, Name: "by-digest"})
		if job.Status != jobs.StatusCompleted {
			t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
		}
		got, err := os.ReadFile(filepath.Join(p.Path, artifact.LockFile))
		if err != nil || !bytes.Equal(got, b.Lock) {
			t.Errorf("pixi.lock = %q, %v", got, err)
		}
		var n int64
		e.db.Model(&Publication{}).Where("project_id = ?", p.ID).Count(&n)
		if n != 0 {
			t.Errorf("an import by digest recorded %d publications", n)
		}
	})

	t.Run("a bundle with assets is its pixi files only", func(t *testing.T) {
		p, job := e.importAndWait(ImportProjectRequest{Reference: reg.host + "/team/old:v1", Name: "old"})
		if job.Status != jobs.StatusCompleted {
			t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
		}
		assertOnlyPixiFiles(t, p.Path)
	})

	t.Run("browse", func(t *testing.T) {
		repos, err := e.svc.ListRepositories(ctx, saved.ID)
		if err != nil {
			t.Fatal(err)
		}
		want := []Repository{{Name: "team/env"}, {Name: "team/old"}}
		if !slices.Equal(repos.Repositories, want) || repos.Truncated {
			t.Errorf("ListRepositories = %+v, want %+v", repos, want)
		}
		tags, err := e.svc.ListTags(ctx, saved.ID, "team/env")
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(tags.Tags, []Tag{{Name: "v1", Digest: obj.ID}}) || tags.Truncated {
			t.Errorf("ListTags = %+v", tags)
		}
	})

	t.Run("publish, then import", func(t *testing.T) {
		src, v := e.createProject("source")
		done := e.publish(src.ID, v.ID, PublishTarget{RegistryID: saved.ID, Repository: "team/source", Tag: "v1"})
		if done.Status != jobs.StatusCompleted {
			t.Fatalf("publish job = %+v\n%s", done, e.logs(done.ID))
		}
		row := e.row(src.ID, v.ID, saved.ID)

		p, job := e.importAndWait(ImportProjectRequest{Reference: reg.host + "/team/source:v1", Name: "republished"})
		if job.Status != jobs.StatusCompleted {
			t.Fatalf("import job = %+v\n%s", job, e.logs(job.ID))
		}
		got, err := e.local.ResolveVersion(ctx, p.ID, "latest")
		if err != nil {
			t.Fatal(err)
		}
		if got.Manifest != v.Manifest || got.Lock != v.Lock {
			t.Errorf("the imported version %s does not hold the files of the published version %s", got.ID, v.ID)
		}
		if !strings.Contains(e.logs(job.ID), row.Digest) {
			t.Errorf("the import did not fetch the published digest %s:\n%s", row.Digest, e.logs(job.ID))
		}
	})

	t.Run("refused credentials", func(t *testing.T) {
		wrong := "not-" + secret
		if _, err := e.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: saved.ID, Secret: &wrong}); err != nil {
			t.Fatal(err)
		}
		defer func() {
			s := secret
			if _, err := e.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: saved.ID, Secret: &s}); err != nil {
				t.Fatal(err)
			}
		}()
		_, err := e.svc.InspectBundle(ctx, reg.host+"/team/env:v1", nil)
		wantErr(t, "InspectBundle", err, ErrAuthFailed)
		p, job := e.importAndWait(ImportProjectRequest{Reference: reg.host + "/team/env:v1", Name: "refused"})
		if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, ErrAuthFailed.Error()) {
			t.Errorf("job %s %q", job.Status, job.Error)
		}
		if _, err := os.Stat(p.Path); !os.IsNotExist(err) {
			t.Errorf("the failed import left its directory: %v", err)
		}
	})

	t.Run("a missing tag", func(t *testing.T) {
		_, err := e.svc.InspectBundle(ctx, reg.host+"/team/env:nope", nil)
		wantErr(t, "InspectBundle", err, ErrReferenceNotFound)
	})
}
