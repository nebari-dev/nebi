package server

import (
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkexec "github.com/nebari-dev/nebi/internal/client/sdk/exec"
)

// getVersion godoc
//
//	@Summary		Get the version of the serving process
//	@Description	Returns the nebi version, the client API version and the runtime mode. It is the only route that needs no session token, and it returns nothing secret.
//	@Tags			system
//	@Produce		json
//	@Success		200	{object}	api.VersionResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host"
//	@Router			/version [get]
func (s *server) getVersion(w http.ResponseWriter, _ *http.Request) error {
	writeJSON(w, http.StatusOK, api.VersionResponse{
		NebiVersion:      s.opts.Version.NebiVersion,
		Commit:           s.opts.Version.Commit,
		ClientAPIVersion: api.ClientAPIVersion,
		Mode:             api.ModeLocal,
	})
	return nil
}

// getCapabilities godoc
//
//	@Summary		Get the capabilities of the serving process
//	@Description	Reports what this process can do beyond the common API, such as showing a native folder dialog or saving a download through a native save dialog, so a client knows which controls to show, the origins allowed to frame the client UI when nebi-web is embedded behind a host's proxy, and this machine's pixi platform.
//	@Tags			system
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.CapabilitiesResponse
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Router			/capabilities [get]
func (s *server) getCapabilities(w http.ResponseWriter, _ *http.Request) error {
	origins := append([]string{}, s.opts.AllowedOrigins...)
	writeJSON(w, http.StatusOK, api.CapabilitiesResponse{
		FolderPicker:   s.opts.FolderPicker != nil,
		SaveFile:       s.opts.FileSaver != nil,
		AllowedOrigins: origins,
		Platform:       sdkexec.Platform(),
	})
	return nil
}
