package cli

import (
	"context"
	"net/http"
	"strconv"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// ProbeServer calls POST /server/probe.
func (c *Client) ProbeServer(ctx context.Context, url string) (api.ServerInfo, error) {
	var out api.ServerInfo
	_, err := c.doJSON(ctx, http.MethodPost, "/server/probe", api.ServerURLRequest{URL: url}, &out)
	return out, err
}

// ConnectServer calls POST /server/connect. The token goes in the body,
// never in the URL.
func (c *Client) ConnectServer(ctx context.Context, req api.ConnectServerRequest) (api.ServerConnection, error) {
	var out api.ServerConnection
	_, err := c.doJSON(ctx, http.MethodPost, "/server/connect", req, &out)
	return out, err
}

// StartSignIn calls POST /server/sign-ins.
func (c *Client) StartSignIn(ctx context.Context, url string) (api.SignIn, error) {
	var out api.SignIn
	_, err := c.doJSON(ctx, http.MethodPost, "/server/sign-ins", api.ServerURLRequest{URL: url}, &out)
	return out, err
}

// WaitSignIn calls GET /server/sign-ins/{id}?wait=, with wait in whole
// seconds, rounded up and at most api.MaxSignInWait. The request is held
// that long, so c's HTTP client must not time out sooner.
func (c *Client) WaitSignIn(ctx context.Context, id uuid.UUID, wait time.Duration) (api.SignInStatus, error) {
	secs := min(int((wait+time.Second-1)/time.Second), api.MaxSignInWait)
	var out api.SignInStatus
	_, err := c.doJSON(ctx, http.MethodGet, "/server/sign-ins/"+id.String()+"?wait="+strconv.Itoa(max(secs, 0)), nil, &out)
	return out, err
}

// CancelSignIn calls DELETE /server/sign-ins/{id}.
func (c *Client) CancelSignIn(ctx context.Context, id uuid.UUID) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/server/sign-ins/"+id.String(), nil, nil)
	return err
}

// GetServer calls GET /server.
func (c *Client) GetServer(ctx context.Context) (api.ServerStatus, error) {
	var out api.ServerStatus
	_, err := c.doJSON(ctx, http.MethodGet, "/server", nil, &out)
	return out, err
}

// VerifyServer calls POST /server/verify.
func (c *Client) VerifyServer(ctx context.Context) (api.ServerConnection, error) {
	var out api.ServerConnection
	_, err := c.doJSON(ctx, http.MethodPost, "/server/verify", nil, &out)
	return out, err
}

// DisconnectServer calls DELETE /server.
func (c *Client) DisconnectServer(ctx context.Context) error {
	_, err := c.doJSON(ctx, http.MethodDelete, "/server", nil, nil)
	return err
}
