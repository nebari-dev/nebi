package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// Stages the create and create_version jobs report through
// jobs.ReportStage. A failed job whose stage is StageInstall solved its lock
// file and recorded its version before the install failed.
const (
	StageLock    = "lock"
	StageInstall = "install"
)

// CreateProjectRequest describes a new project.
type CreateProjectRequest struct {
	Name string
	// Path is the project directory. Empty means DefaultProjectPath(Name).
	// It may be an existing directory; nebi owns it once the project is
	// created, so DeleteProject can remove it with everything in it. A
	// filesystem root, or a directory that is or contains the home
	// directory, the projects directory or the nebi data directory, is
	// refused with ErrProtectedPath.
	Path string

	// Exactly one of Spec (structured input) or Manifest (raw pixi.toml) is set.
	Spec     *artifact.Spec
	Manifest string

	// Description is the first version's description. It is required: an
	// empty or blank one is refused with a *FieldError for "description".
	// It is not written to pixi.toml; a [workspace].description in
	// Manifest is kept as it is.
	Description string
	// Tags are applied to the first version when it is recorded. They are
	// checked before anything is created: an invalid or reserved tag
	// returns ErrInvalidTag.
	Tags []string
	// Install creates and installs in one step: after the lock is solved
	// and the first version is recorded, the create job runs `pixi install`
	// and sets InstalledVersionID. Solving first means a failed install
	// still leaves the first version behind, and the state tells the two
	// failures apart.
	Install bool
}

// CreateProject validates req, writes the project directory and pixi.toml,
// inserts the project row and submits a create job, and returns the project
// and that job.
//
// The job solves the lock file, records the first version (origin
// "created", no base, req.Description and req.Tags) and reports its ID as
// the job's
// VersionID. With req.Install it then installs the environment and sets
// InstalledVersionID.
// When the job fails the project is kept, with pixi.toml as written, so the
// user can fix it or delete the project: with no versions its state is
// StateLockFailed, linked to the job.
func (s *Service) CreateProject(ctx context.Context, req CreateProjectRequest) (*Project, *jobs.Job, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	// 1. Validate the request before touching anything.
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
	manifest, err := buildManifest(req)
	if err != nil {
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

	// 2. Create the directory and pixi.toml.
	created, err := ensureDir(dir)
	if err != nil {
		return nil, nil, err
	}
	manifestPath := filepath.Join(dir, artifact.ManifestFile)
	cleanup := func() {
		if created {
			_ = os.RemoveAll(dir)
		} else {
			_ = os.Remove(manifestPath)
		}
	}
	if err := writeNewFile(manifestPath, manifest); err != nil {
		if created {
			_ = os.RemoveAll(dir)
		}
		if errors.Is(err, fs.ErrExist) {
			return nil, nil, fmt.Errorf("%w: %s", ErrPathNotEmpty, dir)
		}
		// A directory that exists but cannot be written to is a path the
		// caller can change; any other failure to write is not.
		if errors.Is(err, fs.ErrPermission) || errors.Is(err, syscall.EROFS) {
			return nil, nil, fmt.Errorf("%w: writing %s: %w", ErrInvalidPath, manifestPath, err)
		}
		return nil, nil, fmt.Errorf("writing %s: %w", manifestPath, err)
	}

	// 3. Insert the project row.
	p := &Project{
		Name: req.Name,
		Path: dir,
	}
	if err := s.db.WithContext(ctx).Create(p).Error; err != nil {
		cleanup()
		return nil, nil, fmt.Errorf("creating project: %w", uniqueViolation(err, p))
	}

	// 4. Submit the create job.
	job, err := s.jobs.Submit(ctx, p.ID, jobs.TypeCreate, s.createJob(p.ID, dir, description, tags, req.Install), jobs.WithInstall(req.Install))
	if err != nil {
		// Nothing ran: undo the row and the files so the name and the
		// directory are free for a retry.
		if delErr := s.db.WithContext(context.WithoutCancel(ctx)).Delete(&Project{}, "id = ?", p.ID).Error; delErr != nil {
			return nil, nil, fmt.Errorf("submitting create job: %w (and removing the project row failed: %v)", err, delErr)
		}
		cleanup()
		return nil, nil, fmt.Errorf("submitting create job: %w", err)
	}
	return p, job, nil
}

// buildManifest checks that exactly one of Spec and Manifest is set and
// that there is at least one platform, and returns the pixi.toml to write
// with [workspace].name set.
func buildManifest(req CreateProjectRequest) (string, error) {
	hasSpec := req.Spec != nil
	hasManifest := strings.TrimSpace(req.Manifest) != ""
	if hasSpec == hasManifest {
		return "", fmt.Errorf("%w: set exactly one of Spec or Manifest", ErrInvalidManifest)
	}

	if hasSpec {
		if !hasPlatform(req.Spec.Platforms) {
			return "", ErrNoPlatform
		}
		out, err := artifact.RenderManifest(req.Name, "", *req.Spec)
		if err != nil {
			return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
		}
		return out, nil
	}

	parsed, err := artifact.ParseManifest(req.Manifest)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	if !hasPlatform(parsed.Platforms) {
		return "", ErrNoPlatform
	}
	if err := parsed.Validate(); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	out, err := artifact.SetWorkspaceFields(req.Manifest, req.Name, "")
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidManifest, err)
	}
	return out, nil
}

func hasPlatform(platforms []string) bool {
	for _, p := range platforms {
		if strings.TrimSpace(p) != "" {
			return true
		}
	}
	return false
}

// checkPathFree returns ErrPathTaken when a project already tracks dir, a
// directory inside dir or a directory that contains dir (checkNotTracked),
// ErrPathNotEmpty when dir already has a pixi.toml, and ErrInvalidPath when
// dir is not a directory or cannot be checked.
func (s *Service) checkPathFree(ctx context.Context, dir string) error {
	if err := s.checkNotTracked(ctx, dir); err != nil {
		return err
	}
	info, err := os.Stat(dir)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return fmt.Errorf("%w: checking %s: %w", ErrInvalidPath, dir, err)
	case !info.IsDir():
		return fmt.Errorf("%w: %s exists and is not a directory", ErrInvalidPath, dir)
	}
	if _, err := os.Stat(filepath.Join(dir, artifact.ManifestFile)); err == nil {
		return fmt.Errorf("%w: %s", ErrPathNotEmpty, dir)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("%w: checking %s: %w", ErrInvalidPath, dir, err)
	}
	return nil
}

// checkNotTracked returns ErrPathTaken when a project already tracks dir, a
// directory inside dir or a directory that contains dir.
//
// Nested projects are refused because deleting the outer one with its
// files would remove the inner one's files too. Directories are compared
// on disk, so a path that differs from a tracked one only in case is the
// same directory on a case-insensitive filesystem.
//
// A tracked project whose directory cannot be checked on disk (for
// example because a directory on its path cannot be read) is compared by
// path only, instead of failing every create. Create removes nothing, and
// DeleteProject checks again before removing files and refuses when it
// cannot check, which is what protects the files.
func (s *Service) checkNotTracked(ctx context.Context, dir string) error {
	tracked, err := s.trackedPaths(ctx)
	if err != nil {
		return err
	}
	for _, o := range tracked {
		// sameDir and inside compare the paths before going to disk, so
		// an error here means only the on-disk comparison failed.
		if same, err := sameDir(o.Path, dir); err == nil && same {
			return fmt.Errorf("%w: %s is project %q at %s", ErrPathTaken, dir, o.Name, o.Path)
		}
		if in, err := inside(o.Path, dir); err == nil && in {
			return fmt.Errorf("%w: %s is inside project %q at %s", ErrPathTaken, dir, o.Name, o.Path)
		}
		if in, err := inside(dir, o.Path); err == nil && in {
			return fmt.Errorf("%w: %s contains project %q at %s", ErrPathTaken, dir, o.Name, o.Path)
		}
	}
	return nil
}

// ensureDir creates dir when it does not exist and reports whether it did.
// It returns ErrInvalidPath when dir cannot be checked or created.
func ensureDir(dir string) (bool, error) {
	if _, err := os.Stat(dir); err == nil {
		return false, nil
	} else if !errors.Is(err, fs.ErrNotExist) {
		return false, fmt.Errorf("%w: checking %s: %w", ErrInvalidPath, dir, err)
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return false, fmt.Errorf("%w: creating %s: %w", ErrInvalidPath, dir, err)
	}
	return true, nil
}

// writeNewFile writes content to a file that must not exist yet, so two
// creates racing for one directory cannot overwrite each other's pixi.toml.
func writeNewFile(path, content string) error {
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(content); err != nil {
		f.Close()
		_ = os.Remove(path)
		return err
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return err
	}
	return nil
}

// cleanTags trims tags and drops empty and repeated ones, keeping order.
func cleanTags(tags []string) []string {
	var out []string
	seen := make(map[string]bool, len(tags))
	for _, t := range tags {
		t = strings.TrimSpace(t)
		if t == "" || seen[t] {
			continue
		}
		seen[t] = true
		out = append(out, t)
	}
	return out
}

// createJob is the body of the create job. pixi's output goes to the job's
// log. A create cancelled before the first version is recorded leaves the
// project with no versions, in StateLockFailed like a failed lock.
func (s *Service) createJob(projectID uuid.UUID, dir, description string, tags []string, install bool) jobs.Func {
	return func(ctx context.Context, log io.Writer) error {
		jobs.ReportStage(ctx, StageLock)
		if err := s.pixi.Lock(ctx, dir, log); err != nil {
			return pixiFailed(err, ErrLockFailed, "pixi lock")
		}
		manifest, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile))
		if err != nil {
			return fmt.Errorf("reading %s: %w", artifact.ManifestFile, err)
		}
		lock, err := os.ReadFile(filepath.Join(dir, artifact.LockFile))
		if err != nil {
			return fmt.Errorf("reading %s: %w", artifact.LockFile, err)
		}
		var v *ProjectVersion
		err = s.versionTx(ctx, func(tx *gorm.DB) error {
			var err error
			v, err = s.recordVersion(tx, recordVersionRequest{
				ProjectID: projectID,
				EnvironmentSpecification: EnvironmentSpecification{
					Manifest: string(manifest),
					Lock:     string(lock),
				},
				Origin:      OriginCreated,
				Author:      s.author,
				Description: description,
				Tags:        tags,
			})
			if err != nil {
				return err
			}
			return setWorkingCopyVersion(tx, projectID, v.ID)
		})
		if err != nil {
			return fmt.Errorf("recording the first version: %w", err)
		}
		jobs.ReportVersion(ctx, v.ID)
		if !install {
			return nil
		}
		return s.installStep(ctx, projectID, dir, v, false, log)
	}
}
