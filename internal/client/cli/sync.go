package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// The commands that sync a project with the connected server
// (https://github.com/nebari-dev/nebi/issues/733): status, push, pull and
// rebase. Their human output passes every value that came from a server or
// a version's files through terminalSafe; --json prints the client API's
// types as they are.

// syncSession is the handle of a sync command that may ask questions: it
// releases the handle, and with it the owner lock, before a question, so
// the app is not held while a person reads it, and opens it again after.
type syncSession struct {
	ctx   context.Context
	stdin io.Reader
	ask   *prompter
	s     handle
}

// open opens the handle, unless it is open.
func (c *syncSession) open() error {
	if c.s != nil {
		return nil
	}

	s, err := openHandle(c.ctx, os.Stderr)
	if err != nil {
		return err
	}

	c.s = s

	return nil
}

// release closes the handle, if it is open.
func (c *syncSession) release() error {
	if c.s == nil {
		return nil
	}

	err := c.s.close()
	c.s = nil

	return err
}

// terminal reports whether a person can answer questions on stdin.
func (c *syncSession) terminal() bool { return stdinIsTerminal(c.stdin) }

// withSyncSession runs run with a session whose handle is open, as
// withHandle does, and closes it after.
func withSyncSession(cmd *cobra.Command, name string, run func(c *syncSession) error) (err error) {
	c := &syncSession{ctx: cmd.Context(), stdin: cmd.InOrStdin()}
	c.ask = newPrompter(c.stdin)

	if err := c.open(); err != nil {
		return err
	}
	defer func() { err = errors.Join(err, c.release()) }()

	if err := run(c); err != nil {
		return fmt.Errorf("%s failed: %w", name, err)
	}

	return nil
}

func newStatusCmd() *cobra.Command {
	var refresh, outputJSON bool

	cmd := &cobra.Command{
		Use:   "status [project]",
		Short: "Show where a project is relative to the server",
		Long: `Show where a project is relative to the connected server: whether it is linked to
a server project, the versions that are not on the server, the server's
versions that are not on this machine, with who pushed each, when, and what
it changed, the tags that are not in sync, and how many publication records a
push would send. Without a project, the project whose directory holds the
current directory is shown.

It reads this machine's copy of the server project, which the app refreshes
about once a minute, and makes no server call; --refresh reads the server
first.

Usage:
  nebi status [project] [--refresh] [--json]

Examples:
  nebi status                    # The project in this directory
  nebi status myproject --refresh
  nebi status myproject --json`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "status", func(ctx context.Context, s handle) error {
				return runStatus(ctx, s, args, refresh, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&refresh, "refresh", false, "Read the server first")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func runStatus(ctx context.Context, s handle, args []string, refresh, outputJSON bool) error {
	p, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	ps, err := s.GetSync(ctx, id)
	if err != nil {
		return err
	}

	if refresh && ps.Link != nil {
		refreshed, err := s.RefreshSync(ctx, id)

		switch {
		case errors.Is(err, sdkserver.ErrServerProjectGone) || errors.Is(err, sdkserver.ErrForbidden):
			// The refresh marked the link: the state says it.
			if ps, err = s.GetSync(ctx, id); err != nil {
				return err
			}
		case err != nil:
			return explainSync(err, p.Name)
		default:
			ps = refreshed
		}
	}

	if outputJSON {
		return writeJSON(ps)
	}

	printStatus(os.Stdout, p.Name, ps)

	return nil
}

// printStatus writes the human form of a project's sync state.
func printStatus(out io.Writer, name string, ps api.ProjectSync) {
	project := shellWord(name)

	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Project:\t%s\n", terminalSafe(name))

	if l := ps.Link; l != nil {
		fmt.Fprintf(w, "Server:\t%s, project %s\n", terminalSafe(l.ServerURL), terminalSafe(l.ServerProjectName))
		fmt.Fprintf(w, "State:\t%s\n", stateText(ps.State))

		read := "never"
		if l.SyncedAt != nil {
			read = l.SyncedAt.Local().Format(time.DateTime)
		}

		fmt.Fprintf(w, "Server read:\t%s\n", read)
	} else {
		fmt.Fprintf(w, "State:\t%s\n", stateText(ps.State))
	}

	_ = w.Flush()

	switch ps.State {
	case api.StateNotLinked:
		fmt.Fprintf(out, "\nThe project is not linked to a project on the connected server; 'nebi push %s' creates one.\n", project)
	case api.StateInSync:
		fmt.Fprintln(out, "\nEvery version is on the server, and this machine has every version of the server project.")
	case api.StateGone:
		fmt.Fprintln(out, "\nThe server project was deleted. The versions stay on this machine.")
	case api.StateDenied:
		fmt.Fprintln(out, "\nThe server project is no longer shared with you. The versions stay on this machine.")
	}

	if ps.Unpushed > 0 {
		fmt.Fprintf(out, "\n%s on this machine %s not on the server.\n", capitalize(countVersions(ps.Unpushed)), isAre(ps.Unpushed))
	}

	// The copy of a server project that is gone, or no longer shared,
	// says what the server had when it was last read: no push or pull
	// will act on it.
	if ps.State == api.StateGone || ps.State == api.StateDenied {
		return
	}

	if len(ps.Missing) > 0 {
		fmt.Fprintln(out)
		printMissing(out, "The server has versions this machine does not have:", ps.Missing, len(ps.Missing))
	}

	switch ps.State {
	case api.StateAhead:
		fmt.Fprintf(out, "Run 'nebi push %s' to push them.\n", project)
	case api.StateBehind:
		fmt.Fprintf(out, "Run 'nebi pull %s' to pull them.\n", project)
	case api.StateDiverged:
		fmt.Fprintf(out, "The unpushed versions are not based on the server's latest version: run 'nebi rebase %s' to record them again on top of it, "+
			"or 'nebi pull %s --discard-unpushed' to discard them and take the server's.\n", project, project)
	}

	if len(ps.Tags) > 0 {
		fmt.Fprintln(out, "\nTags not in sync:")

		tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
		for _, t := range ps.Tags {
			fmt.Fprintf(tw, "  %s\t%s\there %s, on the server %s\n", terminalSafe(t.Name), tagStateText(t.State), versionOrNone(t.VersionID), versionOrNone(t.ServerVersionID))
		}

		_ = tw.Flush()

		if ps.TagsDiverged {
			fmt.Fprintf(out, "Tags were changed here since this machine and the server last agreed: 'nebi push %s' sends them, and asks about each the server changed too; "+
				"'nebi pull %s' leaves them as they are, and 'nebi pull %s --reset-tags' puts them where the server has them.\n", project, project, project)
		}
	}

	if records := recordChanges(ps.PublicationsToSend, ps.PublicationsToRemove, "sends", "removes"); records != "" {
		fmt.Fprintf(out, "\nA push %s.\n", records)
	}
}

func stateText(state string) string {
	switch state {
	case api.StateNotLinked:
		return "not linked"
	case api.StateInSync:
		return "in sync"
	case api.StateAhead:
		return "ahead of the server"
	case api.StateBehind:
		return "behind the server"
	case api.StateDiverged:
		return "diverged from the server"
	case api.StateGone:
		return "the server project was deleted"
	case api.StateDenied:
		return "the server project is not shared with you"
	case api.StateUnknown:
		return "unknown"
	}

	return terminalSafe(state)
}

func tagStateText(state string) string {
	switch state {
	case api.TagChangedHere:
		return "changed here"
	case api.TagChangedOnServer:
		return "changed on the server"
	case api.TagConflict:
		return "changed here and on the server"
	}

	return terminalSafe(state)
}

func countRecords(n int) string {
	if n == 1 {
		return "1 publication record"
	}

	return fmt.Sprintf("%d publication records", n)
}

// recordChanges says that set publication records go to the server and
// removed ones come off it, with the verbs given (such as "sends" and
// "removes"); "" when there are neither.
func recordChanges(set, removed int, send, remove string) string {
	switch {
	case set > 0 && removed > 0:
		return fmt.Sprintf("%s %s to the server and %s %d from it", send, countRecords(set), remove, removed)
	case set > 0:
		return fmt.Sprintf("%s %s to the server", send, countRecords(set))
	case removed > 0:
		return fmt.Sprintf("%s %s from the server", remove, countRecords(removed))
	}

	return ""
}

func capitalize(s string) string {
	if s == "" {
		return s
	}

	return strings.ToUpper(s[:1]) + s[1:]
}

// resolveHere is resolveVersion for a command that needs the version on
// this machine: a version that is on the server only is refused with a
// *sdkserver.VersionServerOnlyError, the same on both paths.
func resolveHere(ctx context.Context, s installs, p api.ProjectSummary, projectID uuid.UUID, ref string) (api.Version, error) {
	v, err := resolveVersion(ctx, s, p, projectID, ref)
	if err != nil {
		return api.Version{}, err
	}

	if v.SyncState == api.SyncServerOnly {
		return api.Version{}, explainSync(&sdkserver.VersionServerOnlyError{VersionID: v.ID}, p.Name)
	}

	return v, nil
}

// jsonRule is the --json paragraph of the help of push, pull and rebase.
func jsonRule(what string) string {
	return fmt.Sprintf(`With --json, stdout carries exactly one JSON value when the command succeeds:
the finished job, or {"nothing_to_do": %q} when there was nothing to %s. It
carries nothing when the command fails; the error goes to stderr.`, what, what)
}

// nothingToDoJSON is the JSON value of a sync command that had nothing to
// do (see jsonRule).
type nothingToDoJSON struct {
	NothingToDo string `json:"nothing_to_do"`
}

// nothingToDo ends a sync command that had nothing to do: it prints
// message to stderr and, with --json, the one JSON value that says so.
func nothingToDo(outputJSON bool, what, message string) error {
	fmt.Fprintln(os.Stderr, message)

	if outputJSON {
		return writeJSON(nothingToDoJSON{NothingToDo: what})
	}

	return nil
}

// finishJob waits for a job a sync command started, prints it as JSON
// with outputJSON when it completed, and returns it.
func finishJob(c *syncSession, job api.Job, outputJSON bool) (jobs.Job, error) {
	// Wait before the handle is closed: on the in-process path the job
	// runs in this process's runner.
	final, err := waitForJob(c.ctx, c.s, job)
	if err != nil {
		return jobs.Job{}, err
	}

	// Only a job that completed is printed: a command that fails prints
	// nothing on stdout (see jsonRule).
	if outputJSON && final.Status == jobs.StatusCompleted {
		j, err := c.s.GetJob(c.ctx, final.ID)
		if err != nil {
			return jobs.Job{}, err
		}

		if err := writeJSON(j); err != nil {
			return jobs.Job{}, err
		}
	}

	return final, nil
}

// pushOptions are the flags of 'nebi push'.
type pushOptions struct {
	version, name string
	json          bool
}

func newPushCmd() *cobra.Command {
	var opts pushOptions

	cmd := &cobra.Command{
		Use:   "push [project]",
		Short: "Push a project's versions to the server",
		Long: `Push a project's versions to the connected server: the newest version, or the one
--version names, with every version it is based on that is not on the server,
oldest first, then the tags changed here, then the publication records that
changed, also when there is no version to push. Without a project, the project
whose directory holds the current directory is used.

A project that is not linked to a server project gets one, named --name or the
project's name, and the link.

The server takes only versions that build on its latest version. When it has
versions this machine does not have, the push is refused: the command prints
them, who pushed each, when and what it changed, and two ways forward, 'nebi
rebase' and 'nebi pull --discard-unpushed'.

A tag that was changed here and on the server is a conflict: on a terminal
the command asks about each, and a yes puts the server's tag where this
machine has it. Without a terminal it fails and names the tags.

` + jsonRule("push") + `

Usage:
  nebi push [project] [--version <version>] [--name <server name>] [--json]

Examples:
  nebi push                            # The project in this directory
  nebi push myproject --name team-env  # First push, under another name
  nebi push myproject --version v2     # Push up to the version tagged v2`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withSyncSession(cmd, "push", func(c *syncSession) error {
				return runPush(c, args, opts)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.version, "version", "", "Version to push, with the versions before it: latest, a tag, a full version ID or a unique prefix of one (default: the newest)")
	f.StringVar(&opts.name, "name", "", "Name of the server project the first push creates (default: the project's name)")
	f.BoolVar(&opts.json, "json", false, "Output the finished push job, or that there was nothing to push, as JSON")

	return cmd
}

func runPush(c *syncSession, args []string, opts pushOptions) error {
	p, id, err := projectArg(c.ctx, c.s, args)
	if err != nil {
		return err
	}

	req := api.PushRequest{ServerName: opts.name}

	if opts.version != "" {
		v, err := resolveHere(c.ctx, c.s, p, id, opts.version)
		if err != nil {
			return err
		}

		req.VersionID = v.ID
	}

	check, err := c.s.CheckPush(c.ctx, id, req)
	if err != nil {
		return explainSync(err, p.Name)
	}

	if len(check.Missing) > 0 {
		return explainSync(notLatestError(check.Missing), p.Name)
	}

	if !check.CreatesProject && len(check.Versions) == 0 && len(check.TagChanges) == 0 && len(check.TagConflicts) == 0 && check.PublicationChanges == 0 {
		return nothingToDo(opts.json, "push", fmt.Sprintf("Nothing to push: the server has every version, tag and publication record of project %s", terminalSafe(p.Name)))
	}

	if len(check.TagConflicts) > 0 {
		if !c.terminal() {
			return tagConflictError(sdkserver.ErrTagConflict, check.TagConflicts, shellWord(p.Name))
		}

		if err := askTagConflicts(c, p.Name, check.TagConflicts); err != nil {
			return err
		}

		// The push overwrites only the conflicts confirmed, each while it
		// is where the question showed it: one that changed while the
		// question waited, or a new one, fails the job with tag_conflict.
		req.OverwriteTagsSeen = tagsSeen(check.TagConflicts)
	}

	job, err := c.s.Push(c.ctx, id, req)
	if err != nil {
		return explainSync(err, p.Name)
	}

	fmt.Fprintf(os.Stderr, "Pushing the versions of project %s\n", terminalSafe(p.Name))

	final, err := finishJob(c, job, opts.json)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		err := jobFailure("push", final)
		if errors.Is(err, sdkserver.ErrNothingToPush) {
			// Another push sent it all after the check.
			return nothingToDo(opts.json, "push", fmt.Sprintf("Nothing to push: the server has every version, tag and publication record of project %s", terminalSafe(p.Name)))
		}

		return explainSync(err, p.Name)
	}

	return printPushed(c, p.Name, id, final)
}

// printPushed says what a completed push job did, from its result, so the
// summary is what the server took and not what the check before it
// expected.
func printPushed(c *syncSession, name string, id uuid.UUID, final jobs.Job) error {
	res := apiconv.JobResult(final.Type, final.Result)
	if res == nil || res.Push == nil {
		return fmt.Errorf("push job %s reported no result", final.ID)
	}
	did := res.Push

	ps, err := c.s.GetSync(c.ctx, id)
	if err != nil {
		return err
	}

	where := "the server"
	if l := ps.Link; l != nil {
		where = fmt.Sprintf("%s, server project %s", terminalSafe(l.ServerURL), terminalSafe(l.ServerProjectName))
	}

	switch {
	case did.CreatedProject:
		fmt.Fprintf(os.Stderr, "Created the server project and pushed %s of project %s to %s\n", countVersions(len(did.Pushed)), terminalSafe(name), where)
	case did.LinkedProject:
		fmt.Fprintf(os.Stderr, "Linked project %s to %s, which has its first version, and pushed %s\n", terminalSafe(name), where, countVersions(len(did.Pushed)))
	case len(did.Pushed) > 0:
		fmt.Fprintf(os.Stderr, "Pushed %s of project %s to %s\n", countVersions(len(did.Pushed)), terminalSafe(name), where)
	default:
		fmt.Fprintf(os.Stderr, "No version to push: project %s has every version on %s\n", terminalSafe(name), where)
	}

	for _, t := range did.Tags {
		if t.VersionID == "" {
			fmt.Fprintf(os.Stderr, "Removed tag %s on the server\n", terminalSafe(t.Name))
		} else {
			fmt.Fprintf(os.Stderr, "Put tag %s on version %s on the server\n", terminalSafe(t.Name), local.ShortID(t.VersionID))
		}
	}

	if records := recordChanges(did.PublicationsSet, did.PublicationsRemoved, "sent", "removed"); records != "" {
		fmt.Fprintf(os.Stderr, "%s\n", capitalize(records))
	}

	return nil
}

// notLatestError is the refusal of a push that the check found would be
// refused: an *APIError with the code and details of not_latest, so it
// prints as the push job's refusal does, on both paths.
func notLatestError(missing []api.MissingVersion) error {
	var details map[string]any

	raw, _ := json.Marshal(api.NotLatestDetails{Missing: missing, MissingCount: len(missing)})
	_ = json.Unmarshal(raw, &details)

	return &APIError{Code: api.CodeNotLatest, Message: sdkserver.ErrNotLatest.Error(), Details: details}
}

// askTagConflicts asks about each tag conflict, with the handle released,
// and opens it again. A no ends the push.
func askTagConflicts(c *syncSession, name string, conflicts []api.TagSync) error {
	if err := c.release(); err != nil {
		return err
	}

	for _, t := range conflicts {
		q := fmt.Sprintf("Tag %s was changed here and on the server: here it is on version %s, on the server on version %s. Put it on version %s on the server?",
			terminalSafe(t.Name), versionOrNone(t.VersionID), versionOrNone(t.ServerVersionID), versionOrNone(t.VersionID))
		if t.VersionID == "" {
			q = fmt.Sprintf("Tag %s was removed here and moved on the server, to version %s. Remove it on the server?", terminalSafe(t.Name), versionOrNone(t.ServerVersionID))
		}

		if !c.ask.ask(q) {
			return fmt.Errorf("nothing was pushed: tag %s stays as it is here and on the server; %s, and 'nebi pull %s --reset-tags' does that for every tag changed here",
				terminalSafe(t.Name), takeServerTag(t, shellWord(name)), shellWord(name))
		}
	}

	return c.open()
}

// tagsSeen returns the tags as the user was shown them.
func tagsSeen(tags []api.TagSync) []api.TagSeen {
	out := make([]api.TagSeen, len(tags))
	for i, t := range tags {
		out[i] = api.TagSeen{Name: t.Name, VersionID: t.VersionID, ServerVersionID: t.ServerVersionID}
	}

	return out
}

// pullOptions are the flags of 'nebi pull'.
type pullOptions struct {
	version                   string
	resetTags, discard, force bool
	forgetPublications, json  bool
}

func newPullCmd() *cobra.Command {
	var opts pullOptions

	cmd := &cobra.Command{
		Use:   "pull [project]",
		Short: "Pull a project's versions from the server",
		Long: `Pull the server's versions of a project that are not on this machine, up to the
server's latest or the version --version names, with the server's tag changes.
Nothing is installed and no file in the project directory changes. Without a
project, the project whose directory holds the current directory is used.

--version takes a version ID, a unique prefix of one, or a tag. A tag on the
server comes before a tag of the same name here, since a pull takes the
server's versions; 'nebi project version show' takes the tag here first. A
version that is neither here nor on the server is not found.

A tag that was changed here is left as it is: on a terminal the command asks
whether to put such tags where the server has them; without a terminal it
leaves them and prints which differ. --reset-tags puts them where the server
has them without asking.

When this machine has versions that are not on the server and are not based
on the server's latest version, nothing is pulled: the command prints the
server's versions this machine is missing and the two ways forward, 'nebi
rebase' and 'nebi pull --discard-unpushed'.

--discard-unpushed deletes the versions that are not on the server and pulls
the server's: the work in them is lost. It asks for confirmation unless --force
is given, and refuses without a terminal unless --force is given. When one of
those versions is published, it asks whether to unpublish it first; without a
terminal it refuses unless --forget-publications is given, which forgets the
publications and leaves what was published in the registries.

` + jsonRule("pull") + `

Usage:
  nebi pull [project] [--version <version>] [--reset-tags] [--json]
  nebi pull [project] --discard-unpushed [--force] [--forget-publications] [--json]

Examples:
  nebi pull                                  # The project in this directory
  nebi pull myproject --version stable       # Pull up to the server's version tagged stable
  nebi pull myproject --discard-unpushed     # Take the server's versions instead of the unpushed ones`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case opts.force && !opts.discard:
				return errors.New("--force needs --discard-unpushed")
			case opts.forgetPublications && !opts.discard:
				return errors.New("--forget-publications needs --discard-unpushed")
			case opts.discard && (opts.version != "" || opts.resetTags):
				return errors.New("--discard-unpushed takes the server's latest version and tags; it cannot be given with --version or --reset-tags")
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withSyncSession(cmd, "pull", func(c *syncSession) error {
				return runPull(c, args, opts)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.version, "version", "", "Version to pull, with the versions before it: a version ID, a unique prefix of one, or a tag on the server or here, the server's first (default: the server's latest)")
	f.BoolVar(&opts.resetTags, "reset-tags", false, "Put the tags changed here where the server has them, without asking")
	f.BoolVar(&opts.discard, "discard-unpushed", false, "Delete the versions that are not on the server and pull the server's")
	f.BoolVar(&opts.force, "force", false, "With --discard-unpushed, do not ask for confirmation")
	f.BoolVar(&opts.forgetPublications, "forget-publications", false, "With --discard-unpushed, delete published versions too, forgetting their publications")
	f.BoolVar(&opts.json, "json", false, "Output the finished pull or reset job, or that there was nothing to pull, as JSON")

	return cmd
}

func runPull(c *syncSession, args []string, opts pullOptions) error {
	p, id, err := projectArg(c.ctx, c.s, args)
	if err != nil {
		return err
	}

	if opts.version != "" {
		if err := checkVersionRef(p, opts.version); err != nil {
			return err
		}
	}

	before, err := c.s.RefreshSync(c.ctx, id)
	if err != nil {
		return explainSync(err, p.Name)
	}

	// The version named must be here or on the server, after the refresh,
	// whether or not there is anything to pull.
	if opts.version != "" {
		if _, err := c.s.GetVersion(c.ctx, id, opts.version); err != nil {
			return explainSync(err, p.Name)
		}
	}

	if opts.discard {
		return runDiscard(c, p, id, opts)
	}

	if before.State == api.StateDiverged {
		return explainSync(divergedError(before), p.Name)
	}

	req := api.PullRequest{VersionID: opts.version, ResetTags: opts.resetTags}
	reset := opts.resetTags

	diverged := changedHere(before.Tags)
	if !reset && len(diverged) > 0 && c.terminal() {
		if err := c.release(); err != nil {
			return err
		}

		reset = c.ask.ask(fmt.Sprintf("Tags were changed here: %s. Put them where the server has them?", tagStates(diverged)))

		if err := c.open(); err != nil {
			return err
		}

		// The pull resets only the tags shown, each while it is where
		// the question showed it.
		if reset {
			req.ResetTagsSeen = tagsSeen(diverged)
		}
	}

	if len(before.Missing) == 0 && !slices.ContainsFunc(before.Tags, func(t api.TagSync) bool { return t.State == api.TagChangedOnServer }) &&
		(!reset || len(diverged) == 0) {
		err := nothingToDo(opts.json, "pull", fmt.Sprintf("Nothing to pull: project %s has every version and tag change of the server project", terminalSafe(p.Name)))
		printLeftTags(p.Name, diverged)

		return err
	}

	job, err := c.s.Pull(c.ctx, id, req)
	if err != nil {
		return explainSync(err, p.Name)
	}

	fmt.Fprintf(os.Stderr, "Pulling the server's versions of project %s\n", terminalSafe(p.Name))

	final, err := finishJob(c, job, opts.json)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return explainSync(jobFailure("pull", final), p.Name)
	}

	after, err := c.s.GetSync(c.ctx, id)
	if err != nil {
		return err
	}

	res := apiconv.JobResult(final.Type, final.Result)
	if res == nil || res.Pull == nil {
		return fmt.Errorf("pull job %s reported no result", final.ID)
	}

	if n := len(res.Pull.Pulled); n > 0 {
		fmt.Fprintf(os.Stderr, "Pulled %s of project %s\n", countVersions(n), terminalSafe(p.Name))
	} else {
		fmt.Fprintf(os.Stderr, "Pulled the server's tag changes of project %s\n", terminalSafe(p.Name))
	}
	printLeftTags(p.Name, changedHere(after.Tags))

	return nil
}

// changedHere returns the tags that were changed here, which a pull
// leaves as they are unless it resets them.
func changedHere(tags []api.TagSync) []api.TagSync {
	var out []api.TagSync

	for _, t := range tags {
		if t.State == api.TagChangedHere || t.State == api.TagConflict {
			out = append(out, t)
		}
	}

	return out
}

// printLeftTags says which tags a pull left as they are.
func printLeftTags(name string, tags []api.TagSync) {
	if len(tags) == 0 {
		return
	}

	fmt.Fprintf(os.Stderr, "Left the tags changed here as they are: %s; 'nebi pull %s --reset-tags' puts them where the server has them, 'nebi push %s' sends them\n",
		tagStates(tags), shellWord(name), shellWord(name))
}

// divergedError is the refusal of a pull that the refresh found has
// diverged: an *APIError with the code and details of diverged, so it
// prints as the pull job's refusal does, on both paths.
func divergedError(ps api.ProjectSync) error {
	var details map[string]any

	raw, _ := json.Marshal(api.DivergedDetails{Unpushed: ps.Unpushed, Missing: ps.Missing, MissingCount: len(ps.Missing)})
	_ = json.Unmarshal(raw, &details)

	return &APIError{Code: api.CodeDiverged, Message: sdkserver.ErrDiverged.Error(), Details: details}
}

// runDiscard is 'nebi pull --discard-unpushed': it deletes the unpushed
// versions and pulls the server's, after the confirmations.
func runDiscard(c *syncSession, p api.ProjectSummary, id uuid.UUID, opts pullOptions) error {
	list, err := c.s.ListVersions(c.ctx, id)
	if err != nil {
		return err
	}

	var unpushed []api.Version

	for _, v := range list {
		if v.SyncState == api.SyncReadyToPush || v.SyncState == api.SyncNeedsRebase {
			unpushed = append(unpushed, v)
		}
	}

	// An installed version is refused before any question.
	for _, v := range unpushed {
		if v.Installed {
			return &syncError{err: local.ErrVersionInstalled, msg: fmt.Sprintf("unpushed version %s is installed; uninstall it first with 'nebi project uninstall %s', or install another version",
				local.ShortID(v.ID), shellWord(p.Name))}
		}
	}

	if len(unpushed) > 0 && !opts.force {
		if !c.terminal() {
			return fmt.Errorf("refusing to discard %s of project %s without confirmation, because the input is not a terminal; add --force to discard them",
				countVersions(len(unpushed)), terminalSafe(p.Name))
		}

		if err := c.release(); err != nil {
			return err
		}

		fmt.Fprintln(os.Stderr, "These versions are not on the server, and their work will be lost:")

		for _, v := range unpushed {
			fmt.Fprintf(os.Stderr, "  %s  %s\n", local.ShortID(v.ID), orDash(terminalSafe(oneLine(v.Description))))
		}

		if !c.ask.ask(fmt.Sprintf("Discard %s of project %s and take the server's?", countVersions(len(unpushed)), terminalSafe(p.Name))) {
			fmt.Fprintln(os.Stderr, "Aborted.")

			return nil
		}
	}

	if err := c.open(); err != nil {
		return err
	}

	// The reset deletes the versions listed here and no other: one recorded
	// while the user was asked fails it with concurrent_change.
	agreed := make([]string, len(unpushed))
	for i, v := range unpushed {
		agreed[i] = v.ID
	}

	var final jobs.Job

	reset := func(forget bool) error {
		job, err := c.s.ResetToServer(c.ctx, id, api.ResetToServerRequest{UnpushedVersionIDs: agreed, ForgetPublications: forget})
		if err != nil {
			return err
		}

		fmt.Fprintf(os.Stderr, "Discarding the unpushed versions of project %s and pulling the server's\n", terminalSafe(p.Name))

		if final, err = finishJob(c, job, opts.json); err != nil {
			return err
		}

		if final.Status != jobs.StatusCompleted {
			return jobFailure("reset", final)
		}

		return nil
	}

	// The reset runs first without forgetting the publications: the SDK
	// refuses for a publication only when nothing else refuses the
	// delete, so the question comes only then, and nothing is unpublished
	// for a reset that would fail anyway.
	err = reset(opts.forgetPublications)
	if code, _ := errorCode(err); code == api.CodeVersionPublished && c.terminal() {
		err = askAndDelete(c, id, agreed, reset)
	}

	if err != nil {
		return explainSync(err, p.Name)
	}

	after, err := c.s.GetProject(c.ctx, id)
	if err != nil {
		return err
	}

	// The job's result says what it did.
	res := apiconv.JobResult(final.Type, final.Result)
	if res == nil || res.ResetToServer == nil {
		return fmt.Errorf("reset job %s reported no result", final.ID)
	}
	did := res.ResetToServer

	fmt.Fprintf(os.Stderr, "Discarded %s and pulled %s of project %s; the latest version is %s\n",
		countVersions(len(did.Deleted)), countVersions(len(did.Pulled)), terminalSafe(p.Name), versionText(after.LatestVersionID))

	return nil
}

// askAndDelete asks the question of assumption 39 of
// https://github.com/nebari-dev/nebi/issues/733 about the publications of
// the versions, once their delete (again) was refused for publications
// only, and runs it again. On a yes the publications are unpublished and
// the delete runs again without forgetting publications, so one made
// while the user was asked refuses it rather than being forgotten unseen.
// On a no the delete runs again forgetting them: the registries keep what
// was published.
func askAndDelete(c *syncSession, id uuid.UUID, versionIDs []string, again func(forget bool) error) error {
	pubs, err := c.s.ListPublications(c.ctx, id)
	if err != nil {
		return err
	}

	var published []api.Publication

	versions := map[string]bool{}

	for _, pub := range pubs {
		if pub.Status != "failed" && slices.Contains(versionIDs, pub.VersionID) {
			published = append(published, pub)
			versions[pub.VersionID] = true
		}
	}

	if err := c.release(); err != nil {
		return err
	}

	question := fmt.Sprintf("Unpushed versions are published: %s. Unpublish them from their registries first? ", publishedText(published))
	if len(versions) == 1 {
		question = fmt.Sprintf("Version %s is published: %s. Unpublish it from its registries first? ", local.ShortID(published[0].VersionID), publishedText(published))
	}

	unpublish := c.ask.ask(question + "No keeps what was published in the registries and forgets the publications")

	if err := c.open(); err != nil {
		return err
	}

	if !unpublish {
		return again(true)
	}

	for _, pub := range published {
		if err := unpublishFirst(c, pub); err != nil {
			return err
		}
	}

	return again(false)
}

// publishedText lists publications by version and reference.
func publishedText(pubs []api.Publication) string {
	parts := make([]string, len(pubs))
	for i, pub := range pubs {
		parts[i] = fmt.Sprintf("version %s at %s", local.ShortID(pub.VersionID), terminalSafe(reference(pub)))
	}

	return strings.Join(parts, ", ")
}

// unpublishFirst unpublishes a publication and waits for the job.
func unpublishFirst(c *syncSession, pub api.Publication) error {
	pubID, err := uuid.Parse(pub.ID)
	if err != nil {
		return fmt.Errorf("publication id %q: %w", pub.ID, err)
	}

	job, err := c.s.Unpublish(c.ctx, pubID)
	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Unpublishing version %s from %s\n", local.ShortID(pub.VersionID), terminalSafe(reference(pub)))

	final, err := waitForJob(c.ctx, c.s, job)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return jobOutcomeError("unpublish", final)
	}

	return nil
}

func newRebaseCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "rebase [project]",
		Short: "Record the unpushed versions again on top of the server's",
		Long: `Pull the server's versions that are not on this machine and record every
version that is not on the server again on top of the server's latest version,
in order, with the same files, author and description. Each gets a new ID; its
tags, the installed marker and its publications follow it. No file in the
project directory changes and nothing is pushed: push them after. Without a
project, the project whose directory holds the current directory is used.

The command prints each version's old and new ID.

` + jsonRule("rebase") + `

Usage:
  nebi rebase [project] [--json]

Examples:
  nebi rebase              # The project in this directory
  nebi rebase myproject`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withSyncSession(cmd, "rebase", func(c *syncSession) error {
				return runRebase(c, args, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output the finished rebase job, or that there was nothing to rebase, as JSON")

	return cmd
}

func runRebase(c *syncSession, args []string, outputJSON bool) error {
	p, id, err := projectArg(c.ctx, c.s, args)
	if err != nil {
		return err
	}

	job, err := c.s.Rebase(c.ctx, id)
	if err != nil {
		return explainSync(err, p.Name)
	}

	fmt.Fprintf(os.Stderr, "Rebasing the unpushed versions of project %s\n", terminalSafe(p.Name))

	final, err := finishJob(c, job, outputJSON)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		err := jobFailure("rebase", final)
		if errors.Is(err, sdkserver.ErrNothingToRebase) {
			return nothingToDo(outputJSON, "rebase", fmt.Sprintf("Nothing to rebase: every unpushed version of project %s is based on the server's latest version", terminalSafe(p.Name)))
		}

		return explainSync(err, p.Name)
	}

	var moved []api.RebasedVersion
	if res := apiconv.JobResult(final.Type, final.Result); res != nil && res.Rebase != nil {
		moved = res.Rebase.Rebased
	}

	for _, m := range moved {
		fmt.Fprintf(os.Stderr, "Recorded version %s again as %s\n", local.ShortID(m.OldID), local.ShortID(m.NewID))
	}

	fmt.Fprintf(os.Stderr, "Rebased %s of project %s; run 'nebi push %s' to push them\n", countVersions(len(moved)), terminalSafe(p.Name), shellWord(p.Name))

	return nil
}
