package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"sync"

	"github.com/google/uuid"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"
	"oras.land/oras-go/v2/registry/remote/retry"
)

// CheckRegistry makes a request to the registry's /v2/ endpoint with the
// stored credentials. A nil result means the registry is reachable and
// accepts the credentials; it does not prove that they may push to the
// namespace. Credentials are only sent when the registry asks for them, so
// a registry that answers /v2/ without asking reports any credentials as
// accepted. A registry with no stored credentials is only checked for
// being reachable, since public registries such as ghcr.io refuse an
// anonymous request to /v2/ that they would allow on a public repository.
//
// It returns ErrUnreachable when no answer came back, the host did not
// answer as an OCI registry or it failed with a server error (5xx), and
// ErrAuthFailed when the registry or its token server refused the
// credentials or they could not be used, for example a username with no
// password for a registry that asks for basic auth.
//
// Redirects are followed, to another host too, but the answer has to come
// from /v2/ or /v2. A host that sends /v2/ to any other path, such as a
// login or maintenance page, did not answer as an OCI registry: that is
// ErrUnreachable whatever the page's status, with or without credentials.
func (s *Service) CheckRegistry(ctx context.Context, id uuid.UUID) error {
	reg, err := getRegistry(s.db.WithContext(ctx), id)
	if err != nil {
		return err
	}
	secret, err := s.secret(id)
	if err != nil {
		return err
	}
	atV2, err := pingV2(ctx, reg.Host, reg.PlainHTTP, reg.Username, secret)
	if !atV2 {
		notRegistry := fmt.Errorf("%w: %s: /v2/ was redirected to another path, so the host did not answer as an OCI registry", ErrUnreachable, reg.Host)
		if err != nil {
			return fmt.Errorf("%w: %w", notRegistry, err)
		}
		return notRegistry
	}
	switch {
	case err == nil:
		return nil
	case !answered(err):
		return fmt.Errorf("%w: %s: %w", ErrUnreachable, reg.Host, err)
	case reg.Username == "" && secret == "":
		return nil
	default:
		return fmt.Errorf("%w: %s: %w", ErrAuthFailed, reg.Host, err)
	}
}

// isV2Path reports whether path is the registry's API root, with or
// without its trailing slash.
func isV2Path(path string) bool { return path == "/v2/" || path == "/v2" }

// pingV2 makes a request to the registry's /v2/ endpoint with the given
// credentials, or anonymously when both are empty. atV2 reports whether the
// last answer to that request, after redirects, came from /v2/ or /v2. err
// is nil when the answer was a 200.
func pingV2(ctx context.Context, host string, plainHTTP bool, username, secret string) (atV2 bool, err error) {
	reg, err := remote.NewRegistry(host)
	if err != nil {
		return false, err
	}
	reg.PlainHTTP = plainHTTP
	scheme := "https"
	if plainHTTP {
		scheme = "http"
	}
	anonymous := username == "" && secret == ""
	// As before this check looked at redirects: an anonymous request is
	// made with oras' retrying transport, one with credentials is not.
	base := http.DefaultTransport
	if anonymous {
		base = retry.DefaultClient.Transport
	}
	follow := &v2Follower{base: base, start: url.URL{Scheme: scheme, Host: host, Path: "/v2/"}, atV2: true}
	client := &auth.Client{Client: &http.Client{Transport: follow, CheckRedirect: follow.checkRedirect}}
	if !anonymous {
		// The credentials are for this registry's host only.
		client.Credential = auth.StaticCredential(host, auth.Credential{Username: username, Password: secret})
	}
	reg.Client = client
	err = reg.Ping(ctx)
	follow.mu.Lock()
	defer follow.mu.Unlock()
	return follow.atV2, err
}

// v2Follower is the transport of one pingV2. It notes where the request
// to /v2/ ends up after redirects. The requests of one ping are made one
// after the other: /v2/, then the token server when the registry names
// one, then /v2/ again with what the token server gave. Only the requests
// to /v2/ and their redirects count, and the last one decides.
type v2Follower struct {
	base  http.RoundTripper
	start url.URL

	mu sync.Mutex
	// redirected is set by checkRedirect: the next request is a redirect
	// of the one before, not a new one.
	redirected bool
	// following is true while the requests are /v2/ and its redirects.
	following bool
	// atV2 reports whether the last of those requests went to /v2/ or /v2.
	atV2 bool
}

func (f *v2Follower) RoundTrip(req *http.Request) (*http.Response, error) {
	f.mu.Lock()
	if !f.redirected {
		f.following = req.URL.Scheme == f.start.Scheme && req.URL.Host == f.start.Host && req.URL.Path == f.start.Path
	}
	f.redirected = false
	if f.following {
		f.atV2 = isV2Path(req.URL.Path)
	}
	f.mu.Unlock()
	return f.base.RoundTrip(req)
}

// checkRedirect follows up to 10 redirects, as net/http does by default.
func (f *v2Follower) checkRedirect(_ *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	f.mu.Lock()
	f.redirected = true
	f.mu.Unlock()
	return nil
}

// answered reports whether err, from pingV2, came after the registry
// answered as an OCI registry, so it is about authentication: a 401 or 403,
// a 4xx from the token server the registry sent the client to, or a failure
// of the client's own authentication step. A transport error (*url.Error,
// which a cancelled context also gives), a 404 from /v2/, a 5xx and any
// other status from /v2/ mean it did not.
func answered(err error) bool {
	var resp *errcode.ErrorResponse
	if errors.As(err, &resp) {
		fromTokenServer := resp.URL != nil && !isV2Path(resp.URL.Path)
		return resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
			(fromTokenServer && resp.StatusCode < http.StatusInternalServerError)
	}
	var urlErr *url.Error
	return !errors.As(err, &urlErr) && !errors.Is(err, errdef.ErrNotFound)
}
