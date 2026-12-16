// Package servertest starts the reworked team server in-process, for
// tests of its handlers and of the code that calls it, such as the client
// SDK. It is the real server: internal/server/api over internal/server/core,
// on a new, empty database of one driver from coretest, signing in with
// internal/auth/authtest as its identity provider. Test code only.
//
//	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
//		t.Parallel()
//		srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
//		token := srv.Token("alice", "admins") // alice, in the group admins
//		req, _ := http.NewRequest(http.MethodGet, srv.BaseURL+"/auth/me", nil)
//		req.Header.Set("Authorization", "Bearer "+token)
//		resp, err := srv.Client().Do(req)
//		...
//	})
//
// A client is given BaseURL, which has the base path and /api/v1. Core and
// DB reach the data directly, to set up rows with coretest's fixtures or to
// check what a request changed. Clock is the clock the server and core
// share: advance it to pass the five-minute rules. IdP issues tokens for
// any identity (TokenFor) and runs the device flow, for a client test that
// signs in. With Options.Dummy the server runs with auth.type dummy and
// has no IdP: DummyToken (or Token) makes the token of a named user.
//
// Everything is stopped and removed when the test ends.
package servertest

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// ClientID is the client ID of the identity provider's tokens and the
// audience the server takes.
const ClientID = "nebi"

// Options configure the server Start starts.
type Options struct {
	// Dummy starts the server with auth.type dummy: a request carries any
	// JWT with a user claim, which is not verified, and there is no IdP.
	Dummy bool
	// AdminGroups are the groups whose members are admins
	// (auth.oidc_admin_groups).
	AdminGroups []string
	// BasePath is server.base_path, such as "/nebi". Empty means none.
	BasePath string
	// BodyLimit is the largest request body. Zero means the default.
	BodyLimit int64
	// Clock is the clock of the server and core. Nil means a new
	// coretest.Clock at the time Start is called; it does not move unless
	// the test advances it.
	Clock *coretest.Clock
	// Configure, when set, changes the options of the HTTP layer before the
	// server is built, for a test that needs one Start does not offer.
	Configure func(*api.Options)
	// NoWait makes Start return without waiting for the server to reach
	// the identity provider.
	NoWait bool
}

// Server is a running server.
type Server struct {
	// URL is the root of the HTTP server, without the base path.
	URL string
	// BaseURL is URL, the base path and /api/v1: what a client is given.
	BaseURL string
	// Core and DB are the server's data, for a test to set up rows and to
	// check them.
	Core *core.Service
	DB   *gorm.DB
	// API is the HTTP layer.
	API *api.Server
	// IdP is the identity provider. Nil with Options.Dummy.
	IdP *authtest.Server
	// Clock is the clock of the server and core.
	Clock *coretest.Clock
	// HTTP is the HTTP server.
	HTTP *httptest.Server

	logs *syncBuffer
}

// Start starts a server on a new database of d's driver, and stops it when
// the test ends. With OIDC it waits until the server has reached the
// identity provider, unless Options.NoWait is set.
func Start(t testing.TB, d coretest.Database, opts Options) *Server {
	t.Helper()
	clock := opts.Clock
	if clock == nil {
		// The server stores and answers times to the microsecond, so the
		// clock starts on one: tests compare an answer with Clock.Now(),
		// and a system clock with nanoseconds (Linux) would never match.
		clock = coretest.NewClock(time.Now().UTC().Truncate(time.Microsecond))
	}
	svc, db := d.Service(t, core.Options{
		Now:         clock.Now,
		AdminGroups: opts.AdminGroups,
	})
	s := &Server{Core: svc, DB: db, Clock: clock, logs: &syncBuffer{}}

	apiOpts := api.Options{
		Core:      svc,
		BasePath:  opts.BasePath,
		BodyLimit: opts.BodyLimit,
		Build:     api.BuildInfo{Version: "v0.0.0-test", Commit: "servertest"},
		Logger:    slog.New(slog.NewJSONHandler(s.logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		Now:       clock.Now,
	}
	if opts.Dummy {
		apiOpts.Auth = api.AuthOptions{Type: api.AuthDummy}
	} else {
		idp, err := authtest.NewServer(ClientID)
		if err != nil {
			t.Fatalf("starting the identity provider: %v", err)
		}
		t.Cleanup(idp.Close)
		// Tokens outlive the tests' clock moves of five minutes and more.
		idp.TokenTTL = 24 * time.Hour
		s.IdP = idp
		apiOpts.Auth = api.AuthOptions{
			Type:           api.AuthOIDC,
			IssuerURL:      idp.URL,
			ClientID:       ClientID,
			DiscoveryRetry: 10 * time.Millisecond,
		}
	}
	if opts.Configure != nil {
		opts.Configure(&apiOpts)
	}
	srv, err := api.New(apiOpts)
	if err != nil {
		t.Fatalf("api.New: %v", err)
	}
	s.API = srv
	srv.Start(context.Background())
	t.Cleanup(srv.Stop)

	s.HTTP = httptest.NewServer(srv)
	t.Cleanup(s.HTTP.Close)
	s.URL = s.HTTP.URL
	s.BaseURL = s.URL + strings.TrimSuffix(cleanPrefix(opts.BasePath), "/") + api.Prefix

	if !opts.NoWait {
		deadline := time.Now().Add(10 * time.Second)
		for !srv.Ready() {
			if time.Now().After(deadline) {
				t.Fatalf("the server did not reach its identity provider within 10s; logs:\n%s", s.Logs())
			}
			time.Sleep(5 * time.Millisecond)
		}
	}
	return s
}

func cleanPrefix(basePath string) string {
	p := strings.Trim(basePath, "/")
	if p == "" {
		return ""
	}
	return "/" + p
}

// Identity is the identity Token gives username: subject "sub-<username>"
// and a verified email "<username>@example.com".
func Identity(username string, groups ...string) authtest.Identity {
	return authtest.Identity{
		Subject:       "sub-" + username,
		Username:      username,
		Email:         username + "@example.com",
		EmailVerified: true,
		Groups:        groups,
	}
}

// Token returns a valid access token for the user with the username, a
// member of the groups: on an OIDC server one of the IdP, as Identity
// makes it, and with Options.Dummy a dummy token, as DummyToken makes it.
// The first request with it creates the user.
func (s *Server) Token(username string, groups ...string) string {
	if s.IdP == nil {
		return DummyToken(username, groups...)
	}
	return s.TokenFor(Identity(username, groups...))
}

// TokenFor returns a valid access token of the IdP for id. It panics with
// Options.Dummy.
func (s *Server) TokenFor(id authtest.Identity) string {
	if s.IdP == nil {
		panic("servertest: a dummy server has no identity provider: use DummyToken")
	}
	return s.IdP.Token(id)
}

// DummyToken returns the token of the user with the username, a member of
// the groups, for a server with auth.type dummy, as api.DummyClaims reads
// it: an unsigned JWT whose header is {"alg":"none"}, whose payload is
// {"user": username, "groups": groups}, with no groups claim when there
// are no groups, and whose third part is empty. The token is no secret.
func DummyToken(username string, groups ...string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims := struct {
		User   string   `json:"user"`
		Groups []string `json:"groups,omitempty"`
	}{User: username, Groups: groups}
	payload, _ := json.Marshal(claims) // a string and strings always marshal
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
}

// Client returns an HTTP client for the server.
func (s *Server) Client() *http.Client {
	return s.HTTP.Client()
}

// Logs returns what the server has logged, one JSON object per line, at
// debug level and above.
func (s *Server) Logs() string {
	return s.logs.String()
}

// syncBuffer is a buffer safe for concurrent use.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
