package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"sync"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// Exit codes Wait's Result reports.
const (
	ExitCompleted = 0
	// ExitFailed is the exit code of a job that failed or was cancelled.
	ExitFailed = 1
	// ExitDetached is the exit code when Ctrl-C detached from a job that
	// keeps running in its owner: 128 + SIGINT, as a shell reports it.
	ExitDetached = 130
)

// JobSource is where a job runs: in this process's runner (Runner), or in
// an owner reached through its client API (Owner). Wait does no routing;
// the caller picks the source.
type JobSource interface {
	follow(ctx context.Context, id uuid.UUID, fn func(jobs.LogChunk) error) (jobs.Job, error)
	// interrupt handles Ctrl-C. It reports whether Wait detaches; a source
	// that does not detach has cancelled the job, and Wait follows it to
	// its end.
	interrupt(ctx context.Context, id uuid.UUID, stderr io.Writer) (detach bool)
}

// Runner is the source for a job in this process's runner. Ctrl-C cancels
// the job, because it cannot outlive the process.
func Runner(m *jobs.Memory) JobSource { return runnerSource{m} }

type runnerSource struct{ m *jobs.Memory }

func (s runnerSource) follow(ctx context.Context, id uuid.UUID, fn func(jobs.LogChunk) error) (jobs.Job, error) {
	return s.m.FollowLogsFrom(ctx, id, -1, fn)
}

func (s runnerSource) interrupt(ctx context.Context, id uuid.UUID, stderr io.Writer) bool {
	err := s.m.Cancel(ctx, id)
	switch {
	case errors.Is(err, jobs.ErrNotCancellable):
		fmt.Fprintln(stderr, "\nThe job removes files and cannot be stopped part way; waiting for it to finish.")
	case err != nil:
		// Wait reports the follow's own error for the job.
	default:
		// Cancel does nothing to a job that has already finished: say so
		// only for a job it cancelled or is stopping.
		if j, err := s.m.Get(id); err == nil && (j.Active() || j.Status == jobs.StatusCancelled) {
			fmt.Fprintln(stderr, "\nCancelling the job.")
		}
	}
	return false
}

// Owner is the source for a job in another process, the owner, reached
// through its client API. Ctrl-C detaches: the job keeps running there.
func Owner(c *Client) JobSource { return ownerSource{c} }

type ownerSource struct{ c *Client }

func (s ownerSource) follow(ctx context.Context, id uuid.UUID, fn func(jobs.LogChunk) error) (jobs.Job, error) {
	j, err := s.c.FollowJobLogs(ctx, id, -1, fn)
	if err != nil {
		return jobs.Job{}, err
	}
	return jobFromAPI(j)
}

func (ownerSource) interrupt(context.Context, uuid.UUID, io.Writer) bool { return true }

// jobFromAPI is the runner's form of a job from the API, so Result is the
// same for both sources. The project name is the API's addition; Result
// leaves it out.
func jobFromAPI(j api.Job) (jobs.Job, error) {
	id, err := uuid.Parse(j.ID)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("job id %q from the owner: %w", j.ID, err)
	}
	projectID, err := uuid.Parse(j.ProjectID)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("project id %q from the owner: %w", j.ProjectID, err)
	}
	out := jobs.Job{
		ID: id, ProjectID: projectID, Type: jobs.Type(j.Type), Status: jobs.Status(j.Status), Stage: j.Stage, Error: j.Error,
		CreatedAt: j.CreatedAt, StartedAt: j.StartedAt, FinishedAt: j.FinishedAt,
	}
	if j.VersionID != "" {
		// A version ID is a hash, not a UUID, so it is passed on as the
		// owner sent it.
		v := j.VersionID
		out.VersionID = &v
	}
	out.ErrorCode = j.ErrorCode
	raw, err := apiconv.RawJobResult(j.Result)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("result of job %s from the owner: %w", j.ID, err)
	}
	out.Result = raw
	if len(j.ErrorDetails) > 0 {
		// The runner encodes the details from a map, so they encode back
		// the same, with their keys in order.
		raw, err := json.Marshal(j.ErrorDetails)
		if err != nil {
			return jobs.Job{}, fmt.Errorf("error details of job %s from the owner: %w", j.ID, err)
		}
		out.ErrorDetails = raw
	}
	return out, nil
}

// Result is how Wait ended.
type Result struct {
	// Job is the job's final snapshot. Zero when Detached.
	Job jobs.Job
	// Detached is set when Ctrl-C left the job running in its owner.
	Detached bool
}

// ExitCode is the CLI's exit code for the result: ExitCompleted for a
// completed job, ExitFailed for a failed or cancelled one, and
// ExitDetached when Ctrl-C detached.
func (r Result) ExitCode() int {
	switch {
	case r.Detached:
		return ExitDetached
	case r.Job.Status == jobs.StatusCompleted:
		return ExitCompleted
	default:
		return ExitFailed
	}
}

// Wait follows job id in src to its end. It writes the job's log to stderr
// as the job writes it, the same in both sources, and returns the final
// job. ctx is the command's context: when it ends, as on Ctrl-C, Wait
// detaches from a job in an owner and prints the commands to follow or
// cancel it, or cancels a job in this process and follows it to its end.
// A caller that builds ctx with signal.NotifyContext should call its stop
// function once ctx ends, so that a second Ctrl-C ends the process while
// Wait follows a cancelled job to its end.
//
// The log is written escaped for a terminal, as safeLogWriter writes it,
// and is the same for both sources: a byte that is not UTF-8 is written
// as U+FFFD, as it arrives from an owner.
func Wait(ctx context.Context, src JobSource, id uuid.UUID, stderr io.Writer) (Result, error) {
	// The log and the Ctrl-C messages are written from two goroutines.
	w := &lockedWriter{w: stderr}
	return wait(ctx, src, id, w, w)
}

// waitWithLog is Wait with the job's log written to logOut, and only the
// Ctrl-C messages to stderr. 'nebi job logs --follow' writes the log to
// stdout, since the log is what it prints.
func waitWithLog(ctx context.Context, src JobSource, id uuid.UUID, logOut, stderr io.Writer) (Result, error) {
	return wait(ctx, src, id, &lockedWriter{w: logOut}, &lockedWriter{w: stderr})
}

// wait is Wait with the writers each locked, as the log and the Ctrl-C
// messages are written from two goroutines.
func wait(ctx context.Context, src JobSource, id uuid.UUID, logOut, stderr *lockedWriter) (Result, error) {
	followCtx, stopFollow := context.WithCancel(context.WithoutCancel(ctx))
	defer stopFollow()
	type outcome struct {
		job jobs.Job
		err error
	}
	done := make(chan outcome, 1)
	go func() {
		// The log is escaped for the terminal (see safeLogWriter).
		safe := &safeLogWriter{w: logOut}
		j, err := src.follow(followCtx, id, jobs.LogWriter(safe))
		safe.flush()
		done <- outcome{j, err}
	}()

	select {
	case o := <-done:
		return Result{Job: o.job}, o.err
	case <-ctx.Done():
	}
	// A job that finished as ctx ended has a result: report it rather than
	// detach from it or cancel it.
	select {
	case o := <-done:
		return Result{Job: o.job}, o.err
	default:
	}
	if src.interrupt(context.WithoutCancel(ctx), id, stderr) {
		stopFollow()
		o := <-done
		if o.err == nil {
			// The job finished before the follow stopped.
			return Result{Job: o.job}, nil
		}
		if !errors.Is(o.err, context.Canceled) {
			// The follow failed on its own, such as when the owner died:
			// the job may not be running anywhere.
			return Result{}, o.err
		}
		fmt.Fprintf(stderr, "\nDetached. The job keeps running in the nebi app.\n"+
			"  Follow it: nebi job logs --follow %s\n"+
			"  Cancel it: nebi job cancel %s\n", id, id)
		return Result{Detached: true}, nil
	}
	o := <-done
	return Result{Job: o.job}, o.err
}

// lockedWriter serializes writes to w.
type lockedWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (l *lockedWriter) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.w.Write(p)
}
