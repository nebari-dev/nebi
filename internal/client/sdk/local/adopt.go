package local

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// AdoptProjectRequest describes a directory that already is a pixi project
// and becomes a nebi project in place.
type AdoptProjectRequest struct {
	Name string
	// Path is the directory. It is required, and must hold a pixi.toml and
	// a pixi.lock that matches it. Nebi owns it once it is adopted, so
	// DeleteProject can remove it with everything in it, the user's own
	// files included. The directories CreateProject refuses are refused
	// with ErrProtectedPath.
	Path string
	// Description is the first version's description. It is required: an
	// empty or blank one is refused with a *FieldError for "description".
	Description string
	// Tags are applied to the first version. An invalid or reserved tag
	// returns ErrInvalidTag.
	Tags []string
	// Install installs the first version after it is recorded, in the
	// create job.
	Install bool
}

// AdoptProject makes a project of a directory that already is a pixi
// project (https://github.com/nebari-dev/nebi/issues/743 assumption 21): it
// records the directory's pixi.toml and pixi.lock, as they are, as the
// project's first version, in place. Neither file is changed, and nothing
// is solved.
//
// Everything is checked before anything is written, and a refusal leaves
// no project behind:
//
//   - the name, the description and the tags as CreateProject checks them;
//   - ErrProtectedPath for a directory CreateProject refuses;
//   - ErrPathTaken when a project already tracks the directory, a
//     directory inside it or a directory that contains it;
//   - ErrInvalidPath when Path is empty, is not a directory, or has no
//     pixi.toml;
//   - ErrInvalidManifest when pixi.toml does not parse;
//   - ErrLockStale when there is no pixi.lock, or it does not match
//     pixi.toml (PixiRunner.CheckLock, which changes neither file);
//     ErrLockCheckFailed when the check fails otherwise, and
//     ErrWorkingCopyChanged when the files changed while they were checked.
//
// The version's origin is resolved, as CreateResolvedVersion's is: it was
// solved outside nebi. WorkingCopyVersionID is set to it. The project is
// not installed: an environment pixi already made in the directory is not
// taken as nebi's.
//
// It returns the project and its create job, which records nothing: it
// reports the version as the job's VersionID and, with req.Install, installs
// it. A failed install leaves the project and its version, as for
// CreateProject.
func (s *Service) AdoptProject(ctx context.Context, req AdoptProjectRequest) (*Project, *jobs.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Check the request and the directory before writing anything.
	if err := s.ValidateProjectName(ctx, req.Name, nil); err != nil {
		return nil, nil, err
	}
	description, err := newVersionDescription(req.Description)
	if err != nil {
		return nil, nil, err
	}
	if err := checkVersionText(s.author, description); err != nil {
		return nil, nil, err
	}
	tags, err := checkTags(req.Tags)
	if err != nil {
		return nil, nil, err
	}
	if req.Path == "" {
		return nil, nil, fmt.Errorf("%w: adopting needs the directory's path", ErrInvalidPath)
	}
	dir, err := s.projectPath(req.Name, req.Path)
	if err != nil {
		return nil, nil, err
	}
	if err := s.checkOwnable(dir); err != nil {
		return nil, nil, err
	}
	if err := s.checkNotTracked(ctx, dir); err != nil {
		return nil, nil, err
	}
	wc, err := readAdoptable(dir)
	if err != nil {
		return nil, nil, err
	}
	var out bytes.Buffer
	if err := s.pixi.CheckLock(ctx, dir, &out); err != nil {
		if isStaleLock(err) {
			return nil, nil, fmt.Errorf("%w: %s does not match %s in %s; run pixi lock or pixi install there first: %v%s",
				ErrLockStale, artifact.LockFile, artifact.ManifestFile, dir, err, pixiOutput(&out))
		}
		return nil, nil, fmt.Errorf("%w: %w%s", ErrLockCheckFailed, err, pixiOutput(&out))
	}
	// The check ran on the files on disk; make sure they are still the ones
	// that were read.
	if again, err := readAdoptable(dir); err != nil {
		return nil, nil, err
	} else if again != wc {
		return nil, nil, fmt.Errorf("%w; try again", ErrWorkingCopyChanged)
	}

	// 2. Insert the project and its first version together.
	p := &Project{Name: req.Name, Path: dir}
	var v *ProjectVersion
	err = s.versionTx(ctx, func(tx *gorm.DB) error {
		if err := tx.Create(p).Error; err != nil {
			return fmt.Errorf("creating project: %w", uniqueViolation(err, p))
		}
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
		return nil, nil, err
	}
	p.WorkingCopyVersionID = &v.ID

	// 3. Submit the create job.
	job, err := s.jobs.Submit(ctx, p.ID, jobs.TypeCreate, s.adoptJob(p.ID, dir, v, req.Install), jobs.WithInstall(req.Install))
	if err != nil {
		// Nothing ran: undo the rows so the name and the directory are free
		// for a retry. The directory was never written.
		if delErr := s.versionTx(context.WithoutCancel(ctx), func(tx *gorm.DB) error {
			return s.deleteProjectRows(tx, p.ID)
		}); delErr != nil {
			return nil, nil, fmt.Errorf("submitting create job: %w (and removing the project failed: %v)", err, delErr)
		}
		return nil, nil, fmt.Errorf("submitting create job: %w", err)
	}
	return p, job, nil
}

// adoptJob is the body of an adopted project's create job: the version is
// already recorded, so it reports it and, with install, installs it.
func (s *Service) adoptJob(projectID uuid.UUID, dir string, v *ProjectVersion, install bool) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		jobs.ReportVersion(ctx, v.ID)
		if !install {
			return nil
		}
		return s.installStep(ctx, projectID, dir, v, false, log)
	}
}

// readAdoptable reads pixi.toml and pixi.lock of a directory to adopt. It
// returns ErrInvalidPath when dir is not a directory or has no pixi.toml,
// ErrInvalidManifest when pixi.toml does not parse, and ErrLockStale when
// there is no pixi.lock.
func readAdoptable(dir string) (workingCopy, error) {
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return workingCopy{}, fmt.Errorf("%w: %s does not exist", ErrInvalidPath, dir)
	case err != nil:
		return workingCopy{}, fmt.Errorf("%w: checking %s: %w", ErrInvalidPath, dir, err)
	case !info.IsDir():
		return workingCopy{}, fmt.Errorf("%w: %s is not a directory", ErrInvalidPath, dir)
	}
	wc, err := readWorkingCopy(dir)
	if errors.Is(err, ErrWorkingCopyMissing) {
		return workingCopy{}, fmt.Errorf("%w: there is no %s in %s, so it is not a pixi project", ErrInvalidPath, artifact.ManifestFile, dir)
	}
	if err != nil {
		return workingCopy{}, err
	}
	if _, err := artifact.ParseManifest(wc.Manifest); err != nil {
		return workingCopy{}, fmt.Errorf("%w: %s in %s: %v", ErrInvalidManifest, artifact.ManifestFile, dir, err)
	}
	if !wc.HasLock {
		return workingCopy{}, fmt.Errorf("%w: there is no %s in %s; run pixi lock or pixi install there first", ErrLockStale, artifact.LockFile, dir)
	}
	return wc, nil
}
