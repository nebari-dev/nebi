package cli

import "github.com/spf13/cobra"

// RootCommand returns a new nebi command tree, as Execute builds it, for
// cmd/nebi-cli/gendocs, which writes the CLI reference page from it
// (https://github.com/nebari-dev/nebi/issues/743, assumption 23). Run a
// command with Execute, not with this tree.
func RootCommand() *cobra.Command {
	return newRootCmd()
}
