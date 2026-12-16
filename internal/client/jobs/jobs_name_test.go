package jobs

import (
	"context"
	"testing"

	"github.com/google/uuid"
)

// A job carries the project name and install it was submitted with;
// RenameProject renames every job of the project the runner keeps, ended,
// running and pending, and no other project's; the name stays after
// ProjectDeleted.
func TestProjectNameAndInstallFromSubmission(t *testing.T) {
	m := newRunner(t, Options{MaxRunning: 1})
	project, other := uuid.New(), uuid.New()

	ended, err := m.Submit(context.Background(), project, TypeCreate, noop, WithProjectName("first"), WithInstall(true))
	if err != nil {
		t.Fatal(err)
	}
	if j := mustWait(t, m, ended.ID); j.ProjectName != "first" || !j.Install {
		t.Fatalf("ended = %+v, want first, install", j)
	}
	g := newGate()
	running, err := m.Submit(context.Background(), project, TypeInstall, g.body, WithProjectName("first"))
	if err != nil {
		t.Fatal(err)
	}
	g.waitStarted(t)
	pending, err := m.Submit(context.Background(), other, TypeInstall, noop, WithProjectName("unrelated"))
	if err != nil {
		t.Fatal(err)
	}
	if running.Install || pending.Install {
		t.Errorf("install without WithInstall: %v %v", running.Install, pending.Install)
	}

	if err := m.RenameProject(context.Background(), project, "second"); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{ended.ID, running.ID} {
		if j := mustGet(t, m, id); j.ProjectName != "second" {
			t.Errorf("job %s after the rename = %q, want second", j.Type, j.ProjectName)
		}
	}
	if j := mustGet(t, m, pending.ID); j.ProjectName != "unrelated" {
		t.Errorf("another project's job = %q, want unrelated", j.ProjectName)
	}

	close(g.release)
	mustWait(t, m, running.ID)
	if err := m.ProjectDeleted(context.Background(), project); err != nil {
		t.Fatal(err)
	}
	if j := mustGet(t, m, running.ID); j.ProjectName != "second" {
		t.Errorf("after the delete = %q, want second", j.ProjectName)
	}
}
