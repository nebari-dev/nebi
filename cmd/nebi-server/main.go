package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/server"
)

// Version is set via ldflags at build time.
var Version = "dev"

// Commit is the git commit hash, set via ldflags at build time.
var Commit = ""

var (
	host string
	port int
)

var rootCmd = &cobra.Command{
	Use:   "nebi-server",
	Short: "Run the Nebi team server",
	Long: `Start the Nebi team server: the HTTP API under <server.base_path>/api/v1,
and the server UI at every other path under <server.base_path>.

It reads config.yaml from the working directory or /etc/nebi, and NEBI_
environment variables, which override the file (NEBI_ and the key in upper
case with "." as "_"):
  server.host, server.port       where it listens (default port 8460)
  server.base_path               a prefix for every route, behind a proxy
  database.driver, database.dsn  sqlite (default, ./nebi.db) or postgres;
                                 it needs a new, empty database
  limits.request_body_bytes      the largest request body (default 20 MiB)
  log.format, log.level          text or json; debug, info, warn or error

Authentication is delegated to an OpenID Connect provider; the server
accepts the access tokens it issues and issues none itself:
  NEBI_AUTH_TYPE               oidc (default), or dummy for development and
                               testing only: any JWT with a "user" claim is
                               believed, nothing is verified
  NEBI_AUTH_OIDC_ADMIN_GROUPS  groups whose members are admins, also with dummy
  NEBI_AUTH_OIDC_ISSUER_URL    issuer; must match the tokens' "iss" claim
  NEBI_AUTH_OIDC_CLIENT_ID     the client the tokens are issued for
  NEBI_AUTH_OIDC_SCOPES        scopes clients request (default openid,profile,email)
  NEBI_AUTH_OIDC_DISCOVERY_URL optional back-channel discovery URL

On SIGINT or SIGTERM it stops taking requests and lets the running ones
finish, for up to 30 seconds.

Examples:
  nebi-server                    # Run the server
  nebi-server --port 8080        # Override port
  nebi-server --host 127.0.0.1   # Bind only to loopback`,
	Args: cobra.NoArgs,
	Run:  run,
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version",
	Long:  `Print the version of the nebi-server executable.`,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("nebi-server version %s\n", Version)
	},
}

func init() {
	rootCmd.Flags().StringVar(&host, "host", "", "Bind host/IP (overrides server.host), e.g. 127.0.0.1")
	rootCmd.Flags().IntVarP(&port, "port", "p", 0, "Port to run server on (overrides server.port)")

	rootCmd.AddCommand(versionCmd)
}

func run(cmd *cobra.Command, args []string) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		// After the first signal a second one ends the process at once.
		<-ctx.Done()
		stop()
	}()

	err := server.Run(ctx, server.Config{
		Host:    host,
		Port:    port,
		Version: Version,
		Commit:  Commit,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}

func main() {
	if err := rootCmd.Execute(); err != nil {
		os.Exit(1)
	}
}
