package registry

import (
	"context"
	"io"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// Helpers for the publish and unpublish tests, on top of harness_test.go.

// addMemRegistry adds a saved registry called name for host, with the
// given namespace, and returns it with the in-memory registry that stands
// for its host.
func (e *testEnv) addMemRegistry(name, host, namespace string) (*RegistrySummary, *MemoryRegistry) {
	e.t.Helper()
	return e.addRegistry(AddRegistryRequest{Name: name, URL: host, Namespace: namespace, Username: "bot", Secret: "s3cret-" + name}), e.registry(host)
}

// startPublish starts a publish and fails the test when it is refused.
func (e *testEnv) startPublish(projectID uuid.UUID, versionID string, targets ...PublishTarget) *jobs.Job {
	e.t.Helper()
	job, err := e.svc.Publish(context.Background(), PublishRequest{ProjectID: projectID, VersionID: versionID, Targets: targets})
	if err != nil {
		e.t.Fatalf("Publish: %v", err)
	}
	return job
}

// publish publishes and waits for the job.
func (e *testEnv) publish(projectID uuid.UUID, versionID string, targets ...PublishTarget) jobs.Job {
	e.t.Helper()
	return e.wait(e.startPublish(projectID, versionID, targets...))
}

// unpublish unpublishes and waits for the job.
func (e *testEnv) unpublish(pubID uuid.UUID) jobs.Job {
	e.t.Helper()
	job, err := e.svc.Unpublish(context.Background(), pubID)
	if err != nil {
		e.t.Fatalf("Unpublish: %v", err)
	}
	return e.wait(job)
}

// rows returns every publication row, oldest first, read from the table.
func (e *testEnv) rows() []Publication {
	e.t.Helper()
	var out []Publication
	if err := e.db.Order("created_at").Order("id").Find(&out).Error; err != nil {
		e.t.Fatal(err)
	}
	return out
}

// row returns the publication of the version in the registry.
func (e *testEnv) row(projectID uuid.UUID, versionID string, registryID uuid.UUID) Publication {
	e.t.Helper()
	var p Publication
	if err := e.db.Where("project_id = ? AND version_id = ? AND registry_id = ?", projectID, versionID, registryID).Take(&p).Error; err != nil {
		e.t.Fatalf("publication of %s in registry %s: %v", local.ShortID(versionID), registryID, err)
	}
	return p
}

// record returns the saved registry's row.
func (e *testEnv) record(id uuid.UUID) RegistryRecord {
	e.t.Helper()
	var rec RegistryRecord
	if err := e.db.Take(&rec, "id = ?", id).Error; err != nil {
		e.t.Fatal(err)
	}
	return rec
}

// jobsOfType returns the runner's jobs of one type.
func (e *testEnv) jobsOfType(typ jobs.Type) []jobs.Job {
	return e.runner.List(jobs.ListFilter{Types: []jobs.Type{typ}})
}

// projectState returns the state and job ListProjects reports for the
// project.
func (e *testEnv) projectState(id uuid.UUID) (local.State, *uuid.UUID) {
	e.t.Helper()
	list, err := e.local.ListProjects(context.Background())
	if err != nil {
		e.t.Fatal(err)
	}
	for _, p := range list {
		if p.ID == id {
			return p.State, p.JobID
		}
	}
	e.t.Fatalf("project %s is not listed", id)
	return "", nil
}

// tagObject points tag at the object id in an in-memory registry, as
// another client adding its own tag to a published manifest does.
func tagObject(t *testing.T, m *MemoryRegistry, repository, tag, id string) {
	t.Helper()
	m.mu.Lock()
	defer m.mu.Unlock()
	repo := m.repos[repository]
	if repo == nil || repo.objects[id] == nil {
		t.Fatalf("no object %s in %s", id, repository)
	}
	repo.tags[tag] = id
}

// callsOf returns the calls of one method an in-memory registry received.
func callsOf(m *MemoryRegistry, method string) []Call {
	var out []Call
	for _, c := range m.Calls() {
		if c.Method == method {
			out = append(out, c)
		}
	}
	return out
}

// occupyRunner fills the runner's slots with jobs of other projects until
// release is called, so a job submitted meanwhile stays pending.
func (e *testEnv) occupyRunner() (release func()) {
	e.t.Helper()
	gate := make(chan struct{})
	for range jobs.DefaultMaxRunning {
		started := make(chan struct{})
		_, err := e.runner.Submit(context.Background(), uuid.New(), jobs.TypeInstall, func(ctx context.Context, _ io.Writer) error {
			close(started)
			<-gate
			return nil
		})
		if err != nil {
			e.t.Fatal(err)
		}
		<-started
	}
	var once sync.Once
	return func() { once.Do(func() { close(gate) }) }
}
