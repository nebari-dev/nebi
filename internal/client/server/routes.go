package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
)

// routes registers every route of the client API, relative to Prefix. A
// resource puts its handlers in a file of its own and lists its routes
// here.
func (s *server) routes(r *router) {
	r.handle(http.MethodGet, "/version", s.getVersion)
	r.handle(http.MethodGet, "/capabilities", s.getCapabilities)
	r.handle(http.MethodPost, "/desktop/pick-folder", s.pickFolder)
	r.handle(http.MethodPost, "/desktop/show-window", s.showWindow)
	r.handle(http.MethodPost, "/desktop/save-file", s.saveFile)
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

	r.handle(http.MethodGet, "/projects/{id}/versions", s.versionList)
	r.handle(http.MethodPost, "/projects/{id}/versions", s.versionCreate)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}", s.versionGet)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/pixi.toml", s.versionManifest)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/pixi.lock", s.versionLock)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/spec", s.versionSpec)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/packages", s.versionPackages)
	r.handle(http.MethodGet, "/projects/{id}/versions/{version}/archive", s.versionArchive)
	r.handle(http.MethodGet, "/projects/{id}/compare", s.versionCompare)
	r.handle(http.MethodGet, "/projects/{id}/working-copy", s.workingCopyStatus)
	// Recording the project directory is not under /versions/: a literal
	// there, such as /versions/resolved, would take the place of
	// /versions/{version} for a tag with that name.
	r.handle(http.MethodPost, "/projects/{id}/working-copy/record", s.versionRecordWorkingCopy)
	r.handle(http.MethodGet, "/projects/{id}/tags/{tag}", s.tagGet)
	r.handle(http.MethodPut, "/projects/{id}/tags/{tag}", s.tagSet)
	r.handle(http.MethodDelete, "/projects/{id}/tags/{tag}", s.tagDelete)
	r.handle(http.MethodPost, "/projects/{id}/install", s.projectInstall)
	r.handle(http.MethodPost, "/projects/{id}/uninstall", s.projectUninstall)

	r.handle(http.MethodGet, "/registries", s.registryList)
	r.handle(http.MethodPost, "/registries", s.registryAdd)
	r.handle(http.MethodGet, "/registries/{id}", s.registryGet)
	r.handle(http.MethodPatch, "/registries/{id}", s.registryUpdate)
	r.handle(http.MethodDelete, "/registries/{id}", s.registryRemove)
	r.handle(http.MethodPost, "/registries/{id}/check", s.registryCheck)

	r.handle(http.MethodGet, "/projects/{id}/versions/{ref}/publish-defaults", s.publishDefaults)
	r.handle(http.MethodPost, "/projects/{id}/versions/{ref}/publish", s.publish)
	r.handle(http.MethodGet, "/projects/{id}/publications", s.publicationList)
	r.handle(http.MethodPost, "/publications/{id}/unpublish", s.unpublish)
	r.handle(http.MethodDelete, "/publications/{id}", s.publicationForget)

	r.handle(http.MethodGet, "/registry-bundles/inspect", s.bundleInspect)
	r.handle(http.MethodPost, "/projects/import-from-registry", s.projectImportFromRegistry)
	r.handle(http.MethodGet, "/registries/{id}/repositories", s.registryRepositories)
	r.handle(http.MethodGet, "/registries/{id}/tags", s.registryTags)

	r.handle(http.MethodPost, "/server/probe", s.serverProbe)
	r.handle(http.MethodPost, "/server/connect", s.serverConnect)
	r.handle(http.MethodPost, "/server/sign-ins", s.signInStart)
	r.handle(http.MethodGet, "/server/sign-ins/{id}", s.signInGet)
	r.handle(http.MethodDelete, "/server/sign-ins/{id}", s.signInCancel)
	r.handle(http.MethodGet, "/server", s.serverGet)
	r.handle(http.MethodPost, "/server/verify", s.serverVerify)
	r.handle(http.MethodDelete, "/server", s.serverDisconnect)

	// Syncing a project with the server
	// (https://github.com/nebari-dev/nebi/issues/733): sync.go.
	r.handle(http.MethodGet, "/projects/{id}/sync", s.syncGet)
	r.handle(http.MethodPost, "/projects/{id}/sync/refresh", s.syncRefresh)
	r.handle(http.MethodPost, "/projects/{id}/push/check", s.pushCheck)
	r.handle(http.MethodPost, "/projects/{id}/push", s.push)
	r.handle(http.MethodPost, "/projects/{id}/pull", s.pull)
	r.handle(http.MethodPost, "/projects/{id}/rebase", s.rebase)
	r.handle(http.MethodPost, "/projects/{id}/reset-to-server", s.resetToServer)
	r.handle(http.MethodDelete, "/projects/{id}/versions/{version}", s.versionDelete)

	// The server project list, the import from a server and a project's
	// server links (https://github.com/nebari-dev/nebi/issues/734):
	// serverprojects.go.
	r.handle(http.MethodGet, "/server/projects", s.serverProjectList)
	r.handle(http.MethodPost, "/server/projects/refresh", s.serverProjectRefresh)
	r.handle(http.MethodGet, "/server/projects/{id}", s.serverProjectGet)
	r.handle(http.MethodPost, "/projects/import-from-server", s.projectImportFromServer)
	r.handle(http.MethodGet, "/projects/{id}/server-links", s.serverLinkList)
	r.handle(http.MethodDelete, "/projects/{id}/server-links/{link_id}", s.serverLinkRemove)

	// Access to a project on the connected server, by the local project or
	// by the server project's ID, and the user and group searches
	// (https://github.com/nebari-dev/nebi/issues/742): access.go.
	r.handle(http.MethodGet, "/projects/{id}/access", s.accessList)
	r.handle(http.MethodPut, "/projects/{id}/access/{kind}/{subject_id}", s.accessSet)
	r.handle(http.MethodDelete, "/projects/{id}/access/{kind}/{subject_id}", s.accessRemove)
	r.handle(http.MethodGet, "/server/projects/{id}/access", s.serverProjectAccessList)
	r.handle(http.MethodPut, "/server/projects/{id}/access/{kind}/{subject_id}", s.serverProjectAccessSet)
	r.handle(http.MethodDelete, "/server/projects/{id}/access/{kind}/{subject_id}", s.serverProjectAccessRemove)
	r.handle(http.MethodGet, "/server/users", s.serverUserSearch)
	r.handle(http.MethodGet, "/server/groups", s.serverGroupSearch)
}

// errorTable maps every error the handlers return to a status and a code:
// the client API's mapping of the SDK errors (apiconv.ErrorMappings), which
// the job runner gives failed jobs their codes with too, after the errors
// only this server returns. The first entry that matches wins.
var errorTable = append([]errorMapping{
	// A held wait for a sign-in that the app's shutdown ended.
	{Err: errAppStopping, Status: http.StatusServiceUnavailable, Code: api.CodeAppStopping},
}, apiconv.ErrorMappings()...)
