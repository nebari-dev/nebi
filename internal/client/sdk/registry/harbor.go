package registry

// Browse a Harbor registry's repositories through Harbor's own API. Its
// catalog can't be used: Harbor answers 400 to a catalog last that is not
// a repository it holds, so a listing can't start at a namespace, and it
// refuses the catalog to anyone who is not a system administrator.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

const (
	// harborService is the service Harbor's registry names in its bearer
	// challenge, which is how a registry is told to be Harbor's.
	harborService = "harbor-registry"
	// harborPageSize is the largest page Harbor's API serves.
	harborPageSize = 100
	// maxHarborPageBytes is the most of one page of Harbor's repository
	// listing that is read: 100 entries of a few hundred bytes each.
	maxHarborPageBytes = 1 << 20
)

// isHarbor reports whether the registry is Harbor's, from the challenge
// that answers GET /v2/ without credentials. The answer is kept for the
// session. A registry that can't be asked is taken not to be Harbor's, so
// the catalog's request reports what is wrong with it.
func (b *ociRegistry) isHarbor(ctx context.Context) bool {
	if b.harbor != nil {
		return *b.harbor
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.baseURL()+"/v2/", nil)
	if err != nil {
		return false
	}
	// Without the auth client: the challenge is the answer to a request
	// that carries no credentials.
	resp, err := b.client.Client.Do(req)
	if err != nil {
		return false
	}
	_ = resp.Body.Close()
	harbor := false
	for _, challenge := range resp.Header.Values("Www-Authenticate") {
		if strings.Contains(strings.ToLower(challenge), `service="`+harborService+`"`) {
			harbor = true
		}
	}
	b.harbor = &harbor
	return harbor
}

// baseURL is the scheme and host the registry's API is at.
func (b *ociRegistry) baseURL() string {
	scheme := "https"
	if b.plainHTTP {
		scheme = "http"
	}
	return scheme + "://" + b.apiHost()
}

// harborRepositories lists the repositories under namespace, as
// ListRepositories, through Harbor's API. A namespace's first segment is
// a Harbor project and is listed with the project's endpoint; without a
// namespace, every repository the credentials may see is listed. The
// listing is sorted by name, and the cursor is the last name returned: the
// next page asks for the names from it on (q=name=[after~]) and drops it.
// A project that does not exist is an empty listing, as a namespace
// without repositories is in a catalog.
func (b *ociRegistry) harborRepositories(ctx context.Context, namespace string, p Page) ([]string, string, error) {
	if p.After != "" {
		// The cursor goes into Harbor's query, whose syntax a repository
		// name can't break.
		if err := checkRepository(p.After); err != nil {
			return nil, "", err
		}
	}
	path := "/api/v2.0/repositories"
	prefix := ""
	if namespace != "" {
		project, _, _ := strings.Cut(namespace, "/")
		path = "/api/v2.0/projects/" + url.PathEscape(project) + "/repositories"
		prefix = namespace + "/"
	}
	var filters []string
	if strings.Contains(namespace, "/") {
		// Every name in a project starts with the project. Below it, the
		// names are narrowed by Harbor's fuzzy match (it contains the
		// prefix) and then by the prefix itself.
		filters = append(filters, "name=~"+prefix)
	}
	if p.After != "" {
		filters = append(filters, "name=["+p.After+"~]")
	}
	limit := pageLimit(p)
	size := min(limit+2, harborPageSize)
	var names []string
	prevFirst := ""
	for page := 1; ; page++ {
		query := url.Values{"page": {strconv.Itoa(page)}, "page_size": {strconv.Itoa(size)}, "sort": {"name"}}
		if len(filters) > 0 {
			query.Set("q", strings.Join(filters, ","))
		}
		entries, err := b.harborGet(ctx, path+"?"+query.Encode())
		if errors.Is(err, ErrReferenceNotFound) {
			return []string{}, "", nil
		}
		if err != nil {
			return nil, "", err
		}
		// A registry that ignored page would serve the first page
		// forever.
		if len(entries) > 0 && entries[0] == prevFirst {
			return nil, "", errors.New("listing Harbor repositories: the API repeats a page")
		}
		if len(entries) > 0 {
			prevFirst = entries[0]
		}
		for _, name := range entries {
			if name == p.After || !strings.HasPrefix(name, prefix) {
				continue
			}
			// One name past the limit tells whether there is a next page.
			if names = append(names, name); len(names) > limit {
				names, next := cut(names, limit)
				return names, next, nil
			}
		}
		if len(entries) < size {
			return names, "", nil
		}
	}
}

// harborGet reads one page of a Harbor repository listing, with the saved
// credentials in basic auth, as Harbor's API takes them. It returns
// ErrReferenceNotFound for a 404, which Harbor answers for a project that
// does not exist.
func (b *ociRegistry) harborGet(ctx context.Context, pathAndQuery string) ([]string, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, b.baseURL()+pathAndQuery, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/json")
	if b.client.Credential != nil {
		cred, err := b.client.Credential(ctx, b.apiHost())
		if err != nil {
			return nil, err
		}
		if cred.Username != "" || cred.Password != "" {
			req.SetBasicAuth(cred.Username, cred.Password)
		}
	}
	// Not through the auth client, whose credentials are for the
	// registry's bearer tokens. net/http drops the Authorization header on
	// a redirect to another host.
	resp, err := b.client.Client.Do(req)
	if err != nil {
		if ctx.Err() != nil {
			return nil, fmt.Errorf("%w: %w", ctx.Err(), err)
		}
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body := io.LimitReader(resp.Body, maxHarborPageBytes)
	// The URL is not quoted: it is the saved host's, and a redirect can
	// carry a token.
	status := fmt.Errorf("listing Harbor repositories: status %d", resp.StatusCode)
	switch {
	case resp.StatusCode == http.StatusOK:
	case resp.StatusCode == http.StatusNotFound:
		return nil, fmt.Errorf("%w: %w", ErrReferenceNotFound, status)
	case resp.StatusCode == http.StatusUnauthorized:
		return nil, fmt.Errorf("%w: %w", ErrAuthFailed, status)
	case resp.StatusCode == http.StatusForbidden:
		return nil, fmt.Errorf("%w: %w", ErrDenied, status)
	case resp.StatusCode >= http.StatusInternalServerError, resp.StatusCode == http.StatusTooManyRequests:
		return nil, fmt.Errorf("%w: %w", ErrUnreachable, status)
	default:
		return nil, status
	}
	var entries []struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(body).Decode(&entries); err != nil {
		return nil, fmt.Errorf("listing Harbor repositories: the answer is not a repository list: %w", err)
	}
	names := make([]string, len(entries))
	for i, e := range entries {
		names[i] = e.Name
	}
	return names, nil
}
