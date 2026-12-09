package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// importBundle is a bundle whose pixi.toml describes a workspace called
// name, with the lock the fake pixi accepts for it.
func importBundle(name string) Bundle {
	manifest := fmt.Sprintf("[workspace]\nname = %q\ndescription = \"the %s environment\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\", \"osx-arm64\"]\n\n[dependencies]\npython = \"3.12.*\"\n", name, name)
	return Bundle{Manifest: []byte(manifest), Lock: []byte(fakeLockFor(manifest))}
}

// seedBundle stores b in the in-memory registry for host, as a publish
// would, and returns the stored object.
func (e *testEnv) seedBundle(host, repository, tag string, b Bundle) *Object {
	e.t.Helper()
	obj, err := e.registry(host).Put(context.Background(), repository, tag, b, nil)
	if err != nil {
		e.t.Fatalf("Put %s/%s:%s: %v", host, repository, tag, err)
	}
	return obj
}

// methods returns the names of the calls a registry received.
func methods(reg *MemoryRegistry) []string {
	var out []string
	for _, c := range reg.Calls() {
		out = append(out, c.Method)
	}
	return out
}

// importAndWait imports and waits for the job.
func (e *testEnv) importAndWait(req ImportProjectRequest) (*local.Project, jobs.Job) {
	e.t.Helper()
	p, job, err := e.svc.ImportProject(context.Background(), req)
	if err != nil {
		e.t.Fatalf("ImportProject(%s): %v", req.Reference, err)
	}
	return p, e.wait(job)
}

// publications returns every publication row.
func (e *testEnv) publications() []Publication {
	e.t.Helper()
	var list []Publication
	if err := e.db.Order("created_at").Find(&list).Error; err != nil {
		e.t.Fatal(err)
	}
	return list
}

// projectCount returns the number of local projects.
func (e *testEnv) projectCount() int {
	e.t.Helper()
	list, err := e.local.ListProjects(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	return len(list)
}

func TestInspectBundle(t *testing.T) {
	e := newTestEnv(t)
	digests := e.useDigests("ghcr.io")
	b := importBundle("upstream")
	obj := e.seedBundle("ghcr.io", "nebari-dev/env", "v1", b)
	obj.ID = digests.digestOf(obj)
	reg := e.registry("ghcr.io")
	before := len(reg.Calls())

	for _, ref := range []string{"ghcr.io/nebari-dev/env:v1", "ghcr.io/nebari-dev/env@" + obj.ID} {
		info, err := e.svc.InspectBundle(context.Background(), ref, nil)
		if err != nil {
			t.Fatalf("InspectBundle(%s): %v", ref, err)
		}
		want := BundleInfo{Name: "upstream", Description: "the upstream environment", Platforms: []string{"linux-64", "osx-arm64"}, Digest: obj.ID}
		if info.Name != want.Name || info.Description != want.Description || !slices.Equal(info.Platforms, want.Platforms) || info.Digest != want.Digest {
			t.Errorf("InspectBundle(%s) = %+v, want %+v", ref, info, want)
		}
	}
	// Stat and GetManifest only: pixi.lock is not fetched.
	if got := methods(reg)[before:]; !slices.Equal(got, []string{"Stat", "GetManifest", "Stat", "GetManifest"}) {
		t.Errorf("calls = %q", got)
	}
	// GetManifest reads the digest Stat resolved, not the tag again.
	if c := reg.Calls()[before+1]; c.ID == "" || c.Tag != "" {
		t.Errorf("GetManifest got %+v, want the digest", c)
	}
	// It creates nothing.
	if n := e.projectCount(); n != 0 {
		t.Errorf("%d projects after an inspect", n)
	}
	if jobs := e.runner.List(jobs.ListFilter{}); len(jobs) != 0 {
		t.Errorf("jobs after an inspect: %+v", jobs)
	}
	if pubs := e.publications(); len(pubs) != 0 {
		t.Errorf("publications after an inspect: %+v", pubs)
	}
}

// A bundle with no platforms reports an empty list, not nil, so the API
// sends [].
func TestInspectBundleNoPlatforms(t *testing.T) {
	e := newTestEnv(t)
	manifest := "[workspace]\nname = \"bare\"\n"
	e.seedBundle("ghcr.io", "env", "v1", Bundle{Manifest: []byte(manifest), Lock: []byte("x")})
	info, err := e.svc.InspectBundle(context.Background(), "ghcr.io/env:v1", nil)
	if err != nil || info.Platforms == nil || len(info.Platforms) != 0 || info.Name != "bare" {
		t.Errorf("InspectBundle = %+v, %v", info, err)
	}
}

// Each typed error of the table is returned for its case by InspectBundle,
// and fails an import's job with its message.
func TestImportErrors(t *testing.T) {
	ctx := context.Background()
	registryErrors := []error{ErrReferenceNotFound, ErrAuthFailed, ErrDenied, ErrUnreachable, ErrNotNebiBundle, ErrBundleTooLarge, ErrBundleCorrupt}

	t.Run("synchronous", func(t *testing.T) {
		e := newTestEnv(t)
		e.addRegistry(AddRegistryRequest{Name: "a", URL: "ghcr.io/team", Username: "a"})
		e.addRegistry(AddRegistryRequest{Name: "b", URL: "ghcr.io/team", Username: "b"})
		unknown := uuid.New()
		for _, c := range []struct {
			name, ref  string
			registryID *uuid.UUID
			want       error
		}{
			{"no host", "nebari-dev/env:v1", nil, ErrInvalidReference},
			{"no repository", "ghcr.io/:v1", nil, ErrInvalidReference},
			{"no tag or digest", "ghcr.io/nebari-dev/env", nil, ErrInvalidReference},
			{"unknown registry", "ghcr.io/env:v1", &unknown, ErrNotFound},
			{"ambiguous", "ghcr.io/team/env:v1", nil, ErrAmbiguousRegistry},
		} {
			_, err := e.svc.InspectBundle(ctx, c.ref, c.registryID)
			wantErr(t, "InspectBundle "+c.name, err, c.want)
			_, job, err := e.svc.ImportProject(ctx, ImportProjectRequest{Reference: c.ref, RegistryID: c.registryID, Name: "env"})
			wantErr(t, "ImportProject "+c.name, err, c.want)
			if job != nil {
				t.Errorf("%s: a job was submitted", c.name)
			}
		}
		if n := e.projectCount(); n != 0 {
			t.Errorf("%d projects after refused imports", n)
		}
		if calls := e.registry("ghcr.io").Calls(); len(calls) != 0 {
			t.Errorf("the registry was asked: %+v", calls)
		}
	})

	t.Run("from the registry", func(t *testing.T) {
		for _, want := range registryErrors {
			for _, method := range []string{"Stat", "GetManifest", "Get"} {
				e := newTestEnv(t)
				e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
				e.registry("ghcr.io").Fail(method, fmt.Errorf("%w: from %s", want, method))
				_, err := e.svc.InspectBundle(ctx, "ghcr.io/env:v1", nil)
				if method == "Get" {
					if err != nil {
						t.Errorf("InspectBundle must not call Get: %v", err)
					}
				} else {
					wantErr(t, "InspectBundle with "+method+" failing", err, want)
				}
				if method == "GetManifest" {
					continue // the import job does not call it
				}
				p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env"})
				if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, want.Error()) {
					t.Errorf("import with %s failing with %v: job %s %q", method, want, job.Status, job.Error)
				}
				if _, err := e.local.GetProject(ctx, p.ID); !errors.Is(err, local.ErrNotFound) {
					t.Errorf("import with %s failing: the project is still there: %v", method, err)
				}
			}
		}
	})

	t.Run("pixi.toml that does not parse", func(t *testing.T) {
		e := newTestEnv(t)
		e.seedBundle("ghcr.io", "env", "v1", Bundle{Manifest: []byte("not = [toml"), Lock: []byte("x")})
		_, err := e.svc.InspectBundle(ctx, "ghcr.io/env:v1", nil)
		wantErr(t, "InspectBundle", err, ErrNotNebiBundle)
		_, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env"})
		if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, ErrNotNebiBundle.Error()) {
			t.Errorf("job %s %q", job.Status, job.Error)
		}
	})

	t.Run("a missing reference", func(t *testing.T) {
		e := newTestEnv(t)
		_, err := e.svc.InspectBundle(ctx, "ghcr.io/env:v1", nil)
		wantErr(t, "InspectBundle", err, ErrReferenceNotFound)
	})
}

func TestImportProjectByTag(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	b := importBundle("upstream")
	obj := e.seedBundle("ghcr.io", "nebari-dev/env", "v1", b)

	p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/nebari-dev/env:v1", Name: "my-env"})
	if job.Status != jobs.StatusCompleted || job.Type != jobs.TypeRegistryImport {
		t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
	}
	if p.Name != "my-env" || filepath.Base(p.Path) != "my-env" {
		t.Errorf("project = %+v", p)
	}
	v, err := e.local.ResolveVersion(ctx, p.ID, "latest")
	if err != nil {
		t.Fatal(err)
	}
	if v.Manifest != string(b.Manifest) || v.Lock != string(b.Lock) || v.Origin != local.OriginRegistry || v.BaseVersionID != nil {
		t.Errorf("version = origin %s, base %v, files equal %v", v.Origin, v.BaseVersionID, v.Manifest == string(b.Manifest) && v.Lock == string(b.Lock))
	}
	for name, want := range map[string][]byte{artifact.ManifestFile: b.Manifest, artifact.LockFile: b.Lock} {
		got, err := os.ReadFile(filepath.Join(p.Path, name))
		if err != nil || !bytes.Equal(got, want) {
			t.Errorf("%s on disk = %q, %v", name, got, err)
		}
	}
	// The job fetched by the digest Stat resolved, not by the tag again.
	calls := e.registry("ghcr.io").Calls()
	if got := methods(e.registry("ghcr.io")); !slices.Equal(got[len(got)-2:], []string{"Stat", "Get"}) {
		t.Errorf("calls = %q", got)
	}
	if last := calls[len(calls)-1]; last.ID != obj.ID {
		t.Errorf("Get got %+v, want the digest", last)
	}

	pubs := e.publications()
	if len(pubs) != 1 {
		t.Fatalf("want one publication, got %+v", pubs)
	}
	pub := pubs[0]
	if pub.ProjectID != p.ID || pub.VersionID != v.ID || pub.Status != PublicationPublished || pub.Host != "ghcr.io" ||
		pub.Repository != "nebari-dev/env" || pub.Tag != "v1" || pub.Digest != obj.ID || pub.RegistryID != nil ||
		pub.JobID == nil || *pub.JobID != job.ID {
		t.Errorf("publication = %+v", pub)
	}
	logs := e.logs(job.ID)
	for _, want := range []string{"anonymously", "resolved ghcr.io/nebari-dev/env:v1 to " + obj.ID, "fetched pixi.toml", "recorded the version as published"} {
		if !strings.Contains(logs, want) {
			t.Errorf("job log lacks %q:\n%s", want, logs)
		}
	}

	// With no saved registry there are no credentials to unpublish with,
	// and the error does not claim a registry was removed.
	_, err = e.svc.Unpublish(context.Background(), pub.ID)
	if !errors.Is(err, ErrRegistryRemoved) || !strings.Contains(err.Error(), "imported without a saved registry") {
		t.Errorf("Unpublish = %v, want ErrRegistryRemoved saying it was imported without a saved registry", err)
	}
}

func TestImportProjectByDigest(t *testing.T) {
	e := newTestEnv(t)
	digests := e.useDigests("ghcr.io")
	b := importBundle("upstream")
	obj := e.seedBundle("ghcr.io", "env", "v1", b)
	obj.ID = digests.digestOf(obj)
	p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env@" + obj.ID, Name: "my-env"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
	}
	v, err := e.local.ResolveVersion(context.Background(), p.ID, "latest")
	if err != nil || v.Manifest != string(b.Manifest) || v.Lock != string(b.Lock) {
		t.Fatalf("version = %+v, %v", v, err)
	}
	if pubs := e.publications(); len(pubs) != 0 {
		t.Errorf("an import by digest recorded %+v", pubs)
	}
	if logs := e.logs(job.ID); !strings.Contains(logs, "imported by digest "+obj.ID) {
		t.Errorf("the job log lacks the digest:\n%s", logs)
	}
}

// The stored credentials of the matching registry are used for a private
// repository; a public one is read anonymously when no registry matches.
func TestImportCredentials(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	private := e.addRegistry(AddRegistryRequest{Name: "private", URL: "http://registry.example:5000/team", Username: "bot", Secret: "tok"})
	e.seedBundle("registry.example:5000", "team/env", "v1", importBundle("env"))
	e.seedBundle("public.example", "env", "v1", importBundle("env"))

	p, job := e.importAndWait(ImportProjectRequest{Reference: "registry.example:5000/team/env:v1", Name: "from-private"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
	}
	cfgs := e.configs()
	last := cfgs[len(cfgs)-1]
	if last.Host != "registry.example:5000" || !last.PlainHTTP || last.Username != "bot" || last.Secret != "tok" {
		t.Errorf("the import used %v, want the private registry's credentials", last)
	}
	if pubs := e.publications(); len(pubs) != 1 || pubs[0].RegistryID == nil || *pubs[0].RegistryID != private.ID {
		t.Errorf("publications = %+v, want one naming the registry", pubs)
	}
	if logs := e.logs(job.ID); !strings.Contains(logs, `credentials of registry "private"`) {
		t.Errorf("the job log does not say which credentials:\n%s", logs)
	}
	if pubs := e.publications(); pubs[0].ProjectID != p.ID {
		t.Errorf("publication of project %s, want %s", pubs[0].ProjectID, p.ID)
	}

	_, job = e.importAndWait(ImportProjectRequest{Reference: "public.example/env:v1", Name: "from-public"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
	}
	cfgs = e.configs()
	last = cfgs[len(cfgs)-1]
	if last.Kind != KindOCI || last.Host != "public.example" || last.PlainHTTP || last.Username != "" || last.Secret != "" || len(last.Settings) != 0 {
		t.Errorf("the anonymous import used %v", last)
	}
	pubs := e.publications()
	if len(pubs) != 2 || pubs[1].RegistryID != nil || pubs[1].Host != "public.example" {
		t.Errorf("publications = %+v, want the anonymous one with no registry", pubs)
	}

	// InspectBundle picks the same credentials.
	if _, err := e.svc.InspectBundle(ctx, "registry.example:5000/team/env:v1", nil); err != nil {
		t.Fatal(err)
	}
	cfgs = e.configs()
	if last := cfgs[len(cfgs)-1]; last.Secret != "tok" {
		t.Errorf("InspectBundle used %v", last)
	}
}

// Two registries on one host are told apart by namespace; when they cannot
// be, ErrAmbiguousRegistry names the candidates.
func TestImportAmbiguity(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	teamA := e.addRegistry(AddRegistryRequest{Name: "team a", URL: "ghcr.io/team-a", Username: "a", Secret: "sa"})
	teamB := e.addRegistry(AddRegistryRequest{Name: "team b", URL: "ghcr.io/team-b", Username: "b", Secret: "sb"})
	for _, repo := range []string{"team-a/env", "team-b/env", "team-a/sub/env", "other/env", "team-ab/env"} {
		e.seedBundle("ghcr.io", repo, "v1", importBundle("env"))
	}
	usedFor := func(ref string) (RegistryConfig, error) {
		t.Helper()
		_, err := e.svc.InspectBundle(ctx, ref, nil)
		cfgs := e.configs()
		if err != nil || len(cfgs) == 0 {
			return RegistryConfig{}, err
		}
		return cfgs[len(cfgs)-1], nil
	}
	for ref, want := range map[string]string{
		"ghcr.io/team-a/env:v1":     "a",
		"ghcr.io/team-b/env:v1":     "b",
		"ghcr.io/team-a/sub/env:v1": "a",
		"GHCR.IO/team-b/env:v1":     "b",
	} {
		cfg, err := usedFor(ref)
		if err != nil || cfg.Username != want {
			t.Errorf("%s: used %v, %v; want registry %s", ref, cfg, err, want)
		}
	}

	// A namespace is a prefix by whole path components: team-ab is not
	// under team-a. Neither registry matches, and neither is picked.
	for _, ref := range []string{"ghcr.io/other/env:v1", "ghcr.io/team-ab/env:v1"} {
		_, err := e.svc.InspectBundle(ctx, ref, nil)
		var amb *AmbiguousRegistryError
		if !errors.As(err, &amb) || !errors.Is(err, ErrAmbiguousRegistry) {
			t.Fatalf("%s: got %v, want an *AmbiguousRegistryError", ref, err)
		}
		want := []RegistryCandidate{{ID: teamA.ID, Name: "team a"}, {ID: teamB.ID, Name: "team b"}}
		if amb.Host != "ghcr.io" || !slices.Equal(amb.Candidates, want) {
			t.Errorf("%s: error = %+v", ref, amb)
		}
	}

	// The most specific namespace wins: an empty namespace is a prefix of
	// every repository, the least specific one.
	e.addRegistry(AddRegistryRequest{Name: "whole host", URL: "ghcr.io", Username: "all"})
	for ref, want := range map[string]string{"ghcr.io/team-a/env:v1": "a", "ghcr.io/other/env:v1": "all"} {
		cfg, err := usedFor(ref)
		if err != nil || cfg.Username != want {
			t.Errorf("%s: used %v, %v; want registry %s", ref, cfg, err, want)
		}
	}

	// Two registries with the same namespace tie: only those two are
	// candidates.
	twin := e.addRegistry(AddRegistryRequest{Name: "team a again", URL: "ghcr.io/team-a", Username: "a2"})
	_, _, err := e.svc.ImportProject(ctx, ImportProjectRequest{Reference: "ghcr.io/team-a/env:v1", Name: "env"})
	var amb *AmbiguousRegistryError
	if !errors.As(err, &amb) || len(amb.Candidates) != 2 || amb.Candidates[0].ID != teamA.ID || amb.Candidates[1].ID != twin.ID {
		t.Fatalf("tie: got %v", err)
	}

	// Naming a registry settles it.
	p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/team-a/env:v1", RegistryID: &twin.ID, Name: "env"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
	}
	cfgs := e.configs()
	if last := cfgs[len(cfgs)-1]; last.Username != "a2" {
		t.Errorf("the named registry was not used: %v", last)
	}
	if pubs := e.publications(); len(pubs) != 1 || *pubs[0].RegistryID != twin.ID || pubs[0].ProjectID != p.ID {
		t.Errorf("publications = %+v", pubs)
	}
}

// A named registry resolves a reference without a host against its host
// and namespace, and refuses one with another host.
func TestImportNamedRegistry(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	withNS := e.addRegistry(AddRegistryRequest{Name: "ghcr", URL: "ghcr.io/nebari-dev", Username: "bot"})
	noNS := e.addRegistry(AddRegistryRequest{Name: "local", URL: "http://localhost:5000"})
	digests := e.useDigests("ghcr.io")
	obj := e.seedBundle("ghcr.io", "nebari-dev/my-env", "a3f9c1b", importBundle("my-env"))
	obj.ID = digests.digestOf(obj)
	e.seedBundle("localhost:5000", "my-env", "v1", importBundle("my-env"))

	info, err := e.svc.InspectBundle(ctx, "my-env:a3f9c1b", &withNS.ID)
	if err != nil || info.Digest != obj.ID {
		t.Fatalf("host-less inspect = %+v, %v", info, err)
	}
	info, err = e.svc.InspectBundle(ctx, "my-env@"+obj.ID, &withNS.ID)
	if err != nil || info.Digest != obj.ID {
		t.Fatalf("host-less inspect by digest = %+v, %v", info, err)
	}
	if _, err := e.svc.InspectBundle(ctx, "my-env:v1", &noNS.ID); err != nil {
		t.Fatalf("host-less inspect without a namespace: %v", err)
	}
	// A reference with the registry's host is read as it is, with the
	// namespace it spells out.
	if _, err := e.svc.InspectBundle(ctx, "ghcr.io/nebari-dev/my-env:a3f9c1b", &withNS.ID); err != nil {
		t.Fatalf("inspect with the host: %v", err)
	}

	_, job := e.importAndWait(ImportProjectRequest{Reference: "my-env:a3f9c1b", RegistryID: &withNS.ID, Name: "my-env"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
	}
	pubs := e.publications()
	if len(pubs) != 1 || pubs[0].Host != "ghcr.io" || pubs[0].Repository != "nebari-dev/my-env" || pubs[0].Tag != "a3f9c1b" {
		t.Errorf("publication = %+v, want the reference spelled out", pubs)
	}

	// Another host than the named registry's is refused before any request.
	calls := len(e.registry("quay.io").Calls())
	_, err = e.svc.InspectBundle(ctx, "quay.io/nebari-dev/my-env:a3f9c1b", &withNS.ID)
	wantErr(t, "inspect with another host", err, ErrInvalidReference)
	_, _, err = e.svc.ImportProject(ctx, ImportProjectRequest{Reference: "quay.io/nebari-dev/my-env:a3f9c1b", RegistryID: &withNS.ID, Name: "other"})
	wantErr(t, "import with another host", err, ErrInvalidReference)
	if len(e.registry("quay.io").Calls()) != calls {
		t.Error("a request was made for a reference refused up front")
	}
}

// A taken name or path is refused before any request to the registry.
func TestImportChecksNameAndPathBeforeTheRegistry(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	taken, _ := e.createProject("taken")
	e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
	reg := e.registry("ghcr.io")
	before := len(reg.Calls())
	notEmpty := t.TempDir()
	if err := os.WriteFile(filepath.Join(notEmpty, "pixi.toml"), []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		name, project, path string
		want                error
	}{
		{"invalid name", "Not valid", "", local.ErrInvalidName},
		{"taken name", "taken", "", local.ErrNameTaken},
		{"taken path", "other", taken.Path, local.ErrPathTaken},
		{"directory with a pixi.toml", "other", notEmpty, local.ErrPathNotEmpty},
		{"protected path", "other", e.projectsDir, local.ErrProtectedPath},
	} {
		_, job, err := e.svc.ImportProject(ctx, ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: c.project, Path: c.path})
		wantErr(t, c.name, err, c.want)
		if job != nil {
			t.Errorf("%s: a job was submitted", c.name)
		}
	}
	if got := reg.Calls()[before:]; len(got) != 0 {
		t.Errorf("the registry was asked: %+v", got)
	}
}

// A bundle whose lock does not match its manifest fails with
// local.ErrLockStale, and leaves nothing.
func TestImportStaleLock(t *testing.T) {
	e := newTestEnv(t)
	b := importBundle("env")
	b.Lock = []byte("version: 6\n# a lock for another manifest\n")
	e.seedBundle("ghcr.io", "env", "v1", b)
	p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env"})
	if job.Status != jobs.StatusFailed || !strings.Contains(job.Error, local.ErrLockStale.Error()) {
		t.Fatalf("job %s %q", job.Status, job.Error)
	}
	if _, err := e.local.GetProject(context.Background(), p.ID); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("the project is still there: %v", err)
	}
	if _, err := os.Stat(p.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the project directory is still there: %v", err)
	}
	if pubs := e.publications(); len(pubs) != 0 {
		t.Errorf("a failed import recorded %+v", pubs)
	}
}

// After a failed import there is no project row and no directory nebi
// created; the name can be used again.
func TestImportFailureLeavesNothing(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
	e.registry("ghcr.io").Fail("Get", fmt.Errorf("%w: blob gone", ErrBundleCorrupt))
	dir := filepath.Join(t.TempDir(), "new", "env")
	p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env", Path: dir})
	if job.Status != jobs.StatusFailed {
		t.Fatalf("job = %+v", job)
	}
	if _, err := e.local.GetProject(ctx, p.ID); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("the project is still there: %v", err)
	}
	if _, err := os.Stat(filepath.Dir(dir)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory nebi created is still there: %v", err)
	}
	e.registry("ghcr.io").Fail("Get", nil)
	if _, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env", Path: dir}); job.Status != jobs.StatusCompleted {
		t.Errorf("retry: %+v", job)
	}
}

func TestImportCancelled(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
	gate := make(chan struct{})
	started := make(chan struct{})
	blocking := &blockingRegistry{MemoryRegistry: e.registry("ghcr.io"), started: started, gate: gate}
	e.svc.newRegistry = func(RegistryConfig) (Registry, error) { return blocking, nil }

	p, job, err := e.svc.ImportProject(ctx, ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env"})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := e.runner.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if done := e.wait(job); done.Status != jobs.StatusCancelled {
		t.Fatalf("job = %+v", done)
	}
	if _, err := e.local.GetProject(ctx, p.ID); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("the project is still there: %v", err)
	}
	if _, err := os.Stat(p.Path); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the project directory is still there: %v", err)
	}
}

// blockingRegistry holds Get until the gate closes or the call is
// cancelled.
type blockingRegistry struct {
	*MemoryRegistry
	started chan struct{}
	gate    chan struct{}
}

func (b *blockingRegistry) Get(ctx context.Context, ref Ref) (*Bundle, *Object, error) {
	close(b.started)
	select {
	case <-b.gate:
	case <-ctx.Done():
		return nil, nil, ctx.Err()
	}
	return b.MemoryRegistry.Get(ctx, ref)
}

func TestImportInstall(t *testing.T) {
	ctx := context.Background()

	t.Run("installs", func(t *testing.T) {
		e := newTestEnv(t)
		e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
		p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env", Install: true})
		if job.Status != jobs.StatusCompleted || job.Stage != local.StageInstall {
			t.Fatalf("job = %+v\n%s", job, e.logs(job.ID))
		}
		d, err := e.local.GetProject(ctx, p.ID)
		if err != nil || d.State != local.StateInstalled {
			t.Errorf("project = %+v, %v", d, err)
		}
	})
	t.Run("a failed install keeps the project", func(t *testing.T) {
		e := newTestEnv(t)
		e.pixi.installErr = errors.New("install broke")
		e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
		p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env", Install: true})
		if job.Status != jobs.StatusFailed {
			t.Fatalf("job = %+v", job)
		}
		d, err := e.local.GetProject(ctx, p.ID)
		if err != nil || d.State != local.StateInstallFailed || d.VersionCount != 1 {
			t.Fatalf("project = %+v, %v", d, err)
		}
		// The version is recorded, so it is marked published to its source.
		if pubs := e.publications(); len(pubs) != 1 || pubs[0].ProjectID != p.ID {
			t.Errorf("publications = %+v", pubs)
		}
	})
}

// When the reference is already held by another version's publication the
// import keeps that record, records nothing, and does not fail.
func TestImportSourceRecordCollision(t *testing.T) {
	e := newTestEnv(t)
	e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
	first, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "first"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("first import: %+v", job)
	}
	_, job = e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "second"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("second import: %+v\n%s", job, e.logs(job.ID))
	}
	pubs := e.publications()
	if len(pubs) != 1 || pubs[0].ProjectID != first.ID {
		t.Errorf("publications = %+v, want only the first project's", pubs)
	}
	if logs := e.logs(job.ID); !strings.Contains(logs, "already recorded as the publication of another version") {
		t.Errorf("the job log does not say why nothing was recorded:\n%s", logs)
	}
}

// Asset layers are not imported: the in-memory registry has none, so the
// end-to-end test checks this against a registry process
// (testImportEndToEnd); this checks that a project holds only the two
// files, whatever else is in the directory's listing.
func TestImportWritesOnlyThePixiFiles(t *testing.T) {
	e := newTestEnv(t)
	e.seedBundle("ghcr.io", "env", "v1", importBundle("env"))
	p, job := e.importAndWait(ImportProjectRequest{Reference: "ghcr.io/env:v1", Name: "env"})
	if job.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v", job)
	}
	assertOnlyPixiFiles(t, p.Path)
}

// assertOnlyPixiFiles checks that dir holds pixi.toml and pixi.lock and
// nothing else.
func assertOnlyPixiFiles(t *testing.T, dir string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{artifact.LockFile, artifact.ManifestFile}) {
		t.Errorf("%s holds %q, want only the pixi files", dir, names)
	}
}

// digestRegistry is the in-memory registry with OCI-style IDs, so the
// digest form of a reference can be read from it: the IDs it returns are
// "sha256:" digests, which it maps back to the in-memory registry's own.
type digestRegistry struct {
	*MemoryRegistry
	mu    sync.Mutex
	toMem map[string]string // digest -> in-memory ID
}

// useDigests makes the Service read host's registry through a
// digestRegistry, and returns it.
func (e *testEnv) useDigests(host string) *digestRegistry {
	d := &digestRegistry{MemoryRegistry: e.registry(host), toMem: map[string]string{}}
	build := e.svc.newRegistry
	e.svc.newRegistry = func(cfg RegistryConfig) (Registry, error) {
		reg, err := build(cfg)
		if err != nil || cfg.Host != host {
			return reg, err
		}
		return d, nil
	}
	return d
}

func (d *digestRegistry) in(ref Ref) Ref {
	d.mu.Lock()
	defer d.mu.Unlock()
	if id, ok := d.toMem[ref.ID]; ok {
		ref.ID = id
	}
	return ref
}

func (d *digestRegistry) out(obj *Object) *Object {
	if obj == nil {
		return nil
	}
	sum := sha256.Sum256([]byte(obj.ID))
	digest := "sha256:" + hex.EncodeToString(sum[:])
	d.mu.Lock()
	d.toMem[digest] = obj.ID
	d.mu.Unlock()
	obj.ID = digest
	return obj
}

func (d *digestRegistry) Stat(ctx context.Context, ref Ref) (*Object, error) {
	obj, err := d.MemoryRegistry.Stat(ctx, d.in(ref))
	return d.out(obj), err
}

func (d *digestRegistry) Get(ctx context.Context, ref Ref) (*Bundle, *Object, error) {
	b, obj, err := d.MemoryRegistry.Get(ctx, d.in(ref))
	return b, d.out(obj), err
}

func (d *digestRegistry) GetManifest(ctx context.Context, ref Ref) ([]byte, *Object, error) {
	data, obj, err := d.MemoryRegistry.GetManifest(ctx, d.in(ref))
	return data, d.out(obj), err
}

// digestOf returns the digest the registry gives an object it stored.
func (d *digestRegistry) digestOf(obj *Object) string {
	o := *obj
	return d.out(&o).ID
}

// A registry removed while the import job runs is not recorded on the
// publication: the row is one of a removed registry, as RemoveRegistry
// leaves them.
func TestImportSourceRecordAfterItsRegistryWasRemoved(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	reg, mem := e.addMemRegistry("team", "ghcr.io", "")
	e.seedBundle("ghcr.io", "nebari-dev/env", "v1", importBundle("upstream"))

	started, release := mem.Hold("Get")
	defer release()
	_, job, err := e.svc.ImportProject(ctx, ImportProjectRequest{Reference: "ghcr.io/nebari-dev/env:v1", Name: "my-env"})
	if err != nil {
		t.Fatal(err)
	}
	<-started
	if err := e.svc.RemoveRegistry(ctx, reg.ID); err != nil {
		t.Fatal(err)
	}
	release()
	if done := e.wait(job); done.Status != jobs.StatusCompleted {
		t.Fatalf("job = %+v\n%s", done, e.logs(done.ID))
	}
	pubs := e.publications()
	if len(pubs) != 1 || pubs[0].RegistryID != nil || pubs[0].Status != PublicationPublished {
		t.Errorf("publications = %+v; want one, published, with no registry", pubs)
	}
}
