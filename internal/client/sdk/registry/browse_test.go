package registry

import (
	"context"
	"fmt"
	"slices"
	"testing"

	"github.com/google/uuid"
)

func TestListRepositories(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	reg := e.addRegistry(AddRegistryRequest{Name: "ghcr", URL: "ghcr.io/nebari-dev", Username: "bot", Secret: "tok"})
	e.seedBundle("ghcr.io", "nebari-dev/b-env", "v1", importBundle("b"))
	e.seedBundle("ghcr.io", "nebari-dev/a-env", "v1", importBundle("a"))
	e.seedBundle("ghcr.io", "other/env", "v1", importBundle("other"))

	list, err := e.svc.ListRepositories(ctx, reg.ID)
	if err != nil {
		t.Fatal(err)
	}
	want := []Repository{{Name: "nebari-dev/a-env"}, {Name: "nebari-dev/b-env"}}
	if !slices.Equal(list.Repositories, want) || list.Truncated {
		t.Errorf("ListRepositories = %+v, want %+v", list, want)
	}
	// The listing goes through the Registry, under the namespace, with the
	// stored credentials.
	calls := e.registry("ghcr.io").Calls()
	if last := calls[len(calls)-1]; last.Method != "ListRepositories" || last.Namespace != "nebari-dev" {
		t.Errorf("last call = %+v", last)
	}
	cfgs := e.configs()
	if last := cfgs[len(cfgs)-1]; last.Username != "bot" || last.Secret != "tok" {
		t.Errorf("listed with %v", last)
	}

	// Nothing to list is an empty list, not nil.
	empty := e.addRegistry(AddRegistryRequest{Name: "empty", URL: "quay.io/nobody"})
	list, err = e.svc.ListRepositories(ctx, empty.ID)
	if err != nil || list.Repositories == nil || len(list.Repositories) != 0 {
		t.Errorf("empty listing = %+v, %v", list, err)
	}
}

func TestListTags(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	reg := e.addRegistry(AddRegistryRequest{Name: "ghcr", URL: "ghcr.io/nebari-dev"})
	v1 := e.seedBundle("ghcr.io", "nebari-dev/env", "v1", importBundle("one"))
	v2 := e.seedBundle("ghcr.io", "nebari-dev/env", "v2", importBundle("two"))
	if _, err := e.registry("ghcr.io").Put(ctx, "nebari-dev/env", "latest", importBundle("two"), nil); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.ListTags(ctx, reg.ID, "nebari-dev/env")
	if err != nil {
		t.Fatal(err)
	}
	stat := func(tag string) string {
		obj, err := e.registry("ghcr.io").Stat(ctx, Ref{Repository: "nebari-dev/env", Tag: tag})
		if err != nil {
			t.Fatal(err)
		}
		return obj.ID
	}
	want := []Tag{{Name: "latest", Digest: stat("latest")}, {Name: "v1", Digest: v1.ID}, {Name: "v2", Digest: v2.ID}}
	if !slices.Equal(list.Tags, want) || list.Truncated {
		t.Errorf("ListTags = %+v, want %+v", list, want)
	}

	_, err = e.svc.ListTags(ctx, reg.ID, "nebari-dev/missing")
	wantErr(t, "ListTags of a missing repository", err, ErrReferenceNotFound)
}

func TestBrowseErrors(t *testing.T) {
	ctx := context.Background()
	e := newTestEnv(t)
	_, err := e.svc.ListRepositories(ctx, uuid.New())
	wantErr(t, "ListRepositories of an unknown registry", err, ErrNotFound)
	_, err = e.svc.ListTags(ctx, uuid.New(), "env")
	wantErr(t, "ListTags of an unknown registry", err, ErrNotFound)

	reg := e.addRegistry(AddRegistryRequest{Name: "ghcr", URL: "ghcr.io"})
	mem := e.registry("ghcr.io")

	// A registry that turns out not to list its repositories.
	mem.Fail("ListRepositories", fmt.Errorf("%w: the catalog is off", ErrBrowseUnsupported))
	_, err = e.svc.ListRepositories(ctx, reg.ID)
	wantErr(t, "ListRepositories", err, ErrBrowseUnsupported)
	mem.Fail("ListRepositories", nil)

	// One known not to is not asked.
	mem.SetCapabilities(Capabilities{Delete: Supported, Browse: Unsupported})
	before := len(mem.Calls())
	_, err = e.svc.ListRepositories(ctx, reg.ID)
	wantErr(t, "ListRepositories of a registry that does not browse", err, ErrBrowseUnsupported)
	if len(mem.Calls()) != before {
		t.Error("a registry known not to list was asked")
	}
	mem.SetCapabilities(Capabilities{Delete: Supported, Browse: Supported})

	for _, want := range []error{ErrAuthFailed, ErrDenied, ErrUnreachable} {
		mem.Fail("ListRepositories", want)
		mem.Fail("ListTags", want)
		_, err := e.svc.ListRepositories(ctx, reg.ID)
		wantErr(t, "ListRepositories", err, want)
		_, err = e.svc.ListTags(ctx, reg.ID, "env")
		wantErr(t, "ListTags", err, want)
	}
}

// A listing of more than 1,000 entries returns the first 1,000 with
// Truncated set; one of 1,000 or fewer returns them all with it unset.
func TestBrowseTruncation(t *testing.T) {
	ctx := context.Background()
	for _, n := range []int{999, 1000, 1001, 2500} {
		t.Run(fmt.Sprint(n), func(t *testing.T) {
			e := newTestEnv(t)
			reg := e.addRegistry(AddRegistryRequest{Name: "ghcr", URL: "ghcr.io/ns"})
			mem := e.registry("ghcr.io")
			for i := range n {
				b := Bundle{Manifest: []byte("m"), Lock: []byte("l")}
				if _, err := mem.Put(ctx, fmt.Sprintf("ns/env-%04d", i), "v1", b, nil); err != nil {
					t.Fatal(err)
				}
				if _, err := mem.Put(ctx, "ns/many", fmt.Sprintf("t%04d", i), b, nil); err != nil {
					t.Fatal(err)
				}
			}
			wantTruncated := n > maxListing
			wantLen := min(n, maxListing)

			repos, err := e.svc.ListRepositories(ctx, reg.ID)
			if err != nil {
				t.Fatal(err)
			}
			// ns/many sorts after every ns/env-*, so there is one more.
			wantRepos := min(n+1, maxListing)
			if len(repos.Repositories) != wantRepos || repos.Truncated != (n+1 > maxListing) {
				t.Errorf("ListRepositories: %d entries, truncated %v", len(repos.Repositories), repos.Truncated)
			}
			if repos.Repositories[0].Name != "ns/env-0000" {
				t.Errorf("first repository = %s", repos.Repositories[0].Name)
			}

			tags, err := e.svc.ListTags(ctx, reg.ID, "ns/many")
			if err != nil {
				t.Fatal(err)
			}
			if len(tags.Tags) != wantLen || tags.Truncated != wantTruncated {
				t.Errorf("ListTags: %d entries, truncated %v; want %d, %v", len(tags.Tags), tags.Truncated, wantLen, wantTruncated)
			}
			for i, tag := range tags.Tags {
				if tag.Name != fmt.Sprintf("t%04d", i) || tag.Digest == "" {
					t.Fatalf("tag %d = %+v", i, tag)
				}
			}
		})
	}
}

// pagingRegistry pages its listings as a registry may: in pages of at most
// size entries, and with a next cursor after a page that happens to end
// the listing.
type pagingRegistry struct {
	*MemoryRegistry
	size int
	// calls counts listing requests.
	calls int
}

func (p *pagingRegistry) ListTags(ctx context.Context, repository string, pg Page) ([]TagInfo, string, error) {
	p.calls++
	pg.Limit = min(pg.Limit, p.size)
	tags, next, err := p.MemoryRegistry.ListTags(ctx, repository, pg)
	if err == nil && next == "" && len(tags) == pg.Limit {
		next = tags[len(tags)-1].Name
	}
	return tags, next, err
}

// A next cursor after the last entry does not make a listing of exactly
// 1,000 entries truncated, and listings are read over several pages.
func TestBrowsePaging(t *testing.T) {
	ctx := context.Background()
	for _, c := range []struct {
		n             int
		wantTruncated bool
	}{{1000, false}, {1001, true}, {1500, true}} {
		e := newTestEnv(t)
		reg := e.addRegistry(AddRegistryRequest{Name: "ghcr", URL: "ghcr.io"})
		paging := &pagingRegistry{MemoryRegistry: e.registry("ghcr.io"), size: 100}
		e.svc.newRegistry = func(RegistryConfig) (Registry, error) { return paging, nil }
		for i := range c.n {
			if _, err := paging.Put(ctx, "env", fmt.Sprintf("t%04d", i), Bundle{Manifest: []byte("m"), Lock: []byte("l")}, nil); err != nil {
				t.Fatal(err)
			}
		}
		tags, err := e.svc.ListTags(ctx, reg.ID, "env")
		if err != nil {
			t.Fatal(err)
		}
		if len(tags.Tags) != maxListing || tags.Truncated != c.wantTruncated {
			t.Errorf("%d tags: got %d, truncated %v", c.n, len(tags.Tags), tags.Truncated)
		}
		if paging.calls < 10 {
			t.Errorf("%d tags read in %d requests", c.n, paging.calls)
		}
	}
}
