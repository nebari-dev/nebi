package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/exec"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// TODO: shared version package that set this value via ldflags at build time
var Version = "dev"
var Commit = ""

// newPixiRunner builds the PixiRunner. Tests replace it so they need no
// pixi binary.
var newPixiRunner = func(ctx context.Context, path string) (local.PixiRunner, error) {
	return exec.New(ctx, exec.Options{PixiPath: path})
}

// service is what the commands use to reach the projects. Today it runs the
// SDK in this process, while this process holds the owner lock.
type service struct {
	sdk *local.Service

	// What sdk needs, kept so close can shut it down in order.
	owner  *jobs.Owner
	db     *gorm.DB
	runner *jobs.Memory

	// recovering are the file removal jobs recovery started. close waits
	// for them before it closes the runner.
	recovering []uuid.UUID
}

// createService takes the owner lock for the data directory and builds the
// SDK service, as boot.Start does before it serves. On error, it closes what
// it already opened.
//
// The directories, pixi and the database come from internal/client/setup,
// which boot uses too. This package must not import boot: boot imports the
// client API's server, the UI and with it the embedded web apps (see
// imports_test.go).
//
// TODO: the order of the steps here and in close still mirrors boot.Start
// and boot's closeRunner and closeStore by hand. If they drift apart, move
// the runner and service setup into setup as well.
func createService(ctx context.Context) (_ *service, err error) {
	dataDir, err := setup.DataDir()
	if err != nil {
		return nil, err
	}

	// The lock comes before the database: a process that does not get it
	// must not open the database.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		// TODO(#664): when an app holds the lock, send the command to its
		// client API; when a CLI command holds it, wait and name its PID.
		// A job on the routed path runs in the owner, so Ctrl-C detaches
		// from it instead of cancelling it: a command that waits for such
		// a job must exit with Wait's Result.ExitCode (ExitDetached, 130).
		// runProjectCreate maps the job status itself, which is enough
		// only while every job runs in this process and cannot detach.
		return nil, err
	}

	s := &service{owner: owner}
	defer func() {
		if err != nil {
			err = errors.Join(err, s.close())
		}
	}()

	if err := owner.Publish(jobs.OwnerInfo{
		Kind:             jobs.OwnerCLI,
		NebiVersion:      Version,
		ClientAPIVersion: api.ClientAPIVersion,
	}); err != nil {
		return nil, fmt.Errorf("publishing owner info: %w", err)
	}

	pixiPath, err := setup.FindPixi()
	if err != nil {
		return nil, err
	}

	dbPath := filepath.Join(owner.Dir(), setup.DatabaseFile)
	s.db, err = setup.OpenDatabase(dbPath)
	if err != nil {
		return nil, err
	}

	if err := local.Migrate(s.db); err != nil {
		return nil, fmt.Errorf("migrating %s: %w", dbPath, err)
	}

	s.runner = jobs.NewMemory(jobs.Options{})
	pixi, err := newPixiRunner(ctx, pixiPath)
	if err != nil {
		return nil, err
	}

	s.sdk, err = local.New(local.Options{
		DB:          s.db,
		Jobs:        s.runner,
		Pixi:        pixi,
		ProjectsDir: setup.ProjectsDir(),
	})
	if err != nil {
		return nil, err
	}

	s.recover(ctx)

	return s, nil
}

// recover finishes what an earlier process left incomplete, as boot's
// recover does. A failure is not fatal: the records stay, and the next
// start tries again.
func (s *service) recover(ctx context.Context) {
	started, err := s.sdk.RecoverDeletes(ctx)
	if err != nil {
		fmt.Fprintf(os.Stderr, "Warning: unable to finish interrupted project deletes: %v\n", err)
	}

	for _, j := range started {
		s.recovering = append(s.recovering, j.ID)
		fmt.Fprintf(os.Stderr, "Removing the files of a project whose delete was interrupted (job %s)\n", j.ID)
	}

	if err := s.sdk.RecoverInPlaceSolves(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: unable to restore the files of interrupted version solves: %v\n", err)
	}
}

// close waits for the removals recovery started, closes the job runner, the
// SDK service and the database, then releases the owner lock, in that order
// (see jobs.Owner). It skips what was not opened.
func (s *service) close() error {
	var errs []error

	if s.runner != nil {
		// Closing the runner cancels the jobs still pending, and it runs
		// only a few at a time. The removals recovery started were
		// announced, and nothing runs them once this process exits, so
		// they finish first. A removal cannot be cancelled, so there is
		// no context to end the wait. A job the runner no longer keeps
		// has finished.
		for _, id := range s.recovering {
			_, _ = s.runner.Wait(context.Background(), id)
		}

		s.runner.Close()
	}

	if s.sdk != nil {
		s.sdk.Close()
	}

	if s.db != nil {
		if sqlDB, err := s.db.DB(); err == nil {
			if err := sqlDB.Close(); err != nil {
				errs = append(errs, fmt.Errorf("closing the database: %w", err))
			}
		}
	}

	if err := s.owner.Release(); err != nil {
		errs = append(errs, fmt.Errorf("releasing the owner lock: %w", err))
	}

	return errors.Join(errs...)
}
