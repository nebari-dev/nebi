package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// jobActions are the job actions of a handle (issue 686). service runs
// them on this process's runner (job_service.go), ownerAPI through the
// owner's client API (job_owner.go).
//
// A job lives in the memory of the process that runs it. Both
// implementations return an error that matches jobs.ErrUnknownJob for a job
// they do not have, and its message says why the job may be gone: on the
// in-process path no nebi app is running, so the job, if there was one,
// ended with the command that ran it.
type jobActions interface {
	// ListJobs returns every job that matches f, in f.Sort, as the pages
	// of GET /jobs list them. f.After and f.Limit are not used.
	ListJobs(ctx context.Context, f jobs.ListFilter) ([]api.Job, error)
	GetJob(ctx context.Context, id uuid.UUID) (api.Job, error)
	// JobLogs returns the job's kept output.
	JobLogs(ctx context.Context, id uuid.UUID) ([]byte, error)
	// CancelJob cancels the job and returns it as it is after the call. A
	// running job may still be running. A file removal job is refused with
	// an error that matches jobs.ErrNotCancellable.
	CancelJob(ctx context.Context, id uuid.UUID) (api.Job, error)
}
