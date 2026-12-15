package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"github.com/nebari-dev/nebi/internal/client/boot"
	"github.com/nebari-dev/nebi/internal/client/server"
	"github.com/nebari-dev/nebi/internal/client/web"
	"github.com/nebari-dev/nebi/internal/frontend/clientapp"
	"github.com/spf13/cobra"
)

// Version is set via ldflags at build time.
var Version = "dev"

// Commit is the git commit hash, set via ldflags at build time.
var Commit = ""

// The environment variables of the embedding settings. A flag, when given,
// wins over its variable.
const (
	envBasePath       = "NEBI_WEB_BASE_PATH"
	envAllowedOrigins = "NEBI_WEB_ALLOWED_ORIGINS"
)

var (
	port           int
	basePath       string
	allowedOrigins []string
	// host is the removed --host flag, kept hidden to explain its removal.
	host string
)

var rootCmd = &cobra.Command{
	Use:   "nebi-web",
	Short: "Run the Nebi local web app",
	Long: `Start the Nebi local web app: the client API and the client UI on
127.0.0.1, for your browser. It prints a sign-in URL to open.

Only one nebi app runs for a data directory at a time. When the desktop app
or another nebi-web already runs for it, nebi-web prints that app's URL and
exits.

To embed nebi-web in another web application, such as JupyterLab, put it
behind that application's authenticated reverse proxy, which adds
"Authorization: Bearer <token>" to every request it forwards, with the token
from owner.json in the data directory, and changes no other header. Then set
the path the proxy serves it under (--base-path) and the public origins of
the proxy (--allowed-origin). Pages of an allowed origin can frame the UI
and call the API through the proxy, with everything you can do in nebi.

Environment:
  NEBI_DATA_DIR             Data directory (default: the OS application data directory)
  NEBI_PROJECTS_DIR         Where new projects go when no path is given (default: ~/nebi-projects)
  NEBI_PIXI_PATH            The pixi binary (default: pixi on PATH, else ~/.pixi/bin,
                            Homebrew's folders on macOS, or ~/.local/bin)
  NEBI_WEB_BASE_PATH        The base path, when --base-path is not given
  NEBI_WEB_ALLOWED_ORIGINS  The allowed origins, separated by commas, when no
                            --allowed-origin is given

Examples:
  nebi-web                    # Serve on 127.0.0.1:8460
  nebi-web --port 8080        # Serve on another port
  nebi-web --base-path /user/alice/nebi --allowed-origin https://hub.example.com
                              # Serve under /user/alice/nebi, framed by hub.example.com`,
	Args:          cobra.NoArgs,
	SilenceUsage:  true,
	SilenceErrors: true,
	RunE:          run,
}

var versionCmd = &cobra.Command{
	Use:   "version",
	Short: "Print the version",
	Long:  `Print the version of the nebi-web executable.`,
	Args:  cobra.NoArgs,
	Run: func(cmd *cobra.Command, args []string) {
		fmt.Printf("nebi-web version %s\n", Version)
	},
}

func init() {
	rootCmd.Flags().IntVarP(&port, "port", "p", web.DefaultPort, "Port to listen on, on 127.0.0.1")
	rootCmd.Flags().StringVar(&basePath, "base-path", "",
		"Serve the UI and the API under this path only, such as /user/alice/nebi (behind a reverse proxy)")
	rootCmd.Flags().StringArrayVar(&allowedOrigins, "allowed-origin", nil,
		"An origin whose pages may frame the UI and call the API through a reverse proxy, such as https://hub.example.com; repeat for more")
	rootCmd.Flags().StringVar(&host, "host", "", "Removed: nebi-web listens on 127.0.0.1 only")
	_ = rootCmd.Flags().MarkHidden("host")
	rootCmd.AddCommand(versionCmd)
}

// embedding reads the embedding settings from the flags, or from the
// environment where a flag is not given, and checks them.
func embedding(cmd *cobra.Command) (server.Embedding, error) {
	var e server.Embedding
	e.BasePath = basePath
	if !cmd.Flags().Changed("base-path") {
		e.BasePath = os.Getenv(envBasePath)
	}
	if _, err := server.ParseBasePath(e.BasePath); err != nil {
		return e, fmt.Errorf("the base path (--base-path or %s): %w", envBasePath, err)
	}
	e.AllowedOrigins = allowedOrigins
	if !cmd.Flags().Changed("allowed-origin") {
		e.AllowedOrigins = nil
		if v := os.Getenv(envAllowedOrigins); v != "" {
			for _, o := range strings.Split(v, ",") {
				// "a, b" is two origins: a space after the comma is not
				// part of the second.
				e.AllowedOrigins = append(e.AllowedOrigins, strings.TrimSpace(o))
			}
		}
	}
	for _, o := range e.AllowedOrigins {
		if _, err := server.ParseOrigin(o); err != nil {
			return e, fmt.Errorf("the allowed origins (--allowed-origin or %s): %w", envAllowedOrigins, err)
		}
	}
	return e, nil
}

func run(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("host") {
		return fmt.Errorf("--host was removed: nebi-web listens on 127.0.0.1 only, behind a session token")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("--port %d is not a port number", port)
	}
	embed, err := embedding(cmd)
	if err != nil {
		return err
	}
	dataDir, err := boot.DataDir()
	if err != nil {
		return err
	}
	assets, err := clientapp.Assets()
	if err != nil {
		return fmt.Errorf("loading the client UI: %w", err)
	}

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	// After the first signal, a second one stops the process at once.
	go func() {
		<-ctx.Done()
		stop()
	}()

	return web.Run(ctx, web.Options{
		Port:        port,
		DataDir:     dataDir,
		ProjectsDir: boot.ProjectsDir(),
		Version:     server.VersionInfo{NebiVersion: Version, Commit: Commit},
		Assets:      assets,
		Embedding:   embed,
		Stdout:      cmd.OutOrStdout(),
		Stderr:      cmd.ErrOrStderr(),
	})
}

func main() {
	if err := rootCmd.ExecuteContext(context.Background()); err != nil {
		fmt.Fprintf(os.Stderr, "Error: %v\n", err)
		os.Exit(1)
	}
}
