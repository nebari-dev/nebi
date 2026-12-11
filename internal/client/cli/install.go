package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func newProjectInstallCmd() *cobra.Command {
	var (
		version string
		force   bool
	)

	cmd := &cobra.Command{
		Use:   "install <project>",
		Short: "Install a version of a project",
		Long: `Install a version of a project into its directory: the version's pixi.toml
and pixi.lock are written there and pixi install runs. One version is
installed at a time: installing another replaces it, and installing the
installed version again repairs its environment.

--version names the version: latest, a tag, a full version ID or a unique
prefix of one. Without it, the version installed last is installed; when none
was, the version whose install did not finish, or else the latest version.

The install overwrites pixi.toml and pixi.lock, so it is refused when they hold
changes that are in no version. --force overwrites them; 'nebi project version
create' records them as a version first. The install checks the files again
when it starts, so an edit made while it waited makes it fail and change
nothing.

The command waits for the install and prints its output. When the install
fails or is cancelled, it prints why after the output and exits non-zero.

Usage:
  nebi project install <project> [--version <version>] [--force]

Examples:
  nebi project install myproject                    # Install the version installed last, or the latest
  nebi project install myproject --version v1       # Install the version tagged v1
  nebi project install myproject --version 9f2c1e7  # Install the version whose ID starts with 9f2c1e7
  nebi project install myproject --force            # Install and overwrite changes in pixi.toml and pixi.lock`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			var ref *string
			if cmd.Flags().Changed("version") {
				ref = &version
			}

			return withHandle(cmd, "project install", func(ctx context.Context, s handle) error {
				return runProjectInstall(ctx, s, args[0], ref, force)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&version, "version", "", "Version to install: latest, a tag, a full version ID or a unique prefix of one (default: the version installed last, else one whose install did not finish, else the latest)")
	f.BoolVarP(&force, "force", "f", false, "Overwrite changes in pixi.toml and pixi.lock that are in no version")

	return cmd
}

func newProjectUninstallCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "uninstall <project>",
		Short: "Remove a project's environment",
		Long: `Remove a project's environment, the .pixi/envs directory in the project
directory. pixi.toml and pixi.lock stay, so the project can be installed again
with 'nebi project install'. The environment a failed install left behind is
removed too.

The command waits for the removal and prints its output. When it fails or is
cancelled, it prints why after the output and exits non-zero.

Usage:
  nebi project uninstall <project>

Examples:
  nebi project uninstall myproject    # Remove the environment of myproject`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project uninstall", func(ctx context.Context, s handle) error {
				return runProjectUninstall(ctx, s, args[0])
			})
		},
	}

	return cmd
}

// runProjectInstall installs the version ref names of the project called
// name, or with a nil ref the SDK's default, and waits for the job.
func runProjectInstall(ctx context.Context, s handle, name string, ref *string, force bool) error {
	p, id, err := projectArg(ctx, s, []string{name})
	if err != nil {
		return err
	}

	var versionID *string
	if ref != nil {
		v, err := resolveVersion(ctx, s, p, id, *ref)
		if err != nil {
			return err
		}

		versionID = &v.ID
	}

	job, err := s.InstallVersion(ctx, id, versionID, force)
	if err != nil {
		return installError(err, p, ref)
	}

	if versionID != nil {
		fmt.Fprintf(os.Stderr, "Installing version %s of project %q in %s\n", local.ShortID(*versionID), name, p.Path)
	} else {
		fmt.Fprintf(os.Stderr, "Installing project %q in %s\n", name, p.Path)
	}

	// Wait before s.close: on the in-process path the job runs in this
	// process's runner.
	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return jobOutcomeError("install", final)
	}

	// The project is read without ctx: the install is done, and Ctrl-C now
	// must not turn it into an error.
	d, err := s.GetProject(context.WithoutCancel(ctx), id)
	if err != nil || d.InstalledVersionID == nil {
		fmt.Fprintf(os.Stderr, "Installed project %q\n", name)

		return nil
	}

	fmt.Fprintf(os.Stderr, "Installed version %s of project %q\n", local.ShortID(*d.InstalledVersionID), name)

	return nil
}

// runProjectUninstall removes the environment of the project called name
// and waits for the job.
func runProjectUninstall(ctx context.Context, s handle, name string) error {
	p, id, err := projectArg(ctx, s, []string{name})
	if err != nil {
		return err
	}

	job, err := s.Uninstall(ctx, id)
	if err != nil {
		return withBusyHint(err, name)
	}

	fmt.Fprintf(os.Stderr, "Uninstalling project %q\n", name)

	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return jobOutcomeError("uninstall", final)
	}

	fmt.Fprintf(os.Stderr, "Uninstalled project %q; its pixi.toml and pixi.lock stay in %s\n", name, p.Path)

	return nil
}

// jobOutcomeError is the error for a job that failed or was cancelled. It
// carries the job's error as it is: the job's log does not hold it, and
// for an install that refused files edited while it waited, the error is
// the only place that says why.
func jobOutcomeError(what string, j jobs.Job) error {
	if j.Status == jobs.StatusCancelled {
		return fmt.Errorf("the %s job was cancelled", what)
	}

	if j.Error == "" {
		return fmt.Errorf("the %s job %s", what, j.Status)
	}

	return fmt.Errorf("the %s job failed: %s", what, j.Error)
}

// installError is the error for an install the SDK refused. A refusal for
// changes in pixi.toml or pixi.lock names the files and the two ways
// forward; one for a busy project names the job to wait for or cancel.
func installError(err error, p api.ProjectSummary, ref *string) error {
	if !errors.Is(err, local.ErrWorkingCopyModified) {
		return withBusyHint(err, p.Name)
	}

	forceCmd := "nebi project install " + shellWord(p.Name)
	if ref != nil {
		forceCmd += " --version " + shellWord(*ref)
	}

	hint := fmt.Sprintf("run '%s --force' to overwrite them, or 'nebi project version create %s' to record them as a version first",
		forceCmd, shellWord(p.Name))

	files := modifiedFiles(err)
	if len(files) == 0 {
		return fmt.Errorf("%w; %s", err, hint)
	}

	return fmt.Errorf("%w: %s in %s; %s", local.ErrWorkingCopyModified, strings.Join(files, " and "), p.Path, hint)
}

// withBusyHint adds to an ErrProjectBusy error how to follow or cancel the
// job the project waits for. Other errors are returned as they are.
func withBusyHint(err error, name string) error {
	if !errors.Is(err, local.ErrProjectBusy) {
		return err
	}

	ids := busyJobIDs(err)
	if len(ids) == 1 {
		return fmt.Errorf("%w; follow the job with 'nebi job logs --follow %s', or cancel it with 'nebi job cancel %s'", err, ids[0], ids[0])
	}

	return fmt.Errorf("%w; see the jobs with 'nebi job list --project %s --status pending,running'", err, shellWord(name))
}

// modifiedFiles returns the files an ErrWorkingCopyModified error names:
// from the SDK's *local.WorkingCopyModifiedError in this process, or from
// the details of the client API's error.
func modifiedFiles(err error) []string {
	var modified *local.WorkingCopyModifiedError
	if errors.As(err, &modified) {
		return modified.Files
	}

	return detailStrings(err, "files")
}

// busyJobIDs returns the IDs of the jobs an ErrProjectBusy error names:
// from the SDK's *local.BusyError in this process, or from the details of
// the client API's error.
func busyJobIDs(err error) []string {
	var busy *local.BusyError
	if errors.As(err, &busy) {
		ids := make([]string, len(busy.JobIDs))
		for i, id := range busy.JobIDs {
			ids[i] = id.String()
		}

		return ids
	}

	ids := detailStrings(err, "job_ids")
	for _, id := range ids {
		if _, err := uuid.Parse(id); err != nil {
			return nil
		}
	}

	return ids
}

// detailStrings returns the list of strings in the details of a client API
// error under key, or nil.
func detailStrings(err error, key string) []string {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return nil
	}

	list, _ := apiErr.Details[key].([]any)

	out := make([]string, 0, len(list))
	for _, v := range list {
		s, ok := v.(string)
		if !ok {
			return nil
		}

		out = append(out, s)
	}

	return out
}
