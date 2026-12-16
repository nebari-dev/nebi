// Package server serves the client REST API whose contract is
// internal/client/api (issue #680).
//
// New builds the handler from its dependencies. It opens no database,
// starts no job runner and listens on nothing; the composition roots
// (internal/client/web and internal/client/desktop, through
// internal/client/boot) own those. The app passes in what only it has
// through Options: its VersionInfo, and, for the desktop app, a
// FolderPicker, a FileSaver and a Window. Guard protects the handler on a loopback
// listener: it checks the Host header, the session token, Origin and
// Sec-Fetch-Site, and, for nebi-web embedded behind a host's proxy, serves
// under a base path (Embedding).
//
// Every route is listed in routes, and every SDK error the handlers return
// in errorTable, both in routes.go. Every error response has the body
// api.ErrorResponse describes.
package server

import (
	"errors"
	"log/slog"
	"net/http"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// VersionInfo is the build information GET /version reports.
type VersionInfo struct {
	// NebiVersion is the nebi release, such as "0.15.0" or "dev". Required.
	NebiVersion string
	// Commit is the git commit the binary was built from. Optional.
	Commit string
}

// Options are the dependencies of the client API handler.
type Options struct {
	// Service is the local project SDK. Required.
	Service *local.Service
	// Jobs is the job runner the Service submits to. Required.
	Jobs *jobs.Memory
	// Registries is the registry SDK, over the same database and project
	// SDK.
	// Required.
	Registries *registry.Service
	// Server is the server SDK: the connection to a nebi server, over the
	// same database and project SDK. Required.
	Server *sdkserver.Service
	// Logger receives server errors. Nil means slog.Default().
	Logger *slog.Logger
	// Version is reported by GET /version. NebiVersion is required.
	Version VersionInfo
	// FolderPicker shows a native folder dialog. Only the desktop app has
	// one; nil means POST /desktop/pick-folder answers 404 and
	// GET /capabilities reports folder_picker false.
	FolderPicker FolderPicker
	// FileSaver shows a native save dialog. Only the desktop app has one;
	// nil means POST /desktop/save-file answers 404 and GET /capabilities
	// reports save_file false.
	FileSaver FileSaver
	// Window is the desktop app's window. Only the desktop app has one; nil
	// means POST /desktop/show-window answers 404.
	Window Window
	// AllowedOrigins are the allowed origins of nebi-web's Embedding, as
	// Guard.AllowedOrigins returns them, for GET /capabilities. Empty for
	// the desktop app and for nebi-web without embedding.
	AllowedOrigins []string
}

// New returns the client API handler. It serves /api/v1 and answers every
// other path with a 404 in the API's error format. It does not check the
// session token: the desktop app's own window reaches it in-process, and a
// loopback listener wraps it with Guard.RequireToken.
func New(opts Options) (http.Handler, error) {
	switch {
	case opts.Service == nil:
		return nil, errors.New("server: Options.Service is required")
	case opts.Jobs == nil:
		return nil, errors.New("server: Options.Jobs is required")
	case opts.Registries == nil:
		return nil, errors.New("server: Options.Registries is required")
	case opts.Server == nil:
		return nil, errors.New("server: Options.Server is required")
	case opts.Version.NebiVersion == "":
		return nil, errors.New("server: Options.Version.NebiVersion is required")
	}
	if opts.Logger == nil {
		opts.Logger = slog.Default()
	}
	s := &server{opts: opts}
	r := newRouter(opts.Logger, newErrorMap(errorTable))
	s.routes(r)
	return r, nil
}

// server holds what the handlers need. Each handler is a method on it.
type server struct {
	opts Options
}
