// Package apitest is a stand-in for the nebi team server, for tests of the
// code that calls it.
//
// Stub implements apigen.StrictServerInterface, the interface generated from
// internal/server/api/openapi.yaml that the server's handlers implement, so
// the stand-in answers with the same routes, types and error shape as the
// server. Every operation answers 501 not_implemented until a test sets the
// operation's function:
//
//	stub := &apitest.Stub{
//		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
//			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeNone}, nil
//		},
//	}
//	srv := apitest.NewServer(t, stub)
//	client, err := serverapi.NewClientWithResponses(srv.URL+apitest.BasePath, serverapi.WithHTTPClient(srv.Client()))
//
// A test that needs to see or refuse a request before it reaches an
// operation, such as one that checks the Authorization header, wraps
// Stub.Handler in its own http.Handler.
//
// A test that needs the real server, with its database, sign-in and
// rules, starts it with internal/server/servertest instead.
package apitest

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// BasePath is where the server's routes are when server.base_path is empty.
const BasePath = "/api/v1"

// ErrNotImplemented is what an operation with no function returns. The
// handler answers it 501 not_implemented, as the server does for an
// operation that is in the spec and not built yet.
var ErrNotImplemented = errors.New("the operation is not implemented by the stand-in")

// Stub answers each operation with its function, or 501 not_implemented
// when the function is nil. An error a function returns is a 500
// internal_error, except ErrNotImplemented. To answer a refusal, a function
// returns the operation's typed response, such as
// apigen.GetProject404JSONResponse, or its default response with any
// status.
type Stub struct {
	GetHealthFunc        func(context.Context, apigen.GetHealthRequestObject) (apigen.GetHealthResponseObject, error)
	GetVersionFunc       func(context.Context, apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error)
	GetOpenAPISpecFunc   func(context.Context, apigen.GetOpenAPISpecRequestObject) (apigen.GetOpenAPISpecResponseObject, error)
	GetAuthConfigFunc    func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error)
	GetCurrentUserFunc   func(context.Context, apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error)
	ListAuditEntriesFunc func(context.Context, apigen.ListAuditEntriesRequestObject) (apigen.ListAuditEntriesResponseObject, error)
	ListProjectsFunc     func(context.Context, apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error)
	GetProjectFunc       func(context.Context, apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error)
	DeleteProjectFunc    func(context.Context, apigen.DeleteProjectRequestObject) (apigen.DeleteProjectResponseObject, error)
}

var _ apigen.StrictServerInterface = (*Stub)(nil)

// GetHealth implements apigen.StrictServerInterface.
func (s *Stub) GetHealth(ctx context.Context, req apigen.GetHealthRequestObject) (apigen.GetHealthResponseObject, error) {
	if s.GetHealthFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetHealthFunc(ctx, req)
}

// GetVersion implements apigen.StrictServerInterface.
func (s *Stub) GetVersion(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	if s.GetVersionFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetVersionFunc(ctx, req)
}

// GetOpenAPISpec implements apigen.StrictServerInterface.
func (s *Stub) GetOpenAPISpec(ctx context.Context, req apigen.GetOpenAPISpecRequestObject) (apigen.GetOpenAPISpecResponseObject, error) {
	if s.GetOpenAPISpecFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetOpenAPISpecFunc(ctx, req)
}

// GetAuthConfig implements apigen.StrictServerInterface.
func (s *Stub) GetAuthConfig(ctx context.Context, req apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
	if s.GetAuthConfigFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetAuthConfigFunc(ctx, req)
}

// GetCurrentUser implements apigen.StrictServerInterface.
func (s *Stub) GetCurrentUser(ctx context.Context, req apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error) {
	if s.GetCurrentUserFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetCurrentUserFunc(ctx, req)
}

// ListAuditEntries implements apigen.StrictServerInterface.
func (s *Stub) ListAuditEntries(ctx context.Context, req apigen.ListAuditEntriesRequestObject) (apigen.ListAuditEntriesResponseObject, error) {
	if s.ListAuditEntriesFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.ListAuditEntriesFunc(ctx, req)
}

// ListProjects implements apigen.StrictServerInterface.
func (s *Stub) ListProjects(ctx context.Context, req apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
	if s.ListProjectsFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.ListProjectsFunc(ctx, req)
}

// GetProject implements apigen.StrictServerInterface.
func (s *Stub) GetProject(ctx context.Context, req apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
	if s.GetProjectFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetProjectFunc(ctx, req)
}

// DeleteProject implements apigen.StrictServerInterface.
func (s *Stub) DeleteProject(ctx context.Context, req apigen.DeleteProjectRequestObject) (apigen.DeleteProjectResponseObject, error) {
	if s.DeleteProjectFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.DeleteProjectFunc(ctx, req)
}

// Handler serves the stub's operations under prefix, such as BasePath or
// "/team/nebi"+BasePath for a server behind a base path. A path that is not
// a route answers 404 not_found, a parameter that cannot be bound 422
// invalid_parameter, and a body that cannot be decoded 400 invalid_body,
// each in the server's error shape.
func (s *Stub) Handler(prefix string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/", func(w http.ResponseWriter, _ *http.Request) {
		WriteError(w, http.StatusNotFound, apigen.ErrorCodeNotFound, "no such route", nil)
	})
	strict := apigen.NewStrictHandlerWithOptions(s, nil, apigen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			WriteError(w, http.StatusBadRequest, apigen.ErrorCodeInvalidBody, err.Error(), nil)
		},
		ResponseErrorHandlerFunc: func(w http.ResponseWriter, _ *http.Request, err error) {
			if errors.Is(err, ErrNotImplemented) {
				WriteError(w, http.StatusNotImplemented, apigen.ErrorCodeNotImplemented, err.Error(), nil)
				return
			}
			WriteError(w, http.StatusInternalServerError, apigen.ErrorCodeInternalError, err.Error(), nil)
		},
	})
	return apigen.HandlerWithOptions(strict, apigen.StdHTTPServerOptions{
		BaseURL:          prefix,
		BaseRouter:       mux,
		ErrorHandlerFunc: writeParamError,
	})
}

// NewServer starts a server that serves stub under BasePath and closes it
// when the test ends. The client's base URL is its URL followed by
// BasePath.
func NewServer(t testing.TB, stub *Stub) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(stub.Handler(BasePath))
	t.Cleanup(srv.Close)
	return srv
}

// Error returns the error body the server sends for code, with details
// always present.
func Error(code apigen.ErrorCode, message string, details map[string]any) apigen.ErrorResponse {
	if details == nil {
		details = map[string]any{}
	}
	return apigen.ErrorResponse{Error: apigen.ErrorBody{Code: code, Message: message, Details: details}}
}

// WriteError writes an error response in the server's shape. A 401 also
// gets WWW-Authenticate: Bearer.
func WriteError(w http.ResponseWriter, status int, code apigen.ErrorCode, message string, details map[string]any) {
	w.Header().Set("Content-Type", "application/json")
	if status == http.StatusUnauthorized {
		w.Header().Set("WWW-Authenticate", "Bearer")
	}
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(Error(code, message, details))
}

// writeParamError answers a parameter the generated code could not bind.
func writeParamError(w http.ResponseWriter, r *http.Request, err error) {
	name := ""
	var format *apigen.InvalidParamFormatError
	var required *apigen.RequiredParamError
	switch {
	case errors.As(err, &format):
		name = format.ParamName
	case errors.As(err, &required):
		name = required.ParamName
	}
	value := r.URL.Query().Get(name)
	if value == "" {
		value = r.PathValue(name)
	}
	WriteError(w, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, err.Error(),
		map[string]any{"parameter": name, "value": value})
}
