package cli

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// serverSDK returns the server SDK over the service's database, project
// SDK and secret store, built the first time a command needs it, as boot
// builds it for the app.
//
// The SDK's HTTP client is its default, with a timeout, as in the app.
func (s *service) serverSDK() (*sdkserver.Service, error) {
	if s.conn != nil {
		return s.conn, nil
	}

	conn, err := sdkserver.New(sdkserver.Options{
		DB: s.db, Local: s.sdk, Secrets: s.secretStore(), Publications: s.publishedRefs,
		TokenSource: setup.ServerTokenSource(),
	})
	if err != nil {
		return nil, err
	}

	s.conn = conn

	return conn, nil
}

// publishedRefs is the server SDK's Options.Publications over the
// registry SDK, as boot adapts it for the app: the project's publications
// that are published on this machine. Neither SDK imports the other.
func (s *service) publishedRefs(ctx context.Context, projectID uuid.UUID) ([]sdkserver.PublishedRef, error) {
	regs, err := s.registrySDK()
	if err != nil {
		return nil, err
	}

	pubs, err := regs.ListPublications(ctx, projectID)
	if err != nil {
		return nil, err
	}

	var out []sdkserver.PublishedRef

	for _, p := range pubs {
		if p.Status != registry.PublicationPublished {
			continue
		}

		out = append(out, sdkserver.PublishedRef{
			VersionID: p.VersionID, Host: p.Host, Repository: p.Repository, Tag: p.Tag, Digest: p.Digest,
		})
	}

	return out, nil
}

func (s *service) ProbeServer(ctx context.Context, url string) (api.ServerInfo, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerInfo{}, err
	}

	info, err := conn.Probe(ctx, url)
	if err != nil {
		return api.ServerInfo{}, err
	}

	return apiconv.ServerInfo(info), nil
}

func (s *service) ConnectServer(ctx context.Context, req api.ConnectServerRequest) (api.ServerConnection, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerConnection{}, err
	}

	c, err := conn.Connect(ctx, sdkserver.ConnectRequest{URL: req.URL, Token: req.Token, Username: req.Username, Groups: req.Groups})
	if err != nil {
		return api.ServerConnection{}, err
	}

	return apiconv.ServerConnection(c), nil
}

func (s *service) StartSignIn(ctx context.Context, url string) (api.SignIn, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.SignIn{}, err
	}

	signIn, err := conn.StartSignIn(ctx, url)
	if err != nil {
		return api.SignIn{}, err
	}

	return apiconv.SignIn(signIn), nil
}

// WaitSignIn waits as GET /server/sign-ins/{id}?wait= does in the app.
func (s *service) WaitSignIn(ctx context.Context, id uuid.UUID, wait time.Duration) (api.SignInStatus, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.SignInStatus{}, err
	}

	waitCtx, cancel := context.WithTimeout(ctx, wait)
	defer cancel()

	c, err := conn.WaitSignIn(waitCtx, id)
	if err != nil {
		if ctx.Err() == nil && waitCtx.Err() != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled)) {
			return apiconv.SignInStatus(nil), nil
		}

		return api.SignInStatus{}, err
	}

	return apiconv.SignInStatus(c), nil
}

func (s *service) CancelSignIn(ctx context.Context, id uuid.UUID) error {
	conn, err := s.serverSDK()
	if err != nil {
		return err
	}

	return conn.CancelSignIn(ctx, id)
}

func (s *service) GetServer(ctx context.Context) (api.ServerStatus, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerStatus{}, err
	}

	c, err := conn.GetConnection(ctx)
	if errors.Is(err, sdkserver.ErrNotConnected) {
		c, err = nil, nil
	}

	if err != nil {
		return api.ServerStatus{}, err
	}

	out := apiconv.ServerStatus(c, conn.SecretStoreKind())
	if c != nil {
		if out.LinkedProjects, err = conn.CountLinkedProjects(ctx, c.URL); err != nil {
			return api.ServerStatus{}, err
		}
	}

	return out, nil
}

func (s *service) VerifyServer(ctx context.Context) (api.ServerConnection, error) {
	conn, err := s.serverSDK()
	if err != nil {
		return api.ServerConnection{}, err
	}

	c, err := conn.Verify(ctx)
	if err != nil {
		return api.ServerConnection{}, err
	}

	return apiconv.ServerConnection(c), nil
}

func (s *service) DisconnectServer(ctx context.Context) error {
	conn, err := s.serverSDK()
	if err != nil {
		return err
	}

	return conn.Disconnect(ctx)
}
