package cli

import (
	"context"
	"errors"
	"net/http"
	"net/url"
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

// WaitSignIn returns errAppStopped when the app stopped while it held
// the wait, or can no longer be reached: the pending sign-in lived in its
// memory and is gone.
func (o *ownerAPI) WaitSignIn(ctx context.Context, id uuid.UUID, wait time.Duration) (api.SignInStatus, error) {
	st, err := o.c.WaitSignIn(ctx, id, wait)
	if err != nil && ctx.Err() == nil && ownerStopped(err) {
		return st, errAppStopped
	}

	return st, err
}

// errAppStopped: the app that held a pending sign-in stopped, so the
// sign-in is gone.
var errAppStopped = errors.New("the nebi app stopped while the sign-in was pending")

// ownerStopped reports whether err says that the owner stopped: its
// app_stopping answer, no answer at all, as from an address that refuses
// the connection, or a 401, the answer of an owner that started in its
// place with another session token.
func ownerStopped(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		var urlErr *url.Error
		return errors.As(err, &urlErr)
	}

	return apiErr.Code == api.CodeAppStopping || apiErr.Status == http.StatusUnauthorized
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
