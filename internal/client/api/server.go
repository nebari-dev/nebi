package api

import "time"

// Codes of the errors of the server connection
// (https://github.com/nebari-dev/nebi/issues/734). A server that refuses
// credentials is a 409, never a 401: a 401 from the client API always means
// the caller's session token is bad. The secret store's errors keep their
// codes: CodeSecretStoreNotConfigured, CodeSecretKeyInvalid and
// CodeSecretStoreUnavailable.
const (
	// CodeNotConnected: there is no connection to a server.
	CodeNotConnected = "not_connected"
	// CodeInvalidServerURL: the server URL has no host, a scheme other than
	// http or https, user info, a query or a fragment.
	CodeInvalidServerURL = "invalid_server_url"
	// CodeServerUnreachable: the server or its identity provider could not
	// be reached, or answered that it is unavailable.
	CodeServerUnreachable = "server_unreachable"
	// CodeUnsupportedServer: the URL answers, but not as a nebi server this
	// client can use. When the server answered with an error, details
	// carry host, status and server_code, as for CodeServerError.
	CodeUnsupportedServer = "unsupported_server"
	// CodeServerAuthRequired: a connect without a token to a server that
	// needs one, or without a username and a token to a dummy server. A
	// client starts a sign-in or asks for a token or a username.
	CodeServerAuthRequired = "server_auth_required"
	// CodeServerAuthNotSupported: a connect with a username or groups to
	// a server that is not a dummy server, or a sign-in to a dummy server.
	// A client connects with a username or a token to a dummy server, and
	// signs in or passes a token to any other.
	CodeServerAuthNotSupported = "server_auth_not_supported"
	// CodeServerAuthFailed: the server refused the token that was passed
	// to connect, or the one a sign-in got.
	CodeServerAuthFailed = "server_auth_failed"
	// CodeServerAuthExpired: the stored credentials no longer work and
	// could not be refreshed. The connection is kept, with auth_expired
	// set; a client signs in again to the URL it already has.
	CodeServerAuthExpired = "server_auth_expired"
	// CodeSignInNotFound: no pending sign-in has that ID. A sign-in that
	// was cancelled, replaced by a newer one, or started before the app
	// restarted is not found either.
	CodeSignInNotFound = "sign_in_not_found"
	// CodeSignInDenied: the user refused the sign-in.
	CodeSignInDenied = "sign_in_denied"
	// CodeSignInExpired: the code expired before the user approved it.
	CodeSignInExpired = "sign_in_expired"
	// CodeAppStopping: the app stopped while it held a wait for a sign-in.
	// A pending sign-in lives in the app's memory, so it is gone: the
	// user starts again once an app or the CLI runs.
	CodeAppStopping = "app_stopping"
	// CodeSignInApproved: a cancel that came too late. The sign-in was
	// approved and its connection is stored, and kept: the sign-in still
	// answers approved with it.
	CodeSignInApproved = "sign_in_approved"
	// CodeServerError: the server answered with an error that no other
	// code names, such as a 500. Details carry host, the server's
	// normalized host, status, the HTTP status it answered, and
	// server_code, its error code, or "" when its body did not name one.
	// The message names the host, the status and the code, and nothing the
	// server wrote. The connection's routes report such an answer as
	// unsupported_server, with the same details: a server that refuses
	// auth/config or auth/me is not one the client can use.
	CodeServerError = "server_error"
)

// What ServerInfo.Auth and ServerConnection.Auth report.
const (
	// ServerAuthDummy: a server with auth.type dummy, for development and
	// testing. It believes any JWT with a user claim; a connection of this
	// kind is to one as the username it was made with, and keeps no
	// secret.
	ServerAuthDummy = "dummy"
	// ServerAuthSignIn: the client signed in through the server's identity
	// provider and keeps a refresh token. A server that needs
	// authentication reports it in ServerInfo.
	ServerAuthSignIn = "oidc"
	// ServerAuthToken: the client connected with an access token it was
	// given. nebi cannot refresh it; it is replaced only by a new one from
	// the program NEBI_SERVER_TOKEN_HELPER names, when that is set. Only a
	// connection reports it.
	ServerAuthToken = "token"
)

// What SignInStatus.Status reports. A refused or expired sign-in is an
// error, not a status: sign_in_denied or sign_in_expired.
const (
	// SignInPending: the user has not approved the sign-in yet.
	SignInPending = "pending"
	// SignInApproved: the user approved it, and the connection is stored.
	SignInApproved = "approved"
)

// MaxSignInWait is the longest GET /server/sign-ins/{id} holds a request
// with wait, in seconds. A larger wait is cut to it.
const MaxSignInWait = 30

// ServerURLRequest is the body of POST /server/probe and
// POST /server/sign-ins.
type ServerURLRequest struct {
	// URL is the server's URL. With no scheme it gets https://; http:// is
	// kept as typed, for a local server; a path is kept, for a server
	// behind a base path. User info, a query or a fragment is refused.
	URL string `json:"url" example:"nebi.example.com"`
}

// ServerInfo is the body of POST /server/probe: what a server says about
// itself before the client connects.
type ServerInfo struct {
	// URL is the normalized URL, the server's identity on this machine.
	URL string `json:"url" example:"https://nebi.example.com"`
	// Auth is how the server authenticates: dummy, for a server that takes
	// a username or a token, or oidc for a server that needs a sign-in or a
	// token.
	Auth string `json:"auth" enums:"dummy,oidc" example:"oidc"`
}

// ConnectServerRequest is the body of POST /server/connect.
type ConnectServerRequest struct {
	// URL is the server's URL, as in POST /server/probe.
	URL string `json:"url" example:"https://nebi.example.com"`
	// Token is an access token from the server's identity provider, or
	// any JWT with a user claim for a dummy server. It is write-only: no
	// response returns it. nebi cannot refresh it: the connection reads as
	// expired once it expires, unless NEBI_SERVER_TOKEN_HELPER names a
	// program that prints a new one. Leave it out to connect to a dummy
	// server as username.
	Token string `json:"token,omitempty" format:"password"`
	// Username is the user to connect to a dummy server as, and Groups the
	// groups the user is in there. Only for a dummy server, and not with a
	// token. They are kept in the connection, not in the secret store.
	Username string   `json:"username,omitempty" example:"alice"`
	Groups   []string `json:"groups,omitempty" example:"admin"`
}

// SignIn is the body of POST /server/sign-ins: a device sign-in the user
// has not approved yet. The user opens VerificationURIComplete, or
// VerificationURI and types UserCode, in a browser.
type SignIn struct {
	ID       string `json:"id" format:"uuid" example:"0b6e9c2f-1d4a-4c8e-9f3b-2a7d5e1c8b40"`
	UserCode string `json:"user_code" example:"WDJB-MJHT"`
	// VerificationURI is where the user types the code.
	VerificationURI string `json:"verification_uri" example:"https://id.example.com/realms/nebi/device"`
	// VerificationURIComplete is the same page with the code filled in,
	// when the identity provider gives one.
	VerificationURIComplete string `json:"verification_uri_complete,omitempty" example:"https://id.example.com/realms/nebi/device?user_code=WDJB-MJHT"`
	// ExpiresAt is when the code expires.
	ExpiresAt time.Time `json:"expires_at" example:"2026-12-11T10:10:00Z"`
}

// SignInStatus is the body of GET /server/sign-ins/{id}.
type SignInStatus struct {
	Status string `json:"status" enums:"pending,approved" example:"approved"`
	// Connection is the stored connection once the sign-in is approved,
	// and null while it is pending.
	Connection *ServerConnection `json:"connection" extensions:"x-nullable"`
}

// ServerConnection is the server this machine is connected to: the body of
// POST /server/connect and POST /server/verify, and the connection of
// GET /server. It never holds a token.
type ServerConnection struct {
	// URL is the server's normalized URL.
	URL string `json:"url" example:"https://nebi.example.com"`
	// Auth is how the client authenticates: dummy (as a username, to a
	// dummy server), oidc (signed in, with a refresh token) or token (an
	// access token it was given).
	Auth string `json:"auth" enums:"dummy,oidc,token" example:"oidc"`
	// SignedInAs is the email the server returned, or the username when it
	// returned none.
	SignedInAs string `json:"signed_in_as" example:"alice@example.com"`
	// UserID is the signed-in user's ID on the server, from its
	// /auth/me: compare it with the IDs of users (owners, shares,
	// pushed_by_id) to find "you", never the username. Username and Email
	// are who the server says the client is too, as of verified_at.
	UserID   string `json:"user_id" example:"6f1c2b3a-4d5e-4f60-8a7b-9c0d1e2f3a4b"`
	Username string `json:"username" example:"alice"`
	Email    string `json:"email" example:"alice@example.com"`
	// AuthExpired is true when the server refused the stored credentials
	// and they could not be refreshed: the user signs in again.
	AuthExpired bool `json:"auth_expired" example:"false"`
	// TokenExpiry is when the stored access token expires, or null when it
	// is not known or there is none.
	TokenExpiry *time.Time `json:"token_expiry" example:"2026-12-11T10:05:00Z" extensions:"x-nullable"`
	// UnreachableSince is when a call first failed to reach the server,
	// or null when the last call got an answer.
	UnreachableSince *time.Time `json:"unreachable_since" example:"2026-12-11T10:01:00Z" extensions:"x-nullable"`
	// ProjectsSyncedAt is when the server project list was last read
	// whole, or null when it never was.
	ProjectsSyncedAt *time.Time `json:"projects_synced_at" example:"2026-12-11T10:00:05Z" extensions:"x-nullable"`
	ConnectedAt      time.Time  `json:"connected_at" example:"2026-12-11T10:00:00Z"`
	// VerifiedAt is when the server last confirmed who the client is.
	VerifiedAt time.Time `json:"verified_at" example:"2026-12-11T10:00:00Z"`
}

// ServerStatus is the body of GET /server.
type ServerStatus struct {
	// Connection is the stored connection, or null when this machine is
	// not connected to a server. A connection says that a URL and
	// credentials are stored, not that the server can be reached.
	Connection *ServerConnection `json:"connection" extensions:"x-nullable"`
	// SecretStore is where the server tokens are kept. With none, only a
	// dummy server can be connected, with a username, until
	// NEBI_SECRETS_KEY is set.
	SecretStore string `json:"secret_store" enums:"keyring,encrypted_file,none" example:"keyring"`
	// LinkedProjects is how many local projects are linked to a project on
	// the connection's server; 0 with no connection. They stop syncing
	// while another server is connected.
	LinkedProjects int `json:"linked_projects" example:"2"`
}
