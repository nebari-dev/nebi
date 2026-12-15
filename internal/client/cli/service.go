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
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/exec"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// newPixiRunner builds the PixiRunner. Tests replace it so they need no
// pixi binary.
var newPixiRunner = func(ctx context.Context, path string) (local.PixiRunner, error) {
	return exec.New(ctx, exec.Options{PixiPath: path})
}

// service runs a command's actions in this process, with the SDKs, while
// this process holds the owner lock. It is the handle of a command that
// took the lock (see openHandle). Its registry actions are in
// registry_service.go, its server connection actions in
// server_service.go.
type service struct {
	sdk *local.Service

	// regs is the registry SDK, nil until registrySDK builds it.
	regs *registry.Service
	// conn is the server SDK, nil until serverSDK builds it.
	conn *sdkserver.Service
	// secrets is the secret store the two share, nil until secretStore
	// opens it.
	secrets secrets.Store

	// What sdk needs, kept so close can shut it down in order.
	owner  *jobs.Owner
	db     *gorm.DB
	runner *jobs.Memory

	// recovering are the file removal jobs recovery started. close waits
	// for them before it closes the runner.
	recovering []uuid.UUID
}

// newService builds the SDK service on the owner lock this process holds,
// as boot.Start does before it serves. It takes over owner: on error, it
// closes what it opened and releases the lock.
//
// The directories, pixi and the database come from internal/client/setup,
// which boot uses too. This package must not import boot: boot imports the
// client API's server, the UI and with it the embedded web apps (see
// imports_test.go).
//
// TODO: the order of the steps here and in close still mirrors boot.Start
// and boot's closeRunner and closeStore by hand, and so do the registry and
// server SDKs: their Migrate, the DeleteHooks, VersionDeleteChecks and
// VersionHooks, and the secret store from setup.OpenSecretStore
// (registrySDK, serverSDK, secretStore). If they drift apart, move the
// runner and service setup into setup as well.
func newService(ctx context.Context, owner *jobs.Owner) (_ *service, err error) {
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

	if err := registry.Migrate(s.db); err != nil {
		return nil, fmt.Errorf("migrating %s: %w", dbPath, err)
	}

	if err := sdkserver.Migrate(s.db); err != nil {
		return nil, fmt.Errorf("migrating %s: %w", dbPath, err)
	}

	s.runner = jobs.NewMemory(jobs.Options{ErrorCode: apiconv.JobError})
	pixi, err := newPixiRunner(ctx, pixiPath)
	if err != nil {
		return nil, err
	}

	s.sdk, err = local.New(local.Options{
		DB:          s.db,
		Jobs:        s.runner,
		Pixi:        pixi,
		DataDir:     owner.Dir(),
		ProjectsDir: setup.ProjectsDir(),
		// A project's publications and server links go in the
		// transaction that deletes the project, and a version's
		// publications in the one that deletes it, which a published
		// version needs confirmed. A version on a server is not deleted, and
		// that check runs first: a version that is on a server and published
		// is refused as on the server, so the user is not asked to unpublish a
		// version that then cannot be deleted (unpublishing cannot be undone).
		// TestDeleteChecksServerFirst tests the order.
		DeleteHooks:         []local.DeleteHook{registry.DeletePublications, sdkserver.DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{sdkserver.CheckVersionDelete, registry.CheckVersionDelete},
		VersionHooks:        []local.VersionHook{registry.MovePublications, sdkserver.VersionChanged},
	})
	if err != nil {
		return nil, err
	}

	s.recover(ctx)

	return s, nil
}

func (s *service) CreateProject(ctx context.Context, req local.CreateProjectRequest) (api.Project, api.Job, error) {
	p, j, err := s.sdk.CreateProject(ctx, req)
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return apiconv.Project(p), apiconv.Job(*j, p.Name), nil
}

func (s *service) AdoptProject(ctx context.Context, req local.AdoptProjectRequest) (api.Project, api.Job, error) {
	p, j, err := s.sdk.AdoptProject(ctx, req)
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return apiconv.Project(p), apiconv.Job(*j, p.Name), nil
}

func (s *service) ListProjects(ctx context.Context) ([]api.ProjectSummary, error) {
	projects, err := s.sdk.ListProjects(ctx)
	if err != nil {
		return nil, err
	}

	out := make([]api.ProjectSummary, len(projects))
	refs := make([]*api.ProjectSummary, len(projects))
	for i, p := range projects {
		out[i] = apiconv.ProjectSummary(p)
		refs[i] = &out[i]
		// A project deleted since the list was read keeps not_linked, as
		// in the client API.
		state, conflict, err := s.syncState(ctx, p.ID)
		if err != nil && !errors.Is(err, local.ErrNotFound) {
			return nil, err
		}
		if err == nil {
			out[i].SyncState, out[i].TagConflict = state, conflict
		}
	}

	if err := s.withServerLinks(ctx, refs...); err != nil {
		return nil, err
	}

	return out, nil
}

func (s *service) GetProject(ctx context.Context, id uuid.UUID) (api.ProjectDetail, error) {
	p, err := s.sdk.GetProject(ctx, id)
	if err != nil {
		return api.ProjectDetail{}, err
	}

	out := apiconv.ProjectDetail(p)
	if out.SyncState, out.TagConflict, err = s.syncState(ctx, id); err != nil {
		return api.ProjectDetail{}, err
	}

	if err := s.withServerLinks(ctx, &out.ProjectSummary); err != nil {
		return api.ProjectDetail{}, err
	}

	return out, nil
}

func (s *service) RenameProject(ctx context.Context, id uuid.UUID, name string) (api.Project, error) {
	p, err := s.sdk.RenameProject(ctx, id, name)
	if err != nil {
		return api.Project{}, err
	}

	return apiconv.Project(p), nil
}

func (s *service) DeleteProject(ctx context.Context, id uuid.UUID, opts local.DeleteProjectOptions) (*api.Job, error) {
	j, err := s.sdk.DeleteProject(ctx, id, opts)
	if err != nil || j == nil {
		return nil, err
	}

	out := apiconv.Job(*j, "")

	return &out, nil
}

// secretStore returns the secret store of the data directory, opened the
// first time an SDK needs it, as boot opens it once for both SDKs.
//
// A NEBI_SECRETS_KEY that cannot be used does not fail here. As in the app,
// the actions that need a secret return its error (see
// setup.OpenSecretStore), so a command fails the same way on either path.
func (s *service) secretStore() secrets.Store {
	if s.secrets == nil {
		s.secrets, _ = setup.OpenSecretStore(s.owner.Dir())
	}

	return s.secrets
}

// jobSource is this process's runner: Ctrl-C cancels its jobs, which
// cannot outlive the process.
func (s *service) jobSource() JobSource { return Runner(s.runner) }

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

	if err := s.sdk.RecoverImports(ctx); err != nil {
		fmt.Fprintf(os.Stderr, "Warning: unable to remove what interrupted imports left behind: %v\n", err)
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
