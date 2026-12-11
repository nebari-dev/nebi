package core

import (
	"errors"
	"fmt"
)

// The errors core returns for the HTTP layer to map with errors.Is. Every
// refusal core makes is one of these, or wraps one: nothing maps a status
// from an error's text. An error that is none of them is an internal error.
var (
	// ErrNotFound: nothing has that ID. A 404 not_found.
	ErrNotFound = errors.New("not found")
	// ErrForbidden: the caller's role is lower than the operation needs, or
	// the caller is not an admin. A 403 forbidden. An admin never gets it
	// for a project.
	ErrForbidden = errors.New("forbidden")
	// ErrInvalidParameter: a query or path parameter is not valid. A 422
	// invalid_parameter. Returned as an *InvalidParameterError, which says
	// which parameter.
	ErrInvalidParameter = errors.New("invalid parameter")
	// ErrGroupOwner: a group cannot be given Owner, only a user can
	// (assumption 19 of https://github.com/nebari-dev/nebi/issues/737).
	ErrGroupOwner = errors.New("only a user can be given Owner, not a group")
	// ErrInvalidClaims: the verified claims of a token cannot name a user,
	// because the issuer or the subject is empty or does not fit the limits
	// of Claims. A 401 unauthorized.
	ErrInvalidClaims = errors.New("the token has no valid issuer or subject")
	// ErrOldServerDatabase is returned by Migrate for a database that has
	// the old team server's tables. The reworked server needs a new, empty
	// database: nothing is migrated from the old one (assumptions 10 and 18
	// of https://github.com/nebari-dev/nebi/issues/737).
	ErrOldServerDatabase = errors.New("the database belongs to an older nebi server: use a new, empty database")
)

// InvalidParameterError is an ErrInvalidParameter for one parameter.
type InvalidParameterError struct {
	// Name is the parameter's name, as the API spells it, such as "limit".
	Name string
	// Value is the value that was given.
	Value string
	// Reason says what is wrong with it, for people.
	Reason string
}

func (e *InvalidParameterError) Error() string {
	return fmt.Sprintf("invalid parameter %s=%q: %s", e.Name, e.Value, e.Reason)
}

// Is makes errors.Is(err, ErrInvalidParameter) true.
func (e *InvalidParameterError) Is(target error) bool { return target == ErrInvalidParameter }

func invalidParameter(name, value, reason string) error {
	return &InvalidParameterError{Name: name, Value: value, Reason: reason}
}
