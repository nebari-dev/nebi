package registry

// List a registry's repositories and tags (issue #719).

import (
	"context"
	"fmt"

	"github.com/google/uuid"
)

// maxListing is the most entries ListRepositories and ListTags return.
// The rest of a longer listing can still be imported by typing its
// reference.
const maxListing = 1000

// Repository is one entry of a repository listing.
type Repository struct {
	Name string `json:"name"`
}

// Tag is one entry of a tag listing: a tag and the digest it names.
type Tag struct {
	Name   string `json:"name"`
	Digest string `json:"digest"`
}

// RepositoryList is what ListRepositories returns.
type RepositoryList struct {
	Repositories []Repository `json:"repositories"`
	// Truncated is true when the registry holds more than were returned.
	Truncated bool `json:"truncated"`
}

// TagList is what ListTags returns. Truncated is as in RepositoryList.
type TagList struct {
	Tags      []Tag `json:"tags"`
	Truncated bool  `json:"truncated"`
}

// ListRepositories lists the repositories under the registry's namespace,
// at most maxListing of them, with Truncated set when the registry holds
// more. Repository names are whole paths, namespace included, ready to put
// in a reference. Not every registry lists its repositories: one that does
// not returns ErrBrowseUnsupported, and one known not to (its Capabilities
// say so) returns it without a request. The listing is not filtered down
// to nebi bundles; InspectBundle reports one that is not.
//
// It returns ErrNotFound for an unknown registry, and the Registry errors
// of ListRepositories.
func (s *Service) ListRepositories(ctx context.Context, registryID uuid.UUID) (*RepositoryList, error) {
	rec, reg, err := s.openRegistry(ctx, registryID)
	if err != nil {
		return nil, err
	}
	if reg.Capabilities().Browse == Unsupported {
		return nil, fmt.Errorf("%w: registry %q", ErrBrowseUnsupported, rec.Name)
	}
	names, truncated, err := readListing(func(p Page) ([]string, string, error) {
		return reg.ListRepositories(ctx, rec.Namespace, p)
	})
	if err != nil {
		return nil, fmt.Errorf("listing the repositories of registry %q: %w", rec.Name, err)
	}
	out := &RepositoryList{Repositories: make([]Repository, len(names)), Truncated: truncated}
	for i, name := range names {
		out.Repositories[i] = Repository{Name: name}
	}
	return out, nil
}

// ListTags lists a repository's tags with their digests, at most
// maxListing of them, with Truncated set when the repository has more.
// repository is a whole path, as ListRepositories returns it.
//
// It returns ErrNotFound for an unknown registry, and the Registry errors
// of ListTags: ErrReferenceNotFound for a repository the registry does not
// have.
func (s *Service) ListTags(ctx context.Context, registryID uuid.UUID, repository string) (*TagList, error) {
	rec, reg, err := s.openRegistry(ctx, registryID)
	if err != nil {
		return nil, err
	}
	tags, truncated, err := readListing(func(p Page) ([]TagInfo, string, error) {
		return reg.ListTags(ctx, repository, p)
	})
	if err != nil {
		return nil, fmt.Errorf("listing the tags of %s in registry %q: %w", repository, rec.Name, err)
	}
	out := &TagList{Tags: make([]Tag, len(tags)), Truncated: truncated}
	for i, t := range tags {
		out.Tags[i] = Tag{Name: t.Name, Digest: t.ID}
	}
	return out, nil
}

// openRegistry returns a saved registry and a Registry built from it and
// its secret.
func (s *Service) openRegistry(ctx context.Context, id uuid.UUID) (*RegistryRecord, Registry, error) {
	rec, err := getRegistry(s.db.WithContext(ctx), id)
	if err != nil {
		return nil, nil, err
	}
	secret, err := s.secret(id)
	if err != nil {
		return nil, nil, err
	}
	reg, err := s.newRegistry(registryConfig(rec, secret))
	if err != nil {
		return nil, nil, err
	}
	return rec, reg, nil
}

// readListing reads the pages of a listing until it ends or holds more
// than maxListing entries, and returns the first maxListing with whether
// there were more. It asks for one entry beyond maxListing rather than
// trusting a next cursor, which some registries send after a page that
// happens to end the listing, so a listing of exactly maxListing entries
// is not reported as cut.
func readListing[T any](list func(Page) ([]T, string, error)) ([]T, bool, error) {
	out := []T{}
	p := Page{Limit: maxListing + 1}
	for {
		page, next, err := list(p)
		if err != nil {
			return nil, false, err
		}
		out = append(out, page...)
		if len(out) > maxListing {
			return out[:maxListing], true, nil
		}
		// An empty page that still has a next cursor would page forever.
		if next == "" || len(page) == 0 {
			return out, false, nil
		}
		p = Page{After: next, Limit: maxListing + 1 - len(out)}
	}
}
