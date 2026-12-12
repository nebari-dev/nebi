package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

func newImportCmd() *cobra.Command {
	var (
		req          registry.ImportProjectRequest
		registryName string
		fromServer   string
		version      string
	)

	cmd := &cobra.Command{
		Use:   "import (<reference> | --from-server <project>)",
		Short: "Import a project from an OCI registry or from the connected server",
		Long: `Import a bundle from an OCI registry, or a project from the connected nebi
server, as a new project, tracked like any other.

From a registry, the project's first version is the bundle's pixi.toml and
pixi.lock, byte for byte, and it can be installed, versioned and published.

The reference is host/repository:tag or host/repository@sha256:<digest>. The
saved registry that matches its host supplies the credentials, or the bundle
is read anonymously when none does. --registry names the registry to use
instead; the reference may then leave out the host, and is read in that
registry, under its namespace.

--name is the project name, and is required: the name in the bundle's
pixi.toml is not used, and is not rewritten either. The project directory is
set with --path, as for 'nebi project create'. A directory that already holds
a pixi.toml or a pixi.lock is refused.

The bundle is read first, so a wrong reference, refused credentials or an
artifact that is not a nebi bundle is reported before a project is created.
The command then waits for the import, and prints where the project is. A
failed import leaves no project behind.

With --from-server, <project> is a project on the connected server, named by
its name or its ID. Every version of the server project is recorded, with its
tags and publication records, and the project is linked to it, so it can be
pushed to and pulled from. The latest version, or the one --version names (a
version ID, a unique prefix of one, or a server tag), is written to the project
directory. --name is the local project name, by default the server project's
name. The same server project can be imported any number of times, under
different names. The server project is read first, so one that does not exist
or is not shared with you is reported before a project is created.
--from-server and a registry reference, or --registry, do not go together.

Usage:
  nebi import <reference> --name <name> [--path <dir>] [--registry <name>] [--install]
  nebi import --from-server <project> [--name <name>] [--path <dir>] [--version <ref>] [--install]

Examples:
  nebi import ghcr.io/nebari-dev/my-env:a3f9c1b --name my-env                 # Import by tag
  nebi import ghcr.io/nebari-dev/my-env@sha256:<digest> --name my-env         # Import by digest
  nebi import my-env:a3f9c1b --registry ghcr --name my-env                     # Read in the registry called ghcr
  nebi import ghcr.io/nebari-dev/my-env:a3f9c1b --name my-env --path ./my-env --install
  nebi import --from-server data-science                                       # Import a server project
  nebi import --from-server data-science --name ds-old --version stable --install`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			if err := checkImportArgs(cmd, args); err != nil {
				return err
			}

			// A name that cannot be a project's fails here, before the
			// registry or the server is read; a taken one fails when the
			// import starts. With --from-server the name may be left out.
			if req.Name != "" || !cmd.Flags().Changed("from-server") {
				if err := local.CheckNameFormat(req.Name); err != nil {
					return fmt.Errorf("import failed: %w", err)
				}
			}

			// As in project create: the request carries an absolute path,
			// because the process that imports need not share this
			// command's working directory.
			if req.Path != "" {
				if req.Path, err = filepath.Abs(req.Path); err != nil {
					return fmt.Errorf("unable to resolve --path: %w", err)
				}
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if cmd.Flags().Changed("from-server") {
				return escapeError(withHandle(cmd, "import", func(ctx context.Context, s handle) error {
					return runImportFromServer(ctx, s, fromServer, sdkserver.ImportServerProjectRequest{
						Name: req.Name, Path: req.Path, Version: version, Install: req.Install,
					})
				}))
			}

			req.Reference = args[0]

			return withHandle(cmd, "import", func(ctx context.Context, s handle) error {
				return runImport(ctx, s, req, registryName)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&req.Name, "name", "", "Name of the new project (required for a registry reference; default with --from-server: the server project's name)")
	f.StringVar(&fromServer, "from-server", "", "Import this project of the connected server, named by its name or its ID, instead of a registry reference")
	f.StringVar(&version, "version", "", "With --from-server: the version to write to the project directory, a version ID, a unique prefix of one, or a server tag (default: the server's latest)")
	f.StringVar(&req.Path, "path", "", "Project directory, relative to the current directory unless absolute; may be an existing directory that has no pixi.toml or pixi.lock (default: ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set)")
	f.StringVar(&registryName, "registry", "", "Name of the saved registry whose credentials read the bundle; the reference may then leave out the host")
	f.BoolVar(&req.Install, "install", false, "Also run pixi install once the version is recorded")
	cmd.MarkFlagDirname("path")

	return cmd
}

// checkImportArgs refuses the combinations of arguments and flags that do
// not go together: --from-server takes the place of a registry reference
// and of --registry, and --version goes with it only. A registry reference
// needs --name.
func checkImportArgs(cmd *cobra.Command, args []string) error {
	fromServer := cmd.Flags().Changed("from-server")
	switch {
	case fromServer && len(args) == 1:
		return errors.New("--from-server and a registry reference are mutually exclusive: import from the server or from a registry")
	case fromServer && cmd.Flags().Changed("registry"):
		return errors.New("--registry does not go with --from-server: it names a registry to read a reference in")
	case fromServer:
		if v, _ := cmd.Flags().GetString("from-server"); strings.TrimSpace(v) == "" {
			return errors.New("--from-server needs a server project's name or ID")
		}
	case len(args) == 0:
		return errors.New("give a registry reference, or --from-server <project>")
	case cmd.Flags().Changed("version"):
		return errors.New("--version goes with --from-server: a registry reference names its version itself")
	case !cmd.Flags().Changed("name"):
		return errors.New(`required flag(s) "name" not set`)
	}

	return nil
}

// runImport inspects the reference, starts the import and waits for it.
func runImport(ctx context.Context, s handle, req registry.ImportProjectRequest, registryName string) error {
	if registryName != "" {
		id, err := s.RegistryID(ctx, registryName)
		if err != nil {
			return err
		}

		req.RegistryID = &id
	}

	info, err := s.InspectBundle(ctx, req.Reference, req.RegistryID)
	if err != nil {
		return withRegistryHint(err)
	}

	p, job, err := s.ImportProject(ctx, req)
	if err != nil {
		return withRegistryHint(err)
	}

	fmt.Fprintf(os.Stderr, "Importing %s (%s, platforms %s) as project %q at %s\n",
		req.Reference, info.Digest, platformsText(info.Platforms), p.Name, p.Path)

	// Wait before s.close: closing the runner cancels running jobs.
	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return importJobError(p.Name, final)
	}

	if req.Install {
		fmt.Fprintf(os.Stderr, "Imported and installed project %q at %s\n", p.Name, p.Path)
	} else {
		fmt.Fprintf(os.Stderr, "Imported project %q at %s\n", p.Name, p.Path)
	}

	return nil
}

// withRegistryHint says how to settle a reference that several saved
// registries match. The SDK's error ends with their names.
func withRegistryHint(err error) error {
	if !errors.Is(err, registry.ErrAmbiguousRegistry) {
		return err
	}

	return fmt.Errorf("%w; name one with --registry <name>", err)
}

// importJobError is the error for an import job that failed or was
// cancelled, with the job's own error as the reason.
//
// Until the version is recorded, a failed or cancelled import removes the
// project, so there is nothing to clean up. Once it is recorded (the job
// carries its ID), only the install asked for with --install did not
// finish: the project is kept and usable.
func importJobError(name string, job jobs.Job) error {
	what, outcome := "import job", "failed"
	if job.VersionID != nil {
		what = "install"
	}

	if job.Status == jobs.StatusCancelled {
		outcome = "was cancelled"
	}

	if job.Error != "" {
		outcome += ": " + job.Error
	}

	if job.VersionID != nil {
		return fmt.Errorf("the %s %s; project %q is imported with version %s and is not installed",
			what, outcome, name, local.ShortID(*job.VersionID))
	}

	return fmt.Errorf("the %s %s; no project was created", what, outcome)
}

func platformsText(platforms []string) string {
	if len(platforms) == 0 {
		return "none"
	}

	return strings.Join(platforms, ", ")
}
