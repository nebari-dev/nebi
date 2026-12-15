package server

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"

	"github.com/nebari-dev/nebi/internal/frontend/serverapp"
	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/ui"
)

// newUI builds the server UI's handler from the app in assets, or the one
// embedded in the binary when assets is nil. On an oidc server the page
// may send requests to the identity provider's origin, the issuer's, which
// it signs in at (https://github.com/nebari-dev/nebi/issues/742,
// assumption 41); on a dummy server it talks to its own origin only.
func newUI(assets fs.FS, s settings, logger *slog.Logger) (http.Handler, error) {
	if assets == nil {
		var err error
		if assets, err = serverapp.Assets(); err != nil {
			return nil, fmt.Errorf("loading the server UI: %w", err)
		}
	}
	var connect []string
	if auth := s.authOptions(); auth.Type == api.AuthOIDC {
		origin, err := ui.Origin(auth.IssuerURL)
		if err != nil {
			return nil, fmt.Errorf("auth.oidc_issuer_url: %w", err)
		}
		connect = append(connect, origin)
	}
	return ui.New(ui.Options{
		Assets:         assets,
		BasePath:       s.Server.BasePath,
		ConnectOrigins: connect,
		Logger:         logger,
	})
}

// route sends a request under <basePath>/api/v1, and any request outside
// the base path, to the API, which answers a path that is not one of its
// routes with a JSON 404 not_found; every other request gets the server UI,
// which serves the app for any path its router may have.
func route(basePath string, apiHandler, uiHandler http.Handler) http.Handler {
	apiPrefix := basePath + api.Prefix
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p := r.URL.Path
		underBase := basePath == "" || p == basePath || strings.HasPrefix(p, basePath+"/")
		if !underBase || p == apiPrefix || strings.HasPrefix(p, apiPrefix+"/") {
			apiHandler.ServeHTTP(w, r)
			return
		}
		uiHandler.ServeHTTP(w, r)
	})
}
