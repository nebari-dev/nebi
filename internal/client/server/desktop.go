package server

import (
	"context"
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// FolderPicker shows the operating system's folder dialog. The desktop app
// implements it with its native dialog; nebi-web has none, because the user
// brings their own browser. The client UI asks GET /capabilities whether to
// show its "choose folder" button.
type FolderPicker interface {
	// PickFolder shows the dialog and returns the absolute path of the
	// chosen folder, or "" with a nil error when the user cancels.
	PickFolder(ctx context.Context) (string, error)
}

// Window is the desktop app's window.
type Window interface {
	// Show brings the window to the front, unminimizing it if needed. A
	// second desktop app started for the same database calls it, through
	// POST /desktop/show-window, before it exits. While the window is still
	// opening, Show waits for it until ctx ends.
	Show(ctx context.Context) error
}

// pickFolder godoc
//
//	@Summary		Choose a folder with the native dialog
//	@Description	Shows the desktop app's native folder dialog and returns the chosen folder. Answers 204 when the user cancels, and 404 when this process has no folder picker (nebi-web); GET /capabilities tells which.
//	@Tags			desktop
//	@Produce		json
//	@Security		SessionToken
//	@Success		200	{object}	api.PickFolderResponse
//	@Success		204	"The user cancelled the dialog"
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"folder_picker_unavailable"
//	@Failure		503	{object}	api.ErrorResponse	"window_not_ready: the window has closed"
//	@Router			/desktop/pick-folder [post]
func (s *server) pickFolder(w http.ResponseWriter, r *http.Request) error {
	if s.opts.FolderPicker == nil {
		return &Error{Status: http.StatusNotFound, Code: api.CodeFolderPickerUnavailable,
			Message: "this process has no folder picker; only the desktop app has one"}
	}
	path, err := s.opts.FolderPicker.PickFolder(r.Context())
	if err != nil {
		return err
	}
	if path == "" {
		w.WriteHeader(http.StatusNoContent)
		return nil
	}
	writeJSON(w, http.StatusOK, api.PickFolderResponse{Path: path})
	return nil
}

// showWindow godoc
//
//	@Summary		Bring the desktop window to the front
//	@Description	Shows and raises the desktop app's window. A desktop app that starts while another one owns the same database calls it before it exits. While the window is still opening, the request waits for it. Answers 404 when this process has no window (nebi-web).
//	@Tags			desktop
//	@Security		SessionToken
//	@Success		204	"The window was raised"
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request authenticated by the session cookie from another origin"
//	@Failure		404	{object}	api.ErrorResponse	"window_unavailable"
//	@Failure		503	{object}	api.ErrorResponse	"window_not_ready: the window has closed, or the request ended before it opened"
//	@Router			/desktop/show-window [post]
func (s *server) showWindow(w http.ResponseWriter, r *http.Request) error {
	if s.opts.Window == nil {
		return &Error{Status: http.StatusNotFound, Code: api.CodeWindowUnavailable,
			Message: "this process has no window; only the desktop app has one"}
	}
	if err := s.opts.Window.Show(r.Context()); err != nil {
		return err
	}
	w.WriteHeader(http.StatusNoContent)
	return nil
}
