package api

import (
	"context"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// notBuilt answers the operations that are in openapi.yaml and not built
// yet with a 501 not_implemented, after authenticating them like any other
// route (assumption 28 of https://github.com/nebari-dev/nebi/issues/737).
// It is embedded in handlers, so it is the list of what is not built.
//
// To add an operation: add it to openapi.yaml, run make swagger, give
// apitest.Stub its function, and either build it as a method of *handlers
// in a file of its own or, to build it later, add its method here. To
// build an operation listed here, add its method on *handlers in a file of
// its own and delete it here: TestNotBuilt fails while both exist, and
// checks that exactly the methods here answer 501.
type notBuilt struct{}

// ListProjects is built by the server part of https://github.com/nebari-dev/nebi/issues/734.
func (notBuilt) ListProjects(context.Context, apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
	return nil, errNotImplemented
}

// GetProject is built by the server part of https://github.com/nebari-dev/nebi/issues/734.
func (notBuilt) GetProject(context.Context, apigen.GetProjectRequestObject) (apigen.GetProjectResponseObject, error) {
	return nil, errNotImplemented
}

// DeleteProject is built by the server part of https://github.com/nebari-dev/nebi/issues/734.
func (notBuilt) DeleteProject(context.Context, apigen.DeleteProjectRequestObject) (apigen.DeleteProjectResponseObject, error) {
	return nil, errNotImplemented
}

// GetHealth is built by part 3 of https://github.com/nebari-dev/nebi/issues/737.
func (notBuilt) GetHealth(context.Context, apigen.GetHealthRequestObject) (apigen.GetHealthResponseObject, error) {
	return nil, errNotImplemented
}

// GetVersion is built by part 3 of https://github.com/nebari-dev/nebi/issues/737.
func (notBuilt) GetVersion(context.Context, apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	return nil, errNotImplemented
}

// GetOpenAPISpec is built by part 3 of https://github.com/nebari-dev/nebi/issues/737.
func (notBuilt) GetOpenAPISpec(context.Context, apigen.GetOpenAPISpecRequestObject) (apigen.GetOpenAPISpecResponseObject, error) {
	return nil, errNotImplemented
}

// GetAuthConfig is built by part 3 of https://github.com/nebari-dev/nebi/issues/737.
func (notBuilt) GetAuthConfig(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
	return nil, errNotImplemented
}

// GetCurrentUser is built by part 3 of https://github.com/nebari-dev/nebi/issues/737.
func (notBuilt) GetCurrentUser(context.Context, apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error) {
	return nil, errNotImplemented
}

// ListAuditEntries is built by part 3 of https://github.com/nebari-dev/nebi/issues/737.
func (notBuilt) ListAuditEntries(context.Context, apigen.ListAuditEntriesRequestObject) (apigen.ListAuditEntriesResponseObject, error) {
	return nil, errNotImplemented
}
