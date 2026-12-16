package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// Prefix is where the routes are, under the base path.
const Prefix = "/api/v1"

// ServerAPIVersion is the version of the API this build serves, as
// major.minor, which GET /version returns as api_version. It is the
// spec's info.version, and a test keeps the two equal. It follows the rule
// of ClientAPIVersion (internal/client/api/api.go): a part that adds
// endpoints raises the minor version; a change an older client cannot
// read raises the major version. Before the first release there is one
// exception: no released client reads this API, so a change an older
// client cannot read raises only the minor version. 1.1 is such a change,
// as it made owners Subjects, not UserRefs, and took none out of AuthType
// (https://github.com/nebari-dev/nebi/issues/742, assumption 23).
const ServerAPIVersion = "1.1"

// DefaultBodyLimit is the largest request body when Options.BodyLimit is
// zero: 20 MiB, the default of limits.request_body_bytes.
const DefaultBodyLimit int64 = 20 << 20

// AuthType is how the server authenticates (auth.type).
type AuthType string

// The authentication types.
const (
	// AuthOIDC: a request carries an access token of the identity
	// provider. The default.
	AuthOIDC AuthType = "oidc"
	// AuthDummy: a request carries any JWT with a user claim, which is
	// believed without verifying anything. For development and testing
	// only (https://github.com/nebari-dev/nebi/issues/744).
	AuthDummy AuthType = "dummy"
)

// DefaultScopes are the scopes GET /auth/config tells a client to request
// when AuthOptions.Scopes is empty.
var DefaultScopes = []string{"openid", "profile", "email"}

// AuthOptions say how the server authenticates (the auth.* keys).
type AuthOptions struct {
	// Type is AuthOIDC or AuthDummy. Empty means AuthOIDC.
	Type AuthType
	// IssuerURL is the identity provider's issuer
	// (auth.oidc_issuer_url). Required for AuthOIDC.
	IssuerURL string
	// DiscoveryURL, when set, is where the provider's configuration is
	// fetched (auth.oidc_discovery_url), for a provider the server reaches
	// under another host name than users do. Tokens are still checked
	// against IssuerURL.
	DiscoveryURL string
	// ClientID is the audience a token must have (auth.oidc_client_id).
	// Required for AuthOIDC.
	ClientID string
	// Scopes are the scopes a client requests (auth.oidc_scopes). Empty
	// means DefaultScopes.
	Scopes []string
	// DiscoveryRetry is the first wait after a failed discovery, doubled
	// after each failure up to 30 seconds. Zero means 2 seconds.
	DiscoveryRetry time.Duration
	// HTTPClient talks to the identity provider. Nil means a client with
	// a 10 second timeout.
	HTTPClient *http.Client
}

// BuildInfo is what GET /version says about the build.
type BuildInfo struct {
	// Version is the release, or empty for "dev".
	Version string
	// Commit is the commit the build is from, or empty.
	Commit string
}

// Options configure a Server. The composition root fills them from its
// configuration: this package reads no environment variable and no
// configuration file.
type Options struct {
	// Core is the server's data and rules. Required.
	Core *core.Service
	Auth AuthOptions
	// BasePath is server.base_path, for a server behind a prefix, such as
	// "/nebi". Every route is under BasePath + Prefix. Empty means none.
	BasePath string
	// BodyLimit is the largest request body, in bytes
	// (limits.request_body_bytes). Zero means DefaultBodyLimit.
	BodyLimit int64
	Build     BuildInfo
	// Logger gets the request log and the errors. Nil means slog.Default().
	Logger *slog.Logger
	// Now is the server's clock, the one core uses: it decides when a
	// token has expired and when its claims are applied again. Nil means
	// time.Now.
	Now func() time.Time
}

// Server is the HTTP side of the team server: an http.Handler that serves
// every route of openapi.yaml under the base path, with the middleware of
// https://github.com/nebari-dev/nebi/issues/737.
//
// Call Start before serving and Stop after: with AuthOIDC, Start runs the
// identity provider's discovery in the background, and until it has
// succeeded every authenticated request is a 503
// identity_provider_unavailable.
type Server struct {
	handler   http.Handler
	router    *router
	auth      authenticator
	authType  AuthType
	logger    *slog.Logger
	errors    errorWriter
	bodyLimit int64

	startOnce sync.Once
	cancel    context.CancelFunc
	done      chan struct{}
}

// New builds the server. It fails when the options are not valid, or when
// the generated code does not match openapi.yaml.
func New(opts Options) (*Server, error) {
	if opts.Core == nil {
		return nil, errors.New("api: Options.Core is required")
	}
	auth := opts.Auth
	if auth.Type == "" {
		auth.Type = AuthOIDC
	}
	switch auth.Type {
	case AuthOIDC:
		if auth.IssuerURL == "" || auth.ClientID == "" {
			return nil, errors.New("api: auth.type oidc needs auth.oidc_issuer_url and auth.oidc_client_id")
		}
		if len(auth.Scopes) == 0 {
			auth.Scopes = slices.Clone(DefaultScopes)
		}
	case AuthDummy:
	default:
		return nil, fmt.Errorf("api: auth.type %q is not oidc or dummy", auth.Type)
	}
	basePath, err := CleanBasePath(opts.BasePath)
	if err != nil {
		return nil, fmt.Errorf("api: %w", err)
	}
	if opts.BodyLimit < 0 {
		return nil, fmt.Errorf("api: the body limit %d is negative", opts.BodyLimit)
	}
	s := &Server{
		authType:  auth.Type,
		logger:    opts.Logger,
		bodyLimit: opts.BodyLimit,
	}
	if s.logger == nil {
		s.logger = slog.Default()
	}
	if s.bodyLimit == 0 {
		s.bodyLimit = DefaultBodyLimit
	}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	s.errors = errorWriter{logger: s.logger}
	if auth.Type == AuthDummy {
		s.auth = newDummyAuth(opts.Core, now, s.logger)
	} else {
		s.auth = newOIDCAuth(auth, opts.Core, now, s.logger)
	}

	prefix := basePath + Prefix
	ops, err := specOperations(OpenAPISpec, prefix)
	if err != nil {
		return nil, err
	}
	rules, err := specBodyRules()
	if err != nil {
		return nil, err
	}
	h := &handlers{core: opts.Core, auth: auth, build: opts.Build}
	strict := apigen.NewStrictHandlerWithOptions(h, []apigen.StrictMiddlewareFunc{checkBodies(rules)}, apigen.StrictHTTPServerOptions{
		RequestErrorHandlerFunc:  s.errors.requestError,
		ResponseErrorHandlerFunc: s.errors.write,
	})
	if s.router, err = newRouter(strict, ops, prefix, s.errors); err != nil {
		return nil, err
	}
	var handler http.Handler = s.router
	chain := s.chain()
	for i := len(chain) - 1; i >= 0; i-- {
		handler = chain[i].wrap(handler)
	}
	s.handler = handler
	return s, nil
}

// CleanBasePath returns the base path with one leading "/" and no
// trailing one, or "" for none. Space around it and the slashes at its
// ends are dropped, so "nebi", "/nebi" and "/nebi/" are the same. Each
// segment must be made of letters, digits and "-", ".", "_" and "~" (the
// characters a URL never escapes), and must not be empty, "." or "..":
// anything else could be pattern syntax of http.ServeMux, which panics on
// a pattern it cannot parse or that can never match, or a path a request
// never has once cleaned. The composition root checks
// server.base_path with it before it opens the database.
func CleanBasePath(p string) (string, error) {
	trimmed := strings.Trim(strings.TrimSpace(p), "/")
	if trimmed == "" {
		return "", nil
	}
	for seg := range strings.SplitSeq(trimmed, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.IndexFunc(seg, notPathChar) >= 0 {
			return "", fmt.Errorf("the base path %q is not a plain path: each segment must be letters, digits, '-', '.', '_' or '~', and not empty, '.' or '..'", p)
		}
	}
	return "/" + trimmed, nil
}

// notPathChar says whether r may not be in a segment of the base path.
func notPathChar(r rune) bool {
	switch {
	case 'a' <= r && r <= 'z', 'A' <= r && r <= 'Z', '0' <= r && r <= '9':
		return false
	}
	return !strings.ContainsRune("-._~", r)
}

// ServeHTTP serves a request.
func (s *Server) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.handler.ServeHTTP(w, r)
}

// Start starts what the server runs in the background until ctx is done
// or Stop is called: with AuthOIDC, the identity provider's discovery,
// retried until it succeeds; ctx must live as long as the server, as the
// provider's keys are fetched with it later. With AuthDummy it logs a
// warning that the server believes any token, at the error level, so that
// no log.level hides it: it is the only sign of a dummy server
// (https://github.com/nebari-dev/nebi/issues/744, assumption 13). Calls
// after the first do nothing.
func (s *Server) Start(ctx context.Context) {
	s.startOnce.Do(func() {
		if s.authType == AuthDummy {
			s.logger.Log(ctx, slog.LevelError, "auth.type is dummy: tokens are not verified, so anyone who can reach the server "+
				"can act as any user, admins included; use it for development and testing only, never for a deployment")
		}
		ctx, s.cancel = context.WithCancel(ctx)
		s.done = make(chan struct{})
		go func() {
			defer close(s.done)
			s.auth.start(ctx)
		}()
	})
}

// Stop stops what Start started and waits for it. It does not stop
// requests in flight: the http.Server that serves the handler does that.
func (s *Server) Stop() {
	s.startOnce.Do(func() {}) // a Start after Stop does nothing
	if s.cancel != nil {
		s.cancel()
		<-s.done
	}
}

// TokenEndpoint is the token_endpoint of the identity provider's
// discovery document, which the server UI's page sends its sign-in code
// and refresh token to: empty with AuthDummy, and with AuthOIDC until
// discovery has succeeded, after which it does not change. The document
// read is the one at DiscoveryURL when that is set.
func (s *Server) TokenEndpoint() string {
	if a, ok := s.auth.(*oidcAuth); ok {
		if e := a.tokenEndpoint.Load(); e != nil {
			return *e
		}
	}
	return ""
}

// Ready says whether the server can authenticate requests: always with
// AuthDummy, and with AuthOIDC once discovery has succeeded.
func (s *Server) Ready() bool {
	if a, ok := s.auth.(*oidcAuth); ok {
		return a.verifier.Load() != nil
	}
	return true
}
