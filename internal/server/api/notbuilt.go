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

// CreateProject is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) CreateProject(context.Context, apigen.CreateProjectRequestObject) (apigen.CreateProjectResponseObject, error) {
	return nil, errNotImplemented
}

// ListVersions is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) ListVersions(context.Context, apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
	return nil, errNotImplemented
}

// GetVersion is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) GetVersion(context.Context, apigen.GetVersionRequestObject) (apigen.GetVersionResponseObject, error) {
	return nil, errNotImplemented
}

// PushVersion is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) PushVersion(context.Context, apigen.PushVersionRequestObject) (apigen.PushVersionResponseObject, error) {
	return nil, errNotImplemented
}

// ListTags is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) ListTags(context.Context, apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
	return nil, errNotImplemented
}

// SetTag is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) SetTag(context.Context, apigen.SetTagRequestObject) (apigen.SetTagResponseObject, error) {
	return nil, errNotImplemented
}

// DeleteTag is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) DeleteTag(context.Context, apigen.DeleteTagRequestObject) (apigen.DeleteTagResponseObject, error) {
	return nil, errNotImplemented
}

// ListPublications is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) ListPublications(context.Context, apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
	return nil, errNotImplemented
}

// SetPublication is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) SetPublication(context.Context, apigen.SetPublicationRequestObject) (apigen.SetPublicationResponseObject, error) {
	return nil, errNotImplemented
}

// DeletePublication is built by the server part of https://github.com/nebari-dev/nebi/issues/733.
func (notBuilt) DeletePublication(context.Context, apigen.DeletePublicationRequestObject) (apigen.DeletePublicationResponseObject, error) {
	return nil, errNotImplemented
}
