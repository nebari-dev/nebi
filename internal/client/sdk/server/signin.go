package server

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"slices"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/oidcclient"
	"golang.org/x/oauth2"
)

// SignIn is a device sign-in the user has not approved yet.
type SignIn struct {
	ID                      uuid.UUID `json:"id"`
	UserCode                string    `json:"user_code"`
	VerificationURI         string    `json:"verification_uri"`
	VerificationURIComplete string    `json:"verification_uri_complete,omitempty"`
	ExpiresAt               time.Time `json:"expires_at"`
}

// pendingSignIn is the one sign-in the service holds. It lives in memory
// only: a restart of the process drops it, and the user starts again.
//
// Its wait for the user runs in the background from StartSignIn on, so
// WaitSignIn only waits for it: a caller whose context ends can wait
// again, and two callers can wait at once.
type pendingSignIn struct {
	SignIn
	cancel context.CancelFunc
	// stored is set, under Service.signInMu, once the sign-in's connection
	// is stored: from then on it cannot be cancelled.
	stored bool

	once sync.Once
	done chan struct{}
	// conn and err are the outcome, set once before done is closed.
	conn *Connection
	err  error
}

func (p *pendingSignIn) finish(conn *Connection, err error) {
	p.once.Do(func() {
		p.conn, p.err = conn, err
		close(p.done)
	})
}

// drop ends a sign-in that was cancelled, or replaced by a newer sign-in,
// a connect or a disconnect. A caller waiting for it gets
// ErrSignInNotFound.
func (p *pendingSignIn) drop() {
	p.cancel()
	p.finish(nil, fmt.Errorf("%w: it was cancelled, or replaced by a newer sign-in, a connect or a disconnect", ErrSignInNotFound))
}

// result returns the outcome of a finished sign-in, with a connection the
// caller may change.
func (p *pendingSignIn) result() (*Connection, error) {
	if p.err != nil {
		return nil, p.err
	}
	conn := *p.conn
	return &conn, nil
}

// StartSignIn starts a device sign-in with the identity provider of the
// server at rawURL, asking for the scopes the server lists and
// offline_access, for a refresh token. The user approves the returned code
// in a browser; WaitSignIn waits for that and stores the connection.
//
// There is one pending sign-in at a time: starting one drops the previous
// one, and so do a successful Connect and Disconnect, so a code approved
// after the user chose another connection, or none, stores nothing.
// Nothing is stored until the sign-in is approved and the server accepts
// the token.
//
// The verification URIs and the user code come from the identity
// provider, which the server names: a caller prints them and opens the
// page in a browser. StartSignIn checks them first (see
// checkDeviceAuthorization), so a caller never gets a page that is not an
// http or https URL, or text that a terminal would take for a control
// sequence.
//
// It returns ErrInvalidURL, ErrUnreachable, ErrUnsupportedServer (also for
// an identity provider whose verification URI or user code fails those
// checks), ErrAuthNotSupported (a dummy server, which has no identity
// provider: connect with a username or a token)
// and secrets.ErrNoSecretStore (there is no keyring and no
// NEBI_SECRETS_KEY, so the tokens could not be kept).
func (s *Service) StartSignIn(ctx context.Context, rawURL string) (*SignIn, error) {
	u, err := normalizeURL(rawURL)
	if err != nil {
		return nil, err
	}
	cfg, kind, err := s.probe(ctx, u)
	if err != nil {
		return nil, err
	}
	if kind == AuthDummy {
		return nil, fmt.Errorf("%w: %s is a dummy server, with no identity provider: connect with a username or a token", ErrAuthNotSupported, u.Host())
	}
	if err := s.checkSecretStore(); err != nil {
		return nil, err
	}
	scopes := slices.Clone(cfg.Scopes)
	if !slices.Contains(scopes, oidcclient.OfflineAccessScope) {
		scopes = append(scopes, oidcclient.OfflineAccessScope)
	}
	octx := oidcclient.WithHTTPClient(ctx, s.providerHTTP)
	oauthCfg, err := oidcclient.Discover(octx, cfg.IssuerURL, cfg.ClientID, scopes)
	if err != nil {
		return nil, providerError(ctx, cfg.IssuerURL, err)
	}
	device, err := oidcclient.StartDeviceAuthorization(octx, oauthCfg)
	if err != nil {
		return nil, providerError(ctx, cfg.IssuerURL, err)
	}
	if err := checkDeviceAuthorization(device); err != nil {
		return nil, fmt.Errorf("%w: %s %w", ErrUnsupportedServer, providerName(cfg.IssuerURL), err)
	}

	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	p := &pendingSignIn{
		SignIn: SignIn{
			ID:                      uuid.New(),
			UserCode:                device.UserCode,
			VerificationURI:         device.VerificationURI,
			VerificationURIComplete: device.VerificationURIComplete,
			ExpiresAt:               s.now().Add(time.Until(device.Expiry)),
		},
		cancel: cancel,
		done:   make(chan struct{}),
	}
	s.signInMu.Lock()
	if prev := s.signIn; prev != nil {
		prev.drop()
	}
	s.signIn = p
	s.signInMu.Unlock()

	go s.runSignIn(runCtx, p, u, cfg, oauthCfg, device)
	out := p.SignIn
	return &out, nil
}

// runSignIn waits for the user and stores the connection when they
// approve. It ends when the sign-in is approved, refused or expired, or
// when it is dropped.
func (s *Service) runSignIn(ctx context.Context, p *pendingSignIn, u serverURL, cfg *serverapi.AuthConfig, oauthCfg *oauth2.Config, device *oidcclient.DeviceAuthorization) {
	defer p.cancel()
	tok, err := oidcclient.WaitForDeviceToken(oidcclient.WithHTTPClient(ctx, s.providerHTTP), oauthCfg, device)
	switch {
	case errors.Is(err, oidcclient.ErrExpired):
		p.finish(nil, fmt.Errorf("%w: %s", ErrSignInExpired, u.Host()))
		return
	case errors.Is(err, oidcclient.ErrAccessDenied):
		p.finish(nil, fmt.Errorf("%w: %s", ErrSignInDenied, u.Host()))
		return
	case err != nil:
		p.finish(nil, providerError(ctx, cfg.IssuerURL, err))
		return
	}
	conn, err := s.completeSignIn(ctx, p, u, cfg, oauthCfg, tok)
	p.finish(conn, err)
}

// completeSignIn checks the token of an approved sign-in p with the server
// and stores the connection, in place of the stored one, unless p was
// dropped meanwhile.
func (s *Service) completeSignIn(ctx context.Context, p *pendingSignIn, u serverURL, cfg *serverapi.AuthConfig, oauthCfg *oauth2.Config, tok *oauth2.Token) (*Connection, error) {
	if tok.AccessToken == "" {
		return nil, fmt.Errorf("%w: the identity provider of %s issued no access token", ErrUnsupportedServer, u.Host())
	}
	c, err := s.candidate(u, tok.AccessToken)
	if err != nil {
		return nil, err
	}
	user, err := whoAmI(ctx, c)
	if err != nil {
		return nil, err
	}
	now := s.now()
	conn := &Connection{
		ID:          uuid.New(),
		URL:         u.String(),
		Auth:        AuthSignIn,
		UserID:      user.ID,
		Username:    user.Username,
		Email:       user.Email,
		IssuerURL:   cfg.IssuerURL,
		ClientID:    cfg.ClientID,
		TokenExpiry: s.tokenExpiry(tok),
		ConnectedAt: now,
		VerifiedAt:  now,
	}
	cred := &credentials{access: tok.AccessToken, refresh: tok.RefreshToken, oauth: oauthCfg}
	if err := s.storeConnection(ctx, conn, cred, p); err != nil {
		return nil, err
	}
	return s.afterConnect(ctx, conn), nil
}

// WaitSignIn waits until the user approves or refuses the sign-in, or it
// expires, and returns the connection it stored when it was approved.
// When ctx ends first it returns ctx's error and the sign-in stays
// pending, so a caller can wait again; a ctx that has already ended
// returns the outcome when there is one, so it can be used to ask without
// waiting. A finished sign-in keeps its outcome until another one starts,
// it is cancelled, or a connect or a disconnect succeeds.
//
// It returns ErrSignInNotFound, ErrSignInDenied, ErrSignInExpired, and
// what Connect returns when the server refuses the token or it cannot be
// stored.
func (s *Service) WaitSignIn(ctx context.Context, id uuid.UUID) (*Connection, error) {
	p := s.pendingSignIn(id)
	if p == nil {
		return nil, ErrSignInNotFound
	}
	select {
	case <-p.done:
		return p.result()
	default:
	}
	select {
	case <-p.done:
		return p.result()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// CancelSignIn drops a pending sign-in: a caller waiting for it gets
// ErrSignInNotFound, and approving its code afterwards stores nothing. A
// sign-in whose connection is being stored is waited for, so the answer
// is the truth: it returns ErrSignInApproved, and drops nothing, when the
// sign-in was approved and its connection stored, which it keeps;
// WaitSignIn then still returns that connection. It returns
// ErrSignInNotFound when no sign-in has that ID, and ctx's error when ctx
// ends while it waits for a store.
func (s *Service) CancelSignIn(ctx context.Context, id uuid.UUID) error {
	// storeConnection checks that its sign-in is pending and stores the
	// connection under connMu: holding it, the sign-in is either stored or
	// not stored yet, and then never will be once it is dropped.
	if err := s.connMu.lock(ctx); err != nil {
		return err
	}
	defer s.connMu.unlock()
	s.signInMu.Lock()
	p := s.signIn
	switch {
	case p == nil || p.ID != id:
		s.signInMu.Unlock()
		return ErrSignInNotFound
	case p.stored:
		s.signInMu.Unlock()
		return ErrSignInApproved
	}
	s.signIn = nil
	s.signInMu.Unlock()
	p.drop()
	return nil
}

// markStored records that p's connection is stored. s.connMu must be
// held.
func (s *Service) markStored(p *pendingSignIn) {
	s.signInMu.Lock()
	defer s.signInMu.Unlock()
	p.stored = true
}

// dropSignIn drops the pending sign-in, if there is one. A caller waiting
// for it gets ErrSignInNotFound, and an approval of its code stores
// nothing.
func (s *Service) dropSignIn() {
	s.signInMu.Lock()
	p := s.signIn
	s.signIn = nil
	s.signInMu.Unlock()
	if p != nil {
		p.drop()
	}
}

// isPendingSignIn reports whether p is still the pending sign-in.
func (s *Service) isPendingSignIn(p *pendingSignIn) bool {
	s.signInMu.Lock()
	defer s.signInMu.Unlock()
	return s.signIn == p
}

func (s *Service) pendingSignIn(id uuid.UUID) *pendingSignIn {
	s.signInMu.Lock()
	defer s.signInMu.Unlock()
	if s.signIn == nil || s.signIn.ID != id {
		return nil
	}
	return s.signIn
}

// maxUserCodeLength caps the user code. RFC 8628 codes are meant to be
// typed, so real ones are a handful of characters, such as "WDJB-MJHT".
const maxUserCodeLength = 64

// checkDeviceAuthorization refuses a device authorization whose page or
// code a caller could not open or print safely. The identity provider
// sends them, and the server names the provider, so a hostile or broken
// server controls them:
//
//   - verification_uri, and verification_uri_complete when there is one,
//     must be absolute http or https URLs with a host and no user info,
//     written in printable ASCII with no spaces. A page that is a file:
//     URL, an application, or a value that a program opening it would read
//     as an option never reaches a caller. Plain http is allowed, as it is
//     for the server itself, for an identity provider in development: the
//     page is printed with its scheme, so the user sees it.
//   - user_code must be 1 to maxUserCodeLength characters of printable
//     ASCII, with no space at either end. Letters, digits, '-' and a space
//     inside the code, which real providers use, pass.
//
// The error never quotes the value it refuses: it could hold terminal
// control sequences.
func checkDeviceAuthorization(d *oidcclient.DeviceAuthorization) error {
	if err := checkVerificationURI(d.VerificationURI); err != nil {
		return fmt.Errorf("sent a verification_uri that %w", err)
	}
	if d.VerificationURIComplete != "" {
		if err := checkVerificationURI(d.VerificationURIComplete); err != nil {
			return fmt.Errorf("sent a verification_uri_complete that %w", err)
		}
	}
	code := d.UserCode
	switch {
	case code == "" || len(code) > maxUserCodeLength:
		return fmt.Errorf("sent a user_code that is empty or over %d characters", maxUserCodeLength)
	case !isPrintableASCII(code, true) || code[0] == ' ' || code[len(code)-1] == ' ':
		return errors.New("sent a user_code that is not printable ASCII, or starts or ends with a space")
	}
	return nil
}

// checkVerificationURI checks one verification URI, as
// checkDeviceAuthorization says. The error completes "sent a ... that".
func checkVerificationURI(raw string) error {
	if !isPrintableASCII(raw, false) {
		return errors.New("is empty, or not printable ASCII without spaces")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil:
		return errors.New("is not a URL")
	case u.Scheme != "http" && u.Scheme != "https", u.Opaque != "", u.Hostname() == "":
		return errors.New("is not an absolute http or https URL with a host")
	case u.User != nil:
		return errors.New("holds a user name or password")
	}
	return nil
}

// isPrintableASCII reports whether s is not empty and holds only printable
// ASCII, with spaces only when spaces is set.
func isPrintableASCII(s string, spaces bool) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		c := s[i]
		if c < ' ' || c > '~' || (c == ' ' && !spaces) {
			return false
		}
	}
	return true
}
