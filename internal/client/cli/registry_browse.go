package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

func newRegistryBrowseCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "browse <name> [<repository>]",
		Short: "List a registry's repositories, or a repository's tags",
		Long: `List the repositories under a registry's namespace, or, with a repository,
that repository's tags and the digest each names. The registry is read with
its stored credentials.

At most 1,000 entries are shown; when there are more, a line after the list
says so, and anything not shown can still be imported by its reference. The
list is not filtered down to nebi bundles: 'nebi import' reports one that is
not.

Some registries, such as ghcr.io and Docker Hub, do not list their
repositories. Their tags can still be listed one repository at a time.

Usage:
  nebi registry browse <name> [<repository>] [--json]

Examples:
  nebi registry browse ghcr                       # List the repositories
  nebi registry browse ghcr nebari-dev/my-env     # List a repository's tags
  nebi registry browse ghcr --json                # List the repositories in JSON format`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			s, err := openHandle(cmd.Context(), os.Stderr)
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.close()) }()

			if len(args) == 2 {
				err = runRegistryBrowseTags(cmd.Context(), s, args[0], args[1], outputJSON)
			} else {
				err = runRegistryBrowse(cmd.Context(), s, args[0], outputJSON)
			}

			if err != nil {
				return fmt.Errorf("registry browse failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

// browseHandle is what browse needs of a handle: the registry lookup and
// the listings.
type browseHandle interface {
	registries
	imports
}

func runRegistryBrowse(ctx context.Context, s browseHandle, name string, outputJSON bool) error {
	_, id, err := findRegistry(ctx, s, name)
	if err != nil {
		return err
	}

	list, err := s.ListRepositories(ctx, id)
	if errors.Is(err, registry.ErrBrowseUnsupported) {
		return fmt.Errorf("%w; list a repository's tags instead with 'nebi registry browse %s <repository>'", err, name)
	}

	if err != nil {
		return err
	}

	// --json prints the client API's type, the body of
	// GET /registries/{id}/repositories, truncated included.
	if outputJSON {
		return writeJSON(list)
	}

	if len(list.Repositories) == 0 {
		fmt.Fprintf(os.Stderr, "No repositories in registry %q.\n", name)

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "REPOSITORY")

	for _, r := range list.Repositories {
		fmt.Fprintln(w, r.Name)
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the repository list: %w", err)
	}

	if list.Truncated {
		printTruncated(len(list.Repositories), "repositories")
	}

	return nil
}

func runRegistryBrowseTags(ctx context.Context, s browseHandle, name, repository string, outputJSON bool) error {
	_, id, err := findRegistry(ctx, s, name)
	if err != nil {
		return err
	}

	list, err := s.ListTags(ctx, id, repository)
	if err != nil {
		return err
	}

	// As for repositories, --json prints the body of
	// GET /registries/{id}/tags.
	if outputJSON {
		return writeJSON(list)
	}

	if len(list.Tags) == 0 {
		fmt.Fprintf(os.Stderr, "No tags in %s in registry %q.\n", repository, name)

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TAG\tDIGEST")

	for _, t := range list.Tags {
		fmt.Fprintf(w, "%s\t%s\n", t.Name, t.Digest)
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the tag list: %w", err)
	}

	if list.Truncated {
		printTruncated(len(list.Tags), "tags")
	}

	return nil
}

// printTruncated says, after a listing the registry cut, that only the
// first shown entries are listed, and how to reach the others.
func printTruncated(shown int, what string) {
	fmt.Fprintf(os.Stderr, "Only the first %d %s are shown. Import any other with 'nebi import <reference> --name <name>'.\n", shown, what)
}
