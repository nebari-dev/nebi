package server

import (
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"strings"
	"sync"

	"github.com/nebari-dev/nebi/internal/frontend/serverapp"
	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/ui"
)

// newUI builds the server UI's handler from the app in assets, or the one
// embedded in the binary when assets is nil.
//
// On an oidc server the page signs in at the identity provider
// (https://github.com/nebari-dev/nebi/issues/742, assumption 41) with
// oidc-client-ts, which sends requests to two places: the issuer, for the
// discovery document, and the document's token_endpoint, for the code
// and the refresh token. It is set up to call nothing else (no userinfo,
// no revocation, and the end of a session is a navigation). So the page
// may send requests to the issuer's origin from the start, and to the
// token endpoint's once the server has read the provider's discovery
// document, which tokenEndpoint returns, empty until then. A provider
// such as Google has its token endpoint on another origin than its
// issuer. On a dummy server the page talks to its own origin only.
func newUI(assets fs.FS, s settings, tokenEndpoint func() string, logger *slog.Logger) (http.Handler, error) {
	if assets == nil {
		var err error
		if assets, err = serverapp.Assets(); err != nil {
			return nil, fmt.Errorf("loading the server UI: %w", err)
		}
	}
	var connect []string
	var late func() []string
	if auth := s.authOptions(); auth.Type == api.AuthOIDC {
		origin, err := ui.Origin(auth.IssuerURL)
		if err != nil {
			return nil, fmt.Errorf("auth.oidc_issuer_url: %w", err)
		}
		connect = append(connect, origin)
		late = tokenEndpointOrigin(tokenEndpoint, logger)
	}
	return ui.New(ui.Options{
		Assets:             assets,
		BasePath:           s.Server.BasePath,
		ConnectOrigins:     connect,
		LateConnectOrigins: late,
		Logger:             logger,
	})
}

// tokenEndpointOrigin returns, for ui.Options.LateConnectOrigins, the
// origin of the token endpoint that endpoint returns, or nothing while it
// returns "". The endpoint does not change once known, so its origin is
// worked out once; one that is not an http or https URL is left out, with
// a warning, as the page cannot sign in.
func tokenEndpointOrigin(endpoint func() string, logger *slog.Logger) func() []string {
	var (
		once    sync.Once
		origins []string
	)
	return func() []string {
		e := endpoint()
		if e == "" {
			return nil
		}
		once.Do(func() {
			o, err := ui.Origin(e)
			if err != nil {
				logger.Warn("the server UI cannot sign in: the identity provider's token_endpoint is not an http or https URL",
					"token_endpoint", e, "error", err)
				return
			}
			origins = []string{o}
		})
		return origins
	}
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
