package apiconv

import (
	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// ServerConnection returns c as the API's connection. Every connection the
// API and the CLI print goes through it. It copies the fields one by one,
// so a field added to the SDK's connection, such as one that names where a
// token is kept, never reaches a response by itself.
func ServerConnection(c *sdkserver.Connection) api.ServerConnection {
	return api.ServerConnection{
		URL:              c.URL,
		Auth:             string(c.Auth),
		SignedInAs:       c.SignedInAs(),
		UserID:           c.UserID,
		Username:         c.Username,
		Email:            c.Email,
		AuthExpired:      c.AuthExpired,
		TokenExpiry:      c.TokenExpiry,
		UnreachableSince: c.UnreachableSince,
		ProjectsSyncedAt: c.ProjectsSyncedAt,
		ConnectedAt:      c.ConnectedAt,
		VerifiedAt:       c.VerifiedAt,
	}
}

// ServerStatus returns the body of GET /server: c, which is nil when there
// is no connection, and the Kind of the secret store.
func ServerStatus(c *sdkserver.Connection, secretStore string) api.ServerStatus {
	out := api.ServerStatus{SecretStore: secretStore}
	if c != nil {
		conn := ServerConnection(c)
		out.Connection = &conn
	}
	return out
}

// ServerInfo returns i as the body of POST /server/probe.
func ServerInfo(i *sdkserver.ServerInfo) api.ServerInfo {
	return api.ServerInfo{URL: i.URL, Auth: string(i.Auth)}
}

// SignIn returns s as the body of POST /server/sign-ins.
func SignIn(s *sdkserver.SignIn) api.SignIn {
	return api.SignIn{
		ID:                      s.ID.String(),
		UserCode:                s.UserCode,
		VerificationURI:         s.VerificationURI,
		VerificationURIComplete: s.VerificationURIComplete,
		ExpiresAt:               s.ExpiresAt,
	}
}

// SignInStatus returns the body of GET /server/sign-ins/{id}: approved with
// the connection c, or pending when c is nil.
func SignInStatus(c *sdkserver.Connection) api.SignInStatus {
	if c == nil {
		return api.SignInStatus{Status: api.SignInPending}
	}
	conn := ServerConnection(c)
	return api.SignInStatus{Status: api.SignInApproved, Connection: &conn}
}
