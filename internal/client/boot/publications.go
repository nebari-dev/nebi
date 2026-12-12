package boot

import (
	"context"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// publishedRefs is the server SDK's Options.Publications over the registry
// SDK: the project's publications that are published on this machine, as
// the references a push reports to the server. Neither SDK imports the
// other, so the root adapts one to the other.
func publishedRefs(regs *registry.Service) func(ctx context.Context, projectID uuid.UUID) ([]sdkserver.PublishedRef, error) {
	return func(ctx context.Context, projectID uuid.UUID) ([]sdkserver.PublishedRef, error) {
		pubs, err := regs.ListPublications(ctx, projectID)
		if err != nil {
			return nil, err
		}
		var out []sdkserver.PublishedRef
		for _, p := range pubs {
			if p.Status != registry.PublicationPublished {
				continue
			}
			out = append(out, sdkserver.PublishedRef{
				VersionID: p.VersionID, Host: p.Host, Repository: p.Repository, Tag: p.Tag, Digest: p.Digest,
			})
		}
		return out, nil
	}
}
