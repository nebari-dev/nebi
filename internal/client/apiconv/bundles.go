package apiconv

// Conversions for inspect, import and browse (issue #722).

import (
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// BundleInfo returns b as the body of GET /registry-bundles/inspect. Its
// platforms are [], never null.
func BundleInfo(b *registry.BundleInfo) api.BundleInfo {
	platforms := b.Platforms
	if platforms == nil {
		platforms = []string{}
	}
	return api.BundleInfo{Name: b.Name, Description: b.Description, Platforms: platforms, Digest: b.Digest}
}

// RepositoryList returns l as the body of GET /registries/{id}/repositories.
// No repositories is [], never null.
func RepositoryList(l *registry.RepositoryList) api.RepositoryList {
	out := api.RepositoryList{Repositories: make([]api.Repository, len(l.Repositories)), Truncated: l.Truncated}
	for i, r := range l.Repositories {
		out.Repositories[i] = api.Repository{Name: r.Name}
	}
	return out
}

// TagList returns l as the body of GET /registries/{id}/tags. No tags is
// [], never null.
func TagList(l *registry.TagList) api.TagList {
	out := api.TagList{Tags: make([]api.Tag, len(l.Tags)), Truncated: l.Truncated}
	for i, t := range l.Tags {
		out.Tags[i] = api.Tag{Name: t.Name, Digest: t.Digest}
	}
	return out
}

// RegistryCandidates returns the registries an ambiguous reference could
// be read with, as the details of an ambiguous_registry error list them.
func RegistryCandidates(cs []registry.RegistryCandidate) []api.RegistryCandidate {
	out := make([]api.RegistryCandidate, len(cs))
	for i, c := range cs {
		out[i] = api.RegistryCandidate{ID: c.ID.String(), Name: c.Name}
	}
	return out
}
