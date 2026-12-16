// Package server is the composition root of the team server
// (https://github.com/nebari-dev/nebi/issues/737): Run reads the
// configuration, opens the database, migrates it, builds
// internal/server/core and internal/server/api over it, and serves the API
// and, next to it, the server UI of internal/server/ui. It holds no rule
// of its own.
package server

import (
	"context"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync/atomic"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// DefaultShutdownTimeout is how long Run lets the requests in flight
// finish once it is asked to stop, when Config.ShutdownTimeout is zero.
const DefaultShutdownTimeout = 30 * time.Second

// Config is what cmd/nebi-server passes to Run: its flags and the build.
// Everything else comes from the configuration file and the NEBI_
// environment variables.
type Config struct {
	// Host and Port, when set, override server.host and server.port (the
	// --host and --port flags).
	Host string
	Port int
	// Version and Commit are what GET /version reports about the build.
	Version string
	Commit  string

	// The fields below are for tests and for a program that embeds the
	// server. cmd/nebi-server leaves them empty.

	// ConfigFile is the configuration file to read. Empty means config.yaml
	// in the working directory, else /etc/nebi/config.yaml, else none.
	ConfigFile string
	// LookupEnv reads the NEBI_ environment variables. Nil means
	// os.LookupEnv.
	LookupEnv func(string) (string, bool)
	// Listener, when set, is where Run serves, instead of listening on
	// server.host and server.port. Run closes it.
	Listener net.Listener
	// LogOutput gets the server's log. Nil means os.Stdout.
	LogOutput io.Writer
	// ShutdownTimeout is how long the requests in flight may take to
	// finish once ctx is done. Zero means DefaultShutdownTimeout.
	ShutdownTimeout time.Duration
	// UIAssets is the server UI app to serve. Nil means the app embedded
	// in the binary (serverapp.Assets()).
	UIAssets fs.FS
}

// Run runs the team server until ctx is done, then stops taking requests
// and lets the ones in flight finish within Config.ShutdownTimeout. It
// returns nil after a clean stop, and an error when the configuration is
// not valid, the database cannot be opened or belongs to the old server,
// the server cannot listen, or a request was still running when the time
// limit passed.
//
// It starts nothing else: there is no queue, worker or job of any kind on
// the server, and one mode.
func Run(ctx context.Context, cfg Config) error {
	s, err := loadSettings(cfg)
	if err != nil {
		if cfg.Listener != nil {
			_ = cfg.Listener.Close()
		}
		return fmt.Errorf("configuration: %w", err)
	}
	logOutput := cfg.LogOutput
	if logOutput == nil {
		logOutput = os.Stdout
	}
	logger := s.logger(logOutput)
	logger.Info("starting nebi-server", "version", cfg.Version, "commit", cfg.Commit)

	// Every refusal that needs no database comes before the database is
	// opened, so a server that cannot start creates and changes nothing.
	listener := cfg.Listener
	defer func() {
		if listener != nil {
			_ = listener.Close()
		}
	}()
	if listener == nil {
		addr := net.JoinHostPort(s.Server.Host, strconv.Itoa(s.Server.Port))
		if listener, err = net.Listen("tcp", addr); err != nil {
			return fmt.Errorf("listening on %s: %w", addr, err)
		}
	}

	// The UI is built here, so a configuration it refuses is refused
	// before the database is opened. The token endpoint it needs comes
	// from the API, built below, once that has read the identity
	// provider's discovery document.
	var apiServer atomic.Pointer[api.Server]
	tokenEndpoint := func() string {
		if h := apiServer.Load(); h != nil {
			return h.TokenEndpoint()
		}
		return ""
	}
	uiHandler, err := newUI(cfg.UIAssets, s, tokenEndpoint, logger)
	if err != nil {
		return err
	}

	db, err := core.Open(s.databaseOptions())
	if err != nil {
		return fmt.Errorf("opening the database (database.driver %s): %w", s.Database.Driver, err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		return fmt.Errorf("opening the database: %w", err)
	}
	defer func() { _ = sqlDB.Close() }()
	if err := core.Migrate(ctx, db); err != nil {
		return fmt.Errorf("migrating the %s database: %w", s.Database.Driver, err)
	}
	logger.Info("database ready", "driver", s.Database.Driver)

	svc, err := core.New(core.Options{
		DB:          db,
		AdminGroups: splitList(s.Auth.OIDCAdminGroups),
	})
	if err != nil {
		return err
	}
	handler, err := api.New(api.Options{
		Core:      svc,
		Auth:      s.authOptions(),
		BasePath:  s.Server.BasePath,
		BodyLimit: s.Limits.RequestBodyBytes,
		Build:     api.BuildInfo{Version: cfg.Version, Commit: cfg.Commit},
		Logger:    logger,
	})
	if err != nil {
		return err
	}
	apiServer.Store(handler)

	// The HTTP layer's background work, the identity provider's discovery
	// and key fetches, must outlive ctx: requests still in flight after a
	// signal may need the keys. It stops when Run returns.
	bgCtx, stopBackground := context.WithCancel(context.WithoutCancel(ctx))
	handler.Start(bgCtx)
	defer func() {
		stopBackground()
		handler.Stop()
	}()

	// requestCtx is the parent of every request's context. It does not
	// derive from ctx, so a signal does not cancel the requests in flight.
	// It is cancelled when Run returns, which is when the time limit to
	// stop passes if requests are still running: closing a connection
	// cancels its request's context only once the request's body has been
	// read, and a request may still be waiting before that.
	requestCtx, cancelRequests := context.WithCancel(context.WithoutCancel(ctx))
	defer cancelRequests()
	readTimeout := time.Duration(s.Server.ReadTimeoutSeconds) * time.Second
	var writeTimeout time.Duration
	if readTimeout > 0 {
		// A request may take the read timeout to arrive, and then has a
		// minute to be answered.
		writeTimeout = readTimeout + writeTimeoutGrace
	}
	srv := &http.Server{
		Handler:           route(s.Server.BasePath, handler, uiHandler),
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
		BaseContext:       func(net.Listener) context.Context { return requestCtx },
		ErrorLog:          slog.NewLogLogger(logger.Handler(), slog.LevelWarn),
	}

	served := make(chan error, 1)
	go func() { served <- srv.Serve(listener) }()
	logger.Info("nebi-server listening", "address", listener.Addr().String(),
		"ui", "http://"+listener.Addr().String()+s.Server.BasePath+"/",
		"api", "http://"+listener.Addr().String()+s.Server.BasePath+api.Prefix)

	select {
	case err := <-served:
		listener = nil // Serve closed it
		return fmt.Errorf("serving: %w", err)
	case <-ctx.Done():
	}
	listener = nil // Shutdown closes it

	timeout := cfg.ShutdownTimeout
	if timeout <= 0 {
		timeout = DefaultShutdownTimeout
	}
	logger.Info("stopping: no new requests, waiting for the running ones", "time_limit", timeout.String())
	stopCtx, cancelStop := context.WithTimeout(context.WithoutCancel(ctx), timeout)
	defer cancelStop()
	if err := srv.Shutdown(stopCtx); err != nil {
		_ = srv.Close()
		<-served
		logger.Error("stopped before every request finished", "time_limit", timeout.String())
		return fmt.Errorf("stopping: requests were still running after %s: %w", timeout, err)
	}
	<-served
	logger.Info("nebi-server stopped")
	return nil
}
