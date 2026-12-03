package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/oci"
	"oras.land/oras-go/v2/errdef"
	"oras.land/oras-go/v2/registry/remote/errcode"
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
func (s *Service) CheckRegistry(ctx context.Context, id uuid.UUID) error {
	reg, err := getRegistry(s.db.WithContext(ctx), id)
	if err != nil {
		return err
	}
	secret, err := s.secret(id)
	if err != nil {
		return err
	}
	err = oci.Ping(ctx, reg.Host, reg.PlainHTTP, reg.Username, secret)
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

// answered reports whether err, from oci.Ping, came after the registry
// answered as an OCI registry, so it is about authentication: a 401 or 403,
// a 4xx from the token server the registry sent the client to, or a failure
// of the client's own authentication step. A transport error (*url.Error,
// which a cancelled context also gives), a 404 from /v2/, a 5xx and any
// other status from /v2/ mean it did not.
func answered(err error) bool {
	var resp *errcode.ErrorResponse
	if errors.As(err, &resp) {
		fromTokenServer := resp.URL != nil && resp.URL.Path != "/v2/"
		return resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden ||
			(fromTokenServer && resp.StatusCode < http.StatusInternalServerError)
	}
	var urlErr *url.Error
	return !errors.As(err, &urlErr) && !errors.Is(err, errdef.ErrNotFound)
}
