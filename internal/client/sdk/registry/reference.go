package registry

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"

	orasregistry "oras.land/oras-go/v2/registry"
)

// hostPattern is a registry host: a name or an IPv4 address, or an IPv6
// address in brackets, each with an optional port. A name is components of
// ASCII letters, digits, '-' and '_' that start and end with a letter or a
// digit, joined by '.'.
var hostPattern = regexp.MustCompile(`^(?:[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?(?:\.[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?)*|\[[0-9A-Fa-f:.]+\])(?::([0-9]{1,5}))?$`)

// validHost reports whether host is a registry host, as hostPattern
// describes it.
//
// oras' ValidateRegistry alone is not enough. It takes any character above
// ASCII, so a host could hold a lookalike letter, which is sent to a
// different host than the one it reads as (a Cyrillic 'a' in "quay.io"), or
// a space or text direction mark that is not seen. It also only looks at
// what follows the last ':', so it takes a port with no host (":5000",
// which is this machine), an empty port, a second port ("ghcr.io:443:443")
// and an IPv6 address without brackets ("::1"). A name outside ASCII has to
// be given in its "xn--" form, which shows what it is.
func validHost(host string) bool {
	m := hostPattern.FindStringSubmatch(host)
	if m == nil {
		return false
	}
	if port := m[1]; port != "" {
		if n, err := strconv.Atoi(port); err != nil || n > 65535 {
			return false
		}
	}
	return (orasregistry.Reference{Registry: host}).ValidateRegistry() == nil
}

// ParseReference parses an OCI reference such as
// "ghcr.io/nebari-dev/my-env:v1" or
// "ghcr.io/nebari-dev/my-env@sha256:<digest>" into the host of its
// registry and a Ref: the tag form sets Ref.Tag, the digest form Ref.ID.
//
// The host may be left out, as in "nebari-dev/my-env:v1", by a caller that
// knows the registry from elsewhere; host is then empty. As in Docker, the
// first path component is a host when it contains a "." or a ":", or is
// "localhost". A host is refused unless validHost takes it, so a name
// outside ASCII has to be in its "xn--" form. A reference needs a tag or a
// digest; when it has both, the digest is used. It has no scheme: whether
// to use plain HTTP comes from the registry's configuration.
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
		// oras takes hosts that NewRegistry refuses.
		if !validHost(first) {
			return invalid("not a valid registry host")
		}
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
