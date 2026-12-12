package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The job actions of ownerAPI: each one is a call to the owner's client
// API, which answers from the owner's runner.

func (o *ownerAPI) ListJobs(ctx context.Context, f jobs.ListFilter) ([]api.Job, error) {
	return o.c.ListJobs(ctx, f)
}

func (o *ownerAPI) GetJob(ctx context.Context, id uuid.UUID) (api.Job, error) {
	j, err := o.c.GetJob(ctx, id)
	return j, ownerJobError(id, err)
}

func (o *ownerAPI) JobLogs(ctx context.Context, id uuid.UUID) ([]byte, error) {
	data, err := o.c.JobLogs(ctx, id)
	return data, ownerJobError(id, err)
}

func (o *ownerAPI) CancelJob(ctx context.Context, id uuid.UUID) (api.Job, error) {
	j, err := o.c.CancelJob(ctx, id)
	return j, ownerJobError(id, err)
}

// ownerJobError is err, or for a job the owner does not have, an error
// that matches jobs.ErrUnknownJob and says how long the owner keeps jobs.
func ownerJobError(id uuid.UUID, err error) error {
	if !errors.Is(err, jobs.ErrUnknownJob) {
		return err
	}

	return fmt.Errorf("%w %s: the nebi app keeps a job only while it runs, and drops older finished jobs (see 'nebi job --help')",
		jobs.ErrUnknownJob, id)
}
