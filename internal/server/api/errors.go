package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The error format of https://github.com/nebari-dev/nebi/issues/737:
// every response the server itself produces with a status of 400 or more
// is an apigen.ErrorResponse, {"error": {"code", "message", "details"}},
// with a code from the spec's ErrorCode. A handler never writes one: it
// returns an error, and errorWriter.write turns it into the response.
//
//   - An *apiError is a refusal of the HTTP layer itself, such as a missing
//     token or an operation that is not built yet. It is written as it is.
//   - An error of core is mapped by coreErrors, with errors.Is.
//   - A body over the limit (*http.MaxBytesError) is a 413 body_too_large.
//   - Anything else is a 500 internal_error. Its cause is logged and not
//     returned.

// apiError is a refusal the HTTP layer makes itself.
type apiError struct {
	status  int
	code    apigen.ErrorCode
	message string
	// details are the error's details; nil is written as {}.
	details map[string]any
	// cause is logged when the response is written (errorWriter.write). It
	// is never returned.
	cause error
	// retryAfter is the Retry-After header, in seconds; empty is none.
	retryAfter string
}

func (e *apiError) Error() string {
	if e.cause != nil {
		return fmt.Sprintf("%s (%d %s): %v", e.message, e.status, e.code, e.cause)
	}
	return fmt.Sprintf("%s (%d %s)", e.message, e.status, e.code)
}

func (e *apiError) Unwrap() error { return e.cause }

// The refusals of the HTTP layer that carry no details.
var (
	errNotImplemented = &apiError{
		status: http.StatusNotImplemented, code: apigen.ErrorCodeNotImplemented,
		message: "the operation is in the spec and not built yet",
	}
	errUnauthorized = &apiError{
		status: http.StatusUnauthorized, code: apigen.ErrorCodeUnauthorized,
		message: "the token is missing, expired, malformed or not from the server's identity provider",
	}
	errIdentityProviderUnavailable = &apiError{
		status: http.StatusServiceUnavailable, code: apigen.ErrorCodeIdentityProviderUnavailable,
		message: "the server has not reached its identity provider yet",
	}
	errBodyTooLarge = &apiError{
		status: http.StatusRequestEntityTooLarge, code: apigen.ErrorCodeBodyTooLarge,
		message: "the request body is over the server's limit",
	}
)

// internalError is a 500 internal_error whose cause is logged.
func internalError(cause error) *apiError {
	return &apiError{
		status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError,
		message: "internal error", cause: cause,
	}
}

// errorMapping maps the errors that are target, by errors.Is, to a status
// and a code.
type errorMapping struct {
	target error
	status int
	code   apigen.ErrorCode
	// details returns the response's details for err. Nil means {}. An
	// error is a server bug: the response is a 500 internal_error.
	details func(err error) (map[string]any, error)
	// retryAfter is the Retry-After header of the response, in seconds;
	// empty is none.
	retryAfter string
}

// coreErrors maps the typed errors of core (internal/server/core/errors.go)
// to responses. The first row that matches wins. This is the one place an
// error of core becomes a status: a part that adds a refusal to core adds
// its row here, with a details function when the refusal carries fields
// (the "Body also carries" fields of https://github.com/nebari-dev/nebi/issues/733
// and https://github.com/nebari-dev/nebi/issues/734), and adds its code to
// ErrorCode in openapi.yaml. The message is the error's text: core's
// errors are written for people and hold no secret.
var coreErrors = []errorMapping{
	{target: core.ErrNotFound, status: http.StatusNotFound, code: apigen.ErrorCodeNotFound, details: notFoundDetails},
	{target: core.ErrForbidden, status: http.StatusForbidden, code: apigen.ErrorCodeForbidden},
	{target: core.ErrInvalidParameter, status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidParameter, details: invalidParameterDetails},
	// The refusals of https://github.com/nebari-dev/nebi/issues/733
	// (versionerrors.go).
	{target: core.ErrInvalidField, status: http.StatusBadRequest, code: apigen.ErrorCodeInvalidBody, details: invalidFieldDetails},
	{target: core.ErrNotLatest, status: http.StatusConflict, code: apigen.ErrorCodeNotLatest, details: notLatestDetails},
	{target: core.ErrTagConflict, status: http.StatusConflict, code: apigen.ErrorCodeTagConflict, details: tagConflictDetails},
	{target: core.ErrNameTaken, status: http.StatusConflict, code: apigen.ErrorCodeNameTaken},
	{target: core.ErrVersionIDMismatch, status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeVersionIDMismatch},
	{target: core.ErrInvalidCreationTime, status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidCreationTime, details: creationTimeDetails},
	{target: core.ErrInvalidVersion, status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidVersion},
	{target: core.ErrInvalidName, status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidName},
	// The refusal of the access operations of
	// https://github.com/nebari-dev/nebi/issues/742 (access.go).
	{target: core.ErrLastOwner, status: http.StatusConflict, code: apigen.ErrorCodeLastOwner},
	// A write that waited for other writes longer than SQLite's busy
	// timeout: nothing was written, and it can be sent again.
	{target: core.ErrDatabaseBusy, status: http.StatusServiceUnavailable, code: apigen.ErrorCodeDatabaseUnavailable, retryAfter: "1"},
}

// invalidParameterDetails are the details of a 422 invalid_parameter: the
// parameter's name and the value it was given.
func invalidParameterDetails(err error) (map[string]any, error) {
	var p *core.InvalidParameterError
	if !errors.As(err, &p) {
		return nil, nil
	}
	return map[string]any{"parameter": p.Name, "value": p.Value}, nil
}

// toAPIError is the response err is written as.
func toAPIError(err error) *apiError {
	if e, ok := errors.AsType[*apiError](err); ok {
		return e
	}
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		return errBodyTooLarge
	}
	for _, m := range coreErrors {
		if !errors.Is(err, m.target) {
			continue
		}
		e := &apiError{status: m.status, code: m.code, message: err.Error(), retryAfter: m.retryAfter}
		if m.status >= http.StatusInternalServerError {
			// Not the caller's fault: logged as a warning.
			e.cause = err
		}
		if m.details != nil {
			details, derr := m.details(err)
			if derr != nil {
				return internalError(fmt.Errorf("the details of %s: %w (the refusal: %w)", m.code, derr, err))
			}
			e.details = details
		}
		return e
	}
	return internalError(err)
}

// errorWriter writes errors in the error format, and logs those that
// have a cause: a 500 internal_error as an error, another status, such as
// GET /health's 503, as a warning. A refusal without a cause, such as a
// 401, is not logged here: the request's log line has its status.
type errorWriter struct {
	logger *slog.Logger
}

// write writes err as an error response to the request.
func (ew errorWriter) write(w http.ResponseWriter, r *http.Request, err error) {
	e := toAPIError(err)
	if e.cause != nil {
		level := slog.LevelWarn
		if e.status == http.StatusInternalServerError {
			level = slog.LevelError
		}
		ew.logger.LogAttrs(r.Context(), level, "request failed",
			slog.String("method", r.Method),
			slog.String("path", r.URL.Path),
			slog.Int("status", e.status),
			slog.String("code", string(e.code)),
			slog.Any("error", e.cause),
		)
	}
	writeErrorResponse(w, e)
}

// writeErrorResponse writes e. It sets the headers every response gets, as
// an error can be written before the middleware that sets them has run.
func writeErrorResponse(w http.ResponseWriter, e *apiError) {
	details := e.details
	if details == nil {
		details = map[string]any{}
	}
	body, err := json.Marshal(apigen.ErrorResponse{Error: apigen.ErrorBody{
		Code: e.code, Message: e.message, Details: details,
	}})
	status := e.status
	if err != nil {
		// Never the refusal with a body that does not say it.
		status = http.StatusInternalServerError
		body = []byte(`{"error":{"code":"internal_error","message":"internal error","details":{}}}`)
	}
	h := w.Header()
	h.Set("Content-Type", "application/json")
	setSecurityHeaders(h)
	if status == http.StatusUnauthorized {
		h.Set("WWW-Authenticate", "Bearer")
	}
	if e.retryAfter != "" && status == e.status {
		h.Set("Retry-After", e.retryAfter)
	}
	w.WriteHeader(status)
	_, _ = w.Write(body)
}

// paramError answers a parameter the generated code could not bind, such
// as a limit that is not a number: a 422 invalid_parameter, with the
// parameter's name and value in details.
func (ew errorWriter) paramError(w http.ResponseWriter, r *http.Request, err error) {
	name := ""
	var (
		format   *apigen.InvalidParamFormatError
		required *apigen.RequiredParamError
		many     *apigen.TooManyValuesForParamError
	)
	switch {
	case errors.As(err, &format):
		name = format.ParamName
	case errors.As(err, &required):
		name = required.ParamName
	case errors.As(err, &many):
		name = many.ParamName
	}
	value := r.URL.Query().Get(name)
	if value == "" {
		value = r.PathValue(name)
	}
	ew.write(w, r, &apiError{
		status: http.StatusUnprocessableEntity, code: apigen.ErrorCodeInvalidParameter,
		message: err.Error(),
		details: map[string]any{"parameter": name, "value": value},
	})
}

// requestError answers a body the strict handler could not decode: a 413
// body_too_large when it is over the limit, else a 400 invalid_body.
func (ew errorWriter) requestError(w http.ResponseWriter, r *http.Request, err error) {
	if _, ok := errors.AsType[*http.MaxBytesError](err); ok {
		ew.write(w, r, err)
		return
	}
	ew.write(w, r, &apiError{
		status: http.StatusBadRequest, code: apigen.ErrorCodeInvalidBody,
		message: err.Error(),
	})
}
