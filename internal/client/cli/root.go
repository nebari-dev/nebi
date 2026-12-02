package cli

import "github.com/spf13/cobra"

// TODO: handle Ctrl-C. Build the context with signal.NotifyContext and run
// the root command with ExecuteContext, so that Ctrl-C ends cmd.Context()
// and Wait cancels a job running in this process.
func NewRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "nebi",
		Short: "Nebi - Local-first project management for Pixi",
		Long: `Nebi manages projects backed by Pixi workspaces and syncs them to remote servers.

Environment variables:
  NEBI_AUTH_TOKEN    API token for authentication (bypasses "nebi login")
  NEBI_REMOTE_URL    Remote server URL (paired with NEBI_AUTH_TOKEN)
  NEBI_DATA_DIR      Override the local data directory (default: ~/.local/share/nebi)`,
		Example: `  # Track a project and push it to a server
  nebi init
  nebi login https://nebi.company.com
  nebi push myproject:v1.0

  # Compare specs between directories or server versions
  nebi diff ./project-a ./project-b
  nebi diff myproject:v1 myproject:v2`,
	}

	rootCmd.AddCommand(newProjectCmd())

	return rootCmd
}
