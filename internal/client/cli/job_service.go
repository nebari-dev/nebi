package cli

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The job actions of service: each one reads this process's runner. This
// process took the owner lock, so no nebi app is running, and the runner
// holds only the jobs this command started, if any.

func (s *service) ListJobs(ctx context.Context, f jobs.ListFilter) ([]api.Job, error) {
	f.After, f.Limit = 0, 0
	return s.withNames(ctx, s.runner.List(f)...), nil
}

func (s *service) GetJob(ctx context.Context, id uuid.UUID) (api.Job, error) {
	j, err := s.runner.Get(id)
	if err != nil {
		return api.Job{}, inProcessJobError(id, err)
	}

	return s.withNames(ctx, j)[0], nil
}

func (s *service) JobLogs(_ context.Context, id uuid.UUID) ([]byte, error) {
	data, err := s.runner.Logs(id)
	return data, inProcessJobError(id, err)
}

func (s *service) CancelJob(ctx context.Context, id uuid.UUID) (api.Job, error) {
	if err := s.runner.Cancel(ctx, id); err != nil {
		return api.Job{}, inProcessJobError(id, err)
	}

	return s.GetJob(ctx, id)
}

// withNames returns the jobs as the client API does, with the names of
// their projects. As in the server, the name is only shown, so when it
// cannot be read the jobs go out without it rather than fail the command,
// which for a cancel has already taken effect.
func (s *service) withNames(ctx context.Context, list ...jobs.Job) []api.Job {
	ids := make([]uuid.UUID, len(list))
	for i, j := range list {
		ids[i] = j.ProjectID
	}

	names, _ := s.sdk.ProjectNames(ctx, ids)

	out := make([]api.Job, len(list))
	for i, j := range list {
		out[i] = apiconv.Job(j, names[j.ProjectID])
	}

	return out
}

// inProcessJobError is err, or for a job this process's runner does not
// have, an error that matches jobs.ErrUnknownJob and says why: no nebi app
// is running, and a job ends with the process that ran it.
func inProcessJobError(id uuid.UUID, err error) error {
	if !errors.Is(err, jobs.ErrUnknownJob) {
		return err
	}

	return fmt.Errorf("%w %s: no nebi app is running, and a job is kept only while the process that ran it is alive (see 'nebi job --help')",
		jobs.ErrUnknownJob, id)
}
