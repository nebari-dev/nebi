package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// CreateVersionRequest describes a new version made from an existing
// version of the project. Whatever version it starts from, the new version
// is recorded on the project's latest version (see recordVersion).
type CreateVersionRequest struct {
	ProjectID uuid.UUID
	// FromVersionID is the version the new one starts from (required).
	// Its pixi.toml is the starting point for the Spec or the copy, and
	// its pixi.lock the starting point for the solve. It is not the base
	// that is recorded.
	FromVersionID string

	// AllowOlderBase must be true to create a changed version from a
	// version that is not the latest. Such a version starts from an older
	// version's files and leaves out what later versions changed. Without
	// it, CreateVersion returns ErrOlderBase, so every caller has to
	// confirm. An unchanged copy of an older version needs no confirmation.
	AllowOlderBase bool

	// At most one of Spec (structured input) or Manifest (raw pixi.toml) is set.
	// Neither means an unchanged copy of the version named in
	// FromVersionID: no solve, its lock is reused, and the copy becomes
	// the latest version. A Manifest that is set must hold a pixi.toml: an
	// empty or blank one is ErrInvalidManifest, not an unchanged copy.
	Spec     *artifact.Spec
	Manifest *string

	// Description is required: an empty or blank one is refused with a
	// *FieldError for "description". It is stored trimmed.
	Description string
	Tags        []string
	// Install installs the new version once it is recorded, with the
	// install step the create job also runs.
	Install bool
}

// CreateVersionResult is what CreateVersion and CreateResolvedVersion
// return. It has one of three shapes:
//
//   - Version set, Job nil: the version is recorded (no solve was needed).
//     The client API answers 201.
//   - Job set, Version nil: a create_version job is solving the lock file
//     and records the version when it succeeds; the job carries its ID.
//     The client API answers 202.
//   - Version and Job set: CreateVersion with Install recorded the version
//     at once (as in the first shape) and Job is the install job installing
//     it. The client API answers 202, with the version in the body.
//
// InstallError is set instead of Job when the version was recorded but its
// install could not be started; CreateVersion then returns no error,
// because the version exists.
type CreateVersionResult struct {
	Version *ProjectVersion `json:"version,omitempty"`
	Job     *jobs.Job       `json:"job,omitempty"`
	// InstallError says why the install of a recorded Version could not be
	// started. It wraps the error Submit returned, such as ErrProjectBusy.
	InstallError error `json:"-"`
}

// CreateVersion makes a new version of a project from one of its
// versions, the "from" version named in req.FromVersionID. The new version
// is always recorded on the project's latest version at the moment it is
// recorded, so the project's versions stay one chain.
//
//  1. The from version must be a version of the project.
//  2. The new pixi.toml is the Spec applied to the from version's
//     pixi.toml (tables the Spec does not cover are kept), or req.Manifest
//     as given, or the from version's own when neither is set.
//  3. When the from version is not the latest and the new pixi.toml
//     differs from its pixi.toml, req.AllowOlderBase must be set, or
//     ErrOlderBase is returned: the new version would leave out what later
//     versions changed.
//  4. When the pixi.toml is unchanged from the from version, the version
//     is recorded at once with its lock and no solve. This is how an older
//     version becomes the latest one again, with no confirmation.
//  5. Otherwise a create_version job solves the lock file in the project
//     directory, starting from the from version's pixi.lock, and records
//     the version and its tags in one transaction (see createVersionJob).
//     The solve writes pixi.toml and pixi.lock there, so it is refused with
//     ErrWorkingCopyModified when they hold changes that are in no
//     recorded version.
//
// With req.Install the recorded version is then installed into the project
// directory. Install replaces pixi.toml and pixi.lock there, so it is
// refused with ErrWorkingCopyModified when they hold changes that are not
// in any recorded version; record them with CreateResolvedVersion first.
//
// The project directory is checked up front only when the project has no
// pending or running job; otherwise the submitted job checks it when it
// starts and fails with ErrWorkingCopyModified. The same goes for the
// versions: a job reads the version it starts from or installs when it
// starts, and fails with ErrNotFound when an earlier job of the project,
// such as a rebase or a reset to the server, deleted or rebased it
// meanwhile (see jobVersion).
//
// Tags are checked before anything runs: an invalid one returns
// ErrInvalidTag, and one already on another version ErrTagExists.
//
// Besides the errors in #661's table, CreateVersion returns
// ErrInvalidRequest when FromVersionID is not set, a *FieldError (which
// matches ErrInvalidRequest) for a Description that is empty or blank, ErrWorkingCopyModified
// (#682) as above, and ErrWorkingCopyMissing when Install is asked for and
// the project directory is gone. While the project's import has not ended
// it refuses with a *BusyError, whichever way the version would be made
// (see checkNotImporting).
func (s *Service) CreateVersion(ctx context.Context, req CreateVersionRequest) (*CreateVersionResult, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	p, err := s.loadProject(ctx, req.ProjectID)
	if err != nil {
		return nil, err
	}
	if err := s.checkNotImporting(ctx, p.ID); err != nil {
		return nil, err
	}
	tags, err := checkTags(req.Tags)
	if err != nil {
		return nil, err
	}
	if req.FromVersionID == "" {
		return nil, fmt.Errorf("%w: the version to create from is required", ErrInvalidRequest)
	}
	// Before a solve, which would record nothing in the end.
	if req.Description, err = newVersionDescription(req.Description); err != nil {
		return nil, err
	}
	if err := checkVersionText(s.author, req.Description); err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	from, err := versionByID(db, p.ID, req.FromVersionID)
	if err != nil {
		return nil, err
	}
	manifest, err := versionManifest(from.Manifest, req)
	if err != nil {
		return nil, err
	}
	if manifest != from.Manifest && !req.AllowOlderBase {
		latest, err := latestVersion(db, p.ID, "id")
		if err != nil {
			return nil, err
		}
		if latest != nil && from.ID != latest.ID {
			return nil, fmt.Errorf("%w: version %s is not the latest version (%s), and a changed version made from it leaves out what later versions changed; confirm to create from it", ErrOlderBase, ShortID(from.ID), ShortID(latest.ID))
		}
	}
	if err := tagsFree(db, p.ID, "", tags); err != nil {
		return nil, err
	}
	// The project directory is checked here only when no job is pending or
	// running. A running create_version job holds its own pixi.toml there
	// while it solves, which is in no version yet and would be refused as
	// an unsaved edit. Jobs of a project run one at a time, and the job
	// submitted here checks the directory again when it starts, after the
	// earlier job has put its files back.
	active, err := s.activeJobIDs(ctx, p.ID)
	if err != nil {
		return nil, err
	}
	checkDir := len(active) == 0
	if req.Install && checkDir {
		if err := s.checkReplaceable(ctx, p.ID, p.Path); err != nil {
			return nil, err
		}
	}

	if manifest == from.Manifest {
		return s.copyVersion(ctx, p, from, req, tags)
	}

	if checkDir {
		if err := s.checkLockableInPlace(ctx, p.ID, p.Path); err != nil {
			return nil, err
		}
	}
	job, err := s.submit(ctx, p, jobs.TypeCreateVersion, s.createVersionJob(versionJob{
		projectID:   p.ID,
		dir:         p.Path,
		from:        from,
		manifest:    manifest,
		description: req.Description,
		tags:        tags,
		install:     req.Install,
	}), jobs.WithInstall(req.Install))
	if err != nil {
		return nil, fmt.Errorf("submitting create_version job: %w", err)
	}
	return &CreateVersionResult{Job: job}, nil
}

// copyVersion records an unchanged copy of from, with its lock and no
// solve, on the project's latest version, and submits an install job for
// it when asked.
func (s *Service) copyVersion(ctx context.Context, p *Project, from *ProjectVersion, req CreateVersionRequest, tags []string) (*CreateVersionResult, error) {
	var v *ProjectVersion
	err := s.versionTx(ctx, func(tx *gorm.DB) error {
		var err error
		v, err = s.recordVersion(tx, recordVersionRequest{
			ProjectID:                p.ID,
			EnvironmentSpecification: from.EnvironmentSpecification,
			Origin:                   OriginCreated,
			Author:                   s.author,
			Description:              req.Description,
			Tags:                     tags,
		})
		return err
	})
	if err != nil {
		return nil, fmt.Errorf("recording the version: %w", err)
	}
	res := &CreateVersionResult{Version: v}
	if !req.Install {
		return res, nil
	}
	job, err := s.submit(ctx, p, jobs.TypeInstall, func(ctx context.Context, log io.Writer) error {
		return s.installStep(ctx, p.ID, p.Path, v, false, log)
	}, jobs.WithVersion(v.ID))
	if err != nil {
		// The version exists, so this is not a failed create.
		res.InstallError = fmt.Errorf("version %s is recorded, but its install could not be started: %w", ShortID(v.ID), err)
		return res, nil
	}
	res.Job = job
	return res, nil
}

// versionManifest returns the pixi.toml of the new version: the Spec
// applied to from (the pixi.toml of the version it starts from), the raw
// Manifest as given, or from unchanged when neither is set.
func versionManifest(from string, req CreateVersionRequest) (string, error) {
	hasSpec := req.Spec != nil
	hasManifest := req.Manifest != nil
	switch {
	case hasSpec && hasManifest:
		return "", fmt.Errorf("%w: set at most one of Spec or Manifest", ErrInvalidManifest)
	case hasSpec:
		if !hasPlatform(req.Spec.Platforms) {
			return "", ErrNoPlatform
		}
		out, err := artifact.ApplySpec(from, *req.Spec)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
		}
		return out, nil
	case hasManifest:
		if strings.TrimSpace(*req.Manifest) == "" {
			return "", fmt.Errorf("%w: the pixi.toml given is empty", ErrInvalidManifest)
		}
		parsed, err := artifact.ParseManifest(*req.Manifest)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
		}
		if !hasPlatform(parsed.Platforms) {
			return "", ErrNoPlatform
		}
		if err := parsed.Validate(); err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
		}
		return *req.Manifest, nil
	default:
		return from, nil
	}
}

// versionJob is what a create_version job needs.
type versionJob struct {
	projectID uuid.UUID
	dir       string // the project directory
	// from is the version the new one starts from; the solve starts from
	// its pixi.lock. The new version is recorded on the latest version
	// when the job records it, not on from. The job reads from again when
	// it starts and fails when it is gone (see jobVersion).
	from        *ProjectVersion
	manifest    string
	description string
	tags        []string
	install     bool
}

// createVersionJob is the body of a create_version job. It reads the from
// version again, and fails with ErrNotFound when an earlier job of the
// project deleted or rebased it while this one waited (see jobVersion).
// It solves the new pixi.toml starting from the from version's pixi.lock,
// so unrelated packages stay pinned, and records the result in one
// transaction with its tags, on the latest version at that moment, which
// can be newer than the latest when the job was submitted. With install it
// then runs the install step.
//
// The solve runs in the project directory, where relative paths in the
// manifest resolve, and puts the original files back afterwards, so the
// project directory stays on its version until the new one is installed
// (see solveInPlace).
func (s *Service) createVersionJob(j versionJob) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		from, err := s.jobVersion(ctx, j.projectID, j.from.ID, "create the version again from one of the project's versions")
		if err != nil {
			return err
		}
		j.from = from
		jobs.ReportStage(ctx, StageLock)
		solved, err := s.solveInPlace(ctx, j, log)
		if err != nil {
			return err
		}

		var v *ProjectVersion
		err = s.versionTx(ctx, func(tx *gorm.DB) error {
			var err error
			v, err = s.recordVersion(tx, recordVersionRequest{
				ProjectID:                j.projectID,
				EnvironmentSpecification: solved.EnvironmentSpecification,
				Origin:                   OriginCreated,
				Author:                   s.author,
				Description:              j.description,
				Tags:                     j.tags,
			})
			return err
		})
		if err != nil {
			return fmt.Errorf("recording the version: %w", err)
		}
		jobs.ReportVersion(ctx, v.ID)
		if !j.install {
			return nil
		}
		return s.installStep(ctx, j.projectID, j.dir, v, false, log)
	}
}

// solveInPlace locks the new pixi.toml in the project directory, where its
// relative paths resolve. The working copy must hold
// the files of a recorded version, so nothing unsaved is overwritten; it
// is checked again here because it may have changed while the job was
// pending. The new pixi.toml and the base's pixi.lock are written in place
// (see beginInPlace), pixi lock runs, and the original files are put back
// however the solve ends, so the project directory stays on its version
// until install. If pixi.toml is changed while the lock runs, the solve
// fails and the files are left as they are, so the change is kept.
func (s *Service) solveInPlace(ctx context.Context, j versionJob, log io.Writer) (solved workingCopy, err error) {
	if err := s.checkLockableInPlace(ctx, j.projectID, j.dir); err != nil {
		return workingCopy{}, err
	}
	orig, written, err := s.beginInPlace(ctx, j)
	if err != nil {
		return workingCopy{}, err
	}
	defer func() {
		if ferr := s.finishInPlace(ctx, j.projectID, j.dir, written, orig); ferr != nil {
			err = errors.Join(err, ferr)
		}
	}()
	if err := s.pixi.Lock(ctx, j.dir, log); err != nil {
		return workingCopy{}, pixiFailed(err, ErrLockFailed, "pixi lock")
	}
	solved, err = readSolved(j.dir)
	if err != nil {
		return workingCopy{}, err
	}
	if solved.Manifest != j.manifest {
		// finishInPlace reports that the files were left as they are.
		return workingCopy{}, fmt.Errorf("%s changed while it was being locked", artifact.ManifestFile)
	}
	return solved, nil
}

// readSolved reads pixi.toml and pixi.lock after a solve. pixi lock must
// have written the lock file.
func readSolved(dir string) (workingCopy, error) {
	wc, err := readWorkingCopy(dir)
	if err != nil {
		return workingCopy{}, err
	}
	if !wc.HasLock {
		return workingCopy{}, fmt.Errorf("pixi lock wrote no %s", artifact.LockFile)
	}
	return wc, nil
}

// restoreWorkingCopy puts back pixi.toml and pixi.lock as they were read.
func restoreWorkingCopy(dir string, wc workingCopy) error {
	if err := writeFileAtomic(filepath.Join(dir, artifact.ManifestFile), wc.Manifest); err != nil {
		return fmt.Errorf("restoring %s: %w", artifact.ManifestFile, err)
	}
	lockPath := filepath.Join(dir, artifact.LockFile)
	if wc.HasLock {
		if err := writeFileAtomic(lockPath, wc.Lock); err != nil {
			return fmt.Errorf("restoring %s: %w", artifact.LockFile, err)
		}
		return nil
	}
	if err := os.Remove(lockPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("restoring %s: %w", artifact.LockFile, err)
	}
	return nil
}

// checkLockableInPlace allows locking in the project directory only when
// pixi.toml is there and the working copy is the content of a recorded
// version of the project, so the files can be put back as they were and
// no change that exists only on disk is at risk.
func (s *Service) checkLockableInPlace(ctx context.Context, projectID uuid.UUID, dir string) error {
	wc, err := readWorkingCopy(dir)
	if err != nil {
		return fmt.Errorf("%w; a new version is locked in the project directory", err)
	}
	recorded, err := s.isRecorded(ctx, projectID, wc)
	if err != nil {
		return err
	}
	if !recorded {
		return fmt.Errorf("%w: a new version is locked in the project directory, which has changes that are in no version; record them as a resolved version or discard them first", ErrWorkingCopyModified)
	}
	return nil
}

// checkReplaceable allows replacing pixi.toml and pixi.lock in dir: the
// directory must exist, and the files must both be missing or hold a
// recorded version of the project (see isRecorded), so no change that
// exists only on disk is lost. A pixi.lock without a pixi.toml is refused:
// it may hold a lock that is in no version.
func (s *Service) checkReplaceable(ctx context.Context, projectID uuid.UUID, dir string) error {
	if err := checkProjectDir(dir); err != nil {
		return err
	}
	wc, err := readWorkingCopy(dir)
	if errors.Is(err, ErrWorkingCopyMissing) {
		lockPath := filepath.Join(dir, artifact.LockFile)
		if _, err := os.Lstat(lockPath); err == nil {
			return fmt.Errorf("%w: %s has a %s but no %s; remove it or restore %s first", ErrWorkingCopyModified, dir, artifact.LockFile, artifact.ManifestFile, artifact.ManifestFile)
		} else if !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("checking %s: %w", lockPath, err)
		}
		return nil
	}
	if err != nil {
		return err
	}
	recorded, err := s.isRecorded(ctx, projectID, wc)
	if err != nil {
		return err
	}
	if !recorded {
		files, err := s.modifiedFiles(ctx, projectID, wc)
		if err != nil {
			return err
		}
		return fmt.Errorf("%w; record them as a resolved version first", &WorkingCopyModifiedError{Dir: dir, Files: files})
	}
	return nil
}

// modifiedFiles returns the files of wc, a working copy that matches no
// version of the project, that differ from the version nebi last put in
// the project directory: the files WorkingCopyModifiedError names. When
// there is no such version, or no file differs from it, which a working
// copy that matches no version cannot do, it returns every file wc has.
func (s *Service) modifiedFiles(ctx context.Context, projectID uuid.UUID, wc workingCopy) ([]string, error) {
	all := []string{artifact.ManifestFile}
	if wc.HasLock {
		all = append(all, artifact.LockFile)
	}
	db := s.db.WithContext(ctx)
	p, err := projectIn(db, projectID)
	if err != nil {
		return nil, err
	}
	if p.WorkingCopyVersionID == nil {
		return all, nil
	}
	v, err := versionByID(db, projectID, *p.WorkingCopyVersionID)
	if errors.Is(err, ErrNotFound) {
		return all, nil
	}
	if err != nil {
		return nil, err
	}
	var files []string
	if wc.Manifest != v.Manifest {
		files = append(files, artifact.ManifestFile)
	}
	if wc.HasLock && wc.Lock != v.Lock {
		files = append(files, artifact.LockFile)
	}
	if len(files) == 0 {
		return all, nil
	}
	return files, nil
}

// checkInstallable is the check an install makes before it writes into
// dir: checkReplaceable, or with force only that dir exists, since the
// changes there are to be overwritten.
func (s *Service) checkInstallable(ctx context.Context, projectID uuid.UUID, dir string, force bool) error {
	if force {
		return checkProjectDir(dir)
	}
	return s.checkReplaceable(ctx, projectID, dir)
}

// checkProjectDir returns ErrWorkingCopyMissing when the project directory
// dir is gone or is not a directory, also when a regular file stands where
// a directory above it should be.
func checkProjectDir(dir string) error {
	info, err := os.Stat(dir)
	if err != nil && dirGone(dir, err) {
		return fmt.Errorf("%w: project directory %s is gone", ErrWorkingCopyMissing, dir)
	}
	if err != nil {
		return fmt.Errorf("checking %s: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("%w: %s is not a directory", ErrWorkingCopyMissing, dir)
	}
	return nil
}

// isRecorded reports whether wc holds nothing that is in no version of the
// project: its content matches a version by content hash or, when there is
// no pixi.lock, its pixi.toml is a version's pixi.toml, since a missing lock
// loses nothing.
func (s *Service) isRecorded(ctx context.Context, projectID uuid.UUID, wc workingCopy) (bool, error) {
	id, err := s.recordedVersionID(ctx, projectID, wc)
	return id != "", err
}

// recordedVersionID returns the ID of the version of the project that wc
// matches as isRecorded does, or "" when there is none. When several
// versions match, it returns the one nearest the latest in the chain (see
// versionChain).
func (s *Service) recordedVersionID(ctx context.Context, projectID uuid.UUID, wc workingCopy) (string, error) {
	var ids []string
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		q := tx.Model(&ProjectVersion{}).Where("project_id = ?", projectID)
		if wc.HasLock {
			q = q.Where("content_hash = ?", wc.Hash())
		} else {
			q = q.Where("manifest = ?", wc.Manifest)
		}
		if err := q.Pluck("id", &ids).Error; err != nil {
			return err
		}
		if len(ids) < 2 {
			return nil
		}
		chain, err := versionChain(tx, projectID, "id", "base_version_id")
		if err != nil {
			return err
		}
		matches := make(map[string]bool, len(ids))
		for _, id := range ids {
			matches[id] = true
		}
		for _, v := range chain {
			if matches[v.ID] {
				ids = []string{v.ID}
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return "", fmt.Errorf("checking the working copy: %w", err)
	}
	if len(ids) == 0 {
		return "", nil
	}
	return ids[0], nil
}

// installStep installs version v into the project directory dir: the step
// the create job, a create_version job and an install job share.
//
// v names the version; installStep reads it again first, and fails with
// ErrNotFound, changing nothing, when an earlier job of the project deleted
// or rebased it while this job waited (see jobVersion). An install job
// that CreateVersion queues behind a running job is such a job.
//
// It refuses when pixi.toml or pixi.lock in dir hold changes that are in
// no recorded version, unless force is set, in which case they are
// overwritten; it refuses with ErrWorkingCopyMissing either way when the
// directory is gone. The check is made here, in the job, even when the
// caller made it before submitting, because the files may have changed
// while the job was pending. Then, before touching any file, it clears
// InstalledVersionID and sets InstallingVersionID and WorkingCopyVersionID
// to v in one statement, so a crash midway neither leaves the old version
// reported as installed nor loses the failure, and only after that
// reports StageInstall: a job that fails that statement changed nothing,
// so it counts as a refusal
// and the state is the same before and after a restart. It writes the version's pixi.toml and pixi.lock with atomic renames and
// runs pixi install, which never changes pixi.lock. On success it sets
// InstalledVersionID and LastInstalledVersionID to v, clears
// InstallingVersionID and sets PassedOverVersionID to the version that was
// the latest when the step started, or clears it when that was v, in one
// statement. A failed, cancelled or interrupted
// install leaves InstalledVersionID nil, InstallingVersionID set,
// LastInstalledVersionID as it was and v's files in place. When writing
// the files fails and leaves them as they were, and they are not v's, or
// leaves the directory without a pixi.toml as it was, it sets
// WorkingCopyVersionID back, since the directory still holds what it held
// before.
func (s *Service) installStep(ctx context.Context, projectID uuid.UUID, dir string, v *ProjectVersion, force bool, log io.Writer) error {
	// The directory's size changes with the install, however it ends.
	defer s.remeasure(ctx, projectID, dir)
	v, err := s.jobVersion(ctx, projectID, v.ID, "choose the version to install again from the project's versions")
	if err != nil {
		return err
	}
	if err := s.checkInstallable(ctx, projectID, dir, force); err != nil {
		return err
	}
	p, err := projectIn(s.db.WithContext(ctx), projectID)
	if err != nil {
		return err
	}
	// Installing a version that is not the latest when the install starts
	// passes the latest over on purpose; installing the latest clears it
	// (see PassedOverVersionID). It is recorded with the success.
	latest, err := latestVersion(s.db.WithContext(ctx), projectID, "id")
	if err != nil {
		return err
	}
	var passedOver *string
	if latest != nil && latest.ID != v.ID {
		passedOver = &latest.ID
	}
	before, beforeErr := readWorkingCopy(dir)
	if err := s.db.WithContext(ctx).Model(&Project{}).Where("id = ?", projectID).
		Updates(map[string]any{
			"installed_version_id":    nil,
			"installing_version_id":   v.ID,
			"working_copy_version_id": v.ID,
		}).Error; err != nil {
		return fmt.Errorf("recording the start of the install: %w", err)
	}
	jobs.ReportStage(ctx, StageInstall)
	if err := writeVersionFiles(dir, v.Manifest, v.Lock); err != nil {
		after, afterErr := readWorkingCopy(dir)
		// The directory holds what it held before when it has no pixi.toml
		// either time, or the same files, which are not v's, both times.
		stillMissing := errors.Is(beforeErr, ErrWorkingCopyMissing) && errors.Is(afterErr, ErrWorkingCopyMissing)
		stillOther := beforeErr == nil && afterErr == nil && after == before &&
			before.EnvironmentSpecification != v.EnvironmentSpecification
		if !stillMissing && !stillOther {
			return err
		}
		if rerr := s.db.WithContext(context.WithoutCancel(ctx)).Model(&Project{}).Where("id = ?", projectID).
			Update("working_copy_version_id", p.WorkingCopyVersionID).Error; rerr != nil {
			return errors.Join(err, fmt.Errorf("restoring the version on disk: %w", rerr))
		}
		return err
	}
	stopWatch := watchInstall(ctx, dir, v.Lock, s.platform)
	err = s.pixi.Install(ctx, dir, log)
	stopWatch()
	if err != nil {
		return pixiFailed(err, ErrInstallFailed, "pixi install")
	}
	// The environment is installed: record it even if the job is
	// cancelled now, or a complete install would look failed. One UPDATE
	// sets all four columns, so they cannot disagree.
	if err := s.db.WithContext(context.WithoutCancel(ctx)).Model(&Project{}).Where("id = ?", projectID).
		Updates(map[string]any{
			"installed_version_id":      v.ID,
			"last_installed_version_id": v.ID,
			"installing_version_id":     nil,
			"passed_over_version_id":    passedOver,
		}).Error; err != nil {
		return fmt.Errorf("marking version %s installed: %w", ShortID(v.ID), err)
	}
	return nil
}

// jobVersion reads version id of the project for a job that was submitted
// naming it, when the job starts. A job reads the versions it works on then,
// not when it is submitted: while it waited, an earlier job of the project,
// such as a rebase or a reset to the server, may have deleted the version,
// or rebased it, which records it again under a new ID. Once the job runs,
// the version stays until the job ends (see exclusiveVersionTx). When the
// version is gone it returns an error that wraps ErrNotFound, says why, and
// ends with next, what the user can do instead.
func (s *Service) jobVersion(ctx context.Context, projectID uuid.UUID, id, next string) (*ProjectVersion, error) {
	v, err := versionByID(s.db.WithContext(ctx), projectID, id)
	if errors.Is(err, ErrNotFound) {
		return nil, fmt.Errorf("%w: version %s was deleted or rebased while this job waited to start; %s", ErrNotFound, ShortID(id), next)
	}
	return v, err
}

// setWorkingCopyVersion records inside tx that the project directory holds
// version versionID's files.
func setWorkingCopyVersion(tx *gorm.DB, projectID uuid.UUID, versionID string) error {
	if err := tx.Model(&Project{}).Where("id = ?", projectID).
		Update("working_copy_version_id", versionID).Error; err != nil {
		return fmt.Errorf("recording the version on disk: %w", err)
	}
	return nil
}

// writeVersionFiles writes pixi.toml and, when lock is not empty, pixi.lock
// into dir, each with an atomic rename. An empty lock removes pixi.lock.
func writeVersionFiles(dir, manifest, lock string) error {
	if err := writeFileAtomic(filepath.Join(dir, artifact.ManifestFile), manifest); err != nil {
		return fmt.Errorf("writing %s: %w", artifact.ManifestFile, err)
	}
	lockPath := filepath.Join(dir, artifact.LockFile)
	if lock == "" {
		if err := os.Remove(lockPath); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("removing %s: %w", artifact.LockFile, err)
		}
		return nil
	}
	if err := writeFileAtomic(lockPath, lock); err != nil {
		return fmt.Errorf("writing %s: %w", artifact.LockFile, err)
	}
	return nil
}

// writeFileAtomic writes content to a temporary file next to path and
// renames it over path, so readers see the old file or the new one. When
// path is a symlink the file it points at is replaced and the link is
// kept, and an existing file keeps its permissions; a new one gets 0644.
func writeFileAtomic(path, content string) error {
	target, err := filepath.EvalSymlinks(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		target = path
	case err != nil:
		return err
	}
	mode := fs.FileMode(0o644)
	if info, err := os.Stat(target); err == nil {
		mode = info.Mode().Perm()
	} else if !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(target), "."+filepath.Base(target)+".tmp-")
	if err != nil {
		return err
	}
	tmp := f.Name()
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Chmod(mode); err != nil {
		f.Close()
		os.Remove(tmp)
		return err
	}
	if err := f.Close(); err != nil {
		os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, target); err != nil {
		os.Remove(tmp)
		return err
	}
	return nil
}

// CreateResolvedVersion makes a new version of a project from a pixi.toml
// and pixi.lock that were already solved, for users who edit pixi.toml by
// hand and run pixi themselves. It is CreateVersion without the solve: it
// takes both files, as they are in the project directory, instead of
// solving the lock from the pixi.toml.
//
// The description is required: an empty or blank one is refused with a
// *FieldError for "description", which matches ErrInvalidRequest.
//
// It returns ErrWorkingCopyMissing when pixi.toml is gone, and ErrLockStale
// when pixi.lock is missing or does not satisfy pixi.toml
// (PixiRunner.CheckLock, which changes neither file, reports a
// StaleLockError): run pixi lock or pixi install first. Any other failure
// of the check is ErrLockCheckFailed, and files that changed while they
// were checked ErrWorkingCopyChanged. It refuses with a
// *BusyError while a job for the project is pending or running, since jobs
// write these files, or while its import has not ended, and holds off new
// jobs for the project until the version is recorded.
//
// The version's origin is resolved and, like every new version, it is
// recorded on the project's latest version, also when the files in the
// project directory came from an older version: they are what the user
// chose to record, so no confirmation is asked for. WorkingCopyVersionID
// is then set to the new version, whose files the directory now holds; it
// is not read as a base. InstalledVersionID is not changed: the
// environment on disk may not match until the version is installed.
func (s *Service) CreateResolvedVersion(ctx context.Context, projectID uuid.UUID, description string, tags []string) (*CreateVersionResult, error) {
	// Held until the version is recorded, so no job that writes these files
	// can be submitted between the idle check and the write.
	s.mu.Lock()
	defer s.mu.Unlock()

	p, err := s.loadProject(ctx, projectID)
	if err != nil {
		return nil, err
	}
	if err := s.checkNotImporting(ctx, p.ID); err != nil {
		return nil, err
	}
	tags, err = checkTags(tags)
	if err != nil {
		return nil, err
	}
	if description, err = newVersionDescription(description); err != nil {
		return nil, err
	}
	if err := checkVersionText(s.author, description); err != nil {
		return nil, err
	}
	if err := s.checkIdle(ctx, p.ID); err != nil {
		return nil, err
	}
	wc, err := readWorkingCopy(p.Path)
	if err != nil {
		return nil, err
	}
	if !wc.HasLock {
		return nil, fmt.Errorf("%w: there is no %s in %s; run pixi lock or pixi install first", ErrLockStale, artifact.LockFile, p.Path)
	}
	if _, err := artifact.ParseManifest(wc.Manifest); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if err := tagsFree(s.db.WithContext(ctx), p.ID, "", tags); err != nil {
		return nil, err
	}

	var out bytes.Buffer
	if err := s.pixi.CheckLock(ctx, p.Path, &out); err != nil {
		if isStaleLock(err) {
			return nil, fmt.Errorf("%w: %s does not match %s; run pixi lock or pixi install first: %v%s", ErrLockStale, artifact.LockFile, artifact.ManifestFile, err, pixiOutput(&out))
		}
		return nil, fmt.Errorf("%w: %w%s", ErrLockCheckFailed, err, pixiOutput(&out))
	}
	// The check ran on the files on disk; make sure they are still the
	// ones that were read.
	again, err := readWorkingCopy(p.Path)
	if err != nil {
		return nil, err
	}
	if again != wc {
		return nil, fmt.Errorf("%w; try again", ErrWorkingCopyChanged)
	}

	var v *ProjectVersion
	err = s.versionTx(ctx, func(tx *gorm.DB) error {
		var err error
		v, err = s.recordVersion(tx, recordVersionRequest{
			ProjectID:                p.ID,
			EnvironmentSpecification: wc.EnvironmentSpecification,
			Origin:                   OriginResolved,
			Author:                   s.author,
			Description:              description,
			Tags:                     tags,
		})
		if err != nil {
			return err
		}
		return setWorkingCopyVersion(tx, p.ID, v.ID)
	})
	if err != nil {
		return nil, err
	}
	return &CreateVersionResult{Version: v}, nil
}

// checkIdle returns a *BusyError when the project has a pending or running
// job.
func (s *Service) checkIdle(ctx context.Context, projectID uuid.UUID) error {
	active, err := s.activeJobIDs(ctx, projectID)
	if err != nil {
		return err
	}
	if len(active) > 0 {
		return &BusyError{ProjectID: projectID, JobIDs: active}
	}
	return nil
}

// activeJobIDs returns the IDs of the project's pending and running jobs.
func (s *Service) activeJobIDs(ctx context.Context, projectID uuid.UUID) ([]uuid.UUID, error) {
	list, err := s.jobs.ProjectJobs(ctx, projectID)
	if err != nil {
		return nil, fmt.Errorf("reading jobs of project %s: %w", projectID, err)
	}
	var active []uuid.UUID
	for _, j := range list {
		if j.Active() {
			active = append(active, j.ID)
		}
	}
	return active, nil
}

// pixiOutput formats what pixi printed for an error message.
func pixiOutput(out *bytes.Buffer) string {
	text := strings.TrimSpace(out.String())
	if text == "" {
		return ""
	}
	return "\n" + text
}
