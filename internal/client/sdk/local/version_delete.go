package local

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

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

// DeleteVersionsRequest names the newest versions of a project, to delete
// in one transaction.
type DeleteVersionsRequest struct {
	ProjectID uuid.UUID
	// VersionIDs are the whole IDs of the versions, newest first: the
	// latest version, then the version it is based on, and so on, with no
	// gap. Callers that take a tag or a prefix resolve it first, with
	// ResolveVersion.
	VersionIDs []string
	// ForgetPublications is DeleteVersionRequest.ForgetPublications, for
	// every version of the list.
	ForgetPublications bool
	// Then, when set, runs in the delete's transaction after the last
	// version of the list is deleted, with the tags those versions had, by
	// name, each with the version it was on. It returns the tags to put
	// back, by name, each with the version to put it on, and they are set
	// in the same transaction: a name must be one of the tags it was given
	// (ErrInvalidRequest otherwise), and a version one the project keeps
	// (ErrNotFound otherwise). An error from it, or from putting a tag
	// back, undoes the whole delete. sdk/server uses it so a reset to the
	// server puts a tag that the server has back where both sides last
	// agreed on it, in the delete itself. Like a VersionHook, it reads and
	// writes through tx only and must not call a method of this Service
	// that writes or submits a job.
	Then func(tx *gorm.DB, deletedTags map[string]string) (putBack map[string]string, err error)
}

// VersionDeleteCheck can refuse the delete of a version. It runs inside the
// transaction of DeleteVersion or DeleteVersions, once per version, newest
// first, with a request that names that one version, after this package's
// own checks of the version and before the version is deleted, so it reads
// what the delete then removes. It returns nil to let the delete go on, or
// the error to refuse it with, such as one that wraps ErrVersionOnServer or
// a *VersionPublishedError, which names the version. A refusal undoes the
// whole transaction, the deletes of newer versions in the same call
// included.
//
// It must not write, and it reads through tx only. It runs under the locks
// the service holds for the delete (on the path outside a job, also the
// lock every job submission holds, as WhenIdle's fn does), so it must not
// call a method of the Service that writes a version, a tag or a project
// row, or submits a job: that method would wait for those locks and never
// return.
type VersionDeleteCheck func(tx *gorm.DB, req DeleteVersionRequest) error

// VersionHook keeps the rows another part of the client holds for a version
// (for example its publication records) in step when the version is
// removed. It runs inside the transaction that removes the version, and an
// error undoes everything that transaction did. RebaseVersions calls it
// once per moved version, with the version's old ID and the ID it was
// recorded again under, after the new versions are recorded. DeleteVersion
// and DeleteVersions call it once per deleted version, newest first, after
// that version is deleted, with newID empty.
//
// It reads and writes through tx only: a write through another connection
// would wait for tx to end. It runs under the locks the service holds for
// the write, so like a VersionDeleteCheck it must not call a method of the
// Service that writes or submits a job, which would never return.
type VersionHook func(tx *gorm.DB, projectID uuid.UUID, oldID, newID string) error

// DeleteVersion deletes a head version of a project: one that no other
// version is based on, which in a project's one chain is its latest
// version. It is DeleteVersions with one version; see there for what it
// removes and the errors it refuses with. ErrInvalidRequest is returned
// when req.VersionID is empty.
func (s *Service) DeleteVersion(ctx context.Context, req DeleteVersionRequest) error {
	if req.VersionID == "" {
		return fmt.Errorf("%w: a version ID is required", ErrInvalidRequest)
	}
	return s.DeleteVersions(ctx, DeleteVersionsRequest{
		ProjectID:          req.ProjectID,
		VersionIDs:         []string{req.VersionID},
		ForgetPublications: req.ForgetPublications,
	})
}

// DeleteVersions deletes the newest versions of a project, named newest
// first, in one transaction: either every version of the list is deleted
// or none is. This is how a reset to the server ("take theirs") deletes
// every unpushed version. Each version's row and its tags are removed;
// there is no soft delete. No file is touched: the project directory may
// afterwards hold a pixi.toml and pixi.lock that are in no version, which
// the next install then treats as unsaved changes.
//
// The whole list is checked first, and refused, changing nothing, with:
//   - ErrInvalidRequest when it is empty or has an empty ID, and
//     ErrNotFound for an unknown project or version;
//   - ErrVersionNotHead when it is not the head of the project's chain in
//     order: its first version is not the latest one, or a later one is not
//     the version the one before it is based on (out of order, a gap, or a
//     version twice);
//   - ErrOnlyVersion when it names every version of the project. A project
//     keeps at least one version, so a reset to the server of a project
//     that shares no version with the server cannot delete every unpushed
//     version this way.
//
// Then, for each version, newest first, in the same transaction, it is
// refused with ErrVersionInstalled when the version is the installed one or
// the one an install started and did not finish (InstallingVersionID), and
// with the error of the first Options.VersionDeleteChecks that refuses it,
// such as ErrVersionOnServer. A *VersionPublishedError comes last: it is
// returned, for the newest published version, only when every version
// passed every other check, so a caller that asks the user about
// unpublishing on it knows nothing else refuses the delete. Each refusal
// names the version it concerns, and undoes the deletes of the newer
// versions: nothing is deleted. Otherwise the version's tags and row are
// deleted, LastInstalledVersionID and WorkingCopyVersionID are cleared when
// they name it and PassedOverVersionID moves to its base, so no project
// pointer names a missing version, and
// Options.VersionHooks run with its ID and an empty new ID. An error from a
// hook undoes everything too. Last, req.Then runs, and the tags it returns
// are put back (see DeleteVersionsRequest.Then).
//
// It never contacts a server or a registry: a published version is not
// unpublished. It refuses with a *BusyError (errors.Is ErrProjectBusy)
// while a job of the project is pending or running, unless it is called
// from that project's running job (see exclusiveVersionTx).
func (s *Service) DeleteVersions(ctx context.Context, req DeleteVersionsRequest) error {
	if len(req.VersionIDs) == 0 {
		return fmt.Errorf("%w: the versions to delete are required", ErrInvalidRequest)
	}
	for _, id := range req.VersionIDs {
		if id == "" {
			return fmt.Errorf("%w: a version ID is required", ErrInvalidRequest)
		}
	}
	return s.exclusiveVersionTx(ctx, req.ProjectID, func(tx *gorm.DB) error {
		return s.deleteVersions(tx, req)
	})
}

// deleteVersions is the transaction of DeleteVersions.
func (s *Service) deleteVersions(tx *gorm.DB, req DeleteVersionsRequest) error {
	p, err := projectIn(tx, req.ProjectID)
	if err != nil {
		return err
	}
	for _, id := range req.VersionIDs {
		if _, err := versionByIDCols(tx, p.ID, id); err != nil {
			return err
		}
	}
	chain, err := versionChain(tx, p.ID, "id", "base_version_id") // newest first
	if err != nil {
		return err
	}
	if err := checkHead(p, chain, req.VersionIDs); err != nil {
		return err
	}
	if len(req.VersionIDs) >= len(chain) {
		if len(req.VersionIDs) == 1 {
			return fmt.Errorf("%w: version %s of project %s", ErrOnlyVersion, ShortID(req.VersionIDs[0]), p.Name)
		}
		return fmt.Errorf("%w: the %d versions to delete are every version of project %s, which must keep one", ErrOnlyVersion, len(req.VersionIDs), p.Name)
	}
	var deletedTags []ProjectTag
	if req.Then != nil {
		if err := tx.Where("project_id = ? AND version_id IN ?", p.ID, req.VersionIDs).Find(&deletedTags).Error; err != nil {
			return fmt.Errorf("reading the tags of the versions to delete: %w", err)
		}
	}
	// A *VersionPublishedError waits until every version has passed every
	// other check: a caller that asks about unpublishing on it then knows
	// nothing else refuses the delete.
	var published error
	for _, id := range req.VersionIDs {
		if err := s.deleteHead(tx, p, req, id); err != nil {
			var pe *VersionPublishedError
			if !errors.As(err, &pe) {
				return err
			}
			if published == nil {
				published = err
			}
		}
	}
	if published != nil {
		return published
	}
	if req.Then == nil {
		return nil
	}
	return putTagsBack(tx, p, deletedTags, req.Then)
}

// putTagsBack runs a DeleteVersionsRequest's then with the tags the deleted
// versions had, and sets the tags it returns, in tx.
func putTagsBack(tx *gorm.DB, p *Project, deletedTags []ProjectTag, then func(*gorm.DB, map[string]string) (map[string]string, error)) error {
	deleted := make(map[string]string, len(deletedTags))
	for _, t := range deletedTags {
		deleted[t.Name] = t.VersionID
	}
	putBack, err := then(tx, maps.Clone(deleted))
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(putBack)) {
		if _, ok := deleted[name]; !ok {
			return fmt.Errorf("%w: tag %q of project %s was on none of the deleted versions", ErrInvalidRequest, name, p.Name)
		}
		id := putBack[name]
		if _, err := versionByIDCols(tx, p.ID, id); err != nil {
			return err
		}
		if err := tx.Create(&ProjectTag{ProjectID: p.ID, Name: name, VersionID: id}).Error; err != nil {
			return fmt.Errorf("putting tag %q back on version %s: %w", name, ShortID(id), err)
		}
	}
	return nil
}

// checkHead returns ErrVersionNotHead unless ids are the newest versions
// of chain (the project's versions, newest first), in the same order.
func checkHead(p *Project, chain []ProjectVersion, ids []string) error {
	for i, id := range ids {
		if i < len(chain) && chain[i].ID == id {
			continue
		}
		if len(ids) == 1 {
			return fmt.Errorf("%w: version %s of project %s; delete the newer versions first", ErrVersionNotHead, ShortID(id), p.Name)
		}
		at := "nothing"
		if i < len(chain) {
			at = ShortID(chain[i].ID)
		}
		return fmt.Errorf("%w: the versions to delete must be the newest %d versions of project %s, newest first, with no gap; version %d of the list is %s, and version %d of the chain is %s",
			ErrVersionNotHead, len(ids), p.Name, i+1, ShortID(id), i+1, at)
	}
	return nil
}

// deleteHead runs the checks of DeleteVersions for version id, the latest
// version of p in tx, and deletes it.
func (s *Service) deleteHead(tx *gorm.DB, p *Project, req DeleteVersionsRequest, id string) (err error) {
	if p.InstalledVersionID != nil && *p.InstalledVersionID == id {
		return fmt.Errorf("%w: version %s of project %s is installed; uninstall it first", ErrVersionInstalled, ShortID(id), p.Name)
	}
	if p.InstallingVersionID != nil && *p.InstallingVersionID == id {
		return fmt.Errorf("%w: an install of version %s of project %s did not finish; uninstall it first", ErrVersionInstalled, ShortID(id), p.Name)
	}
	one := DeleteVersionRequest{ProjectID: p.ID, VersionID: id, ForgetPublications: req.ForgetPublications}
	// A *VersionPublishedError lets the other checks of the version run,
	// and the delete go on, so the checks of the older versions run too;
	// deleteVersions then returns it, which undoes the transaction.
	var published error
	for _, check := range s.versionChecks {
		if err := check(tx, one); err != nil {
			var pe *VersionPublishedError
			if !errors.As(err, &pe) || published != nil {
				return err
			}
			published = err
		}
	}
	defer func() {
		if err == nil {
			err = published
		}
	}()

	v, err := versionByIDCols(tx, p.ID, id)
	if err != nil {
		return err
	}
	if err := tx.Where("project_id = ? AND version_id = ?", p.ID, id).Delete(&ProjectTag{}).Error; err != nil {
		return fmt.Errorf("deleting the tags of version %s: %w", ShortID(id), err)
	}
	if err := tx.Where("project_id = ? AND id = ?", p.ID, id).Delete(&ProjectVersion{}).Error; err != nil {
		return fmt.Errorf("deleting version %s: %w", ShortID(id), err)
	}
	for _, col := range []string{"last_installed_version_id", "working_copy_version_id"} {
		if err := tx.Model(&Project{}).Where("id = ? AND "+col+" = ?", p.ID, id).Update(col, nil).Error; err != nil {
			return fmt.Errorf("clearing %s: %w", col, err)
		}
	}
	// A version that was passed over goes with every version older than
	// it: the newest of them is now its base, the new latest version.
	if err := tx.Model(&Project{}).Where("id = ? AND passed_over_version_id = ?", p.ID, id).
		Update("passed_over_version_id", v.BaseVersionID).Error; err != nil {
		return fmt.Errorf("moving passed_over_version_id: %w", err)
	}
	for _, hook := range s.versionHooks {
		if err := hook(tx, p.ID, id, ""); err != nil {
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
// project is pending or running or its import has not ended (see
// checkNotImporting), and holds the lock every job submission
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
//     DeleteVersions with ErrVersionNotHead and RecordPulledVersion with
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
	if err := s.checkNotImporting(ctx, projectID); err != nil {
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
