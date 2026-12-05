package registry

import (
	"fmt"
	"strings"

	orasregistry "oras.land/oras-go/v2/registry"
)

// ParseReference parses an OCI reference such as
// "ghcr.io/nebari-dev/my-env:v1" or
// "ghcr.io/nebari-dev/my-env@sha256:<digest>" into the host of its
// registry and a Ref: the tag form sets Ref.Tag, the digest form Ref.ID.
//
// The host may be left out, as in "nebari-dev/my-env:v1", by a caller that
// knows the registry from elsewhere; host is then empty. As in Docker, the
// first path component is a host when it contains a "." or a ":", or is
// "localhost". A reference needs a tag or a digest; when it has both, the
// digest is used. It has no scheme: whether to use plain HTTP comes from
// the registry's configuration.
//
// Every error wraps ErrInvalidReference. The reference itself is not in the
// error, as a pasted one can carry credentials.
func ParseReference(s string) (host string, ref Ref, err error) {
	invalid := func(why string) (string, Ref, error) {
		return "", Ref{}, fmt.Errorf("%w: %s", ErrInvalidReference, why)
	}
	if strings.Contains(s, "://") {
		return invalid("a reference has no scheme")
	}
	first, _, hasPath := strings.Cut(s, "/")
	full := s
	if hasPath && (strings.ContainsAny(first, ".:") || first == "localhost") {
		host = first
	} else {
		// oras always reads the first component as the host.
		full = "localhost/" + s
	}
	parsed, err := orasregistry.ParseReference(full)
	if err != nil {
		return invalid("not a valid registry, repository, tag or digest")
	}
	switch {
	case parsed.Reference == "":
		return invalid("no tag or digest")
	case parsed.ValidateReferenceAsDigest() == nil:
		ref.ID = parsed.Reference
	default:
		ref.Tag = parsed.Reference
	}
	ref.Repository = parsed.Repository
	return host, ref, nil
}

// checkRepository checks a repository name, such as "nebari-dev/my-env",
// against the rules of the distribution spec: lowercase path components
// joined by "/".
func checkRepository(name string) error {
	if (orasregistry.Reference{Registry: "localhost", Repository: name}).ValidateRepository() != nil {
		return fmt.Errorf("%w: repository %q", ErrInvalidReference, name)
	}
	return nil
}

// checkTag checks a tag against the rules of the distribution spec.
func checkTag(tag string) error {
	if (orasregistry.Reference{Reference: tag}).ValidateReferenceAsTag() != nil {
		return fmt.Errorf("%w: tag %q", ErrInvalidReference, tag)
	}
	return nil
}
