package artifact

import (
	"errors"
	"fmt"
	"regexp"
)

// ErrInvalidProjectName is wrapped by every error CheckProjectName returns.
var ErrInvalidProjectName = errors.New("invalid project name")

// projectNamePattern is the OCI distribution spec's rule for a repository
// path component: lowercase letters and digits, in runs separated by one
// '.', one '_', two '_' or any number of '-'. So a name starts and ends
// with a letter or digit, and separators never meet ("a..b", "a._b" and
// "a___b" are refused).
//
// The name is also the default directory name of a client project,
// [workspace].name, the server project name on first push and the last
// component of the default repository a version is published to
// (<namespace>/<name>, or <name> for a registry with no namespace), so it
// has to be a valid repository component.
var projectNamePattern = regexp.MustCompile(`^[a-z0-9]+(?:(?:[._]|__|-+)[a-z0-9]+)*$`)

// MaxProjectNameLen caps names at 63 characters on top of the OCI rule,
// which sets no per-component limit.
const MaxProjectNameLen = 63

// CheckProjectName applies the project name rule, which the client and the
// server share. It checks the format only: whether the name is already
// taken is for the caller's own database. The error wraps
// ErrInvalidProjectName.
func CheckProjectName(name string) error {
	if len(name) > MaxProjectNameLen || !projectNamePattern.MatchString(name) {
		return fmt.Errorf("%w: %q: use up to 63 lowercase letters and digits, separated by '.', '_', '__' or '-', starting and ending with a letter or digit", ErrInvalidProjectName, name)
	}
	return nil
}
