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
//			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeDummy}, nil
//		},
//	}
//	srv := apitest.NewServer(t, stub)
//	client, err := serverapi.NewClientWithResponses(srv.URL+apitest.BasePath, serverapi.WithHTTPClient(srv.Client()))
//
// A test that needs to see or refuse a request before it reaches an
// operation, such as one that checks the Authorization header, wraps
// Stub.Handler in its own http.Handler. A stand-in for a dummy server
// (auth.type dummy) reads the caller of a request with DummyCaller, as the
// server does.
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
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/api"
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
	GetServerVersionFunc func(context.Context, apigen.GetServerVersionRequestObject) (apigen.GetServerVersionResponseObject, error)
	GetOpenAPISpecFunc   func(context.Context, apigen.GetOpenAPISpecRequestObject) (apigen.GetOpenAPISpecResponseObject, error)
	GetAuthConfigFunc    func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error)
	GetCurrentUserFunc   func(context.Context, apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error)
	ListAuditEntriesFunc func(context.Context, apigen.ListAuditEntriesRequestObject) (apigen.ListAuditEntriesResponseObject, error)
	ListProjectsFunc     func(context.Context, apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error)
	GetProjectFunc       func(context.Context, apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error)
	DeleteProjectFunc    func(context.Context, apigen.DeleteProjectRequestObject) (apigen.DeleteProjectResponseObject, error)

	// Versions, tags and publication records
	// (https://github.com/nebari-dev/nebi/issues/733).
	CreateProjectFunc     func(context.Context, apigen.CreateProjectRequestObject) (apigen.CreateProjectResponseObject, error)
	ListVersionsFunc      func(context.Context, apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error)
	GetVersionFunc        func(context.Context, apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error)
	PushVersionFunc       func(context.Context, apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error)
	ListTagsFunc          func(context.Context, apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error)
	SetTagFunc            func(context.Context, apigen.SetTagRequestObject) (apigen.SetTagResponseObject, error)
	DeleteTagFunc         func(context.Context, apigen.DeleteTagRequestObject) (apigen.DeleteTagResponseObject, error)
	ListPublicationsFunc  func(context.Context, apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error)
	SetPublicationFunc    func(context.Context, apigen.SetPublicationRequestObject) (apigen.SetPublicationResponseObject, error)
	DeletePublicationFunc func(context.Context, apigen.DeletePublicationRequestObject) (apigen.DeletePublicationResponseObject, error)

	// Access to a project (https://github.com/nebari-dev/nebi/issues/742).
	ListAccessFunc   func(context.Context, apigen.ListAccessRequestObject) (apigen.ListAccessResponseObject, error)
	SetAccessFunc    func(context.Context, apigen.SetAccessRequestObject) (apigen.SetAccessResponseObject, error)
	RemoveAccessFunc func(context.Context, apigen.RemoveAccessRequestObject) (apigen.RemoveAccessResponseObject, error)
	SearchUsersFunc  func(context.Context, apigen.SearchUsersRequestObject) (apigen.SearchUsersResponseObject, error)
	SearchGroupsFunc func(context.Context, apigen.SearchGroupsRequestObject) (apigen.SearchGroupsResponseObject, error)
}

var _ apigen.StrictServerInterface = (*Stub)(nil)

// GetHealth implements apigen.StrictServerInterface.
func (s *Stub) GetHealth(ctx context.Context, req apigen.GetHealthRequestObject) (apigen.GetHealthResponseObject, error) {
	if s.GetHealthFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetHealthFunc(ctx, req)
}

// GetServerVersion implements apigen.StrictServerInterface.
func (s *Stub) GetServerVersion(ctx context.Context, req apigen.GetServerVersionRequestObject) (apigen.GetServerVersionResponseObject, error) {
	if s.GetServerVersionFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetServerVersionFunc(ctx, req)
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

// DummyCaller reads the caller of a request to a dummy server, as the
// server reads it: the user claim of the bearer token, trimmed and
// lowercased, and its groups claim. ok is false when the request has no
// bearer token with a usable user claim, which a dummy server answers 401
// unauthorized.
func DummyCaller(r *http.Request) (user string, groups []string, ok bool) {
	scheme, token, found := strings.Cut(r.Header.Get("Authorization"), " ")
	if !found || !strings.EqualFold(scheme, "Bearer") {
		return "", nil, false
	}
	claims, err := api.DummyClaims(strings.TrimSpace(token))
	if err != nil {
		return "", nil, false
	}
	return claims.Subject, claims.Groups, true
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

// CreateProject implements apigen.StrictServerInterface.
func (s *Stub) CreateProject(ctx context.Context, req apigen.CreateProjectRequestObject) (apigen.CreateProjectResponseObject, error) {
	if s.CreateProjectFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.CreateProjectFunc(ctx, req)
}

// ListVersions implements apigen.StrictServerInterface.
func (s *Stub) ListVersions(ctx context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
	if s.ListVersionsFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.ListVersionsFunc(ctx, req)
}

// GetVersion implements apigen.StrictServerInterface.
func (s *Stub) GetVersion(ctx context.Context, req apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	if s.GetVersionFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.GetVersionFunc(ctx, req)
}

// PushVersion implements apigen.StrictServerInterface.
func (s *Stub) PushVersion(ctx context.Context, req apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error) {
	if s.PushVersionFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.PushVersionFunc(ctx, req)
}

// ListTags implements apigen.StrictServerInterface.
func (s *Stub) ListTags(ctx context.Context, req apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
	if s.ListTagsFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.ListTagsFunc(ctx, req)
}

// SetTag implements apigen.StrictServerInterface.
func (s *Stub) SetTag(ctx context.Context, req apigen.SetTagRequestObject) (apigen.SetTagResponseObject, error) {
	if s.SetTagFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.SetTagFunc(ctx, req)
}

// DeleteTag implements apigen.StrictServerInterface.
func (s *Stub) DeleteTag(ctx context.Context, req apigen.DeleteTagRequestObject) (apigen.DeleteTagResponseObject, error) {
	if s.DeleteTagFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.DeleteTagFunc(ctx, req)
}

// ListPublications implements apigen.StrictServerInterface.
func (s *Stub) ListPublications(ctx context.Context, req apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
	if s.ListPublicationsFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.ListPublicationsFunc(ctx, req)
}

// SetPublication implements apigen.StrictServerInterface.
func (s *Stub) SetPublication(ctx context.Context, req apigen.SetPublicationRequestObject) (apigen.SetPublicationResponseObject, error) {
	if s.SetPublicationFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.SetPublicationFunc(ctx, req)
}

// DeletePublication implements apigen.StrictServerInterface.
func (s *Stub) DeletePublication(ctx context.Context, req apigen.DeletePublicationRequestObject) (apigen.DeletePublicationResponseObject, error) {
	if s.DeletePublicationFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.DeletePublicationFunc(ctx, req)
}

// ListAccess implements apigen.StrictServerInterface.
func (s *Stub) ListAccess(ctx context.Context, req apigen.ListAccessRequestObject) (apigen.ListAccessResponseObject, error) {
	if s.ListAccessFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.ListAccessFunc(ctx, req)
}

// SetAccess implements apigen.StrictServerInterface.
func (s *Stub) SetAccess(ctx context.Context, req apigen.SetAccessRequestObject) (apigen.SetAccessResponseObject, error) {
	if s.SetAccessFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.SetAccessFunc(ctx, req)
}

// RemoveAccess implements apigen.StrictServerInterface.
func (s *Stub) RemoveAccess(ctx context.Context, req apigen.RemoveAccessRequestObject) (apigen.RemoveAccessResponseObject, error) {
	if s.RemoveAccessFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.RemoveAccessFunc(ctx, req)
}

// SearchUsers implements apigen.StrictServerInterface.
func (s *Stub) SearchUsers(ctx context.Context, req apigen.SearchUsersRequestObject) (apigen.SearchUsersResponseObject, error) {
	if s.SearchUsersFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.SearchUsersFunc(ctx, req)
}

// SearchGroups implements apigen.StrictServerInterface.
func (s *Stub) SearchGroups(ctx context.Context, req apigen.SearchGroupsRequestObject) (apigen.SearchGroupsResponseObject, error) {
	if s.SearchGroupsFunc == nil {
		return nil, ErrNotImplemented
	}
	return s.SearchGroupsFunc(ctx, req)
}
