package local

import (
	"context"
	"errors"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// WhenIdle runs fn for a project that exists and has no pending or running
// job. It is for the other parts of the client that change a project's
// records, such as sdk/registry, which must share this SDK's busy check.
// One that submits a job uses SubmitWhenIdle.
//
// It returns ErrNotFound when the project does not exist and a *BusyError
// while a job for it is pending or running or its import has not ended
// (see checkNotImporting), without calling fn; otherwise
// it returns what fn returns. The checks and fn run under the lock that
// every operation here that submits a job holds, so no job can be submitted
// for the project between the check and what fn does. fn must not call the
// methods of this Service that take that lock, which are those that submit
// a job or write a project row; it may read.
func (s *Service) WhenIdle(ctx context.Context, projectID uuid.UUID, fn func() error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, err := s.loadProject(ctx, projectID); err != nil {
		return err
	}
	if err := s.checkNotImporting(ctx, projectID); err != nil {
		return err
	}
	if err := s.checkIdle(ctx, projectID); err != nil {
		return err
	}
	return fn()
}

// IdleJob is a job SubmitWhenIdle submits.
type IdleJob struct {
	Type jobs.Type
	Run  jobs.Func
	// Undo, when set, undoes what prepare wrote, for a job that could not
	// be submitted. Its context is not cancelled with the request's.
	Undo func(ctx context.Context) error
}

// SubmitWhenIdle is WhenIdle for a part of the client that submits a job
// for a project: prepare runs as WhenIdle's fn does, and the job it returns
// is submitted to this SDK's runner before the lock is released. The job
// then goes to the runner every busy check reads, and no other job can be
// submitted between the check and it.
//
// When the job cannot be submitted, its Undo runs, and the error says so.
// An error from prepare is returned as it is, and nothing is submitted.
func (s *Service) SubmitWhenIdle(ctx context.Context, projectID uuid.UUID, prepare func() (*IdleJob, error)) (*jobs.Job, error) {
	var job *jobs.Job
	err := s.WhenIdle(ctx, projectID, func() error {
		j, err := prepare()
		if err != nil {
			return err
		}
		job, err = s.jobs.Submit(ctx, projectID, j.Type, j.Run)
		if err == nil {
			return nil
		}
		err = fmt.Errorf("submitting %s job: %w", j.Type, err)
		if j.Undo != nil {
			if undoErr := j.Undo(context.WithoutCancel(ctx)); undoErr != nil {
				err = errors.Join(err, undoErr)
			}
		}
		return err
	})
	if err != nil {
		return nil, err
	}
	return job, nil
}

// ProjectJobs returns the project's jobs this SDK's runner still keeps,
// oldest first, as JobRunner.ProjectJobs does.
func (s *Service) ProjectJobs(ctx context.Context, projectID uuid.UUID) ([]jobs.Job, error) {
	return s.jobs.ProjectJobs(ctx, projectID)
}
