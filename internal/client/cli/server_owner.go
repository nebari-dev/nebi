package cli

import (
	"context"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// The server connection actions of ownerAPI: each one is a call to the
// owner's client API, which runs the SDK there. The owner holds the
// connection, its tokens and a pending sign-in: a sign-in started here is
// the owner's.

func (o *ownerAPI) ProbeServer(ctx context.Context, url string) (api.ServerInfo, error) {
	return o.c.ProbeServer(ctx, url)
}

func (o *ownerAPI) ConnectServer(ctx context.Context, url, token string) (api.ServerConnection, error) {
	return o.c.ConnectServer(ctx, api.ConnectServerRequest{URL: url, Token: token})
}

func (o *ownerAPI) StartSignIn(ctx context.Context, url string) (api.SignIn, error) {
	return o.c.StartSignIn(ctx, url)
}

func (o *ownerAPI) WaitSignIn(ctx context.Context, id uuid.UUID, wait time.Duration) (api.SignInStatus, error) {
	return o.c.WaitSignIn(ctx, id, wait)
}

func (o *ownerAPI) CancelSignIn(ctx context.Context, id uuid.UUID) error {
	return o.c.CancelSignIn(ctx, id)
}

func (o *ownerAPI) GetServer(ctx context.Context) (api.ServerStatus, error) {
	return o.c.GetServer(ctx)
}

func (o *ownerAPI) VerifyServer(ctx context.Context) (api.ServerConnection, error) {
	return o.c.VerifyServer(ctx)
}

func (o *ownerAPI) DisconnectServer(ctx context.Context) error {
	return o.c.DisconnectServer(ctx)
}
