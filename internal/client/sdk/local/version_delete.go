package local

import (
	"context"
	"fmt"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// DeleteVersionRequest names a version to delete.
type DeleteVersionRequest struct {
	ProjectID uuid.UUID
	// VersionID is the whole ID of the version. Callers that take a tag or
	// a prefix resolve it first, with ResolveVersion.
	VersionID string
	// ForgetPublications confirms deleting a version that has publication
	// records. They are deleted with it, the registry keeps what was
	// published, and the version can no longer be unpublished with nebi.
	// Without it, a published version is refused with ErrVersionPublished.
	// This package keeps no publications: the check that reads this field
	// is passed in through Options.VersionDeleteChecks.
	ForgetPublications bool
}

// VersionDeleteCheck can refuse the delete of a version. It runs inside
// DeleteVersion's transaction, after this package's own checks and before
// anything is written, so it reads what the delete then removes. It returns
// nil to let the delete go on, or the error to refuse it with, such as one
// that wraps ErrVersionOnServer or a *VersionPublishedError. It must not
// write.
type VersionDeleteCheck func(tx *gorm.DB, req DeleteVersionRequest) error

// VersionHook keeps the rows another part of the client holds for a version
// (for example its publication records) in step when the version is
// removed. It runs inside the transaction that removes the version, and an
// error undoes everything that transaction did. RebaseVersions calls it
// once per moved version, with the version's old ID and the ID it was
// recorded again under, after the new versions are recorded. DeleteVersion
// calls it once, after the version is deleted, with newID empty.
type VersionHook func(tx *gorm.DB, projectID uuid.UUID, oldID, newID string) error

// DeleteVersion deletes a head version of a project: one that no other
// version is based on, which in a project's one chain is its latest
// version. The version's row and its tags are removed; there is no soft
// delete. No file is touched: the project directory may afterwards hold a
// pixi.toml and pixi.lock that are in no version, which the next install
// then treats as unsaved changes.
//
// It refuses, and changes nothing, with:
//   - ErrInvalidRequest when req.VersionID is empty, and ErrNotFound for an
//     unknown project or version;
//   - ErrVersionNotHead when another version is based on it;
//   - ErrOnlyVersion when it is the project's only version;
//   - ErrVersionInstalled when it is the installed version, or the version
//     an install started and did not finish (InstallingVersionID);
//   - the error of the first Options.VersionDeleteChecks that refuses, such
//     as ErrVersionOnServer or a *VersionPublishedError;
//   - a *BusyError (errors.Is ErrProjectBusy) while a job of the project is
//     pending or running, unless it is called from that project's running
//     job (see exclusiveVersionTx).
//
// In the same transaction it clears LastInstalledVersionID and
// WorkingCopyVersionID when they name the version, so no project pointer
// names a missing version, and runs Options.VersionHooks with the version's
// ID and an empty new ID. It never contacts a server or a registry: a
// published version is not unpublished.
func (s *Service) DeleteVersion(ctx context.Context, req DeleteVersionRequest) error {
	if req.VersionID == "" {
		return fmt.Errorf("%w: a version ID is required", ErrInvalidRequest)
	}
	return s.exclusiveVersionTx(ctx, req.ProjectID, func(tx *gorm.DB) error {
		return s.deleteVersion(tx, req)
	})
}

// deleteVersion is DeleteVersion's transaction.
func (s *Service) deleteVersion(tx *gorm.DB, req DeleteVersionRequest) error {
	p, err := projectIn(tx, req.ProjectID)
	if err != nil {
		return err
	}
	v, err := versionByIDCols(tx, p.ID, req.VersionID)
	if err != nil {
		return err
	}
	var based int64
	if err := tx.Model(&ProjectVersion{}).Where("project_id = ? AND base_version_id = ?", p.ID, v.ID).Count(&based).Error; err != nil {
		return fmt.Errorf("checking the versions based on %s: %w", ShortID(v.ID), err)
	}
	if based > 0 {
		return fmt.Errorf("%w: version %s of project %s; delete the newer versions first", ErrVersionNotHead, ShortID(v.ID), p.Name)
	}
	var count int64
	if err := tx.Model(&ProjectVersion{}).Where("project_id = ?", p.ID).Count(&count).Error; err != nil {
		return fmt.Errorf("counting versions: %w", err)
	}
	if count == 1 {
		return fmt.Errorf("%w: version %s of project %s", ErrOnlyVersion, ShortID(v.ID), p.Name)
	}
	if p.InstalledVersionID != nil && *p.InstalledVersionID == v.ID {
		return fmt.Errorf("%w: version %s of project %s is installed; uninstall it first", ErrVersionInstalled, ShortID(v.ID), p.Name)
	}
	if p.InstallingVersionID != nil && *p.InstallingVersionID == v.ID {
		return fmt.Errorf("%w: an install of version %s of project %s did not finish; uninstall it first", ErrVersionInstalled, ShortID(v.ID), p.Name)
	}
	for _, check := range s.versionChecks {
		if err := check(tx, req); err != nil {
			return err
		}
	}

	if err := tx.Where("project_id = ? AND version_id = ?", p.ID, v.ID).Delete(&ProjectTag{}).Error; err != nil {
		return fmt.Errorf("deleting the tags of version %s: %w", ShortID(v.ID), err)
	}
	if err := tx.Where("project_id = ? AND id = ?", p.ID, v.ID).Delete(&ProjectVersion{}).Error; err != nil {
		return fmt.Errorf("deleting version %s: %w", ShortID(v.ID), err)
	}
	for _, col := range []string{"last_installed_version_id", "working_copy_version_id"} {
		if err := tx.Model(&Project{}).Where("id = ? AND "+col+" = ?", p.ID, v.ID).Update(col, nil).Error; err != nil {
			return fmt.Errorf("clearing %s: %w", col, err)
		}
	}
	for _, hook := range s.versionHooks {
		if err := hook(tx, p.ID, v.ID, ""); err != nil {
			return err
		}
	}
	return nil
}

// exclusiveVersionTx runs fn in a version transaction (see versionTx) for a
// write that no other job of the project may overlap, because a running
// job holds the versions it read when it started: an install of a version
// that is deleted or replaced while it runs would name a version that is
// gone.
//
// Called from the body of the project's running job (ctx is the job's,
// see jobs.IDFromContext), it runs fn at once: the runner runs one job of a
// project at a time, so no other job of the project runs meanwhile. This is
// how jobs such as a pull, a rebase or a reset to the server write versions.
// Called from anywhere else, it refuses with a *BusyError while a job of the
// project is pending or running, and holds the lock every job submission
// holds until fn returns, so no job can start for the project in between.
// It returns ErrNotFound for an unknown project.
//
// The in-job path is safe for the jobs of the project that are pending
// behind the calling job, although they were submitted before fn moved or
// removed versions they name. CreateVersion submits such jobs while a job
// runs, and records an unchanged copy at once. Two things make it safe:
//   - every job body reads the versions it works on when it starts, not
//     when it is submitted, and fails with ErrNotFound when one is gone (see
//     jobVersion; installStep and createVersionJob are the bodies that name
//     an existing version). Once it runs, nothing removes or replaces a
//     version until it ends: such writes come only through this function,
//     which no other job of the project can reach while it runs and which
//     refuses everything else while it is active;
//   - a write that removes or replaces versions takes them from its caller,
//     who read them before, and checks them against the chain in fn's
//     transaction: RebaseVersions refuses with ErrRebaseMismatch,
//     DeleteVersion with ErrVersionNotHead and RecordPulledVersion with
//     ErrBaseNotLatest when a version was recorded after the caller read the
//     chain, so no version recorded meanwhile is moved, deleted or left off
//     the chain.
func (s *Service) exclusiveVersionTx(ctx context.Context, projectID uuid.UUID, fn func(tx *gorm.DB) error) error {
	inJob, err := s.inRunningJob(ctx, projectID)
	if err != nil {
		return err
	}
	if inJob {
		return s.versionTx(ctx, fn)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.loadProject(ctx, projectID); err != nil {
		return err
	}
	if err := s.checkIdle(ctx, projectID); err != nil {
		return err
	}
	return s.versionTx(ctx, fn)
}

// inRunningJob reports whether ctx is the context of a running job of the
// project.
func (s *Service) inRunningJob(ctx context.Context, projectID uuid.UUID) (bool, error) {
	id, ok := jobs.IDFromContext(ctx)
	if !ok {
		return false, nil
	}
	list, err := s.jobs.ProjectJobs(ctx, projectID)
	if err != nil {
		return false, fmt.Errorf("reading jobs of project %s: %w", projectID, err)
	}
	for _, j := range list {
		if j.ID == id {
			return j.Status == jobs.StatusRunning, nil
		}
	}
	return false, nil
}
