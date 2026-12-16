package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"text/tabwriter"
	"time"

	"golang.org/x/term"

	"github.com/google/uuid"
	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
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
	cmd.AddCommand(newProjectInstallCmd())
	cmd.AddCommand(newProjectUninstallCmd())
	cmd.AddCommand(newProjectPublicationsCmd())
	cmd.AddCommand(newProjectVersionCmd())
	cmd.AddCommand(newProjectTagsCmd())

	return cmd
}

func newProjectCreateCmd() *cobra.Command {
	var (
		packages      []string
		manifestFname string
		adoptDir      string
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

--description is required: it describes the project's first version, which
the version list and the app name it by.

--adopt <directory> makes a project of a directory that already is a pixi
project, in place: its pixi.toml and pixi.lock are recorded as they are as the
first version, after a check that pixi.lock matches pixi.toml. Nothing in the
directory is changed and nothing is solved. A directory with no pixi.toml or no
pixi.lock, a lock that does not match, and a directory that is, is inside or
contains a project are refused. The manifest and the directory come from
--adopt, so it cannot be combined with --path, --from-file, --platform,
--channel or --package; --tag and --install apply. After adopting, nebi owns
the directory: 'nebi project delete --delete-files' removes it with
everything in it, your own files included.

The project directory is set with --path. When --path is omitted, the directory
is ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set. The
manifest is written to pixi.toml in that directory, which must not already
contain a pixi.toml.

Usage:
  nebi project create <name> --description <text> [--path <dir>] [--platform <platform>]...
                             [--channel <channel>]... [--package <spec>]... [--from-file <pixi.toml>]
                             [--tag <tag>]... [--install]
  nebi project create <name> --description <text> --adopt <dir> [--tag <tag>]... [--install]

Examples:
  nebi project create myproject -d "First version" --platform linux-64 --channel conda-forge    # Create a project from flags
  nebi project create myproject -d "First version" --from-file ./pixi.toml                      # Create a project from a pixi.toml file
  nebi project create myproject -d "First version" --from-file ./pixi.toml --path ./myproject   # Create a project in the given directory
  nebi project create myproject -d "First version" --adopt ./my-pixi-project                    # Adopt an existing pixi project in place`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cfg.Name = args[0]

			if strings.TrimSpace(cfg.Description) == "" {
				return errProjectDescriptionRequired
			}

			if f := cmd.Flags(); f.Changed("adopt") {
				req, err := adoptRequest(f, cfg, adoptDir)
				if err != nil {
					return err
				}

				cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

				return withHandle(cmd, "project create", func(ctx context.Context, s handle) error {
					return runProjectAdopt(ctx, s, req)
				})
			}

			if err := parseCreateProjectFlags(&cfg, packages, manifestFname); err != nil {
				// A manifest file that cannot be read is not a usage error:
				// the flags were right. os.ReadFile returns a *fs.PathError.
				var pathErr *fs.PathError
				cmd.SilenceUsage = errors.As(err, &pathErr)

				// parseCreateProjectFlags returns formatted error, use as is
				return err
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project create", func(ctx context.Context, s handle) error {
				return runProjectCreate(ctx, s, cfg)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&cfg.Path, "path", "", "Project directory, relative to the current directory unless absolute; may be an existing directory that has no pixi.toml. 'nebi project delete --delete-files' removes it with all its contents (default: ~/nebi-projects/<name>, or $NEBI_PROJECTS_DIR/<name> when it is set)")
	f.StringSliceVar(&cfg.Spec.Platforms, "platform", nil, "Target platform (may be repeated)")
	f.StringSliceVar(&cfg.Spec.Channels, "channel", nil, "Conda channel (may be repeated)")
	f.StringArrayVar(&packages, "package", nil, "Package specification, one package per flag (may be repeated)")
	f.StringVar(&manifestFname, "from-file", "", "Path to a pixi.toml file to use as the manifest; cannot be combined with --platform, --channel or --package")
	f.StringVarP(&cfg.Description, "description", "d", "", "Description of the project's first version (required)")
	f.StringSliceVar(&cfg.Tags, "tag", nil, "Tag for the project's first version (may be repeated)")
	f.BoolVar(&cfg.Install, "install", false, "Also run pixi install after pixi lock")
	f.StringVar(&adoptDir, "adopt", "", "Existing pixi project directory to adopt in place: its pixi.toml and pixi.lock become the first version. 'nebi project delete --delete-files' then removes it with all its contents")

	cmd.MarkFlagDirname("path")
	cmd.MarkFlagDirname("adopt")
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
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project list", func(ctx context.Context, s handle) error {
				return runProjectList(ctx, s, outputJson)
			})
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
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project show", func(ctx context.Context, s handle) error {
				return runProjectShow(ctx, s, args[0], outputJson)
			})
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
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project rename", func(ctx context.Context, s handle) error {
				return runProjectRename(ctx, s, args[0], args[1])
			})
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

A project whose versions were pushed to a server is not deleted from the server.

Usage:
  nebi project delete <name> [--delete-files] [--force]

Examples:
  nebi project delete myproject                           # Delete the project and leave its files in place
  nebi project delete myproject --delete-files            # Also remove the project directory, after confirmation
  nebi project delete myproject --delete-files --force    # Remove the project directory without confirmation`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if err := runProjectDelete(cmd.Context(), cmd.InOrStdin(), args[0], cfg, force); err != nil {
				return fmt.Errorf("project delete failed: %w", err)
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&cfg.DeleteFiles, "delete-files", false,
		"Also remove the whole project directory, including files nebi did not write")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")

	return cmd
}

// errAdoptFlags: project create --adopt was given a flag that sets the
// directory or the manifest, which the adopted directory already sets.
var errAdoptFlags = errors.New("--adopt cannot be combined with --path, --from-file, --platform, --channel or --package: the directory and its pixi.toml are the project's")

// adoptRequest is the request of project create --adopt, from the flags
// of the command. It refuses an empty directory and errAdoptFlags.
func adoptRequest(f *pflag.FlagSet, cfg local.CreateProjectRequest, dir string) (local.AdoptProjectRequest, error) {
	for _, name := range []string{"path", "from-file", "platform", "channel", "package"} {
		if f.Changed(name) {
			return local.AdoptProjectRequest{}, errAdoptFlags
		}
	}

	if strings.TrimSpace(dir) == "" {
		return local.AdoptProjectRequest{}, errors.New("--adopt needs the directory of a pixi project")
	}

	// As --path: the request carries an absolute path.
	abs, err := filepath.Abs(dir)
	if err != nil {
		return local.AdoptProjectRequest{}, fmt.Errorf("unable to resolve --adopt %q: %w", dir, err)
	}

	return local.AdoptProjectRequest{
		Name: cfg.Name, Path: abs, Description: cfg.Description, Tags: cfg.Tags, Install: cfg.Install,
	}, nil
}

// errProjectDescriptionRequired: project create was given no description,
// or a blank one, for the first version.
var errProjectDescriptionRequired = errors.New(`--description is required: describe the project's first version, such as --description "First version"`)

// ExitError is a command error with the exit code the process ends with.
// Execute returns it; its caller exits with Code.
type ExitError struct {
	Code int
	Err  error
}

func (e *ExitError) Error() string { return e.Err.Error() }
func (e *ExitError) Unwrap() error { return e.Err }

// errDetached: Ctrl-C detached from a job that keeps running in the nebi
// app; Wait has printed how to follow it.
var errDetached = errors.New("detached from the job, which keeps running in the nebi app")

// waitForJob follows job in s to its end, writing its log to stderr. On
// Ctrl-C it detaches from a job in the owner (an *ExitError with
// ExitDetached) and cancels a job in this process.
func waitForJob(ctx context.Context, s handle, job api.Job) (jobs.Job, error) {
	id, err := uuid.Parse(job.ID)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("job id %q: %w", job.ID, err)
	}

	res, err := Wait(ctx, s.jobSource(), id, os.Stderr)
	if err != nil {
		return jobs.Job{}, fmt.Errorf("unable to follow the %s job: %w", job.Type, err)
	}

	if res.Detached {
		return jobs.Job{}, &ExitError{Code: res.ExitCode(), Err: errDetached}
	}

	return res.Job, nil
}

func runProjectCreate(ctx context.Context, s handle, cfg local.CreateProjectRequest) error {
	// The SDK's errors are returned as they are: the command adds the one
	// prefix that names it (see RunE).
	p, job, err := s.CreateProject(ctx, cfg)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Creating project %q at %s\n", p.Name, p.Path)

	return finishCreate(ctx, s, p, job)
}

// runProjectAdopt adopts a pixi project directory: the first version is
// recorded before the SDK answers, so the create job only reports it, and
// installs it with --install.
func runProjectAdopt(ctx context.Context, s handle, req local.AdoptProjectRequest) error {
	p, job, err := s.AdoptProject(ctx, req)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Adopted %s as project %q\n", p.Path, p.Name)

	return finishCreate(ctx, s, p, job)
}

// finishCreate follows the create job of project p to its end.
func finishCreate(ctx context.Context, s handle, p api.Project, job api.Job) error {
	// Wait before s.close: closing the runner cancels running jobs.
	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	if final.Status == jobs.StatusCompleted {
		fmt.Fprintf(os.Stderr, "Created project %q\n", p.Name)

		return nil
	}

	return createJobError(p.Name, final)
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

func runProjectList(ctx context.Context, s projects, outputJson bool) error {
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return err
	}

	// --json prints the client API's types, the same on both paths: an ID
	// that is not set is null, not left out. The list is the body of
	// GET /projects, envelope included.
	if outputJson {
		return writeJSON(api.ProjectList{Projects: projects})
	}

	if len(projects) == 0 {
		fmt.Fprintln(os.Stderr, "No tracked projects. Run 'nebi project create' to create one.")

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tSTATE\tINSTALLED_VERSION\tINSTALL_LATEST\tSERVER\tSERVER_PROJECT\tID\tPATH")

	for _, p := range projects {
		// The project's server links: the servers, and the server
		// projects on them, in the same order.
		urls := make([]string, len(p.ServerLinks))
		names := make([]string, len(p.ServerLinks))
		for i, l := range p.ServerLinks {
			urls[i], names[i] = l.ServerURL, l.ServerProjectName
		}

		// The installed version only while it is installed, and the
		// latest version when the app offers to install it in its place.
		installed, latest := "-", "-"
		if p.State == string(local.StateInstalled) {
			installed = versionName(p.InstalledVersion)
		}

		if p.OfferInstallLatest {
			latest = versionName(p.LatestVersion)
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			p.Name, p.State, installed, latest, orDash(safeJoin(urls)), orDash(safeJoin(names)), p.ID, p.Path)
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write project list: %w", err)
	}

	return nil
}

func runProjectShow(ctx context.Context, s projects, name string, outputJson bool) error {
	// check given name format before use
	if err := local.CheckNameFormat(name); err != nil {
		return err
	}

	id, err := findProjectID(ctx, s, name)
	if err != nil {
		return err
	}

	p, err := s.GetProject(ctx, id)
	if err != nil {
		return err
	}

	// As in list, --json prints the client API's type.
	if outputJson {
		return writeJSON(p)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Name:\t%s\n", p.Name)
	fmt.Fprintf(w, "ID:\t%s\n", p.ID)
	fmt.Fprintf(w, "Path:\t%s\n", p.Path)
	fmt.Fprintf(w, "State:\t%s\n", p.State)

	if p.JobID != nil {
		fmt.Fprintf(w, "Job:\t%s\n", *p.JobID)
	}

	fmt.Fprintf(w, "Versions:\t%d\n", p.VersionCount)
	fmt.Fprintf(w, "Latest version:\t%s\n", versionName(p.LatestVersion))
	fmt.Fprintf(w, "Installed version:\t%s\n", versionName(p.InstalledVersion))
	fmt.Fprintf(w, "Install latest offered:\t%s\n", yesNo(p.OfferInstallLatest))
	fmt.Fprintf(w, "Last installed version:\t%s\n", versionText(p.LastInstalledVersionID))
	fmt.Fprintf(w, "Server links:\t%s\n", serverLinksText(p.ServerLinks))
	// As of the last refresh: 'nebi status --refresh' reads the server.
	fmt.Fprintf(w, "Tag conflict:\t%s\n", yesNo(p.TagConflict))
	fmt.Fprintf(w, "Created:\t%s\n", p.CreatedAt.Local().Format(time.DateTime))

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write project details: %w", err)
	}

	return nil
}

func runProjectRename(ctx context.Context, s projects, name, newName string) error {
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

	p, err := s.RenameProject(ctx, id, newName)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Renamed project %q to %q\n", name, p.Name)

	return nil
}

// stdinIsTerminal reports whether r is a terminal a person can answer the
// confirmation on. Tests replace it.
var stdinIsTerminal = func(r io.Reader) bool {
	f, ok := r.(*os.File)

	return ok && term.IsTerminal(int(f.Fd()))
}

// errChangedWhileConfirming: the project was deleted, renamed or moved
// while the command waited for the confirmation.
var errChangedWhileConfirming = errors.New("the project changed while waiting for confirmation; run the command again")

// runProjectDelete deletes the project called name. With
// opts.DeleteFiles and without force it first looks the project up,
// releases what it holds, and asks on stdin for confirmation, so it does
// not hold the owner lock while a person reads the prompt. It then opens
// the projects again and deletes the project only if it is still the one
// that was confirmed, at the same path.
func runProjectDelete(ctx context.Context, stdin io.Reader, name string, opts local.DeleteProjectOptions, force bool) (err error) {
	if err := local.CheckNameFormat(name); err != nil {
		return err
	}

	var confirmed *api.ProjectSummary
	if opts.DeleteFiles && !force {
		p, err := lookUpProject(ctx, name)
		if err != nil {
			return err
		}

		if !stdinIsTerminal(stdin) {
			return fmt.Errorf("refusing to remove %s without confirmation, because the input is not a terminal; "+
				"add --force to remove it", p.Path)
		}

		printRemovalWarning(name, p.Path)
		fmt.Fprintf(os.Stderr, "Delete project %q and remove %s? [y/N] ", name, p.Path)

		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.TrimSpace(answer); a != "y" && a != "Y" {
			fmt.Fprintln(os.Stderr, "Aborted.")

			return nil
		}

		confirmed = &p
	}

	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	p, err := findProject(ctx, s, name)
	if err != nil {
		if confirmed != nil && errors.Is(err, local.ErrNotFound) {
			return errChangedWhileConfirming
		}

		return err
	}

	if confirmed != nil && (p.ID != confirmed.ID || p.Path != confirmed.Path) {
		return errChangedWhileConfirming
	}

	if opts.DeleteFiles && force {
		printRemovalWarning(name, p.Path)
	}

	id, err := uuid.Parse(p.ID)
	if err != nil {
		return fmt.Errorf("project id %q: %w", p.ID, err)
	}

	job, err := s.DeleteProject(ctx, id, opts)
	if errors.Is(err, local.ErrProtectedPath) {
		return fmt.Errorf("%w; 'nebi project delete %s' without --delete-files still deletes the project and leaves its files in place", err, name)
	}

	if err != nil {
		return err
	}

	if job == nil {
		fmt.Fprintf(os.Stderr, "Deleted project %q. Its files were left in %s\n", name, p.Path)

		return nil
	}

	// Wait before s.close: the removal runs in this process's runner on
	// the in-process path.
	final, err := waitForJob(ctx, s, *job)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return fmt.Errorf("project %q was deleted, but removing %s %s: %s; nebi finishes the removal the next time it starts",
			name, p.Path, final.Status, final.Error)
	}

	fmt.Fprintf(os.Stderr, "Deleted project %q and removed %s\n", name, p.Path)

	return nil
}

// printRemovalWarning says what delete --delete-files removes.
func printRemovalWarning(name, path string) {
	fmt.Fprintf(os.Stderr, "Deleting project %q removes the directory %s and everything in it, including files nebi did not write.\n", name, path)
}

// lookUpProject finds the project called name and releases what it opened
// to find it.
func lookUpProject(ctx context.Context, name string) (_ api.ProjectSummary, err error) {
	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return api.ProjectSummary{}, err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	return findProject(ctx, s, name)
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
	return writeJSONTo(os.Stdout, v)
}

// writeJSONTo writes v to w as indented JSON.
func writeJSONTo(w io.Writer, v any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")

	if err := enc.Encode(v); err != nil {
		return fmt.Errorf("unable to write JSON: %w", err)
	}

	return nil
}

// findProject returns the project with the given name. Names are unique
// (see local.Service.ValidateProjectName), so at most one project matches.
func findProject(ctx context.Context, s projects, name string) (api.ProjectSummary, error) {
	projects, err := s.ListProjects(ctx)
	if err != nil {
		return api.ProjectSummary{}, err
	}

	for _, p := range projects {
		if p.Name == name {
			return p, nil
		}
	}

	return api.ProjectSummary{}, fmt.Errorf("project %q %w", name, local.ErrNotFound)
}

// findProjectID returns the ID of the project with the given name.
func findProjectID(ctx context.Context, s projects, name string) (uuid.UUID, error) {
	p, err := findProject(ctx, s, name)
	if err != nil {
		return uuid.Nil, err
	}

	id, err := uuid.Parse(p.ID)
	if err != nil {
		return uuid.Nil, fmt.Errorf("project id %q: %w", p.ID, err)
	}

	return id, nil
}

// versionText returns the short form of a version ID (local.ShortID), or
// "-" when there is none. --json prints the whole ID.
func versionText(id *string) string {
	if id == nil {
		return "-"
	}

	return local.ShortID(*id)
}

// versionName names a version in running text, as the app does (answer 8
// of https://github.com/nebari-dev/nebi/issues/739): its description in
// quotes and the short form of its ID in brackets, such as
// “Added seaborn” (4a2e9f1). A version with no description is named by its
// ID alone, and no version is "-".
func versionName(v *api.VersionBrief) string {
	if v == nil {
		return "-"
	}

	id := "(" + local.ShortID(v.ID) + ")"
	if d := terminalSafe(oneLine(v.Description)); d != "" {
		return "“" + d + "” " + id
	}

	return id
}

// serverLinksText names a project's server links: the server project and
// its server, and whether it is gone or no longer shared. 'nebi server
// link list' has the details.
func serverLinksText(links []api.ProjectServerLink) string {
	out := make([]string, len(links))
	for i, l := range links {
		out[i] = terminalSafe(l.ServerProjectName) + " on " + terminalSafe(l.ServerURL)
		switch l.Status {
		case api.ServerLinkGone:
			out[i] += " (deleted on the server)"
		case api.ServerLinkDenied:
			out[i] += " (no longer shared)"
		}
	}

	return orDash(strings.Join(out, ", "))
}
