package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// TestServiceCloseWaitsForRecoveryJobs: close lets every removal that
// recovery started finish. The runner runs only DefaultMaxRunning jobs at
// a time and closing it cancels the pending ones, so close must wait for
// them first.
func TestServiceCloseWaitsForRecoveryJobs(t *testing.T) {
	owner, err := jobs.TryAcquireOwner(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	s := &service{owner: owner, runner: jobs.NewMemory(jobs.Options{})}

	var ran atomic.Int32

	gate := make(chan struct{})
	removal := func(context.Context, io.Writer) error {
		<-gate
		ran.Add(1)

		return nil
	}

	// More removals than run at once, so some are pending when close runs.
	const removals = jobs.DefaultMaxRunning + 2
	for range removals {
		j, err := s.runner.Submit(t.Context(), uuid.New(), jobs.TypeDeleteFiles, removal)
		if err != nil {
			t.Fatal(err)
		}

		s.recovering = append(s.recovering, j.ID)
	}

	closed := make(chan error, 1)
	go func() { closed <- s.close() }()

	select {
	case err := <-closed:
		t.Fatalf("close returned while the removals were running: %v", err)
	case <-time.After(100 * time.Millisecond):
	}

	close(gate)

	select {
	case err := <-closed:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(timeout):
		t.Fatal("close did not return after the removals finished")
	}

	if got := ran.Load(); got != removals {
		t.Errorf("%d of %d removals ran; close cancelled the rest", got, removals)
	}
}

// TestProjectCommandFinishesInterruptedDeletes: a command finishes the
// deletes an earlier process left incomplete, all of them, before it exits.
func TestProjectCommandFinishesInterruptedDeletes(t *testing.T) {
	dataDir := setupCLI(t)

	// The first command creates the database.
	if _, printed, err := runCLI(t, "project", "list"); err != nil {
		t.Fatalf("list: %v\n%s", err, printed)
	}

	// What a delete leaves when its process stops before the files are
	// gone: no project row, a record of the removal, and the project
	// directory moved aside.
	db, err := gorm.Open(sqlite.Open(filepath.Join(dataDir, setup.DatabaseFile)), &gorm.Config{
		Logger: logger.Default.LogMode(logger.Silent),
	})
	if err != nil {
		t.Fatal(err)
	}

	const interrupted = jobs.DefaultMaxRunning + 3

	parent := t.TempDir()
	trash := make([]string, interrupted)

	for i := range trash {
		id := uuid.New()
		path := filepath.Join(parent, fmt.Sprintf("p%d", i))
		trash[i] = filepath.Join(parent, fmt.Sprintf(".p%d.deleting-%s", i, id))

		if err := os.MkdirAll(filepath.Join(trash[i], ".pixi", "envs"), 0o755); err != nil {
			t.Fatal(err)
		}

		if err := db.Exec(
			"INSERT INTO client_pending_removals (id, project_id, path, trash_path, created_at) VALUES (?, ?, ?, ?, ?)",
			uuid.New().String(), id.String(), path, trash[i], time.Now(),
		).Error; err != nil {
			t.Fatal(err)
		}
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}

	if err := sqlDB.Close(); err != nil {
		t.Fatal(err)
	}

	if _, printed, err := runCLI(t, "project", "list"); err != nil {
		t.Fatalf("list: %v\n%s", err, printed)
	}

	for _, dir := range trash {
		if _, err := os.Stat(dir); !os.IsNotExist(err) {
			t.Errorf("%s is still there after the command: %v", dir, err)
		}
	}
}
