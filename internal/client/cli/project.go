package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func newProjectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "Manage projects",
	}

	createCmd := newProjectCreateCmd()
	listCmd := newProjectListCmd()
	showCmd := newProjectShowCmd()
	renameCmd := newProjectRenameCmd()
	deleteCmd := newProjectDeleteCmd()

	cmd.AddCommand(createCmd)
	cmd.AddCommand(listCmd)
	cmd.AddCommand(showCmd)
	cmd.AddCommand(renameCmd)
	cmd.AddCommand(deleteCmd)

	return cmd
}

func newProjectCreateCmd() *cobra.Command {
	var (
		packages      []string
		manifestFname string
	)

	cfg := local.CreateProjectRequest{
		Spec: &artifact.Spec{},
	}

	cmd := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a new project",
		Long: `Create a new project and register it for tracking.

The manifest is supplied in one of two ways, which cannot be combined:
  --platform, --channel, --package   Build a new pixi.toml from flags. At least
                                     one --platform and one --channel are required.
  --from-file <pixi.toml>            Copy an existing pixi.toml file. It must declare
                                     at least one platform. Its [workspace].name is
                                     set to <name>.

The project directory is set with --path. When --path is omitted, the directory
is ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set. The
manifest is written to pixi.toml in that directory, which must not already
contain a pixi.toml.

Usage:
  nebi project create <name> [--path <dir>] [--platform <platform>]... [--channel <channel>]...
                             [--package <spec>]... [--from-file <pixi.toml>]
                             [--description <text>] [--tag <tag>]... [--install]

Examples:
  nebi project create myproject --platform linux-64 --channel conda-forge    # Create a project from flags
  nebi project create myproject --from-file ./pixi.toml                      # Create a project from a pixi.toml file
  nebi project create myproject --from-file ./pixi.toml --path ./myproject   # Create a project in the given directory`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cfg.Name = args[0]

			if err := parseCreateProjectFlags(&cfg, packages, manifestFname); err != nil {
				// A manifest file that cannot be read is not a usage error:
				// the flags were right. os.ReadFile returns a *fs.PathError.
				var pathErr *fs.PathError
				cmd.SilenceUsage = errors.As(err, &pathErr)

				// parseCreateProjectFlags returns formatted error, use as is
				return err
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			s, err := createService(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.close()) }()

			if err := runProjectCreate(cmd.Context(), s, cfg); err != nil {
				return fmt.Errorf("project create failed: %w", err)
			}

			return nil
		},
	}

	f := cmd.Flags()
	f.StringVar(&cfg.Path, "path", "", "Project directory, relative to the current directory unless absolute; may be an existing directory that has no pixi.toml. 'nebi project delete --delete-files' removes it with all its contents (default: ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set)")
	f.StringSliceVar(&cfg.Spec.Platforms, "platform", nil, "Target platform (may be repeated)")
	f.StringSliceVar(&cfg.Spec.Channels, "channel", nil, "Conda channel (may be repeated)")
	f.StringArrayVar(&packages, "package", nil, "Package specification, one package per flag (may be repeated)")
	f.StringVar(&manifestFname, "from-file", "", "Path to a pixi.toml file to use as the manifest; cannot be combined with --platform, --channel or --package")
	f.StringVar(&cfg.Description, "description", "", "Description written to [workspace].description in pixi.toml")
	f.StringSliceVar(&cfg.Tags, "tag", nil, "Tag for the project's first version (may be repeated)")
	f.BoolVar(&cfg.Install, "install", false, "Also run pixi install after pixi lock")

	cmd.MarkFlagDirname("path")
	cmd.MarkFlagFilename("from-file", "toml")

	return cmd
}

func newProjectListCmd() *cobra.Command {
	var outputJson bool

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List tracked projects",
		Long: `List all projects tracked by nebi.

Usage:
  nebi project list [--json]

Examples:
  nebi project list           # List projects
  nebi project list --json    # List projects in JSON format`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			s, err := createService(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.close()) }()

			if err := runProjectList(cmd.Context(), s, outputJson); err != nil {
				return fmt.Errorf("project list failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJson, "json", false, "Output as JSON")

	return cmd
}

func newProjectShowCmd() *cobra.Command {
	var outputJson bool

	cmd := &cobra.Command{
		Use:   "show <name>",
		Short: "Show the details of a project",
		Long: `Show the details of a tracked project.

Usage:
  nebi project show <name> [--json]

Examples:
  nebi project show myproject           # Show project details
  nebi project show myproject --json    # Show project details in JSON format`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			s, err := createService(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.close()) }()

			if err := runProjectShow(cmd.Context(), s, args[0], outputJson); err != nil {
				return fmt.Errorf("project show failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&outputJson, "json", false, "Output as JSON")

	return cmd
}

func newProjectRenameCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rename <name> <new-name>",
		Short: "Rename a project",
		Long: `Rename a tracked project. The new name is validated against the same rules
that apply to 'nebi project create'. The project directory and the name in
pixi.toml are not changed.

Usage:
  nebi project rename <name> <new-name>

Examples:
  nebi project rename myproject newname    # Rename myproject to newname`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			s, err := createService(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.close()) }()

			if err := runProjectRename(cmd.Context(), s, args[0], args[1]); err != nil {
				return fmt.Errorf("project rename failed: %w", err)
			}

			return nil
		},
	}

	return cmd
}

func newProjectDeleteCmd() *cobra.Command {
	var (
		cfg   local.DeleteProjectOptions
		force bool
	)

	cmd := &cobra.Command{
		Use:     "delete <name>",
		Aliases: []string{"rm"},
		Short:   "Delete a project",
		Long: `Delete a tracked project.

Without --delete-files, nebi's records of the project are removed. The files
in the project directory are left in place, and the directory path is printed.

With --delete-files, the whole project directory is also removed, including
files nebi did not write, whether nebi created the directory or the project
was created in an existing one. Before anything is removed, the directory is
printed with a warning that everything in it will be removed, and
confirmation is requested. --force skips the confirmation. When the input is
not a terminal, the command refuses unless --force is given.

A project that was pushed to a server is not deleted from the server.

Usage:
  nebi project delete <name> [--delete-files] [--force]

Examples:
  nebi project delete myproject                           # Delete the project and leave its files in place
  nebi project delete myproject --delete-files            # Also remove the project directory, after confirmation
  nebi project delete myproject --delete-files --force    # Remove the project directory without confirmation`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) (err error) {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			s, err := createService(cmd.Context())
			if err != nil {
				return err
			}
			defer func() { err = errors.Join(err, s.close()) }()

			if err := runProjectDelete(cmd.Context(), s, cfg); err != nil {
				return fmt.Errorf("project delete failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&cfg.DeleteFiles, "delete-files", false,
		"Also remove the whole project directory, including files nebi did not write")
	cmd.Flags().BoolVar(&force, "force", false, "Skip the confirmation prompt")

	return cmd
}

func runProjectCreate(ctx context.Context, s *service, cfg local.CreateProjectRequest) error {
	// The SDK's errors are returned as they are: the command adds the one
	// prefix that names it (see RunE).
	p, job, err := s.sdk.CreateProject(ctx, cfg)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Creating project %q at %s\n", p.Name, p.Path)

	// Wait before s.close: closing the runner cancels running jobs.
	res, err := Wait(ctx, Runner(s.runner), job.ID, os.Stderr)
	if err != nil {
		return fmt.Errorf("unable to follow the create job: %w", err)
	}

	if res.Job.Status == jobs.StatusCompleted {
		fmt.Fprintf(os.Stderr, "Created project %q\n", p.Name)

		return nil
	}

	return createJobError(p.Name, res.Job)
}

// createJobError is the error for a create job that failed or was
// cancelled. It gives the job's own error as the reason; pixi's output is
// already in the log.
//
// What is left depends on how far the job got. Before the first version
// is recorded, the project has no versions and can only be removed. Once
// it is recorded (the job carries its ID), only the install asked for with
// --install did not finish: the project is usable, so the error does not
// say to remove it.
func createJobError(name string, job jobs.Job) error {
	what, outcome := "create job", "failed"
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
		return fmt.Errorf("the %s %s; project %q is created with version %s and is not installed",
			what, outcome, name, local.ShortID(*job.VersionID))
	}

	return fmt.Errorf("the %s %s; project %q is kept, remove it with 'nebi project delete %s'", what, outcome, name, name)
}

func runProjectList(ctx context.Context, s *service, outputJson bool) error {
	projects, err := s.sdk.ListProjects(ctx)
	if err != nil {
		return err
	}

	// --json prints the client API's types, so the output is the same
	// when an owner's client API answers the command: an ID that is not
	// set is null, not left out. The list is the body of GET /projects,
	// envelope included.
	if outputJson {
		out := api.ProjectList{Projects: make([]api.ProjectSummary, len(projects))}
		for i, p := range projects {
			out.Projects[i] = apiconv.ProjectSummary(p)
		}

		return writeJSON(out)
	}

	if len(projects) == 0 {
		fmt.Fprintln(os.Stderr, "No tracked projects. Run 'nebi project create' to create one.")

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tORIGIN\tORIGIN_ID\tID\tPATH")

	for _, p := range projects {
		// ORIGIN and ORIGIN_ID are always "-" for now. They come from the
		// project's Remotes, which stay empty until sdk/remote lands.
		// TODO: fill them from Remotes once sdk/remote lands.
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			p.Name, p.State, "-", "-", p.ID.String(), p.Path)
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write project list: %w", err)
	}

	return nil
}

func runProjectShow(ctx context.Context, s *service, name string, outputJson bool) error {
	// check given name format before use
	if err := local.CheckNameFormat(name); err != nil {
		return err
	}

	id, err := findProjectID(ctx, s, name)
	if err != nil {
		return err
	}

	p, err := s.sdk.GetProject(ctx, id)
	if err != nil {
		return err
	}

	// As in list, --json prints the client API's type.
	if outputJson {
		return writeJSON(apiconv.ProjectDetail(p))
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Name:\t%s\n", p.Name)
	fmt.Fprintf(w, "ID:\t%s\n", p.ID)
	fmt.Fprintf(w, "Path:\t%s\n", p.Path)
	fmt.Fprintf(w, "State:\t%s\n", p.State)

	if p.JobID != nil {
		fmt.Fprintf(w, "Job:\t%s\n", p.JobID)
	}

	fmt.Fprintf(w, "Versions:\t%d\n", p.VersionCount)
	fmt.Fprintf(w, "Latest version:\t%s\n", versionText(p.LatestVersion))
	fmt.Fprintf(w, "Installed version:\t%s\n", versionText(p.InstalledVersion))
	fmt.Fprintf(w, "Last installed version:\t%s\n", versionText(p.LastInstalledVersion))
	// Origin is always "-" for now, as in list.
	// TODO: fill it from Remotes once sdk/remote lands.
	fmt.Fprintf(w, "Origin:\t%s\n", "-")
	fmt.Fprintf(w, "Created:\t%s\n", p.CreatedAt.Local().Format(time.DateTime))

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write project details: %w", err)
	}

	return nil
}

func runProjectRename(ctx context.Context, s *service, name, newName string) error {
	// check name and new name format before use
	if err := local.CheckNameFormat(name); err != nil {
		return err
	} else if err := local.CheckNameFormat(newName); err != nil {
		return err
	}

	id, err := findProjectID(ctx, s, name)
	if err != nil {
		return err
	}

	if newName == name {
		fmt.Fprintf(os.Stderr, "New name %q is the same as the current name, project %q unchanged\n", newName, name)

		return nil
	}

	p, err := s.sdk.RenameProject(ctx, id, newName)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Renamed project %q to %q\n", name, p.Name)

	return nil
}

// errDeleteNotImplemented is what 'project delete' returns until it is
// written, so the command never reports a delete it did not do.
var errDeleteNotImplemented = errors.New("not implemented yet")

func runProjectDelete(ctx context.Context, s *service, cfg local.DeleteProjectOptions) error {
	// TODO(#664): write delete. The SDK this branch sits on has #694 now:
	// DeleteFiles removes the whole project directory, and a protected one
	// is refused with ErrProtectedPath, which is what the delete help
	// describes.
	return errDeleteNotImplemented
}

func parsePackage(s string) (artifact.Package, error) {
	v := strings.TrimSpace(s)
	name, rest := v, ""

	if i := strings.IndexAny(v, packageOperatorChar+" "); i >= 0 {
		name, rest = v[:i], strings.TrimLeft(v[i:], " ")
	}

	if name == "" {
		return artifact.Package{}, errors.New("missing package name")
	}

	constraint := strings.TrimLeft(rest, packageOperatorChar)

	p := artifact.Package{
		Name:       name,
		Operator:   rest[:len(rest)-len(constraint)],
		Constraint: strings.TrimLeft(constraint, " "),
	}

	if _, err := p.VersionSpec(); err != nil {
		return artifact.Package{}, err
	}

	return p, nil
}

const packageOperatorChar = "=<>!~"

// parsePackages parses the --package values. Each value is one package: a
// comma is never a separator, so a value such as "numpy,scipy" is passed on
// as it is and refused as a package name by the SDK. Several packages are
// given by repeating the flag.
func parsePackages(in []string) ([]artifact.Package, error) {
	pkgs := make([]artifact.Package, 0, len(in))

	for _, s := range in {
		p, err := parsePackage(s)
		if err != nil {
			return nil, fmt.Errorf("invalid --package value %q: %w", s, err)
		}

		pkgs = append(pkgs, p)
	}

	return pkgs, nil
}

// errEmptyManifest: the --from-file file has no content.
var errEmptyManifest = errors.New("file is empty")

func parseCreateProjectFlags(
	cfg *local.CreateProjectRequest,
	packages []string,
	manifestFname string,
) error {
	buildSpec := len(cfg.Spec.Platforms) > 0 || len(cfg.Spec.Channels) > 0 || len(packages) > 0
	if manifestFname != "" && buildSpec {
		return fmt.Errorf(
			"--from-file cannot be combined with --platform, --channel or --package")
	}

	// The request carries an absolute path. A relative --path means the
	// working directory of this command, which the process that creates
	// the project need not share, and the client API refuses a path that
	// is not absolute. No --path stays empty, for the SDK's default.
	if cfg.Path != "" {
		abs, err := filepath.Abs(cfg.Path)
		if err != nil {
			return fmt.Errorf("unable to resolve --path %q: %w", cfg.Path, err)
		}

		cfg.Path = abs
	}

	if manifestFname != "" {
		data, err := os.ReadFile(manifestFname)
		if err == nil && strings.TrimSpace(string(data)) == "" {
			// The SDK takes an empty manifest for a missing one, and its
			// error then names the request's fields, not the file.
			err = &fs.PathError{Op: "read", Path: manifestFname, Err: errEmptyManifest}
		}

		if err != nil {
			return fmt.Errorf("unable to read manifest file: %w", err)
		}

		cfg.Manifest = string(data)
		cfg.Spec = nil

		return nil
	}

	if buildSpec {
		pkgs, err := parsePackages(packages)
		if err != nil {
			return err
		}

		cfg.Spec.Packages = pkgs

		return nil
	}

	return fmt.Errorf("either --from-file, or --platform and --channel (and optionally --package), is required")
}

func writeJSON(v any) error {
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")

	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("unable to write JSON: %w", err)
	}

	return nil
}

// findProjectID returns the ID of the project with the given name. Names are
// unique (see local.Service.ValidateProjectName), so at most one project matches.
func findProjectID(ctx context.Context, s *service, name string) (uuid.UUID, error) {
	projects, err := s.sdk.ListProjects(ctx)
	if err != nil {
		return uuid.Nil, err
	}

	for _, p := range projects {
		if p.Name == name {
			return p.ID, nil
		}
	}

	return uuid.Nil, fmt.Errorf("project %q %w", name, local.ErrNotFound)
}

// versionText returns the short form of a version ID (local.ShortID), or
// "-" when there is none. --json prints the whole ID.
func versionText(id *string) string {
	if id == nil {
		return "-"
	}

	return local.ShortID(*id)
}
