package local

import (
	"context"

	"github.com/google/uuid"
)

// WhenIdle runs fn for a project that exists and has no pending or running
// job. It is for the other parts of the client that submit jobs for a
// project, such as sdk/registry's publish and unpublish, which must share
// this SDK's busy check.
//
// It returns ErrNotFound when the project does not exist and a *BusyError
// while a job for it is pending or running, without calling fn; otherwise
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
	if err := s.checkIdle(ctx, projectID); err != nil {
		return err
	}
	return fn()
}
