// Package server is the client SDK for the nebi server this machine is
// connected to (https://github.com/nebari-dev/nebi/issues/734): the one
// connection, its tokens and every call the client makes to a nebi server;
// and what this machine knows about the server projects its local projects
// are linked to (https://github.com/nebari-dev/nebi/issues/733): the links,
// the copy of each server's line with its tags and publication records,
// the refresh that updates the copy, and the sync state and tag state
// computed from it (link.go, refresh.go, sync.go), the push of a
// project's versions, tags and publication records (push.go), the pull of
// a project's versions and tags (pull.go), the rebase and the reset to the
// server (rebase.go, reset.go), the automatic pull that refreshes the
// linked projects on a timer (run.go), the copy of the server project
// list (projects.go), and the import of a server project as a new local
// project (import.go).
//
// Every call to a nebi server goes through the client generated from
// internal/server/api/openapi.yaml, in the subpackage serverapi, over an
// HTTP client that adds the stored token, refreshes it and keeps the
// connection's AuthExpired and UnreachableSince up to date (see
// Service.connected). No call to a server is written by hand.
//
// internal/client/server, the client API's HTTP server, has the same
// package name. A file that imports both imports this package as
// sdkserver:
//
//	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
//
// The package reads no environment variable. The composition roots open
// the secret store and pass it in, as they do for sdk/registry.
package server

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"gorm.io/gorm"
)

// AuthKind is how the client authenticates to the server.
type AuthKind string

const (
	// AuthDummy: a server with auth.type dummy, for development and
	// testing (https://github.com/nebari-dev/nebi/issues/744). The client
	// makes an unsigned token for the connection's DummyUser and
	// DummyGroups for each request. The token is no secret, so nothing is
	// kept in the secret store.
	AuthDummy AuthKind = "dummy"
	// AuthSignIn: device sign-in, with a refresh token.
	AuthSignIn AuthKind = "oidc"
	// AuthToken: an access token the caller passed in. nebi cannot
	// refresh it at the identity provider; it is replaced only by a new
	// one from Options.TokenSource, when there is one.
	AuthToken AuthKind = "token"
)

// Connection is the server this machine is connected to. There is at most
// one row. It holds no token: the tokens are in the secret store, under
// secrets.ServerAccessKey and secrets.ServerRefreshKey of its ID, except
// the one of an AuthDummy connection, which is made from DummyUser and
// DummyGroups for each request.
type Connection struct {
	ID uuid.UUID `gorm:"type:text;primaryKey" json:"id"`
	// URL is the server's base URL: scheme, host, optional port and
	// optional path, with no trailing slash.
	URL  string   `gorm:"not null" json:"url"`
	Auth AuthKind `gorm:"not null" json:"auth"`
	// UserID, Username and Email are who the server's /auth/me says the
	// client is, as of VerifiedAt. UserID is the user's ID on the server,
	// the only safe key for a user: compare it with the IDs of the users
	// the server returns, never a username.
	UserID   string `gorm:"type:text" json:"user_id"`
	Username string `json:"username"`
	Email    string `json:"email"`
	// DummyUser and DummyGroups are the user and groups claims of the
	// token an AuthDummy connection sends. Empty for any other kind.
	DummyUser   string   `json:"dummy_user,omitempty"`
	DummyGroups []string `gorm:"serializer:json" json:"dummy_groups,omitempty"`
	// IssuerURL and ClientID are the identity provider settings the server
	// published when the user signed in. They are needed to refresh.
	// Empty unless Auth is AuthSignIn.
	IssuerURL string `json:"-"`
	ClientID  string `json:"-"`
	// TokenExpiry is when the stored access token expires, when known.
	TokenExpiry *time.Time `json:"token_expiry,omitempty"`
	// AuthExpired is set when the server refused the stored credentials
	// and they could not be refreshed. The user has to sign in again.
	AuthExpired bool `gorm:"not null" json:"auth_expired"`
	// UnreachableSince is set by a call that could not reach the server
	// and cleared by the next call the server answers.
	UnreachableSince *time.Time `json:"unreachable_since,omitempty"`
	// ProjectsSyncedAt is when the read of the stored server project list
	// began, by this machine's clock. Nil until the first refresh. It is
	// shown as "last synced" and nothing else: a clock that is set back
	// would put a later read before an earlier one, so the order of the
	// writes to the copy is ProjectsRevision's.
	ProjectsSyncedAt *time.Time `json:"projects_synced_at,omitempty"`
	// ProjectsRevision counts the writes to the copy of the server project
	// list under this connection: each refresh that stores the list and
	// each GetServerProject that writes a row adds one, in the transaction
	// that writes (see "Writing the copy of the list" in projects.go).
	ProjectsRevision int64     `gorm:"not null;default:0" json:"-"`
	ConnectedAt      time.Time `json:"connected_at"`
	VerifiedAt       time.Time `json:"verified_at"`
}

// TableName keeps the client table apart from the server's tables.
func (Connection) TableName() string { return "client_server_connections" }

// SignedInAs is who the connection is signed in as, for "Signed in as" and
// the client API's signed_in_as: Email when the server returned one,
// Username otherwise.
func (c *Connection) SignedInAs() string {
	if c.Email != "" {
		return c.Email
	}
	return c.Username
}

// Migrate creates the tables of the connection, the copy of the server
// project list, the links and the copies of the servers' lines when they
// are missing. It is idempotent.
func Migrate(db *gorm.DB) error {
	for _, model := range []any{&Connection{}, &ServerProject{}, &ProjectLink{}, &ServerVersion{}, &ServerTag{}, &ServerPublication{}} {
		if db.Migrator().HasTable(model) {
			continue
		}
		if err := db.Migrator().CreateTable(model); err != nil {
			return fmt.Errorf("migrating client server tables: %w", err)
		}
	}
	return nil
}

// Options configures a Service. DB and Secrets are required.
type Options struct {
	// DB is the client database, opened by setup.OpenDatabase: on SQLite
	// every transaction begins with the write lock (BEGIN IMMEDIATE), so a
	// transaction that reads and then writes waits for another writer
	// instead of failing with SQLITE_BUSY.
	DB *gorm.DB
	// Local is the project SDK over the same database. The sync state
	// reads the project's versions through it, and an import creates its
	// project through it. Nothing in the connection needs it, so a service
	// that only connects may leave it nil; GetSync, ListVersions and
	// Refresh then fail. sdk/local does not import this package.
	Local *local.Service
	// Secrets keeps the connection's tokens, under secrets.ServerAccessKey
	// and secrets.ServerRefreshKey of the connection's ID. The composition
	// roots pass the store secrets.OpenLazily opens; tests pass a
	// secrets.MemoryStore.
	Secrets secrets.Store
	// HTTPClient is used for every call to the server and the identity
	// provider. Nil uses a client that waits at most a minute for the
	// headers of a response, and DefaultHTTPTimeout for a whole request.
	//
	// The service uses copies of it with redirect policies of its own, and
	// never changes it: a call to the server follows no redirect, so its
	// token never goes anywhere else, and a call to the identity provider
	// follows only the redirects of a GET (see providerRedirect).
	HTTPClient *http.Client
	// Now is the clock. Nil uses time.Now.
	Now func() time.Time
	// Publications returns the project's publications that are in state
	// "published" on this machine. The composition roots fill it from
	// sdk/registry, so this package does not import that package. Nil
	// means the machine has none.
	Publications func(ctx context.Context, projectID uuid.UUID) ([]PublishedRef, error)
	// Logger receives what Run cannot return: the errors of its refreshes
	// and pull submissions, and the pull jobs it submits. Nil discards
	// them.
	Logger *slog.Logger
	// TokenSource returns a new access token for the connected server,
	// for the user the connection is for. It is for a host that signs
	// the user in itself and hands nebi the token, such as JupyterHub
	// (the composition roots fill it from NEBI_SERVER_TOKEN_HELPER). With
	// it, an AuthToken connection asks for a new token when its token is
	// about to expire or the server refuses it, as an AuthSignIn
	// connection asks the identity provider. Nil means an AuthToken
	// connection keeps the token it was made with.
	TokenSource func(ctx context.Context) (string, error)
}

// PublishedRef is one reference a version is published under on this
// machine.
type PublishedRef struct {
	VersionID  string
	Host       string
	Repository string
	Tag        string
	Digest     string
}

// DefaultHTTPTimeout is the limit on a whole request, the reading of its
// response included, of the HTTP client a Service uses when
// Options.HTTPClient is nil. It is generous, for the bodies of several
// MiB a push sends and a pull reads over slow links: a request that runs out
// of time counts as an unreachable server. A server that does not start
// to answer is caught sooner, by defaultResponseHeaderTimeout.
const DefaultHTTPTimeout = 15 * time.Minute

// defaultResponseHeaderTimeout is how long the default HTTP client waits
// for the headers of a response once the request, its body included, is
// sent.
const defaultResponseHeaderTimeout = time.Minute

// defaultHTTPClient is the HTTP client of a Service when
// Options.HTTPClient is nil: http.DefaultTransport's settings (proxy from
// the environment, dial and TLS handshake timeouts), a limit on the wait
// for a response's headers, and DefaultHTTPTimeout for a whole request.
func defaultHTTPClient() *http.Client {
	var transport *http.Transport
	if t, ok := http.DefaultTransport.(*http.Transport); ok {
		transport = t.Clone()
	} else {
		transport = &http.Transport{Proxy: http.ProxyFromEnvironment}
	}
	transport.ResponseHeaderTimeout = defaultResponseHeaderTimeout
	return &http.Client{Transport: transport, Timeout: DefaultHTTPTimeout}
}

// Service is the server SDK.
type Service struct {
	db      *gorm.DB
	local   *local.Service
	secrets secrets.Store
	// http is for the calls to a nebi server, and follows no redirect.
	http *http.Client
	// providerHTTP is for the calls to an identity provider.
	providerHTTP *http.Client
	now          func() time.Time
	// publications is Options.Publications.
	publications func(ctx context.Context, projectID uuid.UUID) ([]PublishedRef, error)
	// tokenSource is Options.TokenSource.
	tokenSource func(ctx context.Context) (string, error)

	// maxResponseBytes caps the body of every response from a server.
	maxResponseBytes int64
	// listBounds caps one read of a list: maxListPages and
	// maxListEntries. Tests lower them.
	listBounds struct{ pages, entries int }
	// projectListBytes caps the bytes of the pages one refresh of the
	// server project list reads: maxProjectListBytes. Tests lower it.
	projectListBytes int64
	// projectsMu makes the refreshes of the server project list in this
	// process wait for each other, so they do not make each other read
	// the server again (see "Writing the copy of the list" in
	// projects.go); across processes, the claim of ProjectsRevision keeps
	// them right.
	projectsMu ctxMutex

	// connMu serializes the operations that write the connection row and
	// its tokens: connecting, a sign-in that stores its connection, and
	// disconnecting.
	connMu ctxMutex
	// orphans are the IDs of connections that are not stored and whose
	// tokens the secret store could not delete. connMu guards it; the next
	// Connect, sign-in or Disconnect of this process deletes them.
	orphans map[uuid.UUID]bool

	// credMu guards cred, the credentials in memory, and retired. It is
	// never held across a network call: a refresh runs without it, and
	// takes it again to keep and save what the identity provider issued
	// (see Service.token). It is held while the tokens of cred are saved,
	// and while a disconnect deletes them, so the two exclude each other.
	credMu ctxMutex
	cred   *credentials
	// retired are the IDs of connections this process replaced or
	// removed. Their credentials are never loaded again, so a request that
	// read the old row before it was replaced cannot bring them back.
	retired map[uuid.UUID]bool

	// stateMu guards state, and is held while it is written to the row.
	stateMu sync.Mutex
	state   *connState

	// signInMu guards signIn, the one pending sign-in.
	signInMu sync.Mutex
	signIn   *pendingSignIn

	// linkLocks holds a ctxMutex per link ID, taken by a refresh of the
	// link (see lockLink). Entries are never removed: there is one per
	// link this process refreshed.
	linkLocks sync.Map

	// The two seams of the server project list (projects.go): the
	// connection empties the copy in the transaction that replaces or
	// removes it, and a connect and a first push refresh it. New sets them
	// to the methods emptyProjectCopy and refreshProjectsAfterConnect; they
	// are fields only so tests can see when they run.
	emptyProjects   func(tx *gorm.DB) error
	refreshProjects func(ctx context.Context) error

	// Run's state (run.go): running is set while Run runs; wake makes it
	// start a round at once; runInterval and runMaxInterval are its waits,
	// and after its timer (time.After). Tests replace the last three.
	running        atomic.Bool
	wake           chan struct{}
	runInterval    time.Duration
	runMaxInterval time.Duration
	after          func(time.Duration) <-chan time.Time
	logger         *slog.Logger

	// pulled, when set, runs in a pull job after each version it records,
	// with the job's context. It is nil outside tests, which use it to
	// cancel a pull between two versions.
	pulled func(ctx context.Context, versionID string)
	// beforeStep, when set, runs in a rebase or reset job with the job's
	// context and the stage it is about to start ("rebase",
	// "delete_versions", and "pull_versions" after a reset's delete), after
	// the job read what to do. It is nil outside
	// tests, which use it to change the project, the copy or the server
	// between that read and the write.
	beforeStep func(ctx context.Context, stage string)
}

// New returns a Service. Its tables must exist; see Migrate.
func New(opts Options) (*Service, error) {
	switch {
	case opts.DB == nil:
		return nil, errors.New("server: Options.DB is required")
	case opts.Secrets == nil:
		return nil, errors.New("server: Options.Secrets is required")
	}
	base := opts.HTTPClient
	if base == nil {
		base = defaultHTTPClient()
	}
	serverClient, providerClient := *base, *base
	serverClient.CheckRedirect = refuseRedirect
	providerClient.CheckRedirect = providerRedirect
	providerClient.Transport = cappedTransport{next: base.Transport, max: maxProviderResponseBytes}
	now := opts.Now
	if now == nil {
		now = time.Now
	}
	logger := opts.Logger
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	s := &Service{
		db:               opts.DB,
		local:            opts.Local,
		secrets:          opts.Secrets,
		http:             &serverClient,
		providerHTTP:     &providerClient,
		now:              now,
		publications:     opts.Publications,
		tokenSource:      opts.TokenSource,
		maxResponseBytes: defaultMaxResponseBytes,
		connMu:           newCtxMutex(),
		credMu:           newCtxMutex(),
		projectsMu:       newCtxMutex(),
		projectListBytes: maxProjectListBytes,
		retired:          map[uuid.UUID]bool{},
		orphans:          map[uuid.UUID]bool{},
		wake:             make(chan struct{}, 1),
		runInterval:      runEvery,
		runMaxInterval:   runMaxEvery,
		after:            time.After,
		logger:           logger,
	}
	s.listBounds.pages, s.listBounds.entries = maxListPages, maxListEntries
	s.emptyProjects = s.emptyProjectCopy
	s.refreshProjects = s.refreshProjectsAfterConnect
	return s, nil
}

// cappedTransport caps the body of every response at max bytes. A read
// past it fails with errResponseTooLarge. The responses from a nebi
// server are capped by the doer instead, which knows the server's host.
type cappedTransport struct {
	// next sends the request; nil is http.DefaultTransport.
	next http.RoundTripper
	max  int64
}

func (t cappedTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	next := t.next
	if next == nil {
		next = http.DefaultTransport
	}
	resp, err := next.RoundTrip(r)
	if err != nil {
		return nil, err
	}
	resp.Body = &limitedBody{rc: resp.Body, left: t.max, host: strings.ToLower(r.URL.Host)}
	return resp, nil
}

// refuseRedirect makes a redirect the answer to a call to a nebi server.
// The API has no redirects, and Go would send the Authorization header on
// to the same host on another port or scheme, and to a subdomain. The
// answer, a status below 400 that is not a success, is
// ErrUnsupportedServer (see apiClient.check).
func refuseRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

// maxProviderResponseBytes caps the body of a response from an identity
// provider: a discovery document, a device authorization or tokens, a few
// KiB each. The issuer is whatever the auth/config of the URL the user
// typed names, so its answers are capped as a server's are.
const maxProviderResponseBytes = 1 << 20

// maxProviderRedirects is how many redirects a GET to an identity provider
// follows, as many as Go follows by default.
const maxProviderRedirects = 10

// providerRedirect lets a GET to an identity provider, the discovery of
// its configuration, follow redirects: it carries no secret, and go-oidc
// checks that the document names the issuer it was asked for. A request
// that started as anything else (the device authorization and token
// requests, which carry a device code or a refresh token in their body) is
// not sent on, and neither is a request from https to http. The answer of
// the provider is then the redirect, which is not what the client expects
// (ErrUnsupportedServer).
func providerRedirect(req *http.Request, via []*http.Request) error {
	switch {
	case len(via) >= maxProviderRedirects:
		return fmt.Errorf("stopped after %d redirects", maxProviderRedirects)
	case via[0].Method != http.MethodGet:
		return http.ErrUseLastResponse
	case via[len(via)-1].URL.Scheme == "https" && req.URL.Scheme != "https":
		return http.ErrUseLastResponse
	}
	return nil
}

// ctxMutex is a mutex whose lock gives up when the caller's context ends.
type ctxMutex chan struct{}

func newCtxMutex() ctxMutex { return make(ctxMutex, 1) }

// lock takes the mutex, or returns ctx's error when ctx ends first.
func (m ctxMutex) lock(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	select {
	case m <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// lockAlways takes the mutex whatever the caller's context, for work that
// has to finish once it has started, such as keeping the credentials of a
// connection that is already stored. It never waits for a network call.
func (m ctxMutex) lockAlways() { m <- struct{}{} }

func (m ctxMutex) unlock() { <-m }

// lockLink takes the lock of a link in this process, or returns ctx's
// error when ctx ends first. Refreshes of one link wait for each other
// here, so they do not make each other read the server again (see
// "Writing the copy" in link.go); across processes, claimCopy keeps them
// right.
func (s *Service) lockLink(ctx context.Context, linkID uuid.UUID) (unlock func(), err error) {
	m, _ := s.linkLocks.LoadOrStore(linkID, newCtxMutex())
	mu := m.(ctxMutex)
	if err := mu.lock(ctx); err != nil {
		return nil, err
	}
	return mu.unlock, nil
}

// SecretStoreKind is the Kind of the secret store the tokens are kept in,
// which GET /api/v1/server reports as secret_store.
func (s *Service) SecretStoreKind() string { return s.secrets.Kind() }
