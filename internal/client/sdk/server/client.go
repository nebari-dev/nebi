package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"github.com/nebari-dev/nebi/internal/oidcclient"
	"golang.org/x/oauth2"
	"gorm.io/gorm"
)

const (
	// defaultMaxResponseBytes caps the body of a response from a server.
	// The largest it reads is a version with its pixi.toml and pixi.lock,
	// which a server caps at 1 MiB and 16 MiB.
	defaultMaxResponseBytes = 64 << 20
	// refreshMargin is how long before its expiry the access token of a
	// connection that refreshes (see Service.refreshes) is refreshed.
	refreshMargin = 30 * time.Second
)

// errResponseTooLarge is returned by a read past the size limit of a
// response.
var errResponseTooLarge = errors.New("the response is larger than the client accepts")

// apiClient is the generated client for one server, with the mapping of
// its answers to this package's errors. Get one with Service.connected for
// the stored connection, and run every call's result through check or
// decoded:
//
//	c, err := s.connected(ctx)
//	if err != nil {
//		return err
//	}
//	resp, err := c.api.GetCurrentUserWithResponse(ctx)
//	user, err := decoded(c, resp, err, func() *serverapi.CurrentUser { return resp.JSON200 })
type apiClient struct {
	api *serverapi.ClientWithResponses
	// host is the server's normalized host, the only part of its URL an
	// error names.
	host string
	// conn is the stored connection the client is for, as it was read.
	// Nil for a client of Probe, Connect or a sign-in, which keeps no
	// state.
	conn *Connection
	// unauthorized is the error a 401 is: ErrAuthExpired for the stored
	// connection, ErrAuthFailed for credentials being tried.
	unauthorized error
}

// connected returns a client for the stored connection. It reads the
// database, and the secret store the first time a connection is used in
// this process, and makes no network call. It returns ErrNotConnected when
// there is no connection, ErrAuthExpired when its tokens are not in the
// store, and the store's errors.
//
// Every request of the client carries the access token. A signed-in
// connection's token is refreshed shortly before it expires, once for all
// the requests that need it, and a rotated refresh token is saved. When
// the tokens cannot be saved, that request fails, and each later request
// saves them first, failing until the store takes them. A token
// connection's is replaced the same way by a new one from
// Options.TokenSource, and with no token source it is sent as it is. The
// client keeps the connection's AuthExpired and UnreachableSince up to
// date:
//
//   - A refresh the identity provider refuses, a token source that gives
//     no token, and a 401 the server gives after a refresh (or at all, for
//     a token connection with no token source), set AuthExpired;
//     the call returns ErrAuthExpired. A 2xx clears it. The answers of a
//     public route (publicRoutes), which checks no credentials, do
//     neither.
//   - A request that cannot reach the server, or the identity provider, or
//     that the server answers 502, 503 or 504, sets UnreachableSince if it
//     is not set; the call returns ErrUnreachable. Any other answer clears
//     it. ErrUnreachable never sets AuthExpired.
//
// Run the result of each call through check or decoded, which turn it into
// this package's errors.
func (s *Service) connected(ctx context.Context) (*apiClient, error) {
	conn, err := readConnection(s.db.WithContext(ctx))
	if err != nil {
		return nil, err
	}
	u, err := normalizeURL(conn.URL)
	if err != nil {
		return nil, fmt.Errorf("the stored connection: %w", err)
	}
	if conn.Auth != AuthDummy {
		if err := s.credMu.lock(ctx); err != nil {
			return nil, err
		}
		_, err := s.loadCredentialsLocked(ctx, conn, u.Host())
		s.credMu.unlock()
		if err != nil {
			return nil, err
		}
	}
	return s.newAPIClient(u, &doer{s: s, host: u.Host(), conn: conn, apiBasePath: u.APIBasePath()}, conn, ErrAuthExpired)
}

// candidate returns a client for a server that is not the stored
// connection, which sends token ("" for none) and keeps no state. A 401 is
// ErrAuthFailed.
func (s *Service) candidate(u serverURL, token string) (*apiClient, error) {
	return s.newAPIClient(u, &doer{s: s, host: u.Host(), token: token, apiBasePath: u.APIBasePath()}, nil, ErrAuthFailed)
}

func (s *Service) newAPIClient(u serverURL, d *doer, conn *Connection, unauthorized error) (*apiClient, error) {
	api, err := serverapi.NewClientWithResponses(u.APIBase(), serverapi.WithHTTPClient(d))
	if err != nil {
		return nil, fmt.Errorf("building the server client for %s: %w", u.Host(), err)
	}
	return &apiClient{api: api, host: u.Host(), conn: conn, unauthorized: unauthorized}, nil
}

// response is what every generated response has.
type response interface {
	StatusCode() int
	GetBody() []byte
}

// check turns the result of a generated call into this package's errors.
// It is the one place that does, for every call:
//
//   - An error the HTTP client returned is passed on: it already is
//     ErrUnreachable, ErrAuthExpired, a secret store error or the caller's
//     context's error. Any other error is a body the generated code could
//     not read, which is ErrUnsupportedServer.
//   - 2xx is nil. 401 is c.unauthorized. 502, 503 and 504 are
//     ErrUnreachable. Any other status is ErrUnsupportedServer below 400
//     (a redirect, which the client does not follow) and a *ServerError
//     from 400 up, with the code from the server's body,
//     or from the status when the body is not the server's error shape
//     (https://github.com/nebari-dev/nebi/issues/737, "Error format").
func (c *apiClient) check(resp response, err error) error {
	if err != nil {
		return c.callError(err)
	}
	status := resp.StatusCode()
	switch {
	case status >= 200 && status < 300:
		return nil
	case status == http.StatusUnauthorized:
		return fmt.Errorf("%w: %s", c.unauthorized, c.host)
	case unavailable(status):
		return fmt.Errorf("%w: %s answered %d", ErrUnreachable, c.host, status)
	case status < 400:
		return fmt.Errorf("%w: %s answered %d", ErrUnsupportedServer, c.host, status)
	}
	if e, ok := parseErrorBody(resp.GetBody()); ok {
		return &ServerError{Host: c.host, Status: status, Code: string(e.Error.Code), Details: e.Error.Details, fromBody: true}
	}
	return &ServerError{Host: c.host, Status: status, Code: string(statusCodes[status])}
}

// decoded is check for a call whose success has a JSON body: get returns
// it, and a success without one is ErrUnsupportedServer.
func decoded[T any](c *apiClient, resp response, err error, get func() *T) (*T, error) {
	if err := c.check(resp, err); err != nil {
		return nil, err
	}
	if v := get(); v != nil {
		return v, nil
	}
	return nil, fmt.Errorf("%w: %s did not answer in the shape the API defines", ErrUnsupportedServer, c.host)
}

func (c *apiClient) callError(err error) error {
	for _, known := range []error{
		ErrUnreachable, ErrUnsupportedServer, ErrAuthExpired, ErrAuthFailed, ErrNotConnected,
		secrets.ErrSecretStore, secrets.ErrNoSecretStore, secrets.ErrSecretKey,
		context.Canceled, context.DeadlineExceeded,
	} {
		if errors.Is(err, known) {
			return err
		}
	}
	if errors.Is(err, errResponseTooLarge) {
		return fmt.Errorf("%w: %s: %w", ErrUnsupportedServer, c.host, errResponseTooLarge)
	}
	return fmt.Errorf("%w: %s answered with a body the client cannot read", ErrUnsupportedServer, c.host)
}

// unavailable reports whether a status says that the server could not be
// reached: a proxy that cannot reach it, or a server that is not ready.
func unavailable(status int) bool {
	return status == http.StatusBadGateway || status == http.StatusServiceUnavailable || status == http.StatusGatewayTimeout
}

// statusCodes are the codes of the server's error shape that a status
// stands for, used when a body is not in that shape. 503 is left out: it
// is ErrUnreachable whatever the body says.
var statusCodes = map[int]serverapi.ErrorCode{
	http.StatusBadRequest:            serverapi.ErrorCodeInvalidBody,
	http.StatusUnauthorized:          serverapi.ErrorCodeUnauthorized,
	http.StatusForbidden:             serverapi.ErrorCodeForbidden,
	http.StatusNotFound:              serverapi.ErrorCodeNotFound,
	http.StatusMethodNotAllowed:      serverapi.ErrorCodeMethodNotAllowed,
	http.StatusRequestEntityTooLarge: serverapi.ErrorCodeBodyTooLarge,
	http.StatusUnprocessableEntity:   serverapi.ErrorCodeInvalidParameter,
	http.StatusInternalServerError:   serverapi.ErrorCodeInternalError,
	http.StatusNotImplemented:        serverapi.ErrorCodeNotImplemented,
}

// parseErrorBody reads body as the server's error shape, which has a code
// of lower-case letters, digits and underscores (errorCodeFormat). A body
// with any other code is not in that shape: a proxy, or a server this
// client cannot use, wrote it, and its code is not taken, so it never
// reaches an error's text, where it could hold terminal controls, and
// never marks a link gone or denied (ServerError.fromBody).
func parseErrorBody(body []byte) (*serverapi.ErrorResponse, bool) {
	var e serverapi.ErrorResponse
	if err := json.Unmarshal(body, &e); err != nil || !errorCodeFormat.MatchString(string(e.Error.Code)) {
		return nil, false
	}
	return &e, true
}

// errorCodeFormat is the form of the codes of the server's error shape.
var errorCodeFormat = regexp.MustCompile(`^[a-z0-9_]{1,64}$`)

// doer is the HTTP client the generated client is given. For the stored
// connection (conn set) it adds the access token, refreshes it and keeps
// the connection's state; see Service.connected. For a candidate it sends
// token and keeps nothing. Either way it caps the size of a response, and
// hides an error body that is not the server's shape from the generated
// code, which would fail on it, so check can take the code from the status.
// It follows no redirect (see refuseRedirect): a 3xx is the answer.
type doer struct {
	s    *Service
	host string
	conn *Connection
	// token is a candidate's token, "" for none.
	token string
	// apiBasePath is the path of the server's routes, to tell its public
	// routes from the others.
	apiBasePath string
}

// publicRoutes are the routes of the server that need no credentials, by
// their path under the API base: the operations with "security: []" in
// internal/server/api/openapi.yaml. An answer from one says nothing about
// the stored credentials.
var publicRoutes = map[string]bool{"/auth/config": true}

// public reports whether req is to one of publicRoutes.
func (d *doer) public(req *http.Request) bool {
	rel, ok := strings.CutPrefix(req.URL.Path, d.apiBasePath)
	return ok && publicRoutes[rel]
}

// Do implements serverapi.HttpRequestDoer.
func (d *doer) Do(req *http.Request) (*http.Response, error) {
	ctx := req.Context()
	token, err := d.accessToken(ctx, "")
	if err != nil {
		return nil, d.failed(ctx, err)
	}
	resp, err := d.send(req, req.Body, token)
	if err != nil {
		return nil, d.failed(ctx, err)
	}
	// A connection that refreshes whose token the server refuses gets
	// one refresh, and the request is sent again, when it can be.
	// Parallel requests refused the same token share the refresh.
	//
	// A request with a body can be sent again when it has GetBody. The
	// typed methods of serverapi build their bodies over a bytes.Reader
	// (JSON) or a strings.Reader (forms, text) and pass them to
	// http.NewRequest, which sets GetBody for both. A call through a
	// ...WithBody method must pass one of bytes.Reader, bytes.Buffer or
	// strings.Reader for the same: a request that cannot be sent again
	// gets no refresh, and its 401 sets AuthExpired at once.
	replayable := req.Body == nil || req.Body == http.NoBody || req.GetBody != nil
	if resp.StatusCode == http.StatusUnauthorized && d.conn != nil && d.s.refreshes(d.conn) && replayable {
		drain(resp)
		token, err = d.accessToken(ctx, token)
		if err != nil {
			return nil, d.failed(ctx, err)
		}
		var body io.ReadCloser
		if req.GetBody != nil {
			if body, err = req.GetBody(); err != nil {
				return nil, err
			}
		}
		if resp, err = d.send(req, body, token); err != nil {
			return nil, d.failed(ctx, err)
		}
	}
	d.answered(ctx, req, resp.StatusCode)
	if resp.StatusCode == http.StatusTooManyRequests {
		noteRetryAfter(ctx, resp.Header.Get("Retry-After"), d.s.now())
	}
	return d.limit(resp), nil
}

// accessToken returns the token to send. rejected is a token the server
// just refused, which forces a refresh unless another request already
// replaced it.
func (d *doer) accessToken(ctx context.Context, rejected string) (string, error) {
	if d.conn == nil {
		return d.token, nil
	}
	if d.conn.Auth == AuthDummy {
		return dummyToken(d.conn.DummyUser, d.conn.DummyGroups), nil
	}
	return d.s.token(ctx, d.conn, d.host, rejected)
}

func (d *doer) send(req *http.Request, body io.ReadCloser, token string) (*http.Response, error) {
	r := req.Clone(req.Context())
	r.Body = body
	if token != "" {
		r.Header.Set("Authorization", "Bearer "+token)
	}
	return d.s.http.Do(r)
}

// failed turns the error of a request into this package's errors, and
// records an unreachable server. The caller's context ending is its own
// error, and records nothing.
func (d *doer) failed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		err = fmt.Errorf("%w: %s: %w", ErrUnreachable, d.host, urlErr.Err)
	}
	if d.conn != nil && errors.Is(err, ErrUnreachable) {
		d.s.markUnreachable(ctx, d.conn)
	}
	return err
}

// answered records what an answer to req says about the stored
// connection: that the server is reachable or not, and, from a route that
// is not public, whether the credentials work.
func (d *doer) answered(ctx context.Context, req *http.Request, status int) {
	if d.conn == nil {
		return
	}
	if unavailable(status) {
		d.s.markUnreachable(ctx, d.conn)
		return
	}
	d.s.markAnswered(ctx, d.conn, status, !d.public(req))
}

// limit caps the response's body, and, for a status of 400 or more, reads
// it and hides a body that is not the server's error shape behind a
// content type the generated code does not decode.
func (d *doer) limit(resp *http.Response) *http.Response {
	resp.Body = &limitedBody{rc: resp.Body, left: d.s.maxResponseBytes, host: d.host}
	if resp.StatusCode < 400 {
		return resp
	}
	body, err := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if err != nil {
		// The status is enough to map the error.
		body = nil
	}
	if _, ok := parseErrorBody(body); !ok {
		resp.Header.Set("Content-Type", "text/plain; charset=utf-8")
	}
	resp.Body = io.NopCloser(bytes.NewReader(body))
	return resp
}

// drain reads what is left of a response the caller does not use, so the
// connection can be reused, and closes it.
func drain(resp *http.Response) {
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	_ = resp.Body.Close()
}

// limitedBody fails a read past left bytes with errResponseTooLarge, and a
// read the connection broke with ErrUnreachable.
type limitedBody struct {
	rc   io.ReadCloser
	left int64
	host string
}

func (b *limitedBody) Read(p []byte) (int, error) {
	if b.left <= 0 {
		// One byte more tells a body of exactly the limit from a larger one.
		var one [1]byte
		n, err := b.rc.Read(one[:])
		if n > 0 {
			return 0, errResponseTooLarge
		}
		return 0, b.readError(err)
	}
	if int64(len(p)) > b.left {
		p = p[:b.left]
	}
	n, err := b.rc.Read(p)
	b.left -= int64(n)
	return n, b.readError(err)
}

func (b *limitedBody) readError(err error) error {
	if err == nil || errors.Is(err, io.EOF) || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return fmt.Errorf("%w: %s: reading the response: %w", ErrUnreachable, b.host, err)
}

func (b *limitedBody) Close() error { return b.rc.Close() }

// credentials are the tokens of the stored connection, read from the
// secret store once per process (assumption 4 of
// https://github.com/nebari-dev/nebi/issues/734: no other process
// refreshes them).
type credentials struct {
	connID  uuid.UUID
	access  string
	refresh string
	expiry  *time.Time
	// oauth is the identity provider's configuration, discovered at the
	// first refresh, or kept from the sign-in.
	oauth *oauth2.Config
	// refused is set when the identity provider refused the refresh token,
	// so later requests fail without asking it again.
	refused bool
	// unsaved is set while the tokens in memory are newer than the stored
	// ones: a refresh got them and they could not be saved. Every later
	// use of the credentials tries to save them again until it succeeds,
	// because a provider that rotates refresh tokens no longer accepts the
	// stored one, and the next process would start from it.
	unsaved bool
	// refreshing is the refresh in flight, nil when there is none.
	refreshing *refreshCall
}

// refreshCall is one refresh, which every request that needs it waits for.
// access and err are its outcome, set before done is closed.
type refreshCall struct {
	done   chan struct{}
	cancel context.CancelFunc
	access string
	err    error
}

// swapCredentialsLocked makes next the credentials in memory, nil for
// none. A refresh in flight for the credentials it replaces is cancelled,
// and keeps and saves nothing when it ends (see finishRefreshLocked).
// s.credMu must be held.
func (s *Service) swapCredentialsLocked(next *credentials) {
	if old := s.cred; old != nil && old != next && old.refreshing != nil {
		old.refreshing.cancel()
	}
	s.cred = next
}

// errConnectionGone is the error of a request whose connection was
// replaced or removed while it ran.
func errConnectionGone(host string) error {
	return fmt.Errorf("%w: the connection to %s was replaced or removed during the request", ErrNotConnected, host)
}

// loadCredentialsLocked returns the credentials of conn, reading them from
// the secret store unless they are in memory. s.credMu must be held.
func (s *Service) loadCredentialsLocked(ctx context.Context, conn *Connection, host string) (*credentials, error) {
	if s.cred != nil && s.cred.connID == conn.ID {
		return s.cred, nil
	}
	if s.retired[conn.ID] {
		return nil, errConnectionGone(host)
	}
	access, err := s.secrets.Get(secrets.ServerAccessKey(conn.ID))
	if errors.Is(err, secrets.ErrNoSecret) {
		s.markAuthExpired(ctx, conn)
		return nil, fmt.Errorf("%w: %s: no token is stored for the connection", ErrAuthExpired, host)
	}
	if err != nil {
		return nil, secretStoreError("reading", err)
	}
	var refresh string
	if conn.Auth == AuthSignIn {
		refresh, err = s.secrets.Get(secrets.ServerRefreshKey(conn.ID))
		if err != nil && !errors.Is(err, secrets.ErrNoSecret) {
			return nil, secretStoreError("reading", err)
		}
	}
	s.swapCredentialsLocked(&credentials{connID: conn.ID, access: access, refresh: refresh, expiry: conn.TokenExpiry})
	return s.cred, nil
}

// refreshes reports whether the access token of conn can be replaced by a
// new one: a signed-in connection's, with its refresh token at the
// identity provider, and a token connection's when there is a token
// source (Options.TokenSource).
func (s *Service) refreshes(conn *Connection) bool {
	return conn.Auth == AuthSignIn || (conn.Auth == AuthToken && s.tokenSource != nil)
}

// token returns the access token of conn, refreshed first when the
// connection refreshes (see refreshes) and the token expires within
// refreshMargin, or when it is rejected, the token the server just
// refused.
//
// A refresh runs once for every request that needs it, without s.credMu:
// the first such request starts it, and each waits for it until its own
// context ends. The refresh goes on when its waiters have gone, so the
// tokens a provider rotated are kept. A disconnect or a replace of the
// connection cancels it, and it then keeps and saves nothing.
func (s *Service) token(ctx context.Context, conn *Connection, host, rejected string) (string, error) {
	if err := s.credMu.lock(ctx); err != nil {
		return "", err
	}
	cred, err := s.loadCredentialsLocked(ctx, conn, host)
	if err != nil {
		s.credMu.unlock()
		return "", err
	}
	if cred.unsaved {
		if err := s.saveCredentialsLocked(ctx, cred); err != nil {
			s.credMu.unlock()
			return "", err
		}
	}
	if !s.refreshes(conn) || !s.needsRefresh(cred, rejected) {
		access := cred.access
		s.credMu.unlock()
		return access, nil
	}
	if cred.refused {
		s.credMu.unlock()
		return "", fmt.Errorf("%w: %s: the identity provider refused the refresh token", ErrAuthExpired, host)
	}
	if conn.Auth == AuthSignIn && cred.refresh == "" {
		cred.refused = true
		s.credMu.unlock()
		s.markAuthExpired(ctx, conn)
		return "", fmt.Errorf("%w: %s: no refresh token is stored for the connection", ErrAuthExpired, host)
	}
	call := cred.refreshing
	if call == nil {
		call = s.startRefreshLocked(ctx, conn, host, cred)
	}
	s.credMu.unlock()
	select {
	case <-call.done:
		return call.access, call.err
	case <-ctx.Done():
		return "", ctx.Err()
	}
}

// needsRefresh reports whether cred's access token has to be refreshed:
// it is rejected, or, with no token rejected, it expires within
// refreshMargin. s.credMu must be held.
func (s *Service) needsRefresh(cred *credentials, rejected string) bool {
	if rejected != "" {
		return cred.access == rejected
	}
	return cred.expiry != nil && !s.now().Before(cred.expiry.Add(-refreshMargin))
}

// startRefreshLocked starts the refresh of cred in the background and
// records it as cred.refreshing. s.credMu must be held.
func (s *Service) startRefreshLocked(ctx context.Context, conn *Connection, host string, cred *credentials) *refreshCall {
	rctx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	call := &refreshCall{done: make(chan struct{}), cancel: cancel}
	cred.refreshing = call
	refreshToken, oauthCfg := cred.refresh, cred.oauth
	go func() {
		defer cancel()
		var (
			cfg *oauth2.Config
			tok *oauth2.Token
			err error
		)
		if conn.Auth == AuthToken {
			tok, err = s.newToken(rctx)
		} else {
			cfg, tok, err = s.exchange(rctx, conn, oauthCfg, refreshToken)
		}
		s.credMu.lockAlways()
		call.access, call.err = s.finishRefreshLocked(rctx, conn, host, cred, cfg, tok, err)
		s.credMu.unlock()
		close(call.done)
	}()
	return call
}

// exchange trades refreshToken for new tokens at the identity provider of
// conn, discovering its configuration first when cfg is nil. It returns the
// configuration it used.
func (s *Service) exchange(ctx context.Context, conn *Connection, cfg *oauth2.Config, refreshToken string) (*oauth2.Config, *oauth2.Token, error) {
	octx := oidcclient.WithHTTPClient(ctx, s.providerHTTP)
	if cfg == nil {
		discovered, err := oidcclient.Discover(octx, conn.IssuerURL, conn.ClientID, nil)
		if err != nil {
			return nil, nil, err
		}
		cfg = discovered
	}
	tok, err := oidcclient.Refresh(octx, cfg, refreshToken)
	return cfg, tok, err
}

// newToken asks the token source for a new access token of a token
// connection. Its expiry is read from the token, as at Connect.
func (s *Service) newToken(ctx context.Context) (*oauth2.Token, error) {
	access, err := s.tokenSource(ctx)
	if err != nil {
		return nil, err
	}
	tok := &oauth2.Token{AccessToken: access}
	if exp := jwtExpiry(access); exp != nil {
		tok.Expiry = *exp
	}
	return tok, nil
}

// finishRefreshLocked keeps and saves the outcome of a refresh of cred,
// and returns the access token. Credentials that are no longer the ones in
// memory (the connection was replaced or removed while the provider was
// asked) keep and save nothing. s.credMu must be held.
func (s *Service) finishRefreshLocked(ctx context.Context, conn *Connection, host string, cred *credentials, cfg *oauth2.Config, tok *oauth2.Token, err error) (string, error) {
	cred.refreshing = nil
	if s.cred != cred {
		return "", errConnectionGone(host)
	}
	if cfg != nil {
		cred.oauth = cfg
	}
	switch {
	case errors.Is(err, oidcclient.ErrRefreshRefused):
		cred.refused = true
		s.markAuthExpired(ctx, conn)
		return "", fmt.Errorf("%w: %s: the identity provider refused the refresh token", ErrAuthExpired, host)
	case err != nil && conn.Auth == AuthToken:
		// The token source is the only way to a token that works, so the
		// connection needs attention until it answers. It is asked again
		// by the next request, and the server's answer to the token it
		// then gives clears AuthExpired.
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		s.markAuthExpired(ctx, conn)
		return "", fmt.Errorf("%w: %s: getting a new access token: %v", ErrAuthExpired, host, err)
	case err != nil:
		return "", providerError(ctx, conn.IssuerURL, err)
	case tok.AccessToken == "" && conn.Auth == AuthToken:
		s.markAuthExpired(ctx, conn)
		return "", fmt.Errorf("%w: %s: the token source gave no access token", ErrAuthExpired, host)
	case tok.AccessToken == "":
		return "", fmt.Errorf("%w: the identity provider of %s issued no access token", ErrUnsupportedServer, host)
	}
	// The tokens in memory are the ones that work from now on: a rotated
	// refresh token replaces the old one at the provider. Saving them comes
	// after. A failure to save fails this request, and the next use of the
	// credentials saves them again (see credentials.unsaved).
	if tok.RefreshToken != "" {
		cred.refresh = tok.RefreshToken
	}
	cred.access = tok.AccessToken
	cred.expiry = s.tokenExpiry(tok)
	cred.unsaved = true
	if err := s.saveCredentialsLocked(ctx, cred); err != nil {
		return "", err
	}
	return cred.access, nil
}

// saveCredentialsLocked saves the tokens of cred, and the connection's
// TokenExpiry, and clears cred.unsaved. The refresh token is saved before
// the access token; a failure leaves cred.unsaved set, and the next call
// saves both again. s.credMu must be held, and cred must be s.cred.
func (s *Service) saveCredentialsLocked(ctx context.Context, cred *credentials) error {
	if cred.refresh != "" {
		if err := s.secrets.Set(secrets.ServerRefreshKey(cred.connID), cred.refresh); err != nil {
			return secretStoreError("saving", err)
		}
	}
	if err := s.secrets.Set(secrets.ServerAccessKey(cred.connID), cred.access); err != nil {
		return secretStoreError("saving", err)
	}
	cred.unsaved = false
	// Bookkeeping, as in setState: the token is saved, and the expiry is
	// read again from it when it is next used in this process.
	_ = s.db.WithContext(context.WithoutCancel(ctx)).Model(&Connection{}).Where("id = ?", cred.connID).
		Update("token_expiry", cred.expiry).Error
	return nil
}

// tokenExpiry is when tok expires, by the service's clock, when known.
func (s *Service) tokenExpiry(tok *oauth2.Token) *time.Time {
	var at time.Time
	switch {
	case tok.ExpiresIn > 0:
		at = s.now().Add(time.Duration(tok.ExpiresIn) * time.Second)
	case !tok.Expiry.IsZero():
		at = tok.Expiry
	default:
		return nil
	}
	return &at
}

// providerError turns an error of a call to the identity provider at
// issuerURL into this package's errors. The message names the provider's
// host only.
func providerError(ctx context.Context, issuerURL string, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	host := providerName(issuerURL)
	var urlErr *url.Error
	if errors.As(err, &urlErr) {
		return fmt.Errorf("%w: %s: %w", ErrUnreachable, host, urlErr.Err)
	}
	var re *oauth2.RetrieveError
	if errors.As(err, &re) && re.Response != nil && re.Response.StatusCode >= 500 {
		return fmt.Errorf("%w: %s answered %d", ErrUnreachable, host, re.Response.StatusCode)
	}
	return fmt.Errorf("%w: %s did not answer as the client expects", ErrUnsupportedServer, host)
}

// providerName names the identity provider at issuerURL in a message: by
// its host, or as "the identity provider".
func providerName(issuerURL string) string {
	if u, err := url.Parse(issuerURL); err == nil && u.Host != "" {
		return "identity provider " + strings.ToLower(u.Host)
	}
	return "the identity provider"
}

// secretStoreError wraps an error of the secret store. It names no token.
// secrets.ErrNoSecretStore and secrets.ErrSecretKey are not failures of a
// store to read or write, so they are not also made secrets.ErrSecretStore.
func secretStoreError(action string, err error) error {
	if errors.Is(err, secrets.ErrNoSecretStore) || errors.Is(err, secrets.ErrSecretKey) {
		return fmt.Errorf("%s the server tokens: %w", action, err)
	}
	return fmt.Errorf("%w: %s the server tokens: %w", secrets.ErrSecretStore, action, err)
}

// connState is what this process last knew of the stored connection's
// UnreachableSince and AuthExpired. Only the process that owns the database
// writes them (assumption 4 of https://github.com/nebari-dev/nebi/issues/734),
// so the row is written only when one changes, not on every request.
type connState struct {
	id          uuid.UUID
	unreachable bool
	expired     bool
}

// markAuthExpired sets the connection's AuthExpired.
func (s *Service) markAuthExpired(ctx context.Context, conn *Connection) {
	expired := true
	s.setState(ctx, conn, nil, &expired)
}

// markUnreachable sets the connection's UnreachableSince if it is not set.
func (s *Service) markUnreachable(ctx context.Context, conn *Connection) {
	unreachable := true
	s.setState(ctx, conn, &unreachable, nil)
}

// markAnswered records an answer of the server with status: it clears
// UnreachableSince, and, for an answer from a route that checks the
// credentials (authenticated), sets AuthExpired on a 401 or clears it on a
// 2xx.
func (s *Service) markAnswered(ctx context.Context, conn *Connection, status int, authenticated bool) {
	unreachable := false
	var expired *bool
	switch {
	case !authenticated:
	case status == http.StatusUnauthorized:
		refused := true
		expired = &refused
	case status >= 200 && status < 300:
		accepted := false
		expired = &accepted
	}
	s.setState(ctx, conn, &unreachable, expired)
}

// setState writes the connection's UnreachableSince and AuthExpired when
// they differ from what they are, as far as this process knows: conn as it
// was read, until this process writes them. A nil value is left alone.
//
// The write is bookkeeping: it runs when the caller's context has ended,
// and a failure is not the caller's, and is tried again at the next
// request. When the connection was replaced or removed since conn was read,
// nothing is written.
func (s *Service) setState(ctx context.Context, conn *Connection, unreachable, expired *bool) {
	s.stateMu.Lock()
	defer s.stateMu.Unlock()
	st := s.state
	if st == nil || st.id != conn.ID {
		st = &connState{id: conn.ID, unreachable: conn.UnreachableSince != nil, expired: conn.AuthExpired}
		s.state = st
	}
	updates := map[string]any{}
	if unreachable != nil && *unreachable != st.unreachable {
		if *unreachable {
			updates["unreachable_since"] = s.now()
		} else {
			updates["unreachable_since"] = nil
		}
	}
	if expired != nil && *expired != st.expired {
		updates["auth_expired"] = *expired
	}
	if len(updates) == 0 {
		return
	}
	err := s.db.WithContext(context.WithoutCancel(ctx)).Model(&Connection{}).Where("id = ?", conn.ID).Updates(updates).Error
	if err != nil {
		return
	}
	if unreachable != nil {
		st.unreachable = *unreachable
	}
	if expired != nil {
		st.expired = *expired
	}
}

// readConnection returns the stored connection, or ErrNotConnected.
func readConnection(db *gorm.DB) (*Connection, error) {
	var conn Connection
	if err := db.Order("connected_at DESC").First(&conn).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return nil, ErrNotConnected
		}
		return nil, fmt.Errorf("reading the server connection: %w", err)
	}
	return &conn, nil
}
