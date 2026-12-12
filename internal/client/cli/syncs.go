package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// syncs are the actions of a handle that sync a project with the connected
// server (https://github.com/nebari-dev/nebi/issues/733), and delete a
// version. service runs them with the server and project SDKs
// (syncs_service.go), ownerAPI through the owner's client API
// (syncs_owner.go). The jobs they start fail with the code and details of
// their error in jobs.Job.ErrorCode and ErrorDetails on both paths.
type syncs interface {
	// GetSync returns where the project is relative to the connected
	// server, as GET /projects/{id}/sync does: no server call.
	GetSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error)
	// RefreshSync reads the server first, as POST
	// /projects/{id}/sync/refresh does.
	RefreshSync(ctx context.Context, projectID uuid.UUID) (api.ProjectSync, error)
	// CheckPush reports what Push would do with req.
	CheckPush(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.PushCheck, error)
	// Push starts the push job.
	Push(ctx context.Context, projectID uuid.UUID, req api.PushRequest) (api.Job, error)
	// Pull starts the pull job.
	Pull(ctx context.Context, projectID uuid.UUID, req api.PullRequest) (api.Job, error)
	// Rebase starts the rebase job, whose result is the moved versions.
	Rebase(ctx context.Context, projectID uuid.UUID) (api.Job, error)
	// ResetToServer starts the reset_to_server job.
	ResetToServer(ctx context.Context, projectID uuid.UUID, req api.ResetToServerRequest) (api.Job, error)
	// DeleteVersion deletes the head version ref names.
	DeleteVersion(ctx context.Context, projectID uuid.UUID, ref string, forgetPublications bool) error
}
