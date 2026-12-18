package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/client/secrets"
	"gorm.io/gorm"
)

// ServerInfo is what a server says about itself before the client connects.
type ServerInfo struct {
	// URL is the normalized base URL.
	URL string `json:"url"`
	// Auth is AuthDummy or AuthSignIn.
	Auth AuthKind `json:"auth"`
}

// Probe normalizes rawURL and asks the server how it authenticates. It
// stores nothing. It returns ErrInvalidURL, ErrUnreachable or
// ErrUnsupportedServer.
func (s *Service) Probe(ctx context.Context, rawURL string) (*ServerInfo, error) {
	u, err := normalizeURL(rawURL)
	if err != nil {
		return nil, err
	}
	_, kind, err := s.probe(ctx, u)
	if err != nil {
		return nil, err
	}
	return &ServerInfo{URL: u.String(), Auth: kind}, nil
}

// probe reads the server's GET /auth/config.
func (s *Service) probe(ctx context.Context, u serverURL) (*serverapi.AuthConfig, AuthKind, error) {
	c, err := s.candidate(u, "")
	if err != nil {
		return nil, "", err
	}
	resp, err := c.api.GetAuthConfigWithResponse(ctx)
	cfg, err := decoded(c, resp, err, func() *serverapi.AuthConfig { return resp.JSON200 })
	if err != nil {
		// auth/config needs no token, so a refusal of any kind means the
		// URL is not a nebi server this client can use.
		var serverErr *ServerError
		if errors.As(err, &serverErr) || errors.Is(err, ErrAuthFailed) {
			return nil, "", fmt.Errorf("%w: %s has no auth/config the client can read: %w", ErrUnsupportedServer, c.host, err)
		}
		return nil, "", err
	}
	switch cfg.Type {
	case serverapi.AuthTypeDummy:
		return cfg, AuthDummy, nil
	case serverapi.AuthTypeOIDC:
		if cfg.IssuerURL == "" || cfg.ClientID == "" {
			return nil, "", fmt.Errorf("%w: %s names no identity provider", ErrUnsupportedServer, c.host)
		}
		return cfg, AuthSignIn, nil
	default:
		return nil, "", fmt.Errorf("%w: %s reports an authentication type the client does not know", ErrUnsupportedServer, c.host)
	}
}

// whoAmI asks the server who c's credentials are. A refusal other than 401
// and the statuses of an unavailable server means the server is not one
// this client can use.
func whoAmI(ctx context.Context, c *apiClient) (*serverapi.CurrentUser, error) {
	resp, err := c.api.GetCurrentUserWithResponse(ctx)
	user, err := decoded(c, resp, err, func() *serverapi.CurrentUser { return resp.JSON200 })
	var serverErr *ServerError
	if errors.As(err, &serverErr) {
		return nil, fmt.Errorf("%w: %w", ErrUnsupportedServer, err)
	}
	if err != nil {
		return nil, err
	}
	// The ID is what "you" is matched by, so it is stored canonical, as
	// the IDs of the users in the server's other answers are.
	id, err := uuid.Parse(user.ID)
	if err != nil {
		return nil, fmt.Errorf("%w: %s answered /auth/me with a user ID %.64q that is not a UUID", ErrUnsupportedServer, c.host, user.ID)
	}
	user.ID = id.String()
	return user, nil
}

// ConnectRequest connects to a server with a token, or to a dummy server
// as a user.
type ConnectRequest struct {
	// URL is the server's URL, with or without a scheme.
	URL string
	// Token is an access token. It works on a dummy server too, where it
	// is any JWT with a user claim. Leave it empty to connect to a dummy
	// server as Username.
	Token string
	// Username is the user to connect to a dummy server as, and Groups
	// the groups the user is in there (auth.oidc_admin_groups names those
	// whose members are admins). Only for a dummy server, and not with a
	// Token.
	Username string
	Groups   []string
}

// String masks Token, so a request can be printed or logged. A pointer to a
// request uses it too. URL is shown normalized, or masked when it is not a
// valid server URL: user info, a query or a fragment is where a pasted URL
// carries a token.
//
// Only the request itself and a pointer to it are masked, by fmt and by
// log/slog. Encoding a request as JSON is not.
func (r ConnectRequest) String() string {
	shown := ""
	if r.URL != "" {
		shown = "***"
		if u, err := normalizeURL(r.URL); err == nil {
			shown = u.String()
		}
	}
	token := ""
	if r.Token != "" {
		token = "***"
	}
	return fmt.Sprintf("{URL:%s Token:%s Username:%s Groups:%v}", shown, token, r.Username, r.Groups)
}

// GoString masks Token for %#v.
func (r ConnectRequest) GoString() string { return r.String() }

// LogValue masks Token for log/slog.
func (r ConnectRequest) LogValue() slog.Value { return slog.StringValue(r.String()) }

// Connect connects to a dummy server as a user, with the token it makes
// for the user and groups of the request (stored in the connection's row,
// not in the secret store), or to any server with an access token the
// caller passes, which is replaced only by one from Options.TokenSource,
// when there is one. Nothing is stored until the
// server has accepted the credentials: it reads GET /auth/config, then GET
// /auth/me with the token, and only then stores the token and the
// connection.
//
// A stored connection is replaced only when this succeeds, and its tokens
// are deleted after the new connection is stored. A successful connect
// drops a pending sign-in. The copy of the server
// project list is emptied with it, and refreshed afterwards; a failed
// refresh does not fail the connect.
//
// It returns ErrInvalidURL, ErrUnreachable, ErrUnsupportedServer,
// ErrAuthRequired (no token, and the server needs one, or no username for
// a dummy server), ErrAuthNotSupported (a username or groups, and the
// server is not a dummy server), local.ErrInvalidRequest (a token with a
// username or groups, or a username or group that cannot be one),
// ErrAuthFailed (the server refused the token), and, for a token, the
// secret store's errors: secrets.ErrNoSecretStore when there is no keyring
// and no NEBI_SECRETS_KEY.
func (s *Service) Connect(ctx context.Context, req ConnectRequest) (*Connection, error) {
	u, err := normalizeURL(req.URL)
	if err != nil {
		return nil, err
	}
	dummyUser, dummyGroups, err := dummyCredentials(req)
	if err != nil {
		return nil, err
	}
	_, kind, err := s.probe(ctx, u)
	if err != nil {
		return nil, err
	}
	asUser := dummyUser != "" || len(dummyGroups) > 0
	var auth AuthKind
	token := req.Token
	switch {
	case asUser && kind != AuthDummy:
		return nil, fmt.Errorf("%w: %s signs in with an identity provider; a username and groups are only for a dummy server", ErrAuthNotSupported, u.Host())
	case req.Token != "":
		auth = AuthToken
		if err := s.checkSecretStore(); err != nil {
			return nil, err
		}
	case kind == AuthDummy && dummyUser != "":
		auth = AuthDummy
		token = dummyToken(dummyUser, dummyGroups)
	case kind == AuthDummy:
		return nil, fmt.Errorf("%w: %s is a dummy server: give a username or a token", ErrAuthRequired, u.Host())
	default:
		return nil, fmt.Errorf("%w: %s", ErrAuthRequired, u.Host())
	}
	c, err := s.candidate(u, token)
	if err != nil {
		return nil, err
	}
	user, err := whoAmI(ctx, c)
	if err != nil {
		return nil, err
	}
	now := s.now()
	conn := &Connection{ID: uuid.New(), URL: u.String(), Auth: auth, ConnectedAt: now, VerifiedAt: now,
		UserID: user.ID, Username: user.Username, Email: user.Email}
	if auth == AuthToken {
		conn.TokenExpiry = jwtExpiry(req.Token)
	} else {
		conn.DummyUser, conn.DummyGroups = dummyUser, dummyGroups
	}
	if err := s.storeConnection(ctx, conn, &credentials{access: req.Token}, nil); err != nil {
		return nil, err
	}
	return s.afterConnect(ctx, conn), nil
}

// checkSecretStore refuses, before any credentials are asked for, to
// connect in a way that stores tokens on a machine with nowhere to keep
// them.
func (s *Service) checkSecretStore() error {
	if s.secrets.Kind() == secrets.KindNone {
		return fmt.Errorf("storing the server tokens: %w", secrets.ErrNoSecretStore)
	}
	return nil
}

// storeConnection stores conn, and cred's tokens unless conn.Auth is
// AuthDummy, in place of the stored connection.
//
// from is the sign-in that got the tokens, nil for Connect. A sign-in that
// is no longer the pending one (it was cancelled, or replaced by a newer
// sign-in, a connect or a disconnect) stores nothing and returns
// ErrSignInNotFound. A connect drops the pending sign-in once it has
// stored its connection.
//
// The tokens are written first, outside any transaction, so the database
// is not locked while the secret store waits, for example for the user to
// unlock the keyring. Then one transaction replaces the row and empties
// the copy of the server project list. If the tokens cannot be stored,
// nothing is kept; if the row cannot be written, the tokens are deleted.
// The old connection's tokens are deleted after the new connection is
// stored, and after its credentials are retired in memory, so that a
// refresh of them that is in flight cannot save them again. A failure to
// delete them does not fail the connect: the new connection works. The
// deletion is tried again at the next Connect, sign-in or Disconnect of
// this process (see deleteOrphansLocked). Tokens that are still not
// deleted when the process ends stay in the secret store under the ID of a
// connection that no longer exists: nothing reads them again, and nothing
// deletes them, because the store cannot list its keys.
func (s *Service) storeConnection(ctx context.Context, conn *Connection, cred *credentials, from *pendingSignIn) error {
	if err := s.connMu.lock(ctx); err != nil {
		return err
	}
	defer s.connMu.unlock()
	s.deleteOrphansLocked()
	if from != nil && !s.isPendingSignIn(from) {
		return fmt.Errorf("%w: it was cancelled, or replaced by a newer sign-in, a connect or a disconnect", ErrSignInNotFound)
	}
	if conn.Auth != AuthDummy {
		if err := s.putTokens(conn.ID, cred); err != nil {
			return err
		}
	}
	var old []Connection
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := tx.Find(&old).Error; err != nil {
			return err
		}
		if err := deleteConnections(tx); err != nil {
			return err
		}
		if err := s.emptyProjects(tx); err != nil {
			return err
		}
		return tx.Create(conn).Error
	})
	if err != nil {
		err = fmt.Errorf("storing the server connection: %w", err)
		if conn.Auth != AuthDummy {
			if delErr := s.deleteTokens(conn.ID); delErr != nil {
				s.orphans[conn.ID] = true
				err = errors.Join(err, delErr)
			}
		}
		return err
	}
	// The new connection is stored, so its credentials are the ones in
	// memory from now on, whatever the caller's context. Retiring the old
	// connections first means no request loads their tokens again, and a
	// refresh of them that is in flight is cancelled and saves nothing.
	s.credMu.lockAlways()
	for _, o := range old {
		s.retired[o.ID] = true
	}
	if conn.Auth == AuthDummy {
		s.swapCredentialsLocked(nil)
	} else {
		cred.connID, cred.expiry = conn.ID, conn.TokenExpiry
		s.swapCredentialsLocked(cred)
	}
	s.credMu.unlock()
	for _, o := range old {
		if o.Auth != AuthDummy {
			if err := s.deleteTokens(o.ID); err != nil {
				s.orphans[o.ID] = true
			}
		}
	}
	if from == nil {
		s.dropSignIn()
	} else {
		s.markStored(from)
	}
	return nil
}

// putTokens stores cred's access token, and its refresh token when it has
// one. If either cannot be stored, neither is kept. s.connMu must be held.
func (s *Service) putTokens(id uuid.UUID, cred *credentials) error {
	err := s.secrets.Set(secrets.ServerAccessKey(id), cred.access)
	if err == nil && cred.refresh != "" {
		err = s.secrets.Set(secrets.ServerRefreshKey(id), cred.refresh)
	}
	if err == nil {
		return nil
	}
	err = secretStoreError("storing", err)
	if delErr := s.deleteTokens(id); delErr != nil {
		s.orphans[id] = true
		err = errors.Join(err, delErr)
	}
	return err
}

// deleteOrphansLocked tries again to delete the tokens of connections that
// are no longer stored, and forgets each one it deletes. s.connMu must be
// held.
func (s *Service) deleteOrphansLocked() {
	for id := range s.orphans {
		if s.deleteTokens(id) == nil {
			delete(s.orphans, id)
		}
	}
}

// deleteTokens deletes both tokens of the connection with id. Deleting one
// that is not stored is not an error.
func (s *Service) deleteTokens(id uuid.UUID) error {
	var errs []error
	for _, key := range []string{secrets.ServerAccessKey(id), secrets.ServerRefreshKey(id)} {
		if err := s.secrets.Delete(key); err != nil {
			errs = append(errs, secretStoreError("deleting", err))
		}
	}
	return errors.Join(errs...)
}

// deleteConnections deletes every connection row. There is at most one.
func deleteConnections(tx *gorm.DB) error {
	return tx.Where("1 = 1").Delete(&Connection{}).Error
}

// afterConnect refreshes the copy of the server project list after a
// successful connect, and returns the connection as stored then. A failed
// refresh does not fail the connect. It also makes Run, when it runs in
// this process, refresh the linked projects at once (a refresh "after a
// successful connect", https://github.com/nebari-dev/nebi/issues/733),
// which also starts it again after a sign-in that ended expired
// credentials.
func (s *Service) afterConnect(ctx context.Context, conn *Connection) *Connection {
	_ = s.refreshProjects(ctx)
	s.wakeRun()
	if stored, err := readConnection(s.db.WithContext(ctx)); err == nil && stored.ID == conn.ID {
		return stored
	}
	return conn
}

// GetConnection returns the stored connection, or ErrNotConnected. It only
// reads the database and never contacts the server: a connection is
// stored, which says nothing of whether the server can be reached.
func (s *Service) GetConnection(ctx context.Context) (*Connection, error) {
	return readConnection(s.db.WithContext(ctx))
}

// Verify asks the server who the client is, with the stored credentials,
// and updates UserID, Username, Email, VerifiedAt and AuthExpired. It returns
// ErrNotConnected, ErrAuthExpired, ErrUnreachable, ErrUnsupportedServer
// and the secret store's errors.
func (s *Service) Verify(ctx context.Context) (*Connection, error) {
	c, err := s.connected(ctx)
	if err != nil {
		return nil, err
	}
	user, err := whoAmI(ctx, c)
	if err != nil {
		return nil, err
	}
	// The server's answer already cleared AuthExpired and UnreachableSince.
	updates := map[string]any{"verified_at": s.now(), "user_id": user.ID, "username": user.Username, "email": user.Email}
	if err := s.db.WithContext(ctx).Model(&Connection{}).Where("id = ?", c.conn.ID).Updates(updates).Error; err != nil {
		return nil, fmt.Errorf("updating the server connection: %w", err)
	}
	return readConnection(s.db.WithContext(ctx))
}

// Disconnect removes the connection, its tokens and the copy of the server
// project list, and drops a pending sign-in. It never contacts the server
// and revokes nothing at the identity provider. Projects, their versions
// and their links are not touched. It returns ErrNotConnected when there
// is no connection.
//
// The tokens are deleted first: if the secret store cannot delete them,
// the connection is kept and the store's error is returned, so that a
// disconnect that succeeded leaves no token behind. A refresh in flight
// does not hold the disconnect up: it is cancelled, and saves nothing
// once the tokens are deleted.
func (s *Service) Disconnect(ctx context.Context) error {
	if err := s.connMu.lock(ctx); err != nil {
		return err
	}
	defer s.connMu.unlock()
	s.deleteOrphansLocked()
	conn, err := readConnection(s.db.WithContext(ctx))
	if err != nil {
		return err
	}
	// The deletion runs under credMu, which a refresh holds while it saves
	// its tokens, and the credentials in memory are dropped before credMu
	// is released: a save either comes before the deletion, or finds its
	// credentials gone and saves nothing.
	if err := s.credMu.lock(ctx); err != nil {
		return err
	}
	if conn.Auth != AuthDummy {
		if err := s.deleteTokens(conn.ID); err != nil {
			s.credMu.unlock()
			return err
		}
	}
	s.swapCredentialsLocked(nil)
	s.credMu.unlock()
	err = s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		if err := deleteConnections(tx); err != nil {
			return err
		}
		return s.emptyProjects(tx)
	})
	if err != nil {
		return fmt.Errorf("removing the server connection: %w", err)
	}
	// A request that read the row before it was removed gets
	// ErrNotConnected, not ErrAuthExpired for tokens that are gone.
	s.credMu.lockAlways()
	s.retired[conn.ID] = true
	s.credMu.unlock()
	s.dropSignIn()
	return nil
}

// maxDummyUserBytes is the longest user claim a dummy server takes, once
// trimmed and lowercased: the server's core.MaxSubjectBytes.
const maxDummyUserBytes = 255

// dummyCredentials checks the username and groups of a connect request,
// for a dummy server. The username is trimmed and lowercased, as the
// server does; each group is trimmed. A token with either, a username
// that is too long, or a blank group is local.ErrInvalidRequest.
func dummyCredentials(req ConnectRequest) (string, []string, error) {
	user := strings.ToLower(strings.TrimSpace(req.Username))
	var groups []string
	for _, g := range req.Groups {
		g = strings.TrimSpace(g)
		if g == "" {
			return "", nil, fmt.Errorf("%w: a group name is blank", local.ErrInvalidRequest)
		}
		groups = append(groups, g)
	}
	if req.Token != "" && (user != "" || len(groups) > 0) {
		return "", nil, fmt.Errorf("%w: a token, and a username or groups: connect with one or the other", local.ErrInvalidRequest)
	}
	if user == "" && len(groups) > 0 {
		return "", nil, fmt.Errorf("%w: groups need a username", local.ErrInvalidRequest)
	}
	if len(user) > maxDummyUserBytes {
		return "", nil, fmt.Errorf("%w: the username is longer than %d bytes", local.ErrInvalidRequest, maxDummyUserBytes)
	}
	return user, groups, nil
}

// dummyToken is the token of an AuthDummy connection: an unsigned JWT
// whose header is {"alg":"none","typ":"JWT"}, whose payload holds the user
// and groups claims, and whose third part is empty. The server reads its
// user claim and verifies nothing.
func dummyToken(user string, groups []string) string {
	header := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"none","typ":"JWT"}`))
	claims := struct {
		User   string   `json:"user"`
		Groups []string `json:"groups,omitempty"`
	}{User: user, Groups: groups}
	payload, _ := json.Marshal(claims) // a string and strings always marshal
	return header + "." + base64.RawURLEncoding.EncodeToString(payload) + "."
}

// jwtExpiry is the exp claim of token when it is a JWT, for TokenExpiry.
// The token is not verified: the time is only shown, and the server
// decides whether the token is valid.
func jwtExpiry(token string) *time.Time {
	parts := strings.Split(token, ".")
	if len(parts) != 3 {
		return nil
	}
	payload, err := base64.RawURLEncoding.DecodeString(strings.TrimRight(parts[1], "="))
	if err != nil {
		return nil
	}
	var claims struct {
		Exp *json.Number `json:"exp"`
	}
	if err := json.Unmarshal(payload, &claims); err != nil || claims.Exp == nil {
		return nil
	}
	secs, err := claims.Exp.Int64()
	if err != nil || secs <= 0 {
		return nil
	}
	at := time.Unix(secs, 0)
	return &at
}
