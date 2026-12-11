package server

import (
	"errors"
	"fmt"
)

// Errors returned by the service. Callers match them with errors.Is; the
// returned error usually wraps one of them with detail. No error message
// contains a token or the URL the caller typed: a message names the
// server's normalized host, or nothing. The secret store's errors
// (secrets.ErrSecretStore, secrets.ErrNoSecretStore and
// secrets.ErrSecretKey) are declared in internal/client/secrets and are
// returned as they are.
var (
	// ErrNotConnected: there is no connection.
	ErrNotConnected = errors.New("not connected to a server")
	// ErrInvalidURL: the server URL has no host, a scheme other than http
	// or https, user info, a query or a fragment, or cannot be parsed.
	ErrInvalidURL = errors.New("invalid server URL")
	// ErrUnreachable: the server or the identity provider could not be
	// reached, or answered that it is unavailable (502, 503 or 504).
	ErrUnreachable = errors.New("the server could not be reached")
	// ErrUnsupportedServer: the URL answers but is not a nebi server this
	// client can use: it has no auth/config, reports an auth type the
	// client does not know, or answers a request with something other
	// than the spec's shape.
	ErrUnsupportedServer = errors.New("not a nebi server this client can use")
	// ErrAuthRequired: Connect with no token to a server that needs
	// authentication.
	ErrAuthRequired = errors.New("the server requires authentication: sign in or pass a token")
	// ErrAuthNotSupported: Connect with a token, or StartSignIn, to a
	// server with authentication disabled.
	ErrAuthNotSupported = errors.New("the server has authentication disabled: connect without credentials")
	// ErrAuthFailed: the server refused the token that was passed to
	// Connect, or the one a sign-in got.
	ErrAuthFailed = errors.New("the server refused the token")
	// ErrAuthExpired: the stored credentials no longer work and could not
	// be refreshed. The connection is kept, with AuthExpired set; the user
	// signs in again.
	ErrAuthExpired = errors.New("the server credentials have expired: sign in again")
	// ErrSignInNotFound: no pending sign-in has that ID. A sign-in that was
	// cancelled, or dropped by a newer one or by a successful connect or
	// disconnect, is not found either.
	ErrSignInNotFound = errors.New("no pending sign-in has that ID")
	// ErrSignInDenied: the user refused the sign-in.
	ErrSignInDenied = errors.New("the sign-in was refused")
	// ErrSignInExpired: the code expired before the user approved it.
	ErrSignInExpired = errors.New("the sign-in code expired before it was approved")
	// ErrSignInApproved: CancelSignIn came too late. The sign-in was
	// approved and its connection is stored, and kept.
	ErrSignInApproved = errors.New("the sign-in was already approved, and the connection is stored")

	// ErrNotLinked: the project has no link on the connected server.
	ErrNotLinked = errors.New("the project is not linked to a project on the connected server")
	// ErrServerProjectGone: the linked project no longer exists on the
	// server. The link is kept and marked gone; removing it is up to the
	// user.
	ErrServerProjectGone = errors.New("the linked project no longer exists on the server")
	// ErrForbidden: the signed-in user cannot view or edit the server
	// project. A refresh marks the link denied.
	ErrForbidden = errors.New("the signed-in user has no access to the project on the server")
	// ErrVersionRejected: the server refused a version's IDs, creation time
	// or files, or a version read from the server does not match its ID.
	ErrVersionRejected = errors.New("a version was rejected")
)

// ServerError is an answer of the server with a status of 400 or more that
// no other error of this package names, such as a 404 not_found or a 500
// internal_error. Code is the server's error code, or, when the body is not
// the server's error shape (a proxy, or a server at the head of
// https://github.com/nebari-dev/nebi/pull/599), the code the status stands
// for, or "" when the status stands for none.
type ServerError struct {
	// Host is the server's normalized host.
	Host   string
	Status int
	Code   string
	// Details are the error's details from the server's body. Empty when
	// the body is not the server's error shape.
	Details map[string]any
}

// Error names the host, the status and the code. It does not repeat the
// server's message.
func (e *ServerError) Error() string {
	if e.Code == "" {
		return fmt.Sprintf("server %s answered %d", e.Host, e.Status)
	}
	return fmt.Sprintf("server %s answered %d %s", e.Host, e.Status, e.Code)
}
