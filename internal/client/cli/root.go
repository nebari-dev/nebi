package cli

import "github.com/spf13/cobra"

// Execute runs the nebi command with the process arguments.
//
// TODO: handle Ctrl-C. Build the context with signal.NotifyContext and run
// the root command with ExecuteContext, so that Ctrl-C ends cmd.Context()
// and Wait cancels a job running in this process.
func Execute() error {
	return newRootCmd().Execute()
}

func newRootCmd() *cobra.Command {
	rootCmd := &cobra.Command{
		Use:   "nebi",
		Short: "Nebi - project management for Pixi",
		Long: `Nebi manages projects backed by Pixi workspaces.

Environment variables:
  NEBI_DATA_DIR      Override the data directory
  NEBI_PROJECTS_DIR  Directory for new projects when no path is given (default: ~/nebi-projects)
  NEBI_PIXI_PATH     Path to the pixi binary to use`,
	}

	rootCmd.AddCommand(newProjectCmd())

	return rootCmd
}
