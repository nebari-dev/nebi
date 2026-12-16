package cli

import (
	"context"

	"github.com/spf13/cobra"
)

// Execute runs the nebi command with the process arguments and ctx as the
// command's context. When ctx ends, as on Ctrl-C, Wait cancels a job running
// in this process and detaches from one running in the nebi app. A caller
// that builds ctx with signal.NotifyContext should call its stop function
// once ctx ends, so that a second Ctrl-C ends the process (see Wait).
//
// When the returned error is an *ExitError, the process should exit with
// its Code; on any other error, with 1.
func Execute(ctx context.Context) error {
	return newRootCmd().ExecuteContext(ctx)
}

func newRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "nebi",
		Short: "Nebi - project management for Pixi",
		Long: `Nebi manages projects backed by Pixi workspaces.

Environment variables:
  NEBI_DATA_DIR      Override the data directory
  NEBI_PROJECTS_DIR  Directory for new projects when no path is given (default: ~/nebi-projects)
  NEBI_PIXI_PATH     Path to the pixi binary to use
  NEBI_SECRETS_KEY   Keep registry passwords and server tokens in a file in the data directory,
                     encrypted with this key of at least 32 characters, instead of the OS keyring`,
	}

	rootCmd.AddCommand(newProjectCmd())
	rootCmd.AddCommand(newRegistryCmd())
	rootCmd.AddCommand(newServerCmd())
	rootCmd.AddCommand(newPublishCmd())
	rootCmd.AddCommand(newUnpublishCmd())
	rootCmd.AddCommand(newImportCmd())
	rootCmd.AddCommand(newJobCmd())
	rootCmd.AddCommand(newStatusCmd(), newPushCmd(), newPullCmd(), newRebaseCmd())
	addVersion(rootCmd)

	return rootCmd
}
