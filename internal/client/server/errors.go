package server

import (
	"errors"
	"fmt"
	"net/http"
	"regexp"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// Error is an error a handler returns with its status and code set, for
// failures that are not an SDK error, such as a route the process does not
// have. The router writes it as it is.
type Error struct {
	Status  int
	Code    string
	Message string
	Details map[string]any
}

func (e *Error) Error() string { return e.Message }

// errorMapping maps one typed error, matched with errors.Is, to an HTTP
// status and a code.
type errorMapping struct {
	// Err is the error to match, usually an SDK sentinel such as
	// local.ErrNameTaken. Required.
	Err error
	// Status is the HTTP status, 400 to 599. Required.
	Status int
	// Code is the stable code, in snake_case. Required.
	Code string
	// Details returns the details of a matched error, such as the job IDs
	// of a *local.BusyError, found with errors.As. Optional.
	Details func(err error) map[string]any
	// Match, when set, decides whether err matches in place of
	// errors.Is(err, Err), for an error matched by its type with errors.As,
	// such as *sdkserver.ServerError. Err then only names the mapping.
	// Optional.
	Match func(err error) bool
}

// errorMap maps the errors handlers return to statuses and codes. It is
// built once, from errorTable, and only read after that, so it needs no
// lock.
type errorMap struct {
	mappings []errorMapping
}

var codePattern = regexp.MustCompile(`^[a-z][a-z0-9]*(_[a-z0-9]+)*$`)

// newErrorMap returns the map of mappings, in order. It panics on an
// invalid mapping or on an error listed twice: both are mistakes in
// errorTable that every test of the handler would hit.
func newErrorMap(mappings []errorMapping) errorMap {
	for i, mp := range mappings {
		switch {
		case mp.Err == nil:
			panic("server: errorMapping.Err is nil")
		case mp.Status < 400 || mp.Status > 599:
			panic(fmt.Sprintf("server: error %q maps to status %d, want 400 to 599", mp.Err, mp.Status))
		case !codePattern.MatchString(mp.Code):
			panic(fmt.Sprintf("server: error %q maps to code %q, want snake_case", mp.Err, mp.Code))
		}
		for _, earlier := range mappings[:i] {
			if earlier.Err == mp.Err {
				panic(fmt.Sprintf("server: error %q is listed twice", mp.Err))
			}
		}
	}
	return errorMap{mappings: mappings}
}

// resolve returns the status and body for err. An *Error is used as it is;
// otherwise the first registered mapping that matches err, with errors.Is
// or its Match, gives the status and code, and the message is err's text.
// Any other error is a 500 with a generic message, so internal detail does
// not leak; the caller logs it.
func (m errorMap) resolve(err error) (int, api.ErrorBody) {
	var apiErr *Error
	if errors.As(err, &apiErr) {
		return apiErr.Status, api.ErrorBody{Code: apiErr.Code, Message: apiErr.Message, Details: nonNil(apiErr.Details)}
	}
	for _, mp := range m.mappings {
		if !mp.matches(err) {
			continue
		}
		var details map[string]any
		if mp.Details != nil {
			details = mp.Details(err)
		}
		return mp.Status, api.ErrorBody{Code: mp.Code, Message: err.Error(), Details: nonNil(details)}
	}
	return http.StatusInternalServerError, api.ErrorBody{Code: api.CodeInternal, Message: "internal error", Details: map[string]any{}}
}

// matches reports whether err is mp's error.
func (mp errorMapping) matches(err error) bool {
	if mp.Match != nil {
		return mp.Match(err)
	}
	return errors.Is(err, mp.Err)
}

// invalidParameter is the error for a query parameter or header value the
// route does not accept.
func invalidParameter(param, value, why string) error {
	return &Error{Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidParameter,
		Message: fmt.Sprintf("%s %q: %s", param, value, why),
		Details: map[string]any{"parameter": param, "value": value}}
}

func nonNil(details map[string]any) map[string]any {
	if details == nil {
		return map[string]any{}
	}
	return details
}
