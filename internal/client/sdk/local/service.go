// Package local is the client SDK for projects on this machine: the local
// Project data model and its create, list, get, rename and delete
// operations (issue #660), and the immutable versions and movable tags of a
// project with their create, read, tag and delete operations (issue #661),
// and the install and uninstall of a version (issue #682).
// Everything here runs on the user's machine; the server is never
// contacted, and a project exists on a server only after it is pushed.
//
// The SDK owns its tables in the client database (nebi-client.db) and
// shares none with the team server's models in internal/server/core.
//
// Work that belongs to other parts of the client is reached through small
// interfaces, so each part can be built and tested on its own:
//   - JobRunner: background jobs (internal/client/jobs)
//   - PixiRunner: pixi lock, install and lock check (internal/client/sdk/exec)
package local

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os/user"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// JobRunner submits and reports background jobs (internal/client/jobs).
// *jobs.Memory implements it.
type JobRunner interface {
	// Submit adds run as a job of the given type for the project. The job
	// is running when it could start at once, and pending while it waits
	// for a free slot or for the project's running job to finish. The
	// options set what the job carries from its submission on, such as the
	// version an install job installs (jobs.WithVersion).
	Submit(ctx context.Context, projectID uuid.UUID, typ jobs.Type, run jobs.Func, opts ...jobs.SubmitOption) (*jobs.Job, error)
	// ProjectJobs returns the project's jobs the runner still keeps,
	// oldest first: every pending or running job, while the project
	// exists the latest finished one of each type that started and the
	// latest that reported a stage, and older finished ones only until
	// they are dropped.
	//
	// Project reads rely on when this list changes (see readProjects): a
	// job is listed before its body starts, so before it writes anything,
	// and is marked finished, meaning no longer active, only after its
	// body has returned, so after every write it makes. A runner must keep
	// both: a job that writes before it is listed, or is marked finished
	// before its writes are done, can make a read report a state the
	// project was never in. The list may change at other times too, such
	// as when an old finished job is dropped; that only costs a read a
	// retry.
	ProjectJobs(ctx context.Context, projectID uuid.UUID) ([]jobs.Job, error)
	// RetireProject atomically checks that the project has no pending or
	// running job and, when it has none, refuses every later job for it
	// except the allowed types. When jobs are active it returns their IDs
	// and changes nothing.
	RetireProject(ctx context.Context, projectID uuid.UUID, allow ...jobs.Type) ([]uuid.UUID, error)
	// RestoreProject undoes RetireProject.
	RestoreProject(ctx context.Context, projectID uuid.UUID) error
	// RenameProject gives the project's jobs the runner keeps name as
	// their ProjectName.
	RenameProject(ctx context.Context, projectID uuid.UUID, name string) error
	// ProjectDeleted reports that the project's delete has committed, after
	// any job the delete still runs for it was submitted. It ends the
	// retirement, and the runner no longer keeps the project's finished
	// jobs for it.
	ProjectDeleted(ctx context.Context, projectID uuid.UUID) error
	// Cancel cancels a job: a pending job ends as cancelled without
	// running, and a running job has its context cancelled. Cancelling a
	// finished job does nothing. A file removal job cannot be cancelled;
	// for one that is active, Cancel returns a *jobs.NotCancellableError.
	Cancel(ctx context.Context, jobID uuid.UUID) error
	// Wait blocks until the job has finished or ctx is done, and returns
	// the job's final snapshot. ImportProject uses it to undo an import
	// whose job ended without running, as one cancelled while pending
	// does.
	Wait(ctx context.Context, jobID uuid.UUID) (jobs.Job, error)
}

// PixiRunner runs pixi in a project directory (internal/client/sdk/exec).
//
// Each method sends pixi's stdout and stderr to out, the job's log, and
// starts pixi with ctx through process.CommandContext, so cancelling ctx
// stops pixi and its child processes and the method returns promptly.
type PixiRunner interface {
	// Lock solves the manifest in dir and writes dir/pixi.lock.
	Lock(ctx context.Context, dir string, out io.Writer) error
	// Install materializes the locked environment in dir/.pixi.
	Install(ctx context.Context, dir string, out io.Writer) error
	// CheckLock checks that dir/pixi.lock satisfies dir/pixi.toml, without
	// changing either file. It returns nil for a current lock. A stale lock
	// is reported with an error that implements StaleLockError, which the
	// SDK turns into ErrLockStale; any other error means the check itself
	// could not run.
	CheckLock(ctx context.Context, dir string, out io.Writer) error
}

// StaleLockError is implemented by the error PixiRunner.CheckLock returns
// for a stale lock. The runner (internal/client/sdk/exec) defines its own
// error type with a StaleLock method, so it does not import this package
// and its database code; errors.As finds the error through wrapping.
type StaleLockError interface {
	error
	// StaleLock reports whether the lock is stale.
	StaleLock() bool
}

// isStaleLock reports whether err, from PixiRunner.CheckLock, reports a
// stale lock.
func isStaleLock(err error) bool {
	var stale StaleLockError
	return errors.As(err, &stale) && stale.StaleLock()
}

// PixiFailure is implemented by the error PixiRunner returns when pixi
// ran and failed (internal/client/sdk/exec's CommandError), as against
// one that did not start. The SDK turns it into ErrLockFailed or
// ErrInstallFailed.
type PixiFailure interface {
	error
	// PixiFailed reports whether pixi ran and failed.
	PixiFailed() bool
}

// pixiFailed wraps err, from PixiRunner's step, with sentinel when pixi
// ran and failed, and with label otherwise.
func pixiFailed(err error, sentinel error, label string) error {
	var pf PixiFailure
	if errors.As(err, &pf) && pf.PixiFailed() {
		return fmt.Errorf("%w: %w", sentinel, err)
	}
	return fmt.Errorf("%s: %w", label, err)
}

// DeleteHook deletes rows another part of the client keeps for a project
// (for example local publications or server links), inside the transaction
// that deletes the project row.
type DeleteHook func(tx *gorm.DB, projectID uuid.UUID) error

// Options configures a Service. DB, Jobs, Pixi and DataDir are required.
type Options struct {
	DB   *gorm.DB
	Jobs JobRunner
	Pixi PixiRunner

	// DataDir is the nebi data directory, which holds the client database
	// and the owner lock. It must be an absolute path. A project directory
	// that is or contains it is refused, so deleting a project with its
	// files can never remove the database. The SDK reads no environment
	// variables; entrypoints pass the directory they took the owner lock in.
	DataDir string

	// ProjectsDir is where projects go when no path is given. Empty means
	// ~/nebi-projects. The SDK reads no environment variables; entrypoints
	// that honour NEBI_PROJECTS_DIR or a flag pass the result here.
	ProjectsDir string

	// SizeTTL is how long a computed project size is reused before List
	// recomputes it in the background. Zero means one minute.
	SizeTTL time.Duration

	// Author is recorded as the author of the versions this service
	// creates. Empty means the operating system user name, or "unknown".
	Author string

	// Platform is this machine's pixi platform, such as osx-arm64
	// (sdk/exec.Platform). An install reports its progress over the
	// packages the lock resolves for it; empty reports none.
	Platform string

	// DeleteHooks run inside DeleteProject's transaction, after the
	// project's versions are deleted.
	DeleteHooks []DeleteHook

	// VersionDeleteChecks run inside the transaction of DeleteVersion or
	// DeleteVersions, in order, once per version, before it is deleted.
	// The first error refuses the delete, undoes the whole transaction and
	// is returned as it is. This is how the other parts of the client
	// refuse to delete a version they know something about: a version on a
	// server (ErrVersionOnServer) or a published one (ErrVersionPublished).
	// See VersionDeleteCheck for what a check must not do.
	VersionDeleteChecks []VersionDeleteCheck

	// VersionHooks run inside the transaction that removes a version, so
	// what they write is committed with it or not at all. RebaseVersions
	// runs them with each moved version's old and new ID, and
	// DeleteVersion and DeleteVersions with each deleted version's ID and
	// an empty new ID. See VersionHook for what a hook must not do.
	VersionHooks []VersionHook
}

// Service is the local project SDK. Call Close when done with it.
type Service struct {
	db          *gorm.DB
	jobs        JobRunner
	pixi        PixiRunner
	projectsDir string
	dataDir     string
	platform    string
	sizeTTL     time.Duration
	deleteHooks []DeleteHook
	// versionChecks and versionHooks are Options.VersionDeleteChecks and
	// Options.VersionHooks.
	versionChecks []VersionDeleteCheck
	versionHooks  []VersionHook
	author        string

	// mu serializes the operations that write project rows, so the
	// checks they run and the writes they make cannot interleave.
	mu sync.Mutex
	// versionMu serializes version and tag writes; see versionTx.
	versionMu sync.Mutex

	sizes sizeCache
	// measureDir and now are replaced in tests.
	measureDir func(ctx context.Context, dir string) (int64, error)
	now        func() time.Time

	bgCtx    context.Context
	bgCancel context.CancelFunc
	bg       sync.WaitGroup
}

// New returns a Service. The client tables must exist; see Migrate. Call
// RecoverDeletes and RecoverInPlaceSolves once at startup to finish file
// removals and in-place solves that an earlier run left incomplete.
func New(opts Options) (*Service, error) {
	switch {
	case opts.DB == nil:
		return nil, errors.New("local: Options.DB is required")
	case opts.Jobs == nil:
		return nil, errors.New("local: Options.Jobs is required")
	case opts.Pixi == nil:
		return nil, errors.New("local: Options.Pixi is required")
	case opts.DataDir == "":
		return nil, errors.New("local: Options.DataDir is required")
	case !filepath.IsAbs(opts.DataDir):
		return nil, fmt.Errorf("local: Options.DataDir %q is not an absolute path", opts.DataDir)
	}
	ttl := opts.SizeTTL
	if ttl <= 0 {
		ttl = time.Minute
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Service{
		db:            opts.DB,
		jobs:          opts.Jobs,
		pixi:          opts.Pixi,
		projectsDir:   opts.ProjectsDir,
		dataDir:       opts.DataDir,
		platform:      opts.Platform,
		sizeTTL:       ttl,
		deleteHooks:   opts.DeleteHooks,
		versionChecks: opts.VersionDeleteChecks,
		versionHooks:  opts.VersionHooks,
		author:        versionAuthor(opts.Author),
		sizes:         newSizeCache(),
		measureDir:    measureDir,
		now:           time.Now,
		bgCtx:         ctx,
		bgCancel:      cancel,
	}, nil
}

// Close stops background size computation and waits for it to return. It
// does not close the JobRunner, which the caller owns.
func (s *Service) Close() {
	s.bgCancel()
	s.bg.Wait()
}

// versionAuthor returns author, or the operating system user name when it
// is empty, or "unknown".
func versionAuthor(author string) string {
	if author = strings.TrimSpace(author); author != "" {
		return author
	}
	if u, err := user.Current(); err == nil && strings.TrimSpace(u.Username) != "" {
		return u.Username
	}
	return "unknown"
}

// submit submits a job for p that carries p's name (jobs.WithProjectName),
// so the job keeps naming the project after it is deleted.
func (s *Service) submit(ctx context.Context, p *Project, typ jobs.Type, run jobs.Func, opts ...jobs.SubmitOption) (*jobs.Job, error) {
	return s.jobs.Submit(ctx, p.ID, typ, run, append(opts, jobs.WithProjectName(p.Name))...)
}
