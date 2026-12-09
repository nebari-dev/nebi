package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// StageFetch and StageCheck are the stages an import job reports through
// jobs.ReportStage before StageInstall: fetching the files, and checking
// that the lock matches the manifest.
const (
	StageFetch = "fetch"
	StageCheck = "check"
)

// importJobTypes are the job types ImportProject runs as. Each plays the
// create job's part for its project (see creatingJob). The import of a
// project from a nebi server adds its own type here.
var importJobTypes = []jobs.Type{jobs.TypeRegistryImport}

// creatingJob reports whether jobs of type t create their project's first
// version: the create job and the import jobs.
func creatingJob(t jobs.Type) bool {
	return t == jobs.TypeCreate || slices.Contains(importJobTypes, t)
}

// ImportRequest describes a new project whose first version is a pixi.toml
// and pixi.lock that were solved elsewhere: a bundle in a registry
// (sdk/registry), or a project on a nebi server. The caller fetches the
// files, in the job, through Fetch, so this package does not import the
// packages that know where they come from.
type ImportRequest struct {
	// Name is the project name. It is required; the name in the imported
	// pixi.toml is not used and is not rewritten.
	Name string
	// Path is the project directory. Empty means DefaultProjectPath(Name).
	// The rules are those of CreateProjectRequest.Path; a directory that
	// already has a pixi.lock is refused too, because the import writes
	// one.
	Path string
	// JobType is the type of the import job: jobs.TypeRegistryImport. It
	// must be one of importJobTypes.
	JobType jobs.Type
	// Origin is the origin of the first version, such as OriginRegistry.
	Origin VersionOrigin
	// Install installs the first version once it is recorded, with the
	// install step the create job runs.
	Install bool
	// Fetch runs first in the import job and returns the files of the
	// first version, both of them. It writes its progress to log. An error
	// fails the import and becomes the job's error, wrapped.
	Fetch func(ctx context.Context, log io.Writer) (EnvironmentSpecification, error)
	// Recorded, when set, runs inside the transaction that records the
	// first version, so what it writes is committed with the version or
	// not at all. An error from it fails the import, as if the version
	// could not be recorded. It may write to log.
	Recorded func(tx *gorm.DB, v *ProjectVersion, log io.Writer) error
}

// pendingImport records a project that ImportProject reserved and whose
// first version is not recorded yet. It is written with the project row
// and deleted in the transaction that records the version, so while it
// exists the import has not finished: a failed or cancelled import, or
// RecoverImports after a crash, removes the project and what the import
// put on disk.
type pendingImport struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey"`
	// Path is the project directory.
	Path string `gorm:"not null"`
	// CreatedRoot is the topmost directory ImportProject created on the
	// way to Path: Path itself, or a parent of it that did not exist.
	// Empty when Path already existed.
	CreatedRoot string
	// ManifestDigest and LockDigest are the digests of the pixi.toml and
	// pixi.lock the job writes into an existing directory, set before it
	// writes them. A file is removed only while it still has its digest,
	// so one the user put there meanwhile is kept.
	ManifestDigest string
	LockDigest     string
	CreatedAt      time.Time
}

func (pendingImport) TableName() string { return "client_pending_imports" }

// ImportProject reserves a new project and submits an import job that
// records its first version from files fetched elsewhere, and returns the
// project and that job. It is how sdk/registry imports a bundle, and how
// the import of a project from a nebi server is to record its first
// version.
//
//  1. The name and path are checked first, with the rules of
//     CreateProject: ErrInvalidName, ErrNameTaken, ErrInvalidPath,
//     ErrPathTaken, ErrPathNotEmpty (also for a directory that holds a
//     pixi.lock) and ErrProtectedPath. Nothing is fetched before that.
//  2. The project directory is created when it is missing, and the
//     project row is inserted with a pendingImport record, so the job
//     belongs to a project and no other create or import can take the
//     name or the path.
//  3. The job runs Fetch, writes the files into the directory, checks the
//     lock with PixiRunner.CheckLock (a stale one fails with ErrLockStale;
//     nebi does not solve), and records the first version with
//     req.Origin, no base and no tags, running req.Recorded in the same
//     transaction. The job reports the version's ID as its VersionID.
//     With req.Install it then runs the install step.
//
// A failed or cancelled import leaves nothing behind, unlike a failed
// create: the files it wrote, the directory when it created it, and the
// project row are removed, so the name and path are free again. That
// includes a job cancelled before it started, which the service undoes
// once the job has ended (see watchImport), and an import a crash
// interrupted, which RecoverImports undoes at the next start. An install
// that fails after the version is recorded keeps the project, in
// StateInstallFailed, as a create with install does.
//
// It returns ErrInvalidRequest when JobType is not an import job type or
// Fetch is nil.
func (s *Service) ImportProject(ctx context.Context, req ImportRequest) (*Project, *jobs.Job, error) {
	if !slices.Contains(importJobTypes, req.JobType) {
		return nil, nil, fmt.Errorf("%w: %q is not an import job type", ErrInvalidRequest, req.JobType)
	}
	if req.Fetch == nil {
		return nil, nil, fmt.Errorf("%w: an import needs a Fetch", ErrInvalidRequest)
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Check the name and the path before anything is created.
	if err := s.ValidateProjectName(ctx, req.Name, nil); err != nil {
		return nil, nil, err
	}
	dir, err := s.projectPath(req.Name, req.Path)
	if err != nil {
		return nil, nil, err
	}
	if err := s.checkOwnable(dir); err != nil {
		return nil, nil, err
	}
	if err := s.checkPathFree(ctx, dir); err != nil {
		return nil, nil, err
	}
	if err := checkNoLock(dir); err != nil {
		return nil, nil, err
	}

	// 2. Create the directory, and reserve the project.
	createdRoot, err := makeProjectDir(dir)
	if err != nil {
		return nil, nil, err
	}
	p := &Project{Name: req.Name, Path: dir}
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return uniqueViolation(err, p)
		}
		return tx.Create(&pendingImport{ProjectID: p.ID, Path: dir, CreatedRoot: createdRoot}).Error
	})
	if err != nil {
		_ = removeCreatedDirs(dir, createdRoot)
		return nil, nil, fmt.Errorf("creating project: %w", err)
	}

	// 3. Submit the import job.
	job, err := s.jobs.Submit(ctx, p.ID, req.JobType, s.importJob(p.ID, dir, req))
	if err != nil {
		// Nothing ran: undo the reservation so the name and the directory
		// are free for a retry.
		if undoErr := s.abandonImport(context.WithoutCancel(ctx), p.ID); undoErr != nil {
			return nil, nil, fmt.Errorf("submitting %s job: %w (and undoing the import failed: %v; RecoverImports retries it)", req.JobType, err, undoErr)
		}
		return nil, nil, fmt.Errorf("submitting %s job: %w", req.JobType, err)
	}
	s.watchImport(job.ID, p.ID)
	return p, job, nil
}

// projectPath returns the absolute, symlink-resolved project directory for
// a create or import: path, or DefaultProjectPath(name) when it is empty.
// It returns ErrInvalidPath when path cannot be resolved.
func (s *Service) projectPath(name, path string) (string, error) {
	if path == "" {
		return s.DefaultProjectPath(name)
	}
	dir, err := normalizePath(path)
	if err != nil {
		return "", fmt.Errorf("%w: %w", ErrInvalidPath, err)
	}
	return dir, nil
}

// checkNoLock returns ErrPathNotEmpty when dir holds a pixi.lock, which an
// import would have to write over. checkPathFree has checked that dir is a
// directory or does not exist.
func checkNoLock(dir string) error {
	lockPath := filepath.Join(dir, artifact.LockFile)
	switch _, err := os.Lstat(lockPath); {
	case err == nil:
		return fmt.Errorf("%w: %s already contains a %s", ErrPathNotEmpty, dir, artifact.LockFile)
	case missing(err):
		return nil
	default:
		return fmt.Errorf("%w: checking %s: %w", ErrInvalidPath, lockPath, err)
	}
}

// makeProjectDir creates dir and the parents it lacks, and returns the
// topmost directory it created, or "" when dir already existed. It returns
// ErrInvalidPath when dir cannot be checked or created.
func makeProjectDir(dir string) (string, error) {
	top := ""
	for cur := dir; ; cur = filepath.Dir(cur) {
		_, err := os.Stat(cur)
		if err == nil {
			break
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", fmt.Errorf("%w: checking %s: %w", ErrInvalidPath, cur, err)
		}
		top = cur
		if filepath.Dir(cur) == cur {
			break
		}
	}
	if top == "" {
		return "", nil
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		_ = removeCreatedDirs(dir, top)
		return "", fmt.Errorf("%w: creating %s: %w", ErrInvalidPath, dir, err)
	}
	return top, nil
}

// removeCreatedDirs removes the directories makeProjectDir created for dir
// (createdRoot is what it returned): dir with everything in it, then each
// parent up to createdRoot while it is empty, so a parent that something
// else has written into meanwhile is kept. It does nothing when
// createdRoot is empty, and removes only dir when createdRoot is not dir
// or a parent of it.
func removeCreatedDirs(dir, createdRoot string) error {
	if createdRoot == "" {
		return nil
	}
	if err := removeProjectDir(dir); err != nil {
		return fmt.Errorf("removing %s: %w", dir, err)
	}
	if !isWithin(createdRoot, dir) {
		return nil
	}
	for cur := filepath.Dir(dir); ; cur = filepath.Dir(cur) {
		if err := os.Remove(cur); err != nil {
			return nil // not empty, or already gone
		}
		if cur == createdRoot {
			return nil
		}
	}
}

// importJob is the body of an import job; see ImportProject. Until the
// version is recorded, any failure, a cancel included, undoes the import
// before the job ends, so a read that sees the job ended no longer finds
// the project.
func (s *Service) importJob(projectID uuid.UUID, dir string, req ImportRequest) jobs.Func {
	return func(ctx context.Context, log io.Writer) (err error) {
		recorded := false
		defer func() {
			if err == nil || recorded {
				return
			}
			if undoErr := s.abandonImport(context.WithoutCancel(ctx), projectID); undoErr != nil {
				err = errors.Join(err, fmt.Errorf("undoing the import: %w; RecoverImports retries it", undoErr))
			}
		}()

		jobs.ReportStage(ctx, StageFetch)
		spec, err := req.Fetch(ctx, log)
		if err != nil {
			return err
		}
		if err := checkImported(spec); err != nil {
			return err
		}
		if err := s.writeImported(ctx, projectID, dir, spec); err != nil {
			return err
		}

		jobs.ReportStage(ctx, StageCheck)
		if err := s.pixi.CheckLock(ctx, dir, log); err != nil {
			if isStaleLock(err) {
				return fmt.Errorf("%w: the imported %s does not match its %s; nebi does not solve it again: %v", ErrLockStale, artifact.LockFile, artifact.ManifestFile, err)
			}
			return fmt.Errorf("checking %s: %w", artifact.LockFile, err)
		}
		// The check ran on the files on disk; make sure they are still the
		// ones that were written.
		wc, err := readWorkingCopy(dir)
		if err != nil {
			return err
		}
		if !wc.HasLock || wc.EnvironmentSpecification != spec {
			return fmt.Errorf("%s or %s changed while being checked", artifact.ManifestFile, artifact.LockFile)
		}

		var v *ProjectVersion
		err = s.versionTx(ctx, func(tx *gorm.DB) error {
			var err error
			v, err = s.recordVersion(tx, recordVersionRequest{
				ProjectID:                projectID,
				EnvironmentSpecification: spec,
				Origin:                   req.Origin,
				Author:                   s.author,
			})
			if err != nil {
				return err
			}
			if err := setWorkingCopyVersion(tx, projectID, v.ID); err != nil {
				return err
			}
			if err := tx.Delete(&pendingImport{}, "project_id = ?", projectID).Error; err != nil {
				return fmt.Errorf("clearing the import record: %w", err)
			}
			if req.Recorded != nil {
				return req.Recorded(tx, v, log)
			}
			return nil
		})
		if err != nil {
			return fmt.Errorf("recording the first version: %w", err)
		}
		recorded = true
		jobs.ReportVersion(ctx, v.ID)
		if !req.Install {
			return nil
		}
		return s.installStep(ctx, projectID, dir, v, false, log)
	}
}

// checkImported checks the files Fetch returned: both are required, and
// pixi.toml must parse.
func checkImported(spec EnvironmentSpecification) error {
	if strings.TrimSpace(spec.Manifest) == "" {
		return fmt.Errorf("%w: the imported %s is empty", ErrInvalidManifest, artifact.ManifestFile)
	}
	if strings.TrimSpace(spec.Lock) == "" {
		return fmt.Errorf("%w: the import has no %s", ErrLockStale, artifact.LockFile)
	}
	if _, err := artifact.ParseManifest(spec.Manifest); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	return nil
}

// writeImported records the digests of the two files in the project's
// pendingImport, then writes them into dir. Neither may exist yet, so a
// file put there since ImportProject checked the directory is never
// overwritten: it fails with ErrPathNotEmpty.
func (s *Service) writeImported(ctx context.Context, projectID uuid.UUID, dir string, spec EnvironmentSpecification) error {
	res := s.db.WithContext(ctx).Model(&pendingImport{}).Where("project_id = ?", projectID).
		Updates(map[string]any{"manifest_digest": digest(spec.Manifest), "lock_digest": digest(spec.Lock)})
	if res.Error != nil {
		return fmt.Errorf("recording the imported files: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("the import record of project %s is gone", projectID)
	}
	for _, f := range []struct{ name, content string }{
		{artifact.ManifestFile, spec.Manifest},
		{artifact.LockFile, spec.Lock},
	} {
		path := filepath.Join(dir, f.name)
		if err := writeNewFile(path, f.content); err != nil {
			switch {
			case errors.Is(err, fs.ErrExist):
				return fmt.Errorf("%w: %s appeared in %s during the import", ErrPathNotEmpty, f.name, dir)
			case errors.Is(err, fs.ErrPermission), errors.Is(err, syscall.EROFS):
				return fmt.Errorf("%w: writing %s: %w", ErrInvalidPath, path, err)
			}
			return fmt.Errorf("writing %s: %w", path, err)
		}
	}
	return nil
}

// abandonImport undoes an import whose first version was not recorded: it
// removes what the import put on disk (see removeImported), then deletes
// the project row with its pendingImport record, so the name and path are
// free again. The files go first, so if the process stops in between the
// record is still there for RecoverImports. It does nothing when the
// project has no pendingImport, because the version was recorded or the
// import was already undone. A record whose project is gone is dropped and
// its path left alone: the path is no longer that import's to remove.
func (s *Service) abandonImport(ctx context.Context, projectID uuid.UUID) error {
	db := s.db.WithContext(ctx)
	var list []pendingImport
	if err := db.Where("project_id = ?", projectID).Limit(1).Find(&list).Error; err != nil {
		return fmt.Errorf("reading the import record: %w", err)
	}
	if len(list) == 0 {
		return nil
	}
	r := list[0]
	var projects int64
	if err := db.Model(&Project{}).Where("id = ?", projectID).Count(&projects).Error; err != nil {
		return fmt.Errorf("reading the project of the import record: %w", err)
	}
	if projects == 0 {
		if err := db.Delete(&pendingImport{}, "project_id = ?", projectID).Error; err != nil {
			return fmt.Errorf("deleting the import record: %w", err)
		}
		return nil
	}
	if err := removeImported(r); err != nil {
		return err
	}
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := deleteProjectVersions(tx, projectID); err != nil {
			return err
		}
		for _, hook := range s.deleteHooks {
			if err := hook(tx, projectID); err != nil {
				return err
			}
		}
		if err := tx.Delete(&pendingImport{}, "project_id = ?", projectID).Error; err != nil {
			return fmt.Errorf("deleting the import record: %w", err)
		}
		if err := tx.Delete(&Project{}, "id = ?", projectID).Error; err != nil {
			return fmt.Errorf("deleting project row: %w", err)
		}
		return nil
	})
	if err != nil {
		return err
	}
	s.sizes.forget(projectID)
	// The project is gone, so the runner need no longer keep its jobs for
	// it; the failed import job ages out like any other.
	_ = s.jobs.ProjectDeleted(ctx, projectID)
	return nil
}

// removeImported removes what an import put on disk: the directory and
// the parents it created, or, in a directory that existed before, the
// pixi.toml and pixi.lock it wrote while they still hold what it wrote.
func removeImported(r pendingImport) error {
	if r.CreatedRoot != "" {
		return removeCreatedDirs(r.Path, r.CreatedRoot)
	}
	for _, f := range []struct{ name, digest string }{
		{artifact.ManifestFile, r.ManifestDigest},
		{artifact.LockFile, r.LockDigest},
	} {
		if f.digest == "" {
			continue
		}
		path := filepath.Join(r.Path, f.name)
		data, err := os.ReadFile(path)
		if missing(err) {
			continue
		}
		if err != nil {
			return fmt.Errorf("checking %s: %w", path, err)
		}
		if digest(string(data)) != f.digest {
			continue // not what the import wrote
		}
		if err := os.Remove(path); err != nil && !missing(err) {
			return fmt.Errorf("removing %s: %w", path, err)
		}
	}
	return nil
}

// watchImport undoes the import of job jobID when the job ends without
// having run: cancelled while pending, or stopped by the runner's Close.
// A job that ran undoes a failure itself. It stops waiting when the
// service is closed; RecoverImports then undoes the import at the next
// start.
func (s *Service) watchImport(jobID, projectID uuid.UUID) {
	s.bg.Add(1)
	go func() {
		defer s.bg.Done()
		job, err := s.jobs.Wait(s.bgCtx, jobID)
		if err != nil || job.Started() {
			return
		}
		_ = s.abandonImport(context.WithoutCancel(s.bgCtx), projectID)
	}()
}

// RecoverImports undoes the imports an earlier run left unfinished, as a
// crash during an import job does: it removes their projects and what they
// put on disk, as a failed import does. Call it once when the client
// starts, with RecoverDeletes. Imports whose job is still pending or
// running in this service's JobRunner are left alone; like
// RecoverDeletes, it only knows the jobs of its own runner.
func (s *Service) RecoverImports(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	var pending []pendingImport
	if err := s.db.WithContext(ctx).Order("created_at").Find(&pending).Error; err != nil {
		return fmt.Errorf("reading pending imports: %w", err)
	}
	var errs []error
	for _, r := range pending {
		active, err := s.activeJobIDs(ctx, r.ProjectID)
		if err != nil {
			errs = append(errs, err)
			continue
		}
		if len(active) > 0 {
			continue
		}
		if err := s.abandonImport(ctx, r.ProjectID); err != nil {
			errs = append(errs, fmt.Errorf("undoing the import of project %s: %w", r.ProjectID, err))
		}
	}
	return errors.Join(errs...)
}
