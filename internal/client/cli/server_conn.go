package cli

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// serverConnection are the server connection actions of a handle
// (https://github.com/nebari-dev/nebi/issues/734). service runs them with
// the server SDK (server_service.go), ownerAPI through the owner's client
// API (server_owner.go), which then holds the connection, its tokens and a
// pending sign-in. Both return the client API's types and the SDK's errors.
//
// The server project list and a project's server links are later parts of
// that issue: they add interfaces of their own next to this one, embedded
// in handle, and their commands under 'nebi server' (see newServerCmd).
type serverConnection interface {
	// ProbeServer asks the server at url how it authenticates. It stores
	// nothing.
	ProbeServer(ctx context.Context, url string) (api.ServerInfo, error)
	// ConnectServer connects with no credentials when token is empty, and
	// with the access token otherwise.
	ConnectServer(ctx context.Context, url, token string) (api.ServerConnection, error)
	// StartSignIn starts a device sign-in to the server at url, dropping a
	// sign-in that is pending.
	StartSignIn(ctx context.Context, url string) (api.SignIn, error)
	// WaitSignIn waits at most wait for the sign-in to end, and returns
	// pending when it has not. A refused or expired sign-in is an error.
	// When ctx ends first, it returns ctx's error, and the sign-in stays
	// pending.
	WaitSignIn(ctx context.Context, id uuid.UUID, wait time.Duration) (api.SignInStatus, error)
	CancelSignIn(ctx context.Context, id uuid.UUID) error
	// GetServer returns the stored connection, or none, and where the
	// tokens are kept. It never contacts the server.
	GetServer(ctx context.Context) (api.ServerStatus, error)
	// VerifyServer asks the server who the client is, with the stored
	// credentials.
	VerifyServer(ctx context.Context) (api.ServerConnection, error)
	// DisconnectServer removes the connection and its tokens. It never
	// contacts the server.
	DisconnectServer(ctx context.Context) error
}
