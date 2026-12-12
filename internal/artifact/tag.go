package artifact

import (
	"errors"
	"fmt"
	"regexp"
	"strings"
)

// ErrInvalidTagName is wrapped by every error CheckTagName returns.
var ErrInvalidTagName = errors.New("invalid tag")

// LatestTag is the reserved tag that always names a project's latest
// version, the one no other version is based on. It is never stored, on
// the client or on the server.
const LatestTag = "latest"

// tagNamePattern is the OCI distribution spec's tag grammar. Tags are
// published as OCI tags, so a tag that is not a valid OCI tag would break
// publishing later.
var tagNamePattern = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9._-]{0,127}$`)

// versionIDPattern matches a whole version ID: 64 lowercase hex digits.
var versionIDPattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// CheckTagName applies the tag name rule, which the client and the server
// share: the OCI tag grammar, and none of the reserved names. "latest" and
// the "sha-" prefix are refused in any case, so "Latest" cannot be
// mistaken for the reserved tag, and so is a name that looks like a
// version ID. The error wraps ErrInvalidTagName.
func CheckTagName(name string) error {
	if !tagNamePattern.MatchString(name) {
		return fmt.Errorf("%w: %q: use up to 128 letters, digits, '_', '.' and '-', not starting with '.' or '-'", ErrInvalidTagName, name)
	}
	lower := strings.ToLower(name)
	if lower == LatestTag {
		return fmt.Errorf("%w: %q is reserved: it always names the latest version", ErrInvalidTagName, name)
	}
	if strings.HasPrefix(lower, "sha-") {
		return fmt.Errorf("%w: %q: the \"sha-\" prefix is reserved for content-hash tags", ErrInvalidTagName, name)
	}
	if versionIDPattern.MatchString(lower) {
		return fmt.Errorf("%w: %q looks like a version ID", ErrInvalidTagName, name)
	}
	return nil
}
