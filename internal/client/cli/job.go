package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func newJobCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "job",
		Short: "List, show, follow and cancel background jobs",
		Long: `List, show, follow and cancel the background jobs that create, install,
uninstall, publish and import projects, and remove the files of deleted ones.

How long a job is kept:
  A job is kept in the memory of the process that runs it, never on disk.

  While the nebi app (the desktop app or nebi-web) is running, it runs every
  job, also the jobs of nebi commands, which send their work to it. These
  commands show the app's jobs. The app keeps every pending and running job,
  the latest finished job of each type for each project, and the 200 most
  recently finished others. When the app exits, it cancels its pending and
  running jobs, except a file removal that has started, which it finishes
  first, and all of its jobs are gone. Ctrl-C in a nebi command that waits
  for a job in the app leaves the job running there.

  With no nebi app running, a nebi command runs its job itself, waits for it
  and exits when it is done; Ctrl-C cancels it. The job is gone with the
  command: 'nebi job list' then lists nothing, and 'nebi job show', 'logs'
  and 'cancel' find no job.`,
	}

	cmd.AddCommand(newJobListCmd())
	cmd.AddCommand(newJobShowCmd())
	cmd.AddCommand(newJobLogsCmd())
	cmd.AddCommand(newJobCancelCmd())

	return cmd
}

func newJobListCmd() *cobra.Command {
	var (
		statuses, types []string
		project, sort   string
		outputJSON      bool
	)

	cmd := &cobra.Command{
		Use:     "list",
		Aliases: []string{"ls"},
		Short:   "List jobs, newest first",
		Long: fmt.Sprintf(`List every job the nebi app keeps, newest first, or oldest first with
--sort oldest. With no nebi app running there are none, and nothing is
printed (see 'nebi job --help').

--status and --type can be repeated, or given several values separated by
commas: a job matches when it has any of them. --project takes a project
name. The filters combine.

Statuses: %s
Types:    %s
Sorts:    %s

Usage:
  nebi job list [--status <status>]... [--type <type>]... [--project <name>] [--sort <sort>] [--json]

Examples:
  nebi job list                                        # List the jobs
  nebi job list --status pending --status running      # List the jobs that have not finished
  nebi job list --type install --project myproject     # List the install jobs of myproject
  nebi job list --sort oldest                          # List the jobs, oldest first
  nebi job list --json                                 # List the jobs in JSON format`,
			strings.Join(statusNames(), ", "), strings.Join(typeNames(), ", "), strings.Join(sortNames(), ", ")),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, args []string) error {
			f, err := jobListFilter(statuses, types, sort)
			if err != nil {
				return err
			}

			var projectName *string
			if cmd.Flags().Changed("project") {
				projectName = &project
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "job list", func(ctx context.Context, s handle) error {
				return runJobList(ctx, s, f, projectName, outputJSON, os.Stdout)
			})
		},
	}

	f := cmd.Flags()
	f.StringSliceVar(&statuses, "status", nil, "Only jobs with this status (may be repeated)")
	f.StringSliceVar(&types, "type", nil, "Only jobs of this type (may be repeated)")
	f.StringVar(&project, "project", "", "Only the jobs of the project with this name")
	f.StringVar(&sort, "sort", string(jobs.SortNewest), "The order: newest or oldest first")
	f.BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newJobShowCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "show <id>",
		Short: "Show a job's status, stage, error and times",
		Long: `Show a job: its type, project, status, the last stage it reported, why it
failed, when it was created, started and finished, and how long it ran.

Usage:
  nebi job show <id> [--json]

Examples:
  nebi job show 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21           # Show the job
  nebi job show 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21 --json    # Show the job in JSON format`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			id, err := parseJobID(args[0])
			if err != nil {
				return fmt.Errorf("job show failed: %w", err)
			}

			return withHandle(cmd, "job show", func(ctx context.Context, s handle) error {
				return runJobShow(ctx, s, id, outputJSON, os.Stdout)
			})
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newJobLogsCmd() *cobra.Command {
	var follow bool

	cmd := &cobra.Command{
		Use:   "logs <id>",
		Short: "Print a job's output",
		Long: `Print the output a job has kept: the last 1 MiB it wrote.

With --follow, the command prints the kept output and then the new output as
the job writes it, until the job finishes. It exits 0 when the job
completed, and 1 when it failed or was cancelled. Ctrl-C stops following and
leaves the job running.

Usage:
  nebi job logs <id> [--follow]

Examples:
  nebi job logs 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21             # Print the job's output
  nebi job logs 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21 --follow    # Follow the job until it finishes`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			id, err := parseJobID(args[0])
			if err != nil {
				return fmt.Errorf("job logs failed: %w", err)
			}

			return withHandle(cmd, "job logs", func(ctx context.Context, s handle) error {
				return runJobLogs(ctx, s, id, follow, os.Stdout, os.Stderr)
			})
		},
	}

	cmd.Flags().BoolVarP(&follow, "follow", "f", false, "Print new output as the job writes it, until it finishes")

	return cmd
}

func newJobCancelCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "cancel <id>",
		Short: "Cancel a job",
		Long: `Cancel a job and print its status after the call.

A pending job is cancelled at once. A running job is told to stop, and may
still be running when the command returns: it ends as cancelled once its work
has stopped. Cancelling a job that has finished changes nothing. A job that
removes the files of a deleted project cannot be cancelled, since stopping it
part way would leave some of the files.

Usage:
  nebi job cancel <id>

Examples:
  nebi job cancel 8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21    # Cancel the job`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			id, err := parseJobID(args[0])
			if err != nil {
				return fmt.Errorf("job cancel failed: %w", err)
			}

			return withHandle(cmd, "job cancel", func(ctx context.Context, s handle) error {
				return runJobCancel(ctx, s, id, os.Stderr)
			})
		},
	}

	return cmd
}

// parseJobID parses a job ID argument. A job ID is a UUID: anything else
// names no job, which the command says before it sends a request.
func parseJobID(arg string) (uuid.UUID, error) {
	id, err := uuid.Parse(arg)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %q is not a job ID; a job ID is a UUID, as 'nebi job list' prints it", jobs.ErrUnknownJob, arg)
	}

	return id, nil
}

func statusNames() []string {
	var out []string
	for _, s := range jobs.Statuses() {
		out = append(out, string(s))
	}

	return out
}

func sortNames() []string {
	var out []string
	for _, s := range jobs.Sorts() {
		out = append(out, string(s))
	}

	return out
}

func typeNames() []string {
	var out []string
	for _, t := range jobs.Types() {
		out = append(out, string(t))
	}

	return out
}

// jobListFilter checks the --status, --type and --sort values and returns
// them as a filter. An unknown value fails here, before any request is
// sent.
func jobListFilter(statuses, types []string, sort string) (jobs.ListFilter, error) {
	f := jobs.ListFilter{Sort: jobs.Sort(strings.TrimSpace(sort))}
	if !f.Sort.Valid() {
		return jobs.ListFilter{}, fmt.Errorf("unknown --sort %q: use one of %s", sort, strings.Join(sortNames(), ", "))
	}

	for _, v := range statuses {
		s := jobs.Status(strings.TrimSpace(v))
		if !s.Valid() {
			return jobs.ListFilter{}, fmt.Errorf("unknown --status %q: use one of %s", v, strings.Join(statusNames(), ", "))
		}

		f.Statuses = append(f.Statuses, s)
	}

	for _, v := range types {
		t := jobs.Type(strings.TrimSpace(v))
		if !t.Valid() {
			return jobs.ListFilter{}, fmt.Errorf("unknown --type %q: use one of %s", v, strings.Join(typeNames(), ", "))
		}

		f.Types = append(f.Types, t)
	}

	return f, nil
}

// runJobList lists the jobs that match f and, when projectName is not nil,
// belong to the project with that name.
func runJobList(ctx context.Context, s handle, f jobs.ListFilter, projectName *string, outputJSON bool, out io.Writer) error {
	if projectName != nil {
		if err := local.CheckNameFormat(*projectName); err != nil {
			return err
		}

		id, err := findProjectID(ctx, s, *projectName)
		if err != nil {
			return err
		}

		f.ProjectID = id
	}

	list, err := s.ListJobs(ctx, f)
	if err != nil {
		return err
	}

	// --json prints the body of GET /jobs, envelope included, the same on
	// both paths: an empty list is [], not null. Every page is read, so
	// next_cursor is empty.
	if outputJSON {
		if list == nil {
			list = []api.Job{}
		}

		return writeJSONTo(out, api.JobList{Jobs: list})
	}

	// No jobs prints nothing, as the issue asks: with no nebi app running
	// this is every list, and a script reads an empty output.
	if len(list) == 0 {
		return nil
	}

	now := time.Now()
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "ID\tTYPE\tSTATUS\tPROJECT\tCREATED\tDURATION")

	for _, j := range list {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n",
			j.ID, j.Type, j.Status, orDash(j.ProjectName), j.CreatedAt.Local().Format(time.DateTime), jobDuration(j, now))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the job list: %w", err)
	}

	return nil
}

func runJobShow(ctx context.Context, s jobActions, id uuid.UUID, outputJSON bool, out io.Writer) error {
	j, err := s.GetJob(ctx, id)
	if err != nil {
		return err
	}

	// As in list, --json prints the client API's type.
	if outputJSON {
		return writeJSONTo(out, j)
	}

	project := j.ProjectID
	if j.ProjectName != "" {
		project = j.ProjectName + " (" + j.ProjectID + ")"
	}

	version := "-"
	if j.VersionID != "" {
		version = local.ShortID(j.VersionID)
	}

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "ID:\t%s\n", j.ID)
	fmt.Fprintf(w, "Type:\t%s\n", j.Type)
	fmt.Fprintf(w, "Project:\t%s\n", project)
	fmt.Fprintf(w, "Status:\t%s\n", j.Status)
	fmt.Fprintf(w, "Stage:\t%s\n", orDash(j.Stage))
	fmt.Fprintf(w, "Error:\t%s\n", orDash(j.Error))
	if j.ErrorCode != "" {
		fmt.Fprintf(w, "Error code:\t%s\n", j.ErrorCode)
	}
	fmt.Fprintf(w, "Version:\t%s\n", version)
	fmt.Fprintf(w, "Created:\t%s\n", j.CreatedAt.Local().Format(time.DateTime))
	fmt.Fprintf(w, "Started:\t%s\n", timeText(j.StartedAt))
	fmt.Fprintf(w, "Finished:\t%s\n", timeText(j.FinishedAt))
	fmt.Fprintf(w, "Duration:\t%s\n", jobDuration(j, time.Now()))

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the job: %w", err)
	}

	return nil
}

// runJobLogs prints the job's kept output to out. With follow it prints
// the new output too, until the job finishes, and returns an *ExitError
// for a job that did not complete, or that Ctrl-C detached from.
func runJobLogs(ctx context.Context, s handle, id uuid.UUID, follow bool, out, errOut io.Writer) error {
	if !follow {
		data, err := s.JobLogs(ctx, id)
		if err != nil {
			return err
		}

		if _, err := io.WriteString(out, logSafe(data)); err != nil {
			return fmt.Errorf("unable to write the output: %w", err)
		}

		return nil
	}

	// The job is looked up first, so an unknown job gets the message that
	// says how long jobs are kept, as show does.
	if _, err := s.GetJob(ctx, id); err != nil {
		return err
	}

	res, err := waitWithLog(ctx, s.jobSource(), id, out, errOut)
	if err != nil {
		return fmt.Errorf("unable to follow job %s: %w", id, err)
	}

	if res.Detached {
		return &ExitError{Code: res.ExitCode(), Err: errDetached}
	}

	if code := res.ExitCode(); code != ExitCompleted {
		return &ExitError{Code: code, Err: jobEndError(res.Job)}
	}

	return nil
}

// jobEndError says how a job that did not complete ended.
func jobEndError(j jobs.Job) error {
	if j.Status == jobs.StatusFailed && j.Error != "" {
		return fmt.Errorf("job %s failed: %s", j.ID, j.Error)
	}

	return fmt.Errorf("job %s %s", j.ID, statusVerb(j.Status))
}

// statusVerb is how a job with the status ended, for a message.
func statusVerb(s jobs.Status) string {
	switch s {
	case jobs.StatusCancelled:
		return "was cancelled"
	case jobs.StatusFailed:
		return "failed"
	default:
		return "is " + string(s)
	}
}

func runJobCancel(ctx context.Context, s jobActions, id uuid.UUID, errOut io.Writer) error {
	j, err := s.CancelJob(ctx, id)
	if errors.Is(err, jobs.ErrNotCancellable) {
		return fmt.Errorf("%w: job %s removes the files of a deleted project, and stopping it part way would leave some of them; it keeps running until it finishes",
			jobs.ErrNotCancellable, id)
	}

	if err != nil {
		return err
	}

	what := describeJob(j)

	switch jobs.Status(j.Status) {
	case jobs.StatusCancelled:
		fmt.Fprintf(errOut, "Job %s (%s) is cancelled\n", j.ID, what)
	case jobs.StatusRunning:
		fmt.Fprintf(errOut, "Job %s (%s) is still running: it is stopping, and ends as cancelled once its work has stopped. "+
			"Check it with 'nebi job show %s'\n", j.ID, what, j.ID)
	case jobs.StatusCompleted, jobs.StatusFailed:
		fmt.Fprintf(errOut, "Job %s (%s) had already finished, so nothing was cancelled: it is %s\n", j.ID, what, j.Status)
	default:
		fmt.Fprintf(errOut, "Job %s (%s) is %s\n", j.ID, what, j.Status)
	}

	return nil
}

// describeJob names the job's type and its project, when the project
// still exists.
func describeJob(j api.Job) string {
	if j.ProjectName == "" {
		return j.Type
	}

	return j.Type + ", project " + j.ProjectName
}

// jobDuration is how long the job ran: from its start to its end, or to
// now while it runs. "-" for a job that never started.
func jobDuration(j api.Job, now time.Time) string {
	if j.StartedAt == nil {
		return "-"
	}

	end := now
	if j.FinishedAt != nil {
		end = *j.FinishedAt
	}

	d := end.Sub(*j.StartedAt)
	if d < time.Second {
		return d.Round(time.Millisecond).String()
	}

	return d.Round(time.Second).String()
}

// timeText is t in local time, or "-" when it is not set.
func timeText(t *time.Time) string {
	if t == nil {
		return "-"
	}

	return t.Local().Format(time.DateTime)
}
