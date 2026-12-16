package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// InstallRequest describes the install of a project version.
type InstallRequest struct {
	ProjectID uuid.UUID
	// VersionID is the version to install. Nil means the last installed
	// version; when nothing was installed before, the version whose
	// install did not finish (InstallingVersionID); else the latest.
	VersionID *string
	// Force installs even when the working copy has changes that are not
	// in any recorded version. Those changes are overwritten.
	Force bool
}

// InstallVersion installs a version of a project into its directory and
// returns the install job. One version is installed at a time: installing
// another replaces it. Installing the version that is already installed
// runs pixi again, which repairs a damaged environment.
//
//  1. It resolves the version: req.VersionID, or else the last installed
//     version, or else, when nothing was installed before, the version
//     whose install failed, was cancelled or was interrupted and was not
//     followed by an uninstall (InstallingVersionID), or else the latest.
//     It returns ErrNotFound for an unknown project or version, and
//     ErrNoVersions when no version is given and the project has none.
//  2. It refuses with a *BusyError (errors.Is ErrProjectBusy) while a job
//     for the project is pending or running, so a second click cannot
//     queue a duplicate install, and while the project's import has not
//     ended (see checkNotImporting).
//  3. The install overwrites pixi.toml and pixi.lock in the project
//     directory, so unless req.Force is set it refuses with
//     ErrWorkingCopyModified when they hold changes that are in no recorded
//     version (record them with CreateResolvedVersion first). It returns
//     ErrWorkingCopyMissing when the project directory is gone.
//  4. It submits an install job, which carries the version's ID from its
//     submission on (Job.VersionID), also when it fails or is cancelled.
//     The job runs installStep, the step the create
//     and create_version jobs share: it clears InstalledVersionID and sets
//     InstallingVersionID, writes the version's files, runs pixi install
//     with pixi's output in the job's log, and on success sets
//     InstalledVersionID and LastInstalledVersionID and clears
//     InstallingVersionID.
//
// A failed or cancelled install leaves InstalledVersionID nil, the target
// version's files in place and LastInstalledVersionID unchanged; the state
// is then StateInstallFailed, linked to the job while the runner keeps it.
// An install interrupted by a restart, or one whose job is gone, is still
// StateInstallFailed, through InstallingVersionID, with no job. The
// previous version is not put back: the user installs it again, which
// pixi's cache makes fast.
func (s *Service) InstallVersion(ctx context.Context, req InstallRequest) (*jobs.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, err := s.loadProject(ctx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	if err := s.checkNotImporting(ctx, p.ID); err != nil {
		return nil, err
	}
	v, err := s.versionToInstall(ctx, p, req.VersionID)
	if err != nil {
		return nil, err
	}
	// The checks and the Submit run under s.mu, which every other
	// operation that submits a job for a project also holds, so no job can
	// be submitted for the project in between.
	if err := s.checkIdle(ctx, p.ID); err != nil {
		return nil, err
	}
	if err := s.checkInstallable(ctx, p.ID, p.Path, req.Force); err != nil {
		return nil, err
	}
	force := req.Force
	job, err := s.jobs.Submit(ctx, p.ID, jobs.TypeInstall, func(ctx context.Context, log io.Writer) error {
		return s.installStep(ctx, p.ID, p.Path, v, force, log)
	}, jobs.WithVersion(v.ID))
	if err != nil {
		return nil, fmt.Errorf("submitting install job: %w", err)
	}
	return job, nil
}

// versionToInstall returns the whole version InstallVersion installs: the
// one with ID id, or when id is nil the last installed version, or else
// the version whose install did not finish, or else the latest one.
//
// The last installed version comes first: after a failed install, an
// install with no version goes back to the version that worked. When none
// ever did, a retry installs the version whose install did not finish,
// whose files are the ones in the project directory, rather than the
// latest: an import of a line that writes an older version and fails to
// install it leaves exactly that.
func (s *Service) versionToInstall(ctx context.Context, p *Project, id *string) (*ProjectVersion, error) {
	db := s.db.WithContext(ctx)
	if id != nil {
		return versionByID(db, p.ID, *id)
	}
	for _, ptr := range []*string{p.LastInstalledVersionID, p.InstallingVersionID} {
		if ptr == nil {
			continue
		}
		v, err := versionByID(db, p.ID, *ptr)
		// DeleteVersion refuses to delete the version an install did not
		// finish, and clears LastInstalledVersionID with the version it
		// names, so both are always there; fall back anyway.
		if !errors.Is(err, ErrNotFound) {
			return v, err
		}
	}
	v, err := latestVersion(db, p.ID)
	if err != nil {
		return nil, err
	}
	if v == nil {
		return nil, fmt.Errorf("%w: project %s has nothing to install", ErrNoVersions, p.Name)
	}
	return v, nil
}

// Uninstall removes a project's environment and returns the uninstall job.
//
// It refuses with a *BusyError (errors.Is ErrProjectBusy) while a job for
// the project is pending or running or its import has not ended (see
// checkNotImporting), and returns ErrNotInstalled when
// there is nothing to remove: no InstalledVersionID, no
// InstallingVersionID and no .pixi/envs. An environment left behind by a
// failed install, which has no InstalledVersionID, is removed, and a
// failed install that left no environment can still be uninstalled, which
// clears its install_failed state.
//
// The job clears InstalledVersionID and InstallingVersionID, then removes
// .pixi/envs. pixi.toml, pixi.lock and LastInstalledVersionID are kept, so
// the project can be installed again. The job carries, from its submission
// on, the version whose environment it removes: InstalledVersionID, or
// else InstallingVersionID; none for an environment nebi did not install.
func (s *Service) Uninstall(ctx context.Context, projectID uuid.UUID) (*jobs.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, err := s.loadProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err := s.checkNotImporting(ctx, p.ID); err != nil {
		return nil, err
	}
	if err := s.checkIdle(ctx, p.ID); err != nil {
		return nil, err
	}
	envs := envsDir(p.Path)
	if p.InstalledVersionID == nil && p.InstallingVersionID == nil {
		switch _, err := os.Lstat(envs); {
		case errors.Is(err, fs.ErrNotExist):
			return nil, fmt.Errorf("%w: %s has no installed version and no %s", ErrNotInstalled, p.Name, envs)
		case err != nil:
			return nil, fmt.Errorf("checking %s: %w", envs, err)
		}
	}
	// The job names the version whose environment it removes: the
	// installed one, or else the one whose install did not finish. An
	// environment nebi did not install has none.
	var opts []jobs.SubmitOption
	for _, id := range []*string{p.InstalledVersionID, p.InstallingVersionID} {
		if id != nil {
			opts = append(opts, jobs.WithVersion(*id))
			break
		}
	}
	job, err := s.jobs.Submit(ctx, p.ID, jobs.TypeUninstall, s.uninstallJob(p.ID, p.Path, envs), opts...)
	if err != nil {
		return nil, fmt.Errorf("submitting uninstall job: %w", err)
	}
	return job, nil
}

// uninstallJob is the body of the uninstall job. It clears
// InstalledVersionID and InstallingVersionID before touching .pixi, so a
// crash or failure midway does not leave the project reported as
// installed or install_failed, then removes envs.
// A removal that fails part way leaves the project not installed; running
// Uninstall again removes the rest.
func (s *Service) uninstallJob(projectID uuid.UUID, dir, envs string) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		// The directory's size changes with the uninstall, however it ends.
		defer s.remeasure(ctx, projectID, dir)
		if err := s.db.WithContext(ctx).Model(&Project{}).Where("id = ?", projectID).
			Updates(map[string]any{
				"installed_version_id":  nil,
				"installing_version_id": nil,
			}).Error; err != nil {
			return fmt.Errorf("clearing the installed version: %w", err)
		}
		fmt.Fprintf(log, "removing %s\n", envs)
		// RemoveAll removes a symlink at envs, never what it points to. A
		// symlink above envs, such as a symlinked .pixi, is followed, as
		// pixi follows it when it installs: the envs inside its target is
		// what gets removed.
		if err := os.RemoveAll(envs); err != nil {
			return fmt.Errorf("removing %s: %w", envs, err)
		}
		return nil
	}
}

// envsDir is where pixi installs a project's environments.
func envsDir(projectDir string) string {
	return filepath.Join(projectDir, ".pixi", "envs")
}
