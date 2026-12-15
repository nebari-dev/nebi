package cli

import (
	"fmt"

	"github.com/spf13/cobra"
)

// Version and Commit are the build's version and git commit. The build sets
// them with the linker:
//
//	-X github.com/nebari-dev/nebi/internal/client/cli.Version=<version>
//	-X github.com/nebari-dev/nebi/internal/client/cli.Commit=<commit>
//
// as the Makefile and .goreleaser.yaml do for cmd/nebi-cli. Version is
// also what a command that takes the owner lock publishes in owner.json.
var (
	Version = "dev"
	Commit  = ""
)

// versionLine is what nebi version and nebi --version print.
func versionLine() string {
	if Commit == "" {
		return fmt.Sprintf("nebi version %s\n", Version)
	}

	return fmt.Sprintf("nebi version %s (commit %s)\n", Version, Commit)
}

// newVersionCmd is nebi version. It opens nothing in the data directory,
// so it runs while another process holds the owner lock.
func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the version",
		Long:  `Print the version and the git commit of the nebi executable.`,
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprint(cmd.OutOrStdout(), versionLine())
		},
	}
}

// addVersion gives root nebi version and the --version flag, which print
// the same line.
func addVersion(root *cobra.Command) {
	root.Version = Version
	root.SetVersionTemplate(versionLine())
	root.AddCommand(newVersionCmd())
}
