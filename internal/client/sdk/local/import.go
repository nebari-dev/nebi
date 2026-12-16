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
	"sync"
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

// importJobTypes are the job types ImportProject runs as: the import of a
// bundle from a registry, and of a project's line from a nebi server. Each
// plays the create job's part for its project (see creatingJob), so a
// project being imported reads as creating.
var importJobTypes = []jobs.Type{jobs.TypeRegistryImport, jobs.TypeServerImport}

// creatingJob reports whether jobs of type t create their project's first
// version: the create job and the import jobs.
func creatingJob(t jobs.Type) bool {
	return t == jobs.TypeCreate || slices.Contains(importJobTypes, t)
}

// ImportRequest describes a new project whose versions were made
// elsewhere: one version from a bundle in a registry (sdk/registry), or the
// whole line of versions of a project on a nebi server (sdk/server). The
// caller fetches the files, in the job, through Fetch or FetchLine, so
// this package does not import the packages that know where they come
// from. Exactly one of Fetch and FetchLine is set.
type ImportRequest struct {
	// Name is the project name. It is required; the name in the imported
	// pixi.toml is not used and is not rewritten.
	Name string
	// Path is the project directory. Empty means DefaultProjectPath(Name).
	// The rules are those of CreateProjectRequest.Path; a directory that
	// already has a pixi.lock is refused too, because the import writes
	// one.
	Path string
	// JobType is the type of the import job, one of importJobTypes:
	// jobs.TypeRegistryImport or jobs.TypeServerImport.
	JobType jobs.Type
	// Origin is the origin of the version Fetch returns, such as
	// OriginRegistry. With FetchLine every version is recorded with
	// OriginPulled, and Origin must be empty or OriginPulled.
	Origin VersionOrigin
	// Install installs the version written to the project directory once
	// the import has ended, with the install step the create job runs. An
	// install that fails or is cancelled keeps the project, in
	// StateInstallFailed.
	Install bool

	// Fetch runs first in the import job and returns the files of the one
	// version to import, both of them. It writes its progress to log. An
	// error fails the import and becomes the job's error, wrapped.
	Fetch func(ctx context.Context, log io.Writer) (EnvironmentSpecification, error)
	// Recorded, when set, runs inside the transaction that records the
	// version Fetch returned, so what it writes is committed with the
	// version or not at all. An error from it fails the import, as if the
	// version could not be recorded. It may write to log. The
	// transaction's context (tx.Statement.Context) is the import job's, so
	// jobs.IDFromContext gives the job. Only with Fetch.
	Recorded func(tx *gorm.DB, v *ProjectVersion, log io.Writer) error

	// FetchLine imports a whole line of versions. It runs first in the
	// import job, calls record once for each version, oldest first, as the
	// version arrives, and returns the ID of the version whose files go
	// into the project directory: one of the versions it recorded. It
	// writes its progress to log. An error from it fails the import and
	// becomes the job's error, wrapped. So does the first error record
	// returns to it, whatever FetchLine does with it: the import fails with
	// that error even when FetchLine returns nil, and joined with what
	// FetchLine returns when that does not wrap it.
	//
	// record records one version as it was given, with origin pulled, as
	// RecordPulledVersion does, in a transaction of its own, so neither
	// the files of earlier versions nor the database's write lock are held
	// while FetchLine waits for the next version. It refuses, and records
	// nothing, a version whose ID does not hash from its fields
	// (ErrVersionIDMismatch), one that is not based on the version
	// recorded before it, or that has a base when it is the first
	// (ErrBaseNotLatest), one that lacks a file (ErrInvalidManifest,
	// ErrInvalidRequest), any call once ctx is done (ctx's error), any
	// call after it has returned an error (that first error, wrapped), and
	// any call after FetchLine has returned (ErrInvalidRequest). Calls are
	// serialized.
	FetchLine func(ctx context.Context, log io.Writer, record func(PulledVersion) error) (checkout string, err error)
	// Completed, when set, runs inside the transaction that ends an import
	// through FetchLine, with the project's ID and the IDs of the versions
	// recorded, oldest first. What it writes is committed with the end of the import or
	// not at all; an error from it fails the import, which removes the
	// project and every version recorded. It may write to log, and
	// tx.Statement.Context is the import job's. It can put tags on the
	// versions recorded with TagImportedVersions. Only with FetchLine.
	Completed func(tx *gorm.DB, projectID uuid.UUID, versionIDs []string, log io.Writer) error

	// Ended, when set, runs once in the import job after the transaction
	// that ends the import has committed, outside any transaction, and
	// before the install that Install asks for. It is for work that
	// follows a successful import and does not decide it, such as
	// sdk/server refreshing the server project list: an error from it is
	// written to log and does not fail the import. A failed or cancelled
	// import does not run it. It goes with either Fetch or FetchLine.
	Ended func(ctx context.Context, projectID uuid.UUID, log io.Writer) error
}

// check refuses a request that does not say how to fetch its versions, or
// mixes the fields of the two ways.
func (req ImportRequest) check() error {
	if !slices.Contains(importJobTypes, req.JobType) {
		return fmt.Errorf("%w: %q is not an import job type", ErrInvalidRequest, req.JobType)
	}
	switch {
	case req.Fetch == nil && req.FetchLine == nil:
		return fmt.Errorf("%w: an import needs a Fetch or a FetchLine", ErrInvalidRequest)
	case req.Fetch != nil && req.FetchLine != nil:
		return fmt.Errorf("%w: an import has a Fetch or a FetchLine, not both", ErrInvalidRequest)
	case req.Fetch != nil && req.Completed != nil:
		return fmt.Errorf("%w: Completed goes with FetchLine; use Recorded with Fetch", ErrInvalidRequest)
	case req.FetchLine != nil && req.Recorded != nil:
		return fmt.Errorf("%w: Recorded goes with Fetch; use Completed with FetchLine", ErrInvalidRequest)
	case req.FetchLine != nil && req.Origin != "" && req.Origin != OriginPulled:
		return fmt.Errorf("%w: the versions of a line are recorded with origin %s, not %s", ErrInvalidRequest, OriginPulled, req.Origin)
	}
	return nil
}

// pendingImport records a project that ImportProject reserved and whose
// import has not ended. It is written with the project row and deleted in
// the transaction that ends the import, so while it exists the import has
// not happened: a failed or cancelled import, or RecoverImports after a
// crash, removes the project, every version and tag recorded for it so
// far, the rows of the DeleteHooks, and what the import put on disk.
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

// checkNotImporting refuses a write to a project that has a pendingImport
// record: one being imported, or one whose import failed or was
// interrupted and was not undone (it reads as StateLockFailed). Until the
// import has ended, the import job is the project's only writer: it
// records the versions through FetchLine's record and ends the import with
// one transaction, and a failure or RecoverImports removes the project
// with everything recorded for it. A write from elsewhere would break the
// line the import is recording, or be removed with the project.
//
// It returns a *BusyError with ImportUnfinished set, naming the project's
// pending and running jobs, which are the import job while it runs and
// none once it has ended. A call from the body of the project's running
// job, which is then the import job, goes through, as in
// exclusiveVersionTx. DeleteProject does not call it.
//
// A pendingImport record is only ever written with a new project row, so
// a project that passes the check can never fail it later: the check need
// not run in the transaction of the write.
func (s *Service) checkNotImporting(ctx context.Context, projectID uuid.UUID) error {
	unfinished, err := importUnfinished(s.db.WithContext(ctx), projectID)
	if err != nil || !unfinished {
		return err
	}
	inJob, err := s.inRunningJob(ctx, projectID)
	if err != nil {
		return err
	}
	if inJob {
		return nil
	}
	active, err := s.activeJobIDs(ctx, projectID)
	if err != nil {
		return err
	}
	return &BusyError{ProjectID: projectID, JobIDs: active, ImportUnfinished: true}
}

// importUnfinished reports whether the project has a pendingImport record.
func importUnfinished(db *gorm.DB, projectID uuid.UUID) (bool, error) {
	var records int64
	if err := db.Model(&pendingImport{}).Where("project_id = ?", projectID).Count(&records).Error; err != nil {
		return false, fmt.Errorf("reading the import record of project %s: %w", projectID, err)
	}
	return records > 0, nil
}

// ImportProject reserves a new project and submits an import job that
// records its versions from files fetched elsewhere, and returns the
// project and that job. It is how sdk/registry imports a bundle (Fetch,
// one version), and how sdk/server imports a project's whole line from a
// nebi server (FetchLine).
//
//  1. The request is checked (see ImportRequest), then the name and path,
//     with the rules of CreateProject: ErrInvalidName, ErrNameTaken,
//     ErrInvalidPath, ErrPathTaken, ErrPathNotEmpty (also for a directory
//     that holds a pixi.lock) and ErrProtectedPath. Nothing is fetched
//     before that.
//  2. The project directory is created when it is missing, and the
//     project row is inserted with a pendingImport record, so the job
//     belongs to a project and no other create or import can take the
//     name or the path.
//  3. With Fetch, the job runs Fetch and has one version to write. With
//     FetchLine, it runs FetchLine, which records each version of the
//     line, oldest first, as it arrives, with the identity it was given
//     and origin pulled (see recordLine); the version to write is the one
//     FetchLine returns, which need not be the latest. FetchLine fails
//     the import with ErrNoVersions when it recorded nothing, and with
//     ErrInvalidRequest when the version it returns is not one it
//     recorded.
//  4. The job writes that version's files into the directory and checks
//     the lock with PixiRunner.CheckLock (a stale one fails with
//     ErrLockStale; nebi does not solve).
//  5. One transaction ends the import: it records the version Fetch
//     returned (with req.Origin, no base and no tags), sets the working
//     copy version, runs req.Recorded or req.Completed, and deletes the
//     pendingImport record. The job reports the version in the directory
//     as its VersionID, and runs req.Ended. With req.Install it then
//     installs that version with the install step.
//
// Until the import has ended, the project reads as creating while the job
// is active, and every write to it from outside the import job, but
// DeleteProject, is refused with a *BusyError (see checkNotImporting), so
// what the import records is the line it was given and nothing else.
//
// A failed or cancelled import leaves nothing behind, unlike a failed
// create: the versions and tags recorded for it, the files it wrote, the
// directory when it created it, and the project row are removed, so the
// name and path are free again. That includes a job cancelled before it
// started, which the service undoes once the job has ended (see
// watchImport), and an import a crash interrupted, which RecoverImports
// undoes at the next start. An install that fails after the import has
// ended keeps the project, in StateInstallFailed, as a create with install
// does. When the undo itself fails, the project stays, with its
// pendingImport record: it reads as StateLockFailed, refuses every write
// but DeleteProject, and RecoverImports retries the undo at the next
// start.
//
// It returns ErrInvalidRequest when JobType is not an import job type, or
// when the request has neither or both of Fetch and FetchLine, or the
// fields of one with the other (see ImportRequest).
func (s *Service) ImportProject(ctx context.Context, req ImportRequest) (*Project, *jobs.Job, error) {
	if err := req.check(); err != nil {
		return nil, nil, err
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
	job, err := s.jobs.Submit(ctx, p.ID, req.JobType, s.importJob(p.ID, dir, req), jobs.WithInstall(req.Install))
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
// transaction that ends the import commits, any failure, a cancel or a
// panic included, undoes the import before the job ends, so a read that
// sees the job ended no longer finds the project.
func (s *Service) importJob(projectID uuid.UUID, dir string, req ImportRequest) jobs.Func {
	return func(ctx context.Context, log io.Writer) (err error) {
		// Every way out before the import ended is a failure. It is told by
		// ended, not by err, which a panic leaves nil.
		ended := false
		defer func() {
			if ended {
				return
			}
			if undoErr := s.abandonImport(context.WithoutCancel(ctx), projectID); undoErr != nil {
				err = errors.Join(err, fmt.Errorf("undoing the import: %w; RecoverImports retries it", undoErr))
			}
		}()

		jobs.ReportStage(ctx, StageFetch)
		var v *ProjectVersion
		if req.FetchLine != nil {
			v, err = s.importLine(ctx, projectID, dir, req, log)
		} else {
			v, err = s.importOne(ctx, projectID, dir, req, log)
		}
		if err != nil {
			return err
		}
		ended = true
		jobs.ReportVersion(ctx, v.ID)
		if req.Ended != nil {
			if err := req.Ended(ctx, projectID, log); err != nil {
				fmt.Fprintf(log, "after the import: %v\n", err)
			}
		}
		if !req.Install {
			return nil
		}
		return s.installStep(ctx, projectID, dir, v, false, log)
	}
}

// importOne is the import of one version through Fetch: it writes and
// checks the version's files, and records the version in the transaction
// that ends the import. It returns the version.
func (s *Service) importOne(ctx context.Context, projectID uuid.UUID, dir string, req ImportRequest, log io.Writer) (*ProjectVersion, error) {
	spec, err := req.Fetch(ctx, log)
	if err != nil {
		return nil, err
	}
	if err := s.checkOutImported(ctx, projectID, dir, spec, log); err != nil {
		return nil, err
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
		if err := deleteImportRecord(tx, projectID); err != nil {
			return err
		}
		if req.Recorded != nil {
			return req.Recorded(tx, v, log)
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("recording the first version: %w", err)
	}
	return v, nil
}

// importLine is the import of a whole line through FetchLine: it records
// the versions FetchLine gives it (see recordLine), writes and checks the
// files of the version FetchLine returns, and ends the import in one
// transaction that runs req.Completed. It returns the version in the
// project directory.
//
// It holds the files of one version at a time: record keeps only the IDs,
// and the version to write is read back from the database once the line
// is recorded.
func (s *Service) importLine(ctx context.Context, projectID uuid.UUID, dir string, req ImportRequest, log io.Writer) (*ProjectVersion, error) {
	line := &recordLine{s: s, ctx: ctx, projectID: projectID}
	checkout, err := func() (string, error) {
		// Closed however FetchLine ends, a panic included, so a goroutine
		// it left behind cannot record afterwards.
		defer line.close()
		return req.FetchLine(ctx, log, line.record)
	}()
	ids, recordErr := line.recorded()
	// The first error record returned fails the import, also when FetchLine
	// went on without it.
	if recordErr != nil && !errors.Is(err, recordErr) {
		err = errors.Join(recordErr, err)
	}
	if err != nil {
		return nil, err
	}
	if len(ids) == 0 {
		return nil, fmt.Errorf("%w: the imported line has no versions", ErrNoVersions)
	}
	if !slices.Contains(ids, checkout) {
		return nil, fmt.Errorf("%w: the version to write to the project directory, %q, is not one of the %d versions imported", ErrInvalidRequest, checkout, len(ids))
	}
	v, err := versionByID(s.db.WithContext(ctx), projectID, checkout)
	if err != nil {
		return nil, err
	}
	if err := s.checkOutImported(ctx, projectID, dir, v.EnvironmentSpecification, log); err != nil {
		return nil, err
	}
	err = s.versionTx(ctx, func(tx *gorm.DB) error {
		if err := setWorkingCopyVersion(tx, projectID, v.ID); err != nil {
			return err
		}
		if req.Completed != nil {
			if err := req.Completed(tx, projectID, ids, log); err != nil {
				return err
			}
		}
		return deleteImportRecord(tx, projectID)
	})
	if err != nil {
		return nil, fmt.Errorf("ending the import: %w", err)
	}
	return v, nil
}

// recordLine is the record function an import through FetchLine passes
// to it. Each call records one version in a transaction of its own, so
// nothing is held between two calls but the IDs recorded.
type recordLine struct {
	s         *Service
	ctx       context.Context // the import job's
	projectID uuid.UUID

	mu     sync.Mutex
	ids    []string
	err    error // the first error record returned
	closed bool
}

// record records pv on the version recorded before it (see recordPulled).
// The import job is the project's running job, which the runner runs
// alone for the project, and checkNotImporting refuses every other write
// to the project until the import has ended, so no BusyError check is
// needed, unlike in RecordPulledVersion; versionTx still serializes it
// with every other version write.
func (l *recordLine) record(pv PulledVersion) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.closed {
		return fmt.Errorf("%w: version %s was given after FetchLine returned", ErrInvalidRequest, ShortID(pv.ID))
	}
	if l.err != nil {
		return fmt.Errorf("version %s was given after the line failed: %w", ShortID(pv.ID), l.err)
	}
	err := l.recordOne(pv)
	if err != nil {
		l.err = err
	}
	return err
}

// recordOne is record once the line is known to be open and not failed.
// Call it with l.mu held.
func (l *recordLine) recordOne(pv PulledVersion) error {
	if err := l.ctx.Err(); err != nil {
		return err
	}
	var id string
	err := l.s.versionTx(l.ctx, func(tx *gorm.DB) error {
		v, err := recordPulled(tx, l.projectID, pv)
		if err != nil {
			return err
		}
		id = v.ID
		return nil
	})
	if err != nil {
		return fmt.Errorf("recording version %d of the line: %w", len(l.ids)+1, err)
	}
	l.ids = append(l.ids, id)
	return nil
}

// close refuses any later call to record.
func (l *recordLine) close() {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.closed = true
}

// recorded returns the IDs recorded, oldest first, and the first error
// record returned.
func (l *recordLine) recorded() ([]string, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return slices.Clone(l.ids), l.err
}

// TagImportedVersions puts tags, by name, on the versions of a project
// whose import has not ended, in tx: the transaction ImportRequest's
// Completed runs in, so the tags are committed with the end of the import
// or not at all, and a failed import removes them with the project. It is
// how the import of a server project's line gives the project a tag for
// each tag the server has (https://github.com/nebari-dev/nebi/issues/734,
// "Import", step 4.4); the versions of a line are recorded without tags.
//
// It sets none of them, and returns ErrInvalidTag for a name ValidateTagName
// refuses, ErrNotFound for a version that is not one of the project's,
// ErrTagExists for a name the project has already, and ErrInvalidRequest
// when the project's import has ended or it has none: tags of a project
// that exists are set with SetTag and ChangeTag.
func TagImportedVersions(tx *gorm.DB, projectID uuid.UUID, tags map[string]string) error {
	names := make([]string, 0, len(tags))
	for name := range tags {
		if err := ValidateTagName(name); err != nil {
			return err
		}
		names = append(names, name)
	}
	slices.Sort(names)
	unfinished, err := importUnfinished(tx, projectID)
	if err != nil {
		return err
	}
	if !unfinished {
		return fmt.Errorf("%w: project %s is not being imported; set its tags with SetTag", ErrInvalidRequest, projectID)
	}
	if err := tagsFree(tx, projectID, "", names); err != nil {
		return err
	}
	for _, name := range names {
		if _, err := versionByIDCols(tx, projectID, tags[name]); err != nil {
			return err
		}
	}
	for _, name := range names {
		if err := tx.Create(&ProjectTag{ProjectID: projectID, Name: name, VersionID: tags[name]}).Error; err != nil {
			return fmt.Errorf("tagging version %s %q: %w", ShortID(tags[name]), name, err)
		}
	}
	return nil
}

// checkOutImported writes the files of the imported version to write into
// the project directory and checks its lock there: the files must be
// complete and pixi.toml must parse, and a stale lock fails with
// ErrLockStale.
func (s *Service) checkOutImported(ctx context.Context, projectID uuid.UUID, dir string, spec EnvironmentSpecification, log io.Writer) error {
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
		return fmt.Errorf("%w: %w", ErrLockCheckFailed, err)
	}
	// The check ran on the files on disk; make sure they are still the ones
	// that were written.
	wc, err := readWorkingCopy(dir)
	if err != nil {
		return err
	}
	if !wc.HasLock || wc.EnvironmentSpecification != spec {
		return fmt.Errorf("%s or %s changed while being checked", artifact.ManifestFile, artifact.LockFile)
	}
	return nil
}

// deleteImportRecord deletes the project's pendingImport record in tx. A
// record that is gone means the import was undone meanwhile, so the
// import fails rather than ending on a project that is being removed.
func deleteImportRecord(tx *gorm.DB, projectID uuid.UUID) error {
	res := tx.Delete(&pendingImport{}, "project_id = ?", projectID)
	if res.Error != nil {
		return fmt.Errorf("clearing the import record: %w", res.Error)
	}
	if res.RowsAffected == 0 {
		return fmt.Errorf("the import record of project %s is gone", projectID)
	}
	return nil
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

// abandonImport undoes an import that has not ended: the transaction that
// ends it has not committed, so the project still has its pendingImport
// record. It removes what the import put on disk (see removeImported),
// then deletes, in one transaction, the project row with its
// pendingImport record and every row recorded for it so far (see
// deleteProjectRows): the versions a line import recorded, their tags and
// the rows of the DeleteHooks. The name and path are then free again. The
// files go first, so if they cannot be removed, or the process stops in
// between, the record is still there for RecoverImports, and the project
// meanwhile reads as StateLockFailed and refuses writes (see
// checkNotImporting). It does nothing when the project has no
// pendingImport, because the import ended or was already undone. A record
// whose project is gone is dropped and its path left alone: the path is no
// longer that import's to remove.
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
		return s.deleteProjectRows(tx, projectID)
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
