package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func newProjectVersionDeleteCmd() *cobra.Command {
	var forget bool

	cmd := &cobra.Command{
		Use:   "delete <version> [project]",
		Short: "Delete the latest version of a project",
		Long: `Delete a version of a project with its tags. Only the latest version can be
deleted, and a project keeps at least one version. No file in the project
directory changes: it may then hold a pixi.toml and pixi.lock that are in no
version. The installed version cannot be deleted. Without a project, the project
whose directory holds the current directory is used.

A version that is on the server cannot be deleted: the next pull would bring
it back. A published version is deleted only with its publications: on a
terminal the command asks whether to unpublish it from its registries first,
and a no keeps what was published in the registries and forgets the
publications. Without a terminal it refuses and names the publications unless
--forget-publications is given, which forgets them without asking.

Usage:
  nebi project version delete <version> [project] [--forget-publications]

Examples:
  nebi project version delete latest                  # The latest version of the project in this directory
  nebi project version delete 9f2c1e7 myproject
  nebi project version delete latest myproject --forget-publications`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withSyncSession(cmd, "project version delete", func(c *syncSession) error {
				return runProjectVersionDelete(c, args[0], args[1:], forget)
			})
		},
	}

	cmd.Flags().BoolVar(&forget, "forget-publications", false, "Delete a published version, forgetting its publications; what was published stays in the registries")

	return cmd
}

func runProjectVersionDelete(c *syncSession, ref string, args []string, forget bool) error {
	p, id, err := projectArg(c.ctx, c.s, args)
	if err != nil {
		return err
	}

	v, err := resolveHere(c.ctx, c.s, p, id, ref)
	if err != nil {
		return err
	}

	// The delete runs first without forgetting the publications: the SDK
	// refuses for a publication only when nothing else refuses the delete,
	// so the question comes only then, and nothing is unpublished for a
	// delete that would fail anyway.
	err = c.s.DeleteVersion(c.ctx, id, v.ID, forget)
	if code, _ := errorCode(err); code == api.CodeVersionPublished && c.terminal() {
		err = askAndDelete(c, id, []string{v.ID}, func(forget bool) error {
			return c.s.DeleteVersion(c.ctx, id, v.ID, forget)
		})
	}

	if err != nil {
		if errors.Is(err, local.ErrVersionOnServer) {
			return &syncError{err: err, msg: fmt.Sprintf("version %s is on the server, and only a version that is not can be deleted here: the next pull would bring it back", local.ShortID(v.ID))}
		}

		return explainSync(err, p.Name)
	}

	fmt.Fprintf(os.Stderr, "Deleted version %s of project %s\n", local.ShortID(v.ID), terminalSafe(p.Name))

	return nil
}
