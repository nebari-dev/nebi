package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// routes registers every route of the client API, relative to Prefix. A
// resource puts its handlers in a file of its own and lists its routes
// here.
func (s *server) routes(r *router) {
	r.handle(http.MethodGet, "/version", s.getVersion)
	r.handle(http.MethodGet, "/capabilities", s.getCapabilities)
	r.handle(http.MethodPost, "/desktop/pick-folder", s.pickFolder)
	r.handle(http.MethodPost, "/desktop/show-window", s.showWindow)
	r.handle(http.MethodGet, "/jobs", s.listJobs)
	r.handle(http.MethodGet, "/jobs/{id}", s.getJob)
	r.handle(http.MethodPost, "/jobs/{id}/cancel", s.cancelJob)
	r.handle(http.MethodGet, "/jobs/{id}/logs", s.jobLogs)
	r.handle(http.MethodGet, "/jobs/{id}/logs/stream", s.streamJobLogs)

	r.handle(http.MethodPost, "/projects", s.projectCreate)
	r.handle(http.MethodGet, "/projects", s.projectList)
	r.handle(http.MethodGet, "/projects/validate-name", s.projectValidateName)
	r.handle(http.MethodGet, "/projects/default-path", s.projectDefaultPath)
	r.handle(http.MethodGet, "/projects/{id}", s.projectGet)
	r.handle(http.MethodPatch, "/projects/{id}", s.projectRename)
	r.handle(http.MethodDelete, "/projects/{id}", s.projectDelete)
}

// errorTable maps every SDK error the handlers return to a status and a
// code. Several resources return the same errors, such as local.ErrNotFound,
// so each error is listed once, here. The first entry that matches wins:
// list a more specific error before one it wraps.
var errorTable = []errorMapping{
	{Err: local.ErrNotFound, Status: http.StatusNotFound, Code: api.CodeNotFound},
	{Err: jobs.ErrUnknownJob, Status: http.StatusNotFound, Code: api.CodeUnknownJob},
	{Err: jobs.ErrNotCancellable, Status: http.StatusConflict, Code: api.CodeNotCancellable, Details: notCancellableDetails},
	{Err: local.ErrInvalidName, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidName},
	{Err: local.ErrNoPlatform, Status: http.StatusUnprocessableEntity, Code: api.CodeNoPlatform},
	{Err: local.ErrInvalidManifest, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidManifest},
	{Err: local.ErrInvalidTag, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidTag},
	{Err: local.ErrInvalidPath, Status: http.StatusUnprocessableEntity, Code: api.CodeInvalidPath},
	{Err: local.ErrNameTaken, Status: http.StatusConflict, Code: api.CodeNameTaken},
	{Err: local.ErrPathTaken, Status: http.StatusConflict, Code: api.CodePathTaken},
	{Err: local.ErrPathNotEmpty, Status: http.StatusConflict, Code: api.CodePathNotEmpty},
	{Err: local.ErrProjectBusy, Status: http.StatusConflict, Code: api.CodeProjectBusy, Details: busyDetails},
	{Err: local.ErrFilesNotManaged, Status: http.StatusConflict, Code: api.CodeFilesNotManaged},
}
