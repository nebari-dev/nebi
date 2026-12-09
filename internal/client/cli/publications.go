package cli

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// publications are the publish and unpublish actions of a handle (#721).
// service runs them with the registry SDK (publications_service.go),
// ownerAPI through the owner's client API (publications_owner.go).
type publications interface {
	// PublishDefaults returns the full ID of the version ref names, and
	// the default target of every registry for it, as GET
	// /projects/{id}/versions/{ref}/publish-defaults does. ref is latest, a
	// tag, a full version ID or a unique prefix of one.
	PublishDefaults(ctx context.Context, projectID uuid.UUID, ref string) (api.PublishDefaults, error)
	// Publish starts the job that publishes req.VersionID to req.Targets.
	Publish(ctx context.Context, req registry.PublishRequest) (api.Job, error)
	// ListPublications returns the publications of every version of the
	// project, oldest first.
	ListPublications(ctx context.Context, projectID uuid.UUID) ([]api.Publication, error)
	// Unpublish starts the job that deletes the publication's content from
	// its registry.
	Unpublish(ctx context.Context, id uuid.UUID) (api.Job, error)
	// ForgetPublication deletes the publication on this machine only.
	ForgetPublication(ctx context.Context, id uuid.UUID) error
}
