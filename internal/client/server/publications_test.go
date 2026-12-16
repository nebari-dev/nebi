package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// pubEnv serves the client API with a registry SDK whose registries are
// in memory, one MemoryRegistry per host.
type pubEnv struct {
	jobEnv

	mu   sync.Mutex
	mems map[string]*registry.MemoryRegistry
}

func newPubEnv(t *testing.T) *pubEnv {
	t.Helper()
	e := &pubEnv{mems: map[string]*registry.MemoryRegistry{}}
	opts := testOptionsFull(t, jobs.Options{}, fakePixi{}, secrets.NewMemoryStore(secrets.KindKeyring),
		func(cfg registry.RegistryConfig) (registry.Registry, error) { return e.mem(cfg.Host), nil })
	e.jobEnv = jobEnv{opts: opts, h: newHandler(t, opts)}
	return e
}

// mem returns the in-memory registry of host.
func (e *pubEnv) mem(host string) *registry.MemoryRegistry {
	e.mu.Lock()
	defer e.mu.Unlock()
	m, ok := e.mems[host]
	if !ok {
		m = registry.NewMemoryRegistry()
		e.mems[host] = m
	}
	return m
}

// addRegistry adds a registry called name on host, with the namespace
// team.
func (e *pubEnv) addRegistry(t *testing.T, name, host string) api.Registry {
	t.Helper()
	body := fmt.Sprintf(`{"name": %q, "url": "https://%s/team"}`, name, host)
	return decodeResponse[api.Registry](t, do(e.h, http.MethodPost, api.Prefix+"/registries", withBody(body)), http.StatusCreated)
}

// project creates a project whose one version has the tag first, and
// returns it with that version's ID.
func (e *pubEnv) project(t *testing.T, name string) (*local.Project, string) {
	t.Helper()
	p, j, err := e.opts.Service.CreateProject(context.Background(), local.CreateProjectRequest{
		Description: "First version",
		Name:        name, Tags: []string{"first"},
		Spec: &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if j := e.wait(t, j.ID); j.Status != jobs.StatusCompleted || j.VersionID == nil {
		t.Fatalf("create job %+v", j)
	}
	v, err := e.opts.Service.ResolveVersion(context.Background(), p.ID, "latest")
	if err != nil {
		t.Fatal(err)
	}
	return p, v.ID
}

func versionPath(projectID uuid.UUID, ref string) string {
	return api.Prefix + "/projects/" + projectID.String() + "/versions/" + ref
}

func publishBody(targets ...api.PublishTarget) string {
	b, err := json.Marshal(api.PublishRequest{Targets: targets})
	if err != nil {
		panic(err)
	}
	return string(b)
}

// publish publishes the version ref to targets and waits for the job,
// which must end with status.
func (e *pubEnv) publish(t *testing.T, projectID uuid.UUID, ref string, status jobs.Status, targets ...api.PublishTarget) api.Job {
	t.Helper()
	rec := do(e.h, http.MethodPost, versionPath(projectID, ref)+"/publish", withBody(publishBody(targets...)))
	out := decodeResponse[api.JobResponse](t, rec, http.StatusAccepted)
	if out.Job.Type != string(jobs.TypePublish) || out.Job.ProjectID != projectID.String() {
		t.Fatalf("publish answered %+v, want a publish job of the project", out.Job)
	}
	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != status {
		t.Fatalf("publish job %+v, want %s", j, status)
	}
	return out.Job
}

func (e *pubEnv) publications(t *testing.T, projectID uuid.UUID) []api.Publication {
	t.Helper()
	rec := do(e.h, http.MethodGet, api.Prefix+"/projects/"+projectID.String()+"/publications")
	return decodeResponse[api.PublicationList](t, rec, http.StatusOK).Publications
}

// unpublish unpublishes the publication and waits for the job, which must
// end with status.
func (e *pubEnv) unpublish(t *testing.T, pubID string, status jobs.Status) api.Job {
	t.Helper()
	rec := do(e.h, http.MethodPost, api.Prefix+"/publications/"+pubID+"/unpublish")
	out := decodeResponse[api.JobResponse](t, rec, http.StatusAccepted)
	if out.Job.Type != string(jobs.TypeUnpublish) {
		t.Fatalf("unpublish answered %+v, want an unpublish job", out.Job)
	}
	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != status {
		t.Fatalf("unpublish job %+v, want %s", j, status)
	}
	return out.Job
}

func target(reg api.Registry, repository, tag string) api.PublishTarget {
	return api.PublishTarget{RegistryID: reg.ID, Repository: repository, Tag: tag}
}

// wantTarget checks that an error body names the target at index.
func wantTarget(t *testing.T, body api.ErrorBody, index int) {
	t.Helper()
	if got, ok := body.Details["target"].(float64); !ok || int(got) != index {
		t.Fatalf("details %v, want target %d", body.Details, index)
	}
}

// Publish defaults resolve every form of ref to the full version ID, and
// give one target per registry, ordered by name, with the default
// reference: <namespace>/<project name> and the short version ID.
func TestPublishDefaults(t *testing.T) {
	e := newPubEnv(t)
	quay := e.addRegistry(t, "quay", "quay.example")
	ghcr := e.addRegistry(t, "ghcr", "ghcr.example")
	p, versionID := e.project(t, "demo")

	for _, ref := range []string{"latest", "first", versionID, versionID[:8]} {
		rec := do(e.h, http.MethodGet, versionPath(p.ID, ref)+"/publish-defaults")
		got := decodeResponse[api.PublishDefaults](t, rec, http.StatusOK)
		short := local.ShortID(versionID)
		want := []api.PublishTarget{target(ghcr, "team/demo", short), target(quay, "team/demo", short)}
		if got.VersionID != versionID || len(got.Targets) != 2 || got.Targets[0] != want[0] || got.Targets[1] != want[1] {
			t.Errorf("defaults of %q = %+v, want version %s and %+v", ref, got, versionID, want)
		}
	}

	// A version published under another reference keeps it.
	e.publish(t, p.ID, "latest", jobs.StatusCompleted, target(quay, "team/other", "v1"))
	got := decodeResponse[api.PublishDefaults](t, do(e.h, http.MethodGet, versionPath(p.ID, "latest")+"/publish-defaults"), http.StatusOK)
	if got.Targets[1] != target(quay, "team/other", "v1") {
		t.Errorf("defaults after a publish %+v, want quay's existing reference", got.Targets)
	}

	for _, tt := range []struct {
		name, path string
		status     int
		code       string
	}{
		{"missing version", versionPath(p.ID, "nosuch"), http.StatusNotFound, api.CodeNotFound},
		{"short prefix", versionPath(p.ID, versionID[:3]), http.StatusUnprocessableEntity, api.CodeInvalidRequest},
		{"missing project", versionPath(uuid.New(), "latest"), http.StatusNotFound, api.CodeNotFound},
		{"project not a UUID", api.Prefix + "/projects/nope/versions/latest", http.StatusNotFound, api.CodeNotFound},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, do(e.h, http.MethodGet, tt.path+"/publish-defaults"), tt.status, tt.code)
		})
	}
}

// Publish answers 202 with the job for one registry and for several, and
// the list returns every version's publications with their status, digest
// and job. A failed target shows its error_code, and the others still
// publish.
func TestPublishAndListPublications(t *testing.T) {
	e := newPubEnv(t)
	a := e.addRegistry(t, "a", "a.example")
	b := e.addRegistry(t, "b", "b.example")
	p, versionID := e.project(t, "demo")

	if pubs := e.publications(t, p.ID); len(pubs) != 0 {
		t.Fatalf("publications before a publish %+v", pubs)
	}

	one := e.publish(t, p.ID, "first", jobs.StatusCompleted, target(a, "team/demo", "one"))
	pubs := e.publications(t, p.ID)
	if len(pubs) != 1 || pubs[0].Status != "published" || pubs[0].VersionID != versionID || pubs[0].RegistryID == nil ||
		*pubs[0].RegistryID != a.ID || pubs[0].Host != "a.example" || pubs[0].Repository != "team/demo" || pubs[0].Tag != "one" ||
		pubs[0].Digest == "" || pubs[0].JobID == nil || *pubs[0].JobID != one.ID || pubs[0].ErrorCode != "" {
		t.Fatalf("publications after one publish %+v", pubs)
	}

	e.mem("b.example").Fail("Put", fmt.Errorf("%w: push refused", registry.ErrDenied))
	e.publish(t, p.ID, versionID[:10], jobs.StatusFailed, target(a, "team/demo", "one"), target(b, "team/demo", "one"))
	pubs = e.publications(t, p.ID)
	if len(pubs) != 2 {
		t.Fatalf("publications after a publish to two registries %+v", pubs)
	}
	byRegistry := map[string]api.Publication{}
	for _, pub := range pubs {
		byRegistry[*pub.RegistryID] = pub
	}
	if got := byRegistry[a.ID]; got.Status != "published" || got.Digest == "" {
		t.Errorf("publication in a %+v, want published", got)
	}
	if got := byRegistry[b.ID]; got.Status != "failed" || got.ErrorCode != registry.CodeDenied || !strings.Contains(got.Error, "push refused") || got.Digest != "" {
		t.Errorf("publication in b %+v, want failed with denied", got)
	}

	// A publication carries exactly the fields of the issue. Once its
	// registry is removed it stays, with registry_id null, not left out.
	if rec := do(e.h, http.MethodDelete, api.Prefix+"/registries/"+b.ID); rec.Code != http.StatusNoContent {
		t.Fatalf("removing registry b = %d %s", rec.Code, rec.Body)
	}
	rec := do(e.h, http.MethodGet, api.Prefix+"/projects/"+p.ID.String()+"/publications")
	raw := decodeResponse[map[string][]map[string]json.RawMessage](t, rec, http.StatusOK)["publications"]
	want := []string{"id", "version_id", "registry_id", "host", "repository", "tag", "digest", "status", "error_code", "error", "job_id"}
	for i, pub := range raw {
		if len(pub) != len(want) {
			t.Errorf("publication %d has the fields %v, want %v", i, keys(pub), want)
		}
		for _, k := range want {
			if _, ok := pub[k]; !ok {
				t.Errorf("publication %d lacks %s", i, k)
			}
		}
	}
	for _, pub := range e.publications(t, p.ID) {
		if pub.Host == "b.example" && pub.RegistryID != nil {
			t.Errorf("publication in the removed registry %+v, want registry_id null", pub)
		}
	}
}

func keys(m map[string]json.RawMessage) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

// Unpublish answers 202 with the job, which deletes the content from the
// registry and the record. Forget answers 204, removes the record and
// sends nothing to the registry.
func TestUnpublishAndForget(t *testing.T) {
	e := newPubEnv(t)
	reg := e.addRegistry(t, "reg", "reg.example")
	p, _ := e.project(t, "demo")
	e.publish(t, p.ID, "latest", jobs.StatusCompleted, target(reg, "team/demo", "one"))
	pub := e.publications(t, p.ID)[0]

	e.unpublish(t, pub.ID, jobs.StatusCompleted)
	if pubs := e.publications(t, p.ID); len(pubs) != 0 {
		t.Fatalf("publications after unpublish %+v", pubs)
	}
	var deleted bool
	for _, c := range e.mem("reg.example").Calls() {
		deleted = deleted || c.Method == "Delete" && c.ID == pub.Digest
	}
	if !deleted {
		t.Fatalf("unpublish sent no delete of %s: %+v", pub.Digest, e.mem("reg.example").Calls())
	}
	got := decodeResponse[api.Registry](t, do(e.h, http.MethodGet, api.Prefix+"/registries/"+reg.ID), http.StatusOK)
	if got.Unpublish != string(registry.Supported) {
		t.Errorf("registry after an unpublish %+v, want unpublish supported", got)
	}

	e.publish(t, p.ID, "latest", jobs.StatusCompleted, target(reg, "team/demo", "two"))
	pub = e.publications(t, p.ID)[0]
	calls := len(e.mem("reg.example").Calls())
	rec := do(e.h, http.MethodDelete, api.Prefix+"/publications/"+pub.ID)
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE = %d %q, want 204 with no body", rec.Code, rec.Body)
	}
	if pubs := e.publications(t, p.ID); len(pubs) != 0 {
		t.Fatalf("publications after forget %+v", pubs)
	}
	if after := e.mem("reg.example").Calls(); len(after) != calls {
		t.Fatalf("forget contacted the registry: %+v", after[calls:])
	}
}

// The registry payload carries unpublish, which an unpublish the registry
// refuses as unsupported sets, and reset_unpublish on PATCH sets back to
// unknown.
func TestRegistryUnpublishCapability(t *testing.T) {
	e := newPubEnv(t)
	mem := e.mem("reg.example")
	mem.SetCapabilities(registry.Capabilities{Delete: registry.Unknown, Browse: registry.Unknown})
	reg := e.addRegistry(t, "reg", "reg.example")
	if reg.Unpublish != string(registry.Unknown) {
		t.Fatalf("added registry %+v, want unpublish unknown", reg)
	}
	p, _ := e.project(t, "demo")
	e.publish(t, p.ID, "latest", jobs.StatusCompleted, target(reg, "team/demo", "one"))
	pub := e.publications(t, p.ID)[0]

	mem.Fail("Delete", fmt.Errorf("%w: 405", registry.ErrDeleteUnsupported))
	e.unpublish(t, pub.ID, jobs.StatusFailed)
	if got := e.publications(t, p.ID); len(got) != 1 || got[0].Status != "published" || got[0].ErrorCode != registry.CodeUnpublishUnsupported {
		t.Fatalf("publication after a refused unpublish %+v, want published with unpublish_unsupported", got)
	}
	list := decodeResponse[api.RegistryList](t, do(e.h, http.MethodGet, api.Prefix+"/registries"), http.StatusOK)
	if list.Registries[0].Unpublish != string(registry.Unsupported) {
		t.Fatalf("registry after a refused unpublish %+v, want unpublish unsupported", list.Registries[0])
	}

	path := api.Prefix + "/registries/" + reg.ID
	got := decodeResponse[api.Registry](t, do(e.h, http.MethodPatch, path, withBody(`{"name": "renamed"}`)), http.StatusOK)
	if got.Unpublish != string(registry.Unsupported) {
		t.Fatalf("after a rename %+v, want unpublish kept", got)
	}
	got = decodeResponse[api.Registry](t, do(e.h, http.MethodPatch, path, withBody(`{"reset_unpublish": true}`)), http.StatusOK)
	if got.Unpublish != string(registry.Unknown) || got.Name != "renamed" {
		t.Fatalf("after reset_unpublish %+v, want unpublish unknown", got)
	}
}

// Each typed error of publish, publications and unpublish maps to the
// status and code of the issue's table through its route, with the job IDs
// of a busy project and the index of the refused target in details.
func TestPublicationErrors(t *testing.T) {
	e := newPubEnv(t)
	a := e.addRegistry(t, "a", "a.example")
	b := e.addRegistry(t, "b", "b.example")
	p, versionID := e.project(t, "demo")
	other, _ := e.project(t, "other")
	publish := versionPath(p.ID, "latest") + "/publish"

	e.publish(t, other.ID, "latest", jobs.StatusCompleted, target(b, "team/taken", "t"))
	e.publish(t, p.ID, "latest", jobs.StatusCompleted, target(a, "team/demo", "one"))
	e.mem("b.example").Fail("Put", fmt.Errorf("%w: refused", registry.ErrAuthFailed))
	e.publish(t, p.ID, "latest", jobs.StatusFailed, target(b, "team/demo", "one"))
	var published, failed api.Publication
	for _, pub := range e.publications(t, p.ID) {
		if pub.Status == "published" {
			published = pub
		} else {
			failed = pub
		}
	}

	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		code                     string
		target                   int // -1 for none
	}{
		{"publish no targets", http.MethodPost, publish, publishBody(), http.StatusUnprocessableEntity, api.CodeInvalidTarget, -1},
		{"publish a registry twice", http.MethodPost, publish, publishBody(target(b, "team/demo", "x"), target(b, "team/demo", "y")), http.StatusUnprocessableEntity, api.CodeInvalidTarget, 1},
		{"publish a bad repository", http.MethodPost, publish, publishBody(target(b, "Not Valid", "x")), http.StatusUnprocessableEntity, api.CodeInvalidReference, 0},
		{"publish a bad tag", http.MethodPost, publish, publishBody(target(b, "team/demo", "x"), target(a, "team/demo", "-bad")), http.StatusUnprocessableEntity, api.CodeInvalidReference, 1},
		{"publish a taken reference", http.MethodPost, publish, publishBody(target(a, "team/demo", "one"), target(b, "team/taken", "t")), http.StatusConflict, api.CodeReferenceTaken, 1},
		{"publish under another reference", http.MethodPost, publish, publishBody(target(a, "team/demo", "two")), http.StatusConflict, api.CodeAlreadyPublished, 0},
		{"publish to a missing registry", http.MethodPost, publish, publishBody(target(b, "team/demo", "x"), api.PublishTarget{RegistryID: uuid.NewString(), Repository: "r", Tag: "t"}), http.StatusNotFound, api.CodeNotFound, 1},
		{"publish to a registry ID that is not a UUID", http.MethodPost, publish, publishBody(api.PublishTarget{RegistryID: "nope", Repository: "r", Tag: "t"}), http.StatusNotFound, api.CodeNotFound, 0},
		{"publish a missing version", http.MethodPost, versionPath(p.ID, "nosuch") + "/publish", publishBody(target(b, "team/demo", "x")), http.StatusNotFound, api.CodeNotFound, -1},
		{"publish a short prefix", http.MethodPost, versionPath(p.ID, versionID[:3]) + "/publish", publishBody(target(b, "team/demo", "x")), http.StatusUnprocessableEntity, api.CodeInvalidRequest, -1},
		{"publish in a missing project", http.MethodPost, versionPath(uuid.New(), "latest") + "/publish", publishBody(target(b, "team/demo", "x")), http.StatusNotFound, api.CodeNotFound, -1},
		{"publish an unknown field", http.MethodPost, publish, `{"targets": [], "latest": true}`, http.StatusBadRequest, api.CodeInvalidBody, -1},
		{"publications of a missing project", http.MethodGet, api.Prefix + "/projects/" + uuid.NewString() + "/publications", "", http.StatusNotFound, api.CodeNotFound, -1},
		{"unpublish a failed publication", http.MethodPost, api.Prefix + "/publications/" + failed.ID + "/unpublish", "", http.StatusConflict, api.CodeNotPublished, -1},
		{"unpublish a missing publication", http.MethodPost, api.Prefix + "/publications/" + uuid.NewString() + "/unpublish", "", http.StatusNotFound, api.CodeNotFound, -1},
		{"unpublish an ID that is not a UUID", http.MethodPost, api.Prefix + "/publications/nope/unpublish", "", http.StatusNotFound, api.CodeNotFound, -1},
		{"forget a missing publication", http.MethodDelete, api.Prefix + "/publications/" + uuid.NewString(), "", http.StatusNotFound, api.CodeNotFound, -1},
	} {
		t.Run(tt.name, func(t *testing.T) {
			var edit []func(*http.Request)
			if tt.body != "" {
				edit = append(edit, withBody(tt.body))
			}
			body := wantError(t, do(e.h, tt.method, tt.path, edit...), tt.status, tt.code)
			if tt.target >= 0 {
				wantTarget(t, body, tt.target)
			} else if _, ok := body.Details["target"]; ok {
				t.Errorf("details %v name a target", body.Details)
			}
		})
	}
	if pubs := e.publications(t, p.ID); len(pubs) != 2 {
		t.Fatalf("a refused publish changed the publications: %+v", pubs)
	}

	t.Run("project busy", func(t *testing.T) {
		h := newHold()
		j := e.submit(t, p.ID, jobs.TypeInstall, h.body)
		// The job must be over before the next subtest, or its unpublish
		// is refused as busy too.
		defer func() {
			close(h.release)
			e.wait(t, j.ID)
		}()
		h.waitStarted(t)
		for _, req := range []struct{ method, path, body string }{
			{http.MethodPost, publish, publishBody(target(b, "team/demo", "one"))},
			{http.MethodPost, api.Prefix + "/publications/" + published.ID + "/unpublish", ""},
			{http.MethodDelete, api.Prefix + "/publications/" + published.ID, ""},
		} {
			var edit []func(*http.Request)
			if req.body != "" {
				edit = append(edit, withBody(req.body))
			}
			body := wantError(t, do(e.h, req.method, req.path, edit...), http.StatusConflict, api.CodeProjectBusy)
			if ids, _ := body.Details["job_ids"].([]any); len(ids) != 1 || ids[0] != j.ID.String() || body.Details["project_id"] != p.ID.String() {
				t.Errorf("%s %s: details %v, want job_ids [%s]", req.method, req.path, body.Details, j.ID)
			}
		}
	})

	t.Run("unpublish unsupported", func(t *testing.T) {
		e.mem("a.example").Fail("Delete", fmt.Errorf("%w: 405", registry.ErrDeleteUnsupported))
		e.unpublish(t, published.ID, jobs.StatusFailed)
		calls := len(e.mem("a.example").Calls())
		wantError(t, do(e.h, http.MethodPost, api.Prefix+"/publications/"+published.ID+"/unpublish"), http.StatusConflict, api.CodeUnpublishUnsupported)
		if after := e.mem("a.example").Calls(); len(after) != calls {
			t.Errorf("a refused unpublish contacted the registry: %+v", after[calls:])
		}
	})

	t.Run("registry removed", func(t *testing.T) {
		if rec := do(e.h, http.MethodDelete, api.Prefix+"/registries/"+a.ID); rec.Code != http.StatusNoContent {
			t.Fatalf("removing the registry = %d %s", rec.Code, rec.Body)
		}
		wantError(t, do(e.h, http.MethodPost, api.Prefix+"/publications/"+published.ID+"/unpublish"), http.StatusConflict, api.CodeRegistryRemoved)
		// Forget is the way out.
		if rec := do(e.h, http.MethodDelete, api.Prefix+"/publications/"+published.ID); rec.Code != http.StatusNoContent {
			t.Fatalf("forget after the registry was removed = %d %s", rec.Code, rec.Body)
		}
	})
}

// Every publish and unpublish error maps to the status and code of the
// issue's table, also the ones no route test reaches, such as a version
// prefix that matches two versions.
func TestPublicationErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	busy := &local.BusyError{ProjectID: uuid.New(), JobIDs: []uuid.UUID{uuid.New()}}
	for _, tt := range []struct {
		err     error
		status  int
		code    string
		details map[string]any
	}{
		{local.ErrNotFound, http.StatusNotFound, api.CodeNotFound, map[string]any{}},
		{registry.ErrNotFound, http.StatusNotFound, api.CodeNotFound, map[string]any{}},
		{local.ErrAmbiguousVersion, http.StatusConflict, api.CodeAmbiguousVersion, map[string]any{}},
		{local.ErrInvalidRequest, http.StatusUnprocessableEntity, api.CodeInvalidRequest, map[string]any{}},
		{registry.ErrInvalidTarget, http.StatusUnprocessableEntity, api.CodeInvalidTarget, map[string]any{}},
		{&registry.TargetError{Index: 2, Err: registry.ErrInvalidTarget}, http.StatusUnprocessableEntity, api.CodeInvalidTarget, map[string]any{"target": 2}},
		{&registry.TargetError{Index: 1, Err: registry.ErrInvalidReference}, http.StatusUnprocessableEntity, api.CodeInvalidReference, map[string]any{"target": 1}},
		{&registry.TargetError{Index: 3, Err: registry.ErrReferenceTaken}, http.StatusConflict, api.CodeReferenceTaken, map[string]any{"target": 3}},
		{&registry.TargetError{Index: 0, Err: registry.ErrAlreadyPublished}, http.StatusConflict, api.CodeAlreadyPublished, map[string]any{"target": 0}},
		{registry.ErrReferenceTaken, http.StatusConflict, api.CodeReferenceTaken, map[string]any{}},
		{registry.ErrNotPublished, http.StatusConflict, api.CodeNotPublished, map[string]any{}},
		{registry.ErrRegistryRemoved, http.StatusConflict, api.CodeRegistryRemoved, map[string]any{}},
		{registry.ErrUnpublishUnsupported, http.StatusConflict, api.CodeUnpublishUnsupported, map[string]any{}},
		{busy, http.StatusConflict, api.CodeProjectBusy, map[string]any{"project_id": busy.ProjectID.String(), "job_ids": []string{busy.JobIDs[0].String()}}},
	} {
		wrapped := fmt.Errorf("doing something: %w", tt.err)
		status, body := m.resolve(wrapped)
		if status != tt.status || body.Code != tt.code || body.Message != wrapped.Error() || fmt.Sprint(body.Details) != fmt.Sprint(tt.details) {
			t.Errorf("resolve(%v) = %d %+v, want %d %s %v", wrapped, status, body, tt.status, tt.code, tt.details)
		}
	}
}
