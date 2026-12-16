// Package jobs runs the client's background jobs: long operations such as
// solving a project's lock file or removing its directory, which callers
// start and then follow by job ID instead of waiting on them.
//
// Memory is an in-process runner. Jobs do not survive a restart of the
// process that ran them, and one runner does not see the jobs of another,
// so every client process that shares a data directory must go through the
// same runner for its busy checks to hold. The owner lock (TryAcquireOwner,
// ReadOwner) decides which process runs it; see Owner.
package jobs

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
)

// Type says what a job does.
type Type string

const (
	// TypeCreate solves a new project's lock file (and installs it when
	// requested) and records the first version.
	TypeCreate Type = "create"
	// TypeCreateVersion solves the lock file of a new version of a project
	// (and installs it when requested) and records the version.
	TypeCreateVersion Type = "create_version"
	// TypeInstall materializes a project's environment.
	TypeInstall Type = "install"
	// TypeUninstall removes a project's environment.
	TypeUninstall Type = "uninstall"
	// TypeDeleteFiles removes a deleted project's directory from disk.
	TypeDeleteFiles Type = "delete_files"
	// TypePublish sends one version of a project to one or more registries.
	TypePublish Type = "publish"
	// TypeUnpublish deletes a published version from a registry.
	TypeUnpublish Type = "unpublish"
	// TypeRegistryImport fetches a bundle from a registry and records it as
	// the first version of a new project (and installs it when requested).
	TypeRegistryImport Type = "registry_import"
	// TypeServerImport records the whole line of versions of a project on
	// a nebi server as a new project, writes one of them into the project
	// directory (and installs it when requested).
	TypeServerImport Type = "server_import"
	// TypePush sends a project's unpushed versions, its tag changes and its
	// publication records to the nebi server it is linked to, creating the
	// server project on a first push.
	TypePush Type = "push"
	// TypePull records a nebi server's versions that are not on this
	// machine in a linked project's history, from the copy of the server's
	// line, and brings the server's tag changes down. It installs nothing
	// and writes no file.
	TypePull Type = "pull"
	// TypeRebase records a nebi server's versions that are not on this
	// machine and moves a linked project's unpushed versions onto them,
	// giving each a new ID and creation time. It writes no file.
	TypeRebase Type = "rebase"
	// TypeResetToServer deletes a linked project's unpushed versions and
	// pulls the server's versions ("take theirs"). It writes no file.
	TypeResetToServer Type = "reset_to_server"
)

// Cancellable reports whether jobs of this type can be cancelled. A file
// removal job cannot: stopping it part way would leave a half-removed
// directory.
func (t Type) Cancellable() bool {
	return t != TypeDeleteFiles
}

// Types returns every job type. The client API's spec lists the same
// values for a job's type.
func Types() []Type {
	return []Type{TypeCreate, TypeCreateVersion, TypeInstall, TypeUninstall, TypeDeleteFiles, TypePublish, TypeUnpublish, TypeRegistryImport, TypeServerImport, TypePush, TypePull, TypeRebase, TypeResetToServer}
}

// Valid reports whether t is one of Types.
func (t Type) Valid() bool { return slices.Contains(Types(), t) }

// Status is where a job is in its life cycle. The frontend uses the same
// values.
type Status string

const (
	// StatusPending: the job waits for a free slot, or for the job running
	// for its project to finish.
	StatusPending Status = "pending"
	// StatusRunning: the job's body is running.
	StatusRunning Status = "running"
	// StatusCompleted: the body returned nil.
	StatusCompleted Status = "completed"
	// StatusFailed: the body returned an error or panicked.
	StatusFailed Status = "failed"
	// StatusCancelled: the job was cancelled, or the runner was closed,
	// before it started, or while it ran and its body returned an error.
	StatusCancelled Status = "cancelled"
)

// Statuses returns every job status. The client API's spec lists the same
// values for a job's status.
func Statuses() []Status {
	return []Status{StatusPending, StatusRunning, StatusCompleted, StatusFailed, StatusCancelled}
}

// Valid reports whether s is one of Statuses.
func (s Status) Valid() bool { return slices.Contains(Statuses(), s) }

// Defaults for the zero values of Options.
const (
	DefaultMaxRunning   = 2
	DefaultKeepFinished = 200
	DefaultLogLimit     = 1 << 20 // 1 MiB
)

// Options configures a Memory runner. Zero values take the defaults.
type Options struct {
	// MaxRunning is the most job bodies that run at the same time, across
	// every project and job type. Values below 1 mean DefaultMaxRunning.
	MaxRunning int
	// KeepFinished is how many finished jobs are kept, beyond the latest
	// finished jobs of each type for each project (see Memory): the most
	// recently finished across all projects. Values below 1 mean
	// DefaultKeepFinished.
	KeepFinished int
	// LogLimit is how many bytes of output are kept per job; older output
	// is dropped. Values below 1 mean DefaultLogLimit.
	LogLimit int
	// ErrorCode classifies the error a failed job's body returned: the
	// client API code of the typed error, and the details that go with it
	// as a JSON object, as a request that failed the same way answers them
	// (assumption 55 of https://github.com/nebari-dev/nebi/issues/734). It
	// returns "" and nil for an error that has no code. The composition
	// roots pass the client API's mapping (apiconv.JobError); nil sets no
	// code.
	ErrorCode func(err error) (code string, details json.RawMessage)
}

// Job is a snapshot of a background job.
type Job struct {
	ID        uuid.UUID `json:"id"`
	ProjectID uuid.UUID `json:"project_id"`
	// ProjectName is the project's name as the submitter gave it
	// (WithProjectName), or as a rename since gave it (RenameProject). It
	// stays when the project is deleted. Empty when the submitter gave
	// none.
	ProjectName string `json:"project_name,omitempty"`
	Type        Type   `json:"type"`
	Status      Status `json:"status"`
	// Stage is the last step the job reported with ReportStage, e.g. "lock"
	// or "install". Empty until the job reports one.
	Stage string `json:"stage,omitempty"`
	// Error is why a failed job failed. Empty for other statuses.
	Error string `json:"error,omitempty"`
	// ErrorCode is the client API code of the typed error a failed job
	// returned, set by Options.ErrorCode. Empty when the job did not fail
	// or the error has no code.
	ErrorCode string `json:"error_code,omitempty"`
	// ErrorDetails is a JSON object: the details the client API returns
	// with ErrorCode. Nil when there are none. It is replaced, never
	// changed in place, so snapshots share it safely.
	ErrorDetails json.RawMessage `json:"error_details,omitempty"`
	// VersionID is the version the job recorded or acts on. Versions do
	// not point at jobs; the job carries it.
	//
	// A job that acts on one version carries it from its submission on
	// (WithVersion), pending included, and keeps it when it fails or is
	// cancelled: an install, the version it installs; an uninstall, the
	// version whose environment it removes (the installed one, or else the
	// one whose install did not finish; none for an environment nebi did
	// not install); a publish or an unpublish, the version it publishes or
	// unpublishes; a push, the version it brings the server up to (the
	// one asked for, or the newest when the push was asked for).
	//
	// A job that records a version (create, create_version,
	// registry_import, server_import) carries it once it is recorded
	// (ReportVersion; a server_import reports the one it writes into the
	// project directory); with install, that is also the version it
	// installs. Nil for other jobs (delete_files, pull, rebase,
	// reset_to_server), and until then.
	VersionID *string `json:"version_id,omitempty"`
	// Install is set, from its submission on (WithInstall), on a create,
	// create_version, registry_import or server_import job that also
	// installs the version it records. False for every other job, an
	// install job included.
	Install bool `json:"install,omitempty"`
	// Progress is how far the stage the job reported last has got, set
	// with ReportProgress; nil when the stage reports none, and cleared by
	// ReportStage. It is replaced, never changed in place.
	Progress *Progress `json:"progress,omitempty"`
	// Result is what the job reports it did beyond VersionID, as JSON, set
	// with ReportResult: push, pull, rebase and reset_to_server jobs
	// report what they changed. Nil until the job reports one. It is replaced, never changed in
	// place, so snapshots share it safely.
	Result    json.RawMessage `json:"result,omitempty"`
	CreatedAt time.Time       `json:"created_at"`
	// StartedAt is nil until the body starts, and stays nil for a job
	// cancelled while pending.
	StartedAt  *time.Time `json:"started_at,omitempty"`
	FinishedAt *time.Time `json:"finished_at,omitempty"`
}

// Active reports whether the job is pending or running.
func (j Job) Active() bool {
	return j.Status == StatusPending || j.Status == StatusRunning
}

// Started reports whether the job's body has started. A pending job, and a
// job cancelled while pending, has not.
func (j Job) Started() bool {
	return j.StartedAt != nil
}

// Func is the body of a job. Output written to log is kept with the job
// and can be followed with FollowLogs; pixi's stdout and stderr go there.
// log is safe for concurrent use.
//
// The context is cancelled when the job is cancelled or the runner is
// closed, except for job types that cannot be cancelled (see
// Type.Cancellable), whose context is never cancelled. The body must then
// return promptly, so every process it starts must be started with ctx
// (for pixi, through process.CommandContext, which also stops pixi's
// child processes).
type Func func(ctx context.Context, log io.Writer) error

// ErrClosed is returned by Submit after Close.
var ErrClosed = errors.New("job runner is closed")

// ErrProjectRetired is returned by Submit for a project retired with
// RetireProject, for job types it did not allow.
var ErrProjectRetired = errors.New("project no longer accepts jobs")

// ErrUnknownJob is returned for a job ID the runner does not know: one it
// never ran, or a finished job it has since dropped.
var ErrUnknownJob = errors.New("unknown job")

// ErrNotCancellable is matched by the *NotCancellableError Cancel returns
// for an active job whose type cannot be cancelled.
var ErrNotCancellable = errors.New("job cannot be cancelled")

// NotCancellableError is returned by Cancel for a pending or running job
// of a type that cannot be cancelled (see Type.Cancellable). It matches
// ErrNotCancellable with errors.Is.
type NotCancellableError struct {
	JobID uuid.UUID
	Type  Type
}

func (e *NotCancellableError) Error() string {
	return fmt.Sprintf("%v: %s job %s", ErrNotCancellable, e.Type, e.JobID)
}

// Unwrap makes errors.Is(err, ErrNotCancellable) true.
func (e *NotCancellableError) Unwrap() error { return ErrNotCancellable }

type ctxKey struct{}

type jobCtx struct {
	id             uuid.UUID
	report         func(stage string)
	reportVersion  func(id string)
	reportResult   func(result json.RawMessage)
	reportProgress func(p Progress)
}

// Progress is how far a stage of a running job has got: an install, how
// many of the environment's conda and PyPI packages are in place, and the
// one put in place last.
type Progress struct {
	// Done of Total items of the stage are done.
	Done  int `json:"done"`
	Total int `json:"total"`
	// Package is the item done last, nil before the first.
	Package *ProgressPackage `json:"package,omitempty"`
}

// ProgressPackage is a package an install put in place.
type ProgressPackage struct {
	Name    string `json:"name"`
	Version string `json:"version"`
	// Kind is conda or pypi.
	Kind string `json:"kind"`
	// Channel is the URL of the conda channel the lock resolved it from;
	// empty for a PyPI package.
	Channel string `json:"channel"`
	// Size is its download size as the lock records it, nil when it
	// records none.
	Size *int64 `json:"size,omitempty"`
}

// IDFromContext returns the ID of the job whose body is running with ctx.
func IDFromContext(ctx context.Context) (uuid.UUID, bool) {
	jc, ok := ctx.Value(ctxKey{}).(*jobCtx)
	if !ok {
		return uuid.Nil, false
	}
	return jc.id, true
}

// ReportStage records the step the running job has reached, and clears
// the progress of the step before. It does nothing when ctx does not
// belong to a job.
func ReportStage(ctx context.Context, stage string) {
	if jc, ok := ctx.Value(ctxKey{}).(*jobCtx); ok {
		jc.report(stage)
	}
}

// ReportProgress records how far the running job's stage has got,
// replacing the progress reported before. It does nothing when ctx does
// not belong to a job.
func ReportProgress(ctx context.Context, p Progress) {
	if jc, ok := ctx.Value(ctxKey{}).(*jobCtx); ok {
		jc.reportProgress(p)
	}
}

// ReportVersion records the version the running job created, replacing
// any VersionID the job had. It does nothing when ctx does not belong to a
// job.
func ReportVersion(ctx context.Context, versionID string) {
	if jc, ok := ctx.Value(ctxKey{}).(*jobCtx); ok {
		jc.reportVersion(versionID)
	}
}

// ReportResult records what the running job did, as the JSON of result
// (see Job.Result); a later call replaces it. It does nothing when ctx does
// not belong to a job, and returns the error of a result that does not
// encode.
func ReportResult(ctx context.Context, result any) error {
	jc, ok := ctx.Value(ctxKey{}).(*jobCtx)
	if !ok {
		return nil
	}
	raw, err := json.Marshal(result)
	if err != nil {
		return fmt.Errorf("encoding the job's result: %w", err)
	}
	jc.reportResult(raw)
	return nil
}

// Memory runs submitted jobs in goroutines and keeps their state in memory.
//
// At most Options.MaxRunning jobs run at once, and at most one per project.
// The others wait as pending and start in submission order, skipping a job
// whose project is busy so it does not hold back jobs for other projects.
//
// Finished jobs are dropped when they are no longer needed: the latest
// finished job of each type is kept for each project until ProjectDeleted
// reports the project deleted, and the others are kept up to
// Options.KeepFinished, most recently finished first. Active jobs are never dropped. Jobs are dropped as other
// jobs finish.
//
// The latest job of each type is kept, not only the latest job of the
// project, because project state reads more than one: a failed install
// must still decide the state after a later job of another type finishes.
// "Latest" follows submission order, the order ProjectJobs returns, and
// counts only jobs that started: a job cancelled while pending never ran,
// so it says nothing about the project and is never kept in place of the
// job that did run. The latest finished job of each type that reported a
// stage is kept too, when it is another job: a job that stopped before
// its first stage, such as one that refused at a check, may say nothing
// about the project either, so the earlier job that got further stays.
type Memory struct {
	maxRunning   int
	keepFinished int
	logLimit     int
	errorCode    func(error) (string, json.RawMessage)

	mu     sync.Mutex
	jobs   map[uuid.UUID]*entry
	byProj map[uuid.UUID][]*entry // each project's jobs in submission order
	// submitted counts the jobs submitted; each entry's seq is its place in
	// that count, so List can order jobs whose CreatedAt is equal.
	submitted uint64
	// pending holds the jobs waiting to start, in submission order.
	pending []*entry
	running int
	// busy holds the projects that have a running job.
	busy map[uuid.UUID]bool
	// finished holds the kept finished jobs, in the order they finished.
	finished []*entry
	// retired maps a retired project to the job types it still accepts.
	retired map[uuid.UUID]map[Type]bool
	// gone holds the projects reported deleted with ProjectDeleted while
	// the runner still keeps jobs of theirs. An entry goes with the
	// project's last kept job.
	gone   map[uuid.UUID]bool
	closed bool

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup
}

type entry struct {
	job  Job
	seq  uint64
	run  Func // nil once the job has started or ended
	done chan struct{}
	log  *jobLog
	// cancel cancels the body's context; set while the job runs.
	cancel context.CancelFunc
	// cancelled is set when Cancel or Close asks a running job to stop.
	cancelled bool
}

// NewMemory returns a ready runner. Call Close when done with it.
func NewMemory(opts Options) *Memory {
	if opts.MaxRunning < 1 {
		opts.MaxRunning = DefaultMaxRunning
	}
	if opts.KeepFinished < 1 {
		opts.KeepFinished = DefaultKeepFinished
	}
	if opts.LogLimit < 1 {
		opts.LogLimit = DefaultLogLimit
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &Memory{
		maxRunning:   opts.MaxRunning,
		keepFinished: opts.KeepFinished,
		logLimit:     opts.LogLimit,
		errorCode:    opts.ErrorCode,
		jobs:         make(map[uuid.UUID]*entry),
		byProj:       make(map[uuid.UUID][]*entry),
		busy:         make(map[uuid.UUID]bool),
		retired:      make(map[uuid.UUID]map[Type]bool),
		gone:         make(map[uuid.UUID]bool),
		ctx:          ctx,
		cancel:       cancel,
	}
}

// SubmitOption sets what a job carries from its submission on.
type SubmitOption func(*Job)

// WithVersion makes the job carry versionID as its VersionID from its
// submission on: the one version the job acts on, such as the version an
// install job installs.
func WithVersion(versionID string) SubmitOption {
	return func(j *Job) { j.VersionID = &versionID }
}

// WithProjectName makes the job carry name as its ProjectName from its
// submission on.
func WithProjectName(name string) SubmitOption {
	return func(j *Job) { j.ProjectName = name }
}

// WithInstall makes the job carry install as its Install from its
// submission on: whether a job that records a version also installs it.
func WithInstall(install bool) SubmitOption {
	return func(j *Job) { j.Install = install }
}

// Submit adds run as a job of the given type for projectID and returns a
// snapshot of it: running when it could start at once, pending otherwise.
// The job outlives ctx; only Cancel and Close stop it.
func (m *Memory) Submit(_ context.Context, projectID uuid.UUID, typ Type, run Func, opts ...SubmitOption) (*Job, error) {
	if run == nil {
		return nil, errors.New("job body is nil")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.closed {
		return nil, ErrClosed
	}
	if allowed, ok := m.retired[projectID]; ok && !allowed[typ] {
		return nil, fmt.Errorf("%w: %s job for project %s", ErrProjectRetired, typ, projectID)
	}
	id := uuid.New()
	m.submitted++
	e := &entry{
		seq: m.submitted,
		job: Job{
			ID:        id,
			ProjectID: projectID,
			Type:      typ,
			Status:    StatusPending,
			CreatedAt: time.Now(),
		},
		run:  run,
		done: make(chan struct{}),
		log:  newJobLog(m.logLimit),
	}
	for _, opt := range opts {
		opt(&e.job)
	}
	m.jobs[id] = e
	m.byProj[projectID] = append(m.byProj[projectID], e)
	m.pending = append(m.pending, e)
	m.schedule()
	job := e.job
	return &job, nil
}

// schedule starts pending jobs, oldest first, while there is a free slot,
// skipping jobs whose project already has one running. Called with mu held.
func (m *Memory) schedule() {
	if m.closed {
		return
	}
	kept := m.pending[:0]
	for _, e := range m.pending {
		if m.running < m.maxRunning && !m.busy[e.job.ProjectID] {
			m.start(e)
			continue
		}
		kept = append(kept, e)
	}
	clear(m.pending[len(kept):])
	m.pending = kept
}

// start marks e running and runs its body in a goroutine. Called with mu
// held.
func (m *Memory) start(e *entry) {
	m.running++
	m.busy[e.job.ProjectID] = true
	started := time.Now()
	e.job.Status = StatusRunning
	e.job.StartedAt = &started

	// A job that cannot be cancelled must not stop part way, so Close does
	// not reach its context either.
	parent := m.ctx
	if !e.job.Type.Cancellable() {
		parent = context.WithoutCancel(m.ctx)
	}
	ctx, cancel := context.WithCancel(parent)
	e.cancel = cancel
	ctx = context.WithValue(ctx, ctxKey{}, &jobCtx{
		id: e.job.ID,
		report: func(stage string) {
			m.mu.Lock()
			e.job.Stage = stage
			e.job.Progress = nil
			m.mu.Unlock()
		},
		reportProgress: func(p Progress) {
			if p.Package != nil {
				pkg := *p.Package
				p.Package = &pkg
			}
			m.mu.Lock()
			e.job.Progress = &p
			m.mu.Unlock()
		},
		reportVersion: func(versionID string) {
			m.mu.Lock()
			e.job.VersionID = &versionID
			m.mu.Unlock()
		},
		reportResult: func(result json.RawMessage) {
			m.mu.Lock()
			e.job.Result = result
			m.mu.Unlock()
		},
	})
	run := e.run
	e.run = nil
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		err := call(ctx, run, e.log)
		// The context is checked as soon as the body returns. A cancel that
		// lands after this check finds the job finishing and changes
		// nothing, so a body that failed on its own stays failed. One that
		// lands between the body returning and this check counts: nothing
		// tells it apart from a cancel that caused the error.
		interrupted := ctx.Err() != nil
		cancel()
		// The error is classified before the lock is taken: the mapping
		// only reads the error.
		var (
			code    string
			details json.RawMessage
		)
		if err != nil && m.errorCode != nil {
			code, details = m.errorCode(err)
		}
		m.mu.Lock()
		defer m.mu.Unlock()
		m.running--
		delete(m.busy, e.job.ProjectID)
		switch {
		case err == nil:
			m.finish(e, StatusCompleted, "")
		case e.cancelled && interrupted:
			m.finish(e, StatusCancelled, "")
		default:
			e.job.ErrorCode, e.job.ErrorDetails = code, details
			m.finish(e, StatusFailed, err.Error())
		}
		m.schedule()
	}()
}

func call(ctx context.Context, run Func, log io.Writer) (err error) {
	defer func() {
		if r := recover(); r != nil {
			err = fmt.Errorf("job panicked: %v", r)
		}
	}()
	return run(ctx, log)
}

// finish records the end of a job, ends its log, wakes its waiters and
// drops the finished jobs no longer kept. Called with mu held.
func (m *Memory) finish(e *entry, status Status, errMsg string) {
	finished := time.Now()
	e.job.Status = status
	e.job.Error = errMsg
	e.job.FinishedAt = &finished
	e.run = nil
	e.cancel = nil
	e.log.finish()
	close(e.done)
	m.finished = append(m.finished, e)
	m.evict()
}

// evict drops finished jobs beyond the kept ones: for each project not
// reported deleted with ProjectDeleted, the latest finished job of each
// type that started and the latest that reported a stage; and the
// KeepFinished most recently finished others. Called with mu held.
func (m *Memory) evict() {
	latest := func(e *entry, match func(Job) bool) bool {
		list := m.byProj[e.job.ProjectID]
		for i := len(list) - 1; i >= 0; i-- {
			if o := list[i]; o.job.Type == e.job.Type && !o.job.Active() && match(o.job) {
				return o == e
			}
		}
		return false
	}
	pinned := func(e *entry) bool {
		if m.gone[e.job.ProjectID] {
			return false
		}
		return latest(e, Job.Started) || latest(e, func(j Job) bool { return j.Stage != "" })
	}
	excess := -m.keepFinished
	for _, e := range m.finished {
		if !pinned(e) {
			excess++
		}
	}
	if excess <= 0 {
		return
	}
	kept := m.finished[:0]
	for _, e := range m.finished {
		if excess > 0 && !pinned(e) {
			m.drop(e)
			excess--
			continue
		}
		kept = append(kept, e)
	}
	clear(m.finished[len(kept):])
	m.finished = kept
}

// drop forgets a finished job. Called with mu held.
func (m *Memory) drop(e *entry) {
	delete(m.jobs, e.job.ID)
	pid := e.job.ProjectID
	list := slices.DeleteFunc(m.byProj[pid], func(o *entry) bool { return o == e })
	if len(list) == 0 {
		delete(m.byProj, pid)
		delete(m.gone, pid)
	} else {
		m.byProj[pid] = list
	}
}

// Cancel cancels a job. A pending job ends as cancelled without running. A
// running job has its context cancelled and ends as cancelled when its body
// returns an error; Cancel does not wait for that. A cancel that comes once
// the runner has seen the body return changes nothing, so a job that failed
// on its own stays failed. Cancelling a finished job does nothing. Cancel
// returns a *NotCancellableError for an active job whose type cannot be
// cancelled, and ErrUnknownJob for an unknown ID.
func (m *Memory) Cancel(_ context.Context, id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.jobs[id]
	if !ok {
		return fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	return m.cancelLocked(e)
}

// cancelLocked is Cancel for a known job. Called with mu held.
func (m *Memory) cancelLocked(e *entry) error {
	if !e.job.Active() {
		return nil
	}
	if !e.job.Type.Cancellable() {
		return &NotCancellableError{JobID: e.job.ID, Type: e.job.Type}
	}
	if e.job.Status == StatusPending {
		m.pending = slices.DeleteFunc(m.pending, func(o *entry) bool { return o == e })
		m.finish(e, StatusCancelled, "")
		return nil
	}
	e.cancelled = true
	e.cancel()
	return nil
}

// RetireProject atomically checks that the project has no pending or
// running job and, when it has none, makes Submit refuse every later job
// for it except those of the allowed types. When jobs are active it
// returns their IDs and retires nothing. Deleting a project retires it, so
// no job can start between the busy check and the delete.
//
// Retiring is a reservation that RestoreProject can undo, so a retired
// project's latest finished jobs are still kept. The retirement ends with
// ProjectDeleted, once the delete has gone through, or with RestoreProject.
func (m *Memory) RetireProject(_ context.Context, projectID uuid.UUID, allow ...Type) ([]uuid.UUID, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	var active []uuid.UUID
	for _, e := range m.byProj[projectID] {
		if e.job.Active() {
			active = append(active, e.job.ID)
		}
	}
	if len(active) > 0 {
		return active, nil
	}
	allowed := make(map[Type]bool, len(allow))
	for _, t := range allow {
		allowed[t] = true
	}
	m.retired[projectID] = allowed
	return nil, nil
}

// RestoreProject undoes RetireProject, for a delete that did not happen.
func (m *Memory) RestoreProject(_ context.Context, projectID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.retired, projectID)
	return nil
}

// RenameProject gives every job of the project the runner keeps, ended or
// not, name as its ProjectName: the jobs list names a project as it is
// called now, and a deleted project as it was last called.
func (m *Memory) RenameProject(_ context.Context, projectID uuid.UUID, name string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, e := range m.byProj[projectID] {
		e.job.ProjectName = name
	}
	return nil
}

// ProjectDeleted reports that the project is deleted for good. Call it once
// the delete has committed, after submitting any job the delete still runs
// for the project. It ends the project's retirement, and its finished jobs
// are no longer kept for it: they age out like any other old job. Active
// jobs, such as a running file removal, are not affected.
func (m *Memory) ProjectDeleted(_ context.Context, projectID uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.retired, projectID)
	if len(m.byProj[projectID]) > 0 {
		m.gone[projectID] = true
		m.evict()
	}
	return nil
}

// Get returns a snapshot of the job.
func (m *Memory) Get(id uuid.UUID) (Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	e, ok := m.jobs[id]
	if !ok {
		return Job{}, fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	return e.job, nil
}

// ProjectJobs returns snapshots of the project's jobs, oldest first.
func (m *Memory) ProjectJobs(_ context.Context, projectID uuid.UUID) ([]Job, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	list := m.byProj[projectID]
	if len(list) == 0 {
		return nil, nil
	}
	out := make([]Job, len(list))
	for i, e := range list {
		out[i] = e.job
	}
	return out, nil
}

// Sort is the order List returns jobs in. Both orders follow submission
// order, which never changes for a job, so a page that starts after a
// position (ListFilter.After) skips and repeats no job whatever happens
// to other jobs in between.
type Sort string

const (
	// SortNewest lists the most recently submitted job first. The zero
	// value of Sort means it.
	SortNewest Sort = "newest"
	// SortOldest lists the earliest submitted job first.
	SortOldest Sort = "oldest"
)

// Sorts returns every Sort. The client API's spec lists the same values
// for the sort parameter of GET /jobs.
func Sorts() []Sort { return []Sort{SortNewest, SortOldest} }

// Valid reports whether s is one of Sorts.
func (s Sort) Valid() bool { return slices.Contains(Sorts(), s) }

// ListFilter selects the jobs List and ListPage return. Statuses, Types
// and ProjectID left at their zero value match every job; the ones that
// are set must all match.
type ListFilter struct {
	// Statuses matches a job with any of these statuses.
	Statuses []Status
	// Types matches a job of any of these types.
	Types []Type
	// ProjectID matches the jobs of one project.
	ProjectID uuid.UUID
	// Sort is the order. "" means SortNewest.
	Sort Sort
	// After starts the list after the job at this position in Sort: the
	// Next of the page before. 0 starts at the first job.
	After uint64
	// Limit is the most jobs returned. Values below 1 mean no limit.
	Limit int
}

// Page is one page of ListPage.
type Page struct {
	// Jobs are the matching jobs, in the filter's Sort.
	Jobs []Job
	// Next is the position of the last of Jobs, for ListFilter.After, when
	// more jobs matched than Limit; 0 when none is left. A position is
	// the job's place in submission order, which stays valid when that job
	// is dropped.
	Next uint64
}

func (f ListFilter) match(j Job) bool {
	return (len(f.Statuses) == 0 || slices.Contains(f.Statuses, j.Status)) &&
		(len(f.Types) == 0 || slices.Contains(f.Types, j.Type)) &&
		(f.ProjectID == uuid.Nil || f.ProjectID == j.ProjectID)
}

// List returns the jobs of ListPage, without the position of the next
// page.
func (m *Memory) List(f ListFilter) []Job {
	return m.ListPage(f).Jobs
}

// ListPage returns snapshots of the kept jobs that match f, across every
// project, in f.Sort, starting after the position f.After, and at most
// f.Limit of them. Jobs the runner has dropped (see Memory) are not
// listed.
//
// Paging is keyed by submission order: a page holds the matching jobs
// submitted after (SortOldest) or before (SortNewest) the last job of the
// page before, as they are when the page is read. No job is listed on two
// pages, and none is skipped because another job started, finished, was
// cancelled or dropped, or was submitted, between two pages. A job
// dropped before its page is read is not on it; one submitted after the
// first page is on a later page only in SortOldest.
func (m *Memory) ListPage(f ListFilter) Page {
	oldest := f.Sort == SortOldest
	m.mu.Lock()
	defer m.mu.Unlock()
	matched := make([]*entry, 0, len(m.jobs))
	for _, e := range m.jobs {
		if f.After > 0 && (oldest && e.seq <= f.After || !oldest && e.seq >= f.After) {
			continue
		}
		if f.match(e.job) {
			matched = append(matched, e)
		}
	}
	slices.SortFunc(matched, func(a, b *entry) int {
		if oldest {
			return cmp.Compare(a.seq, b.seq)
		}
		return cmp.Compare(b.seq, a.seq)
	})
	var next uint64
	if f.Limit > 0 && len(matched) > f.Limit {
		matched = matched[:f.Limit]
		next = matched[len(matched)-1].seq
	}
	out := make([]Job, len(matched))
	for i, e := range matched {
		out[i] = e.job
	}
	return Page{Jobs: out, Next: next}
}

// Wait blocks until the job has finished or ctx is done, and returns the
// job's final snapshot, even when the job has been dropped since.
func (m *Memory) Wait(ctx context.Context, id uuid.UUID) (Job, error) {
	m.mu.Lock()
	e, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return Job{}, fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	select {
	case <-e.done:
		m.mu.Lock()
		defer m.mu.Unlock()
		return e.job, nil
	case <-ctx.Done():
		return Job{}, ctx.Err()
	}
}

// Logs returns the job's kept output: the last Options.LogLimit bytes it
// wrote.
func (m *Memory) Logs(id uuid.UUID) ([]byte, error) {
	m.mu.Lock()
	e, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return nil, fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	b, _, _, _, _ := e.log.readFrom(-1)
	return b, nil
}

// FollowLogs writes the job's kept output to w, then its new output as the
// job writes it, and returns nil once the job has finished and all of it is
// written. It returns early with ctx's error when ctx is done before the
// job has finished, or with w's error when a write fails. Several readers
// can follow one job.
//
// Each reader reads the job's kept output at its own pace, so a slow reader
// never blocks the job. A reader holds at most Options.LogLimit bytes of
// its own, the copy it is writing to w, so memory stays bounded by LogLimit
// per job plus at most LogLimit per follower. A reader that falls more than LogLimit bytes
// behind skips the output no longer kept, and a marker line in the stream
// says how many bytes it skipped.
func (m *Memory) FollowLogs(ctx context.Context, id uuid.UUID, w io.Writer) error {
	_, err := m.FollowLogsFrom(ctx, id, -1, LogWriter(w))
	return err
}

// LogWriter returns a FollowLogsFrom callback that writes a job's output to
// w, with one marker line where the reader skipped output. The CLI uses it
// for a job in this process and for a job followed through the client API,
// so both print the same.
func LogWriter(w io.Writer) func(LogChunk) error {
	return func(c LogChunk) error {
		if c.Skipped > 0 {
			if _, err := fmt.Fprintf(w, "\n[nebi] %d bytes of output skipped: this reader fell behind the output the job keeps\n", c.Skipped); err != nil {
				return err
			}
		}
		if len(c.Data) > 0 {
			if _, err := w.Write(c.Data); err != nil {
				return err
			}
		}
		return nil
	}
}

// LogChunk is a piece of a job's output, as FollowLogsFrom delivers it.
type LogChunk struct {
	// Data is the output. It may be empty when Skipped is not zero.
	Data []byte
	// Skipped counts the bytes before Data, from the offset the reader
	// asked for, that the job no longer keeps.
	Skipped int64
	// Next is the byte offset after Data: the offset to resume from.
	Next int64
}

// FollowLogsFrom is FollowLogs with byte offsets, for a reader that
// reconnects and must not receive a byte twice. Offsets count every byte
// the job has written, including the bytes no longer kept. It calls fn
// with the output from byte offset off on, then with new output as the job
// writes it; a negative off starts at the oldest kept byte, and an off past
// the end starts at the end. fn is not called for an empty read.
//
// Once the job has finished and fn has had all of its output,
// FollowLogsFrom returns the job's final snapshot, even when the runner has
// dropped the job since. It returns early with ctx's error when ctx is
// done before the job has finished, with fn's error when fn fails, and
// with ErrUnknownJob for an unknown ID. A job that has finished is always
// followed to its end, also when ctx is done: fn gets the rest of the
// output and FollowLogsFrom returns the final snapshot.
func (m *Memory) FollowLogsFrom(ctx context.Context, id uuid.UUID, off int64, fn func(LogChunk) error) (Job, error) {
	m.mu.Lock()
	e, ok := m.jobs[id]
	m.mu.Unlock()
	if !ok {
		return Job{}, fmt.Errorf("%w: %s", ErrUnknownJob, id)
	}
	for {
		data, skipped, next, done, changed := e.log.readFrom(off)
		if len(data) > 0 || skipped > 0 {
			if err := fn(LogChunk{Data: data, Skipped: skipped, Next: next}); err != nil {
				return Job{}, err
			}
		}
		if done {
			// The log ends in finish, under mu, after the final status is
			// set.
			m.mu.Lock()
			defer m.mu.Unlock()
			return e.job, nil
		}
		off = next
		select {
		case <-changed:
		case <-ctx.Done():
			// ctx can end at the same moment as the job, as when the owner
			// cancels its requests once its jobs have ended. The select
			// picks between the two at random, so a job that has ended is
			// read to its end here too.
			if !e.log.ended() {
				return Job{}, ctx.Err()
			}
		}
	}
}

// Close cancels pending and running jobs, waits for running ones to
// return and rejects new submissions. The jobs it stops end as cancelled.
// A running job that cannot be cancelled (a file removal) is left to
// finish: its context is not cancelled, and it ends as completed or failed.
func (m *Memory) Close() {
	m.mu.Lock()
	if !m.closed {
		m.closed = true
		pending := m.pending
		m.pending = nil
		for _, e := range pending {
			m.finish(e, StatusCancelled, "")
		}
		for _, e := range m.jobs {
			if e.job.Status == StatusRunning && e.job.Type.Cancellable() {
				e.cancelled = true
			}
		}
	}
	m.mu.Unlock()
	m.cancel()
	m.wg.Wait()
}

// jobLog is a job's output: the last bytes it wrote, which Logs returns
// and followers read from at their own pace.
type jobLog struct {
	mu  sync.Mutex
	buf tailBuffer
	// total counts every byte written; the kept bytes are the last
	// len(buf.buf) of them.
	total int64
	done  bool
	// changed is closed when output is written or the log ends, to wake
	// the followers. A write replaces it with a new one.
	changed chan struct{}
}

func newJobLog(limit int) *jobLog {
	return &jobLog{buf: tailBuffer{max: limit}, changed: make(chan struct{})}
}

// Write keeps p and wakes the followers. Output written after the job
// finished is discarded.
func (l *jobLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.done || len(p) == 0 {
		return len(p), nil
	}
	l.buf.Write(p)
	l.total += int64(len(p))
	close(l.changed)
	l.changed = make(chan struct{})
	return len(p), nil
}

// readFrom returns a copy of the output from byte offset off on, the
// offset after it, whether the log has ended, and a channel closed on the
// next change. skipped counts the bytes from off on that are no longer
// kept. A negative off reads from the oldest kept byte.
func (l *jobLog) readFrom(off int64) (data []byte, skipped, next int64, done bool, changed <-chan struct{}) {
	l.mu.Lock()
	defer l.mu.Unlock()
	oldest := l.total - int64(len(l.buf.buf))
	if off < oldest {
		if off >= 0 {
			skipped = oldest - off
		}
		off = oldest
	}
	return l.buf.bytesFrom(int(off - oldest)), skipped, l.total, l.done, l.changed
}

// ended reports whether the log has ended.
func (l *jobLog) ended() bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.done
}

// finish ends the log: later writes are discarded and followers return.
func (l *jobLog) finish() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if !l.done {
		l.done = true
		close(l.changed)
	}
}

// tailBuffer keeps the last max bytes written to it. It grows as output
// arrives, up to max, and then wraps around.
type tailBuffer struct {
	max   int
	buf   []byte // len(buf) <= max
	start int    // index of the oldest byte once len(buf) == max; else 0
}

func (b *tailBuffer) Write(p []byte) {
	if len(p) >= b.max {
		b.buf = append(b.buf[:0], p[len(p)-b.max:]...)
		b.start = 0
		return
	}
	if room := b.max - len(b.buf); room > 0 {
		n := min(room, len(p))
		b.buf = append(b.buf, p[:n]...)
		p = p[n:]
	}
	for len(p) > 0 {
		n := copy(b.buf[b.start:], p)
		p = p[n:]
		b.start = (b.start + n) % b.max
	}
}

// bytesFrom returns a copy of the kept bytes from the i-th oldest on.
func (b *tailBuffer) bytesFrom(i int) []byte {
	out := make([]byte, max(len(b.buf)-i, 0))
	if len(out) == 0 {
		return out
	}
	if p := b.start + i; p < len(b.buf) {
		n := copy(out, b.buf[p:])
		copy(out[n:], b.buf[:b.start])
	} else {
		copy(out, b.buf[p-len(b.buf):b.start])
	}
	return out
}
