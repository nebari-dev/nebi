package cli

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// serverProjects are the actions of a handle on the server project list,
// the import from a server and a local project's server links
// (https://github.com/nebari-dev/nebi/issues/734). service runs them with
// the server SDK (server_projects_service.go), ownerAPI through the owner's
// client API (server_projects_owner.go). Both return the client API's
// types and the SDK's errors.
type serverProjects interface {
	// ListServerProjects reads this machine's copy of the server project
	// list. It never contacts the server.
	ListServerProjects(ctx context.Context, search string) (api.ServerProjectList, error)
	// RefreshServerProjects reads the whole list from the server.
	RefreshServerProjects(ctx context.Context) (api.ServerProjectList, error)
	// GetServerProject reads one project from the server, by its ID.
	GetServerProject(ctx context.Context, id string) (api.ServerProject, error)
	// ImportServerProject reserves the project and starts the
	// server_import job that fills it.
	ImportServerProject(ctx context.Context, req sdkserver.ImportServerProjectRequest) (api.Project, api.Job, error)
	// ListServerLinks returns a local project's server links. It never
	// contacts a server.
	ListServerLinks(ctx context.Context, projectID uuid.UUID) ([]api.ServerLink, error)
	// RemoveServerLink removes a link of the project. It never contacts a
	// server.
	RemoveServerLink(ctx context.Context, projectID, linkID uuid.UUID) error
}

func newServerProjectCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "project",
		Short: "List the projects on the connected server",
		Long: `List the projects you can view on the connected server, and show one.

This machine keeps a copy of the server's project list: the commands read it
and do not contact the server, unless --refresh is given. A server project is
named by its name or its ID. A name that the copy does not hold makes the
command read the list from the server once.

A server project is imported with 'nebi import --from-server <project>'. No
command deletes a project on the server.`,
	}

	cmd.AddCommand(newServerProjectListCmd())
	cmd.AddCommand(newServerProjectShowCmd())
	cmd.AddCommand(newServerProjectAccessCmd())

	return cmd
}

func newServerProjectListCmd() *cobra.Command {
	var (
		search              string
		refresh, outputJSON bool
	)

	cmd := &cobra.Command{
		Use:   "list",
		Short: "List the projects on the connected server",
		Long: `List the projects you can view on the connected server: each with its owners,
your role, its latest version and when it was pushed, and the local projects
linked to it; then when the list was last read from the server.

The list is this machine's copy and the server is not contacted. --refresh
reads it from the server first. --search keeps the projects whose name contains
the text, ignoring case.

Usage:
  nebi server project list [--search <text>] [--refresh] [--json]

Examples:
  nebi server project list                    # The copy of the list
  nebi server project list --refresh          # Read the list from the server
  nebi server project list --search data      # Projects whose name contains "data"
  nebi server project list --json             # The list in JSON format`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return escapeError(withHandle(cmd, "server project list", func(ctx context.Context, s handle) error {
				return runServerProjectList(ctx, s, search, refresh, outputJSON)
			}))
		},
	}

	cmd.Flags().StringVar(&search, "search", "", "Keep the projects whose name contains this text, ignoring case")
	cmd.Flags().BoolVar(&refresh, "refresh", false, "Read the list from the server first")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newServerProjectShowCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "show <project>",
		Short: "Show a project on the connected server",
		Long: `Read a project from the connected server and show it: its owners, your role,
its versions and its latest version, and the local projects linked to it.

<project> is the server project's name or its ID.

Usage:
  nebi server project show <project> [--json]

Examples:
  nebi server project show data-science
  nebi server project show 7c4b2a10-3e5f-4d6a-9b8c-1d2e3f4a5b6c --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return escapeError(withHandle(cmd, "server project show", func(ctx context.Context, s handle) error {
				return runServerProjectShow(ctx, s, args[0], outputJSON)
			}))
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newServerLinkCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "link",
		Short: "Show and remove a local project's links to server projects",
		Long: `Show and remove a local project's links to projects on nebi servers.

A local project is linked to a server project when it was imported from it or
pushed to it. It has at most one link per server; only the link to the
connected server syncs. The commands read and change this machine only.`,
	}

	cmd.AddCommand(newServerLinkListCmd())
	cmd.AddCommand(newServerLinkRemoveCmd())

	return cmd
}

func newServerLinkListCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "list <project>",
		Short: "List a local project's server links",
		Long: `List the links of the local project <project> to projects on nebi servers:
for each, the server, the server project's name, your role, the sync state and
when the server's versions were last read. A server project that was deleted,
or is no longer shared with you, is shown as such, with since when.

It reads this machine only, and works with no connection.

Usage:
  nebi server link list <project> [--json]

Examples:
  nebi server link list data-science
  nebi server link list data-science --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return escapeError(withHandle(cmd, "server link list", func(ctx context.Context, s handle) error {
				return runServerLinkList(ctx, s, args[0], outputJSON)
			}))
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newServerLinkRemoveCmd() *cobra.Command {
	var (
		server string
		force  bool
	)

	cmd := &cobra.Command{
		Use:   "remove <project>",
		Short: "Remove a local project's server link",
		Long: `Remove the link of the local project <project> to a project on a nebi server,
and this machine's copy of that server project's versions.

Nothing is deleted, here or on the server: the project keeps its versions, tags
and files, and the server project stays as it is. The project is then not
linked to that server, and a later push creates a new server project.

--server picks the link when the project has links to several servers.
Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi server link remove <project> [--server <url>] [--force]

Examples:
  nebi server link remove data-science
  nebi server link remove data-science --server nebi.example.com --force`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if err := runServerLinkRemove(cmd.Context(), cmd.InOrStdin(), args[0], server, force); err != nil {
				return escapeError(fmt.Errorf("server link remove failed: %w", err))
			}

			return nil
		},
	}

	cmd.Flags().StringVar(&server, "server", "", "URL of the server whose link to remove, when the project has several")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")

	return cmd
}

// errNoServerProjectNamed: no project on the server has the name a command
// was given, after a refresh of the list.
var errNoServerProjectNamed = errors.New("no project on the server has that name")

// matchServerProject returns the project of list that arg names. A project
// whose ID is arg wins over one whose name is arg, which a teammate may
// have chosen to look like the ID; then a project with that exact name;
// then one with that name in another case. other is a different project
// whose name is arg, when the one returned matched by its ID.
func matchServerProject(list api.ServerProjectList, arg string) (match, other *api.ServerProject) {
	byName := func(same func(a, b string) bool) *api.ServerProject {
		for i := range list.Projects {
			if same(list.Projects[i].Name, arg) {
				return &list.Projects[i]
			}
		}

		return nil
	}

	exact := func(a, b string) bool { return a == b }

	for i := range list.Projects {
		if strings.EqualFold(list.Projects[i].ID, arg) {
			if o := byName(exact); o != nil && o.ID != list.Projects[i].ID {
				return &list.Projects[i], o
			}

			return &list.Projects[i], nil
		}
	}

	if p := byName(exact); p != nil {
		return p, nil
	}

	return byName(strings.EqualFold), nil
}

// resolveServerProject reads from the server the project arg names, by its
// name or its ID (matchServerProject), from this machine's copy of the
// list. An ID the copy does not hold is asked about as it is, before a
// project whose name is that ID. The copy may be out of date: when it
// holds no project that arg names, or the server has no project with the
// ID taken, the list is read from the server once and arg looked up again,
// by its name too. Errors name arg, as it was typed.
func resolveServerProject(ctx context.Context, s handle, arg string) (api.ServerProject, error) {
	list, err := s.ListServerProjects(ctx, "")
	if err != nil {
		return api.ServerProject{}, err
	}

	_, isID := uuid.Parse(arg)
	refreshed := false

	// An ID the copy does not hold is asked about before a project of the
	// copy whose name looks like it is taken.
	id := ""
	if m, other := matchServerProject(list, arg); m != nil && (isID != nil || strings.EqualFold(m.ID, arg)) {
		id = m.ID
		noteIDWins(m, other, arg)
	} else if isID == nil {
		id = arg
	} else {
		if list, err = refreshForLookUp(ctx, s, arg); err != nil {
			return api.ServerProject{}, err
		}

		refreshed = true

		m, other := matchServerProject(list, arg)
		if m == nil {
			return api.ServerProject{}, notFoundText(arg, isID == nil)
		}

		id = m.ID
		noteIDWins(m, other, arg)
	}

	p, err := s.GetServerProject(ctx, id)
	if errors.Is(err, sdkserver.ErrServerProjectNotFound) && !refreshed {
		// The copy gave an ID the server no longer has (the project was
		// deleted, and maybe created again under the same name), or arg
		// is an ID the copy does not hold that may be a name.
		if list, rerr := refreshForLookUp(ctx, s, arg); rerr == nil {
			if m, other := matchServerProject(list, arg); m != nil && m.ID != id {
				noteIDWins(m, other, arg)
				p, err = s.GetServerProject(ctx, m.ID)
			}
		}
	}

	if errors.Is(err, sdkserver.ErrServerProjectNotFound) {
		return api.ServerProject{}, notFoundText(arg, isID == nil)
	}

	if err != nil {
		return api.ServerProject{}, withExpiredHint(ctx, s, err)
	}

	return p, nil
}

// refreshForLookUp reads the server project list from the server, to look
// arg up again.
func refreshForLookUp(ctx context.Context, s handle, arg string) (api.ServerProjectList, error) {
	list, err := s.RefreshServerProjects(ctx)
	if err != nil {
		return api.ServerProjectList{}, fmt.Errorf("no project called %q in this machine's copy of the server project list, and the list could not be read again: %w",
			terminalSafe(arg), withExpiredHint(ctx, s, err))
	}

	return list, nil
}

// notFoundText is the error for an arg that names no server project.
func notFoundText(arg string, isID bool) error {
	if isID {
		return fmt.Errorf("%w: %s, and no project on the server is called that; run 'nebi server project list' to see the projects you can view",
			sdkserver.ErrServerProjectNotFound, terminalSafe(arg))
	}

	return fmt.Errorf("%w: %q; run 'nebi server project list' to see the projects you can view", errNoServerProjectNamed, terminalSafe(arg))
}

// noteIDWins says on stderr that arg is the ID of m, which was taken, and
// the name of other, which was not.
func noteIDWins(m, other *api.ServerProject, arg string) {
	if other == nil {
		return
	}

	fmt.Fprintf(os.Stderr, "%s is the ID of server project %s, which is used; server project %s (ID %s) is named %s too: name it by its ID to use it.\n",
		terminalSafe(arg), terminalSafe(m.Name), terminalSafe(other.Name), terminalSafe(other.ID), terminalSafe(arg))
}

// withExpiredHint says how to sign in again after ErrAuthExpired.
func withExpiredHint(ctx context.Context, s serverConnection, err error) error {
	if !errors.Is(err, sdkserver.ErrAuthExpired) {
		return err
	}

	st, getErr := s.GetServer(ctx)
	if getErr != nil || st.Connection == nil {
		return err
	}

	return expiredHint(err, st.Connection.URL)
}

func runServerProjectList(ctx context.Context, s handle, search string, refresh, outputJSON bool) error {
	if refresh {
		if _, err := s.RefreshServerProjects(ctx); err != nil {
			return withExpiredHint(ctx, s, err)
		}
	}

	list, err := s.ListServerProjects(ctx, search)
	if err != nil {
		return err
	}

	// --json prints the client API's type, the body of GET
	// /server/projects, the same on both paths.
	if outputJSON {
		return writeJSON(list)
	}

	if list.SyncedAt == nil {
		fmt.Fprintln(os.Stderr, "The server project list has not been read yet. Run 'nebi server project list --refresh' to read it from the server.")

		return nil
	}

	if len(list.Projects) == 0 {
		if strings.TrimSpace(search) != "" {
			fmt.Fprintf(os.Stderr, "No server projects match %q.\n", terminalSafe(strings.TrimSpace(search)))
		} else {
			fmt.Fprintln(os.Stderr, "Nothing is shared with you on this server yet.")
		}
	} else if err := printServerProjects(os.Stdout, list.Projects); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Project list read %s. Run 'nebi server project list --refresh' to read it again.\n", timeText(list.SyncedAt))

	return nil
}

// printServerProjects writes the projects as a table. Every value that came
// from the server is escaped (terminalSafe).
func printServerProjects(out io.Writer, projects []api.ServerProject) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tOWNERS\tROLE\tLATEST\tDESCRIPTION\tPUSHED\tLOCAL PROJECTS")

	for _, p := range projects {
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\t%s\n",
			terminalSafe(p.Name), orDash(ownersText(p.Owners)), roleText(p.Role), local.ShortID(p.LatestVersionID),
			orDash(clip(terminalSafe(p.LatestDescription), 40)),
			timeText(&p.LatestPushedAt)+" by "+terminalSafe(p.LatestPushedBy), orDash(localNames(p.LocalProjects)))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the server project list: %w", err)
	}

	return nil
}

func runServerProjectShow(ctx context.Context, s handle, arg string, outputJSON bool) error {
	p, err := resolveServerProject(ctx, s, arg)
	if err != nil {
		return err
	}

	if outputJSON {
		return writeJSON(p)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Name:\t%s\n", terminalSafe(p.Name))
	fmt.Fprintf(w, "ID:\t%s\n", terminalSafe(p.ID))
	fmt.Fprintf(w, "Owners:\t%s\n", orDash(ownersText(p.Owners)))
	fmt.Fprintf(w, "Your role:\t%s\n", roleText(p.Role))
	fmt.Fprintf(w, "Versions:\t%d\n", p.VersionCount)
	fmt.Fprintf(w, "Latest version:\t%s\n", local.ShortID(p.LatestVersionID))
	fmt.Fprintf(w, "Description:\t%s\n", orDash(terminalSafe(p.LatestDescription)))
	fmt.Fprintf(w, "Pushed:\t%s by %s\n", timeText(&p.LatestPushedAt), terminalSafe(p.LatestPushedBy))
	fmt.Fprintf(w, "Created:\t%s\n", timeText(&p.CreatedAt))
	fmt.Fprintf(w, "Local projects:\t%s\n", orDash(localNames(p.LocalProjects)))

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the server project: %w", err)
	}

	return nil
}

// runImportFromServer imports the server project arg names as a new local
// project. It reads the project from the server first, so a project that
// is gone or not shared is reported before a local project exists, and its
// name is the default local name.
func runImportFromServer(ctx context.Context, s handle, arg string, req sdkserver.ImportServerProjectRequest) error {
	sp, err := resolveServerProject(ctx, s, arg)
	if err != nil {
		return err
	}

	req.ServerProjectID = sp.ID

	nameGiven := req.Name != ""
	if !nameGiven {
		req.Name = sp.Name
	}

	p, job, err := s.ImportServerProject(ctx, req)
	if errors.Is(err, local.ErrNameTaken) {
		if nameGiven {
			return fmt.Errorf("%w; choose another local name with --name <name>", err)
		}

		return fmt.Errorf("%w; a local project already has the server project's name: choose a local name with --name <name>", err)
	}

	if err != nil {
		return err
	}

	what := "its latest version"
	if req.Version != "" {
		what = fmt.Sprintf("version %q", terminalSafe(req.Version))
	}

	fmt.Fprintf(os.Stderr, "Importing server project %s (%s, with %s in the directory) as project %q at %s\n",
		terminalSafe(sp.Name), countVersions(sp.VersionCount), what, p.Name, p.Path)

	// Wait before s.close: closing the runner cancels running jobs.
	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	if final.Status != jobs.StatusCompleted {
		return importFromServerJobError(p.Name, final)
	}

	if req.Install {
		fmt.Fprintf(os.Stderr, "Imported and installed project %q at %s\n", p.Name, p.Path)
	} else {
		fmt.Fprintf(os.Stderr, "Imported project %q at %s\n", p.Name, p.Path)
	}

	return nil
}

// importFromServerJobError is the error of an import from a server whose
// job did not complete. A job that failed with a code before its version
// was recorded gives an error with that code and the job's details, as the
// sync commands do (jobFailure), so errors.Is matches the SDK's error on
// both paths; any other is importJobError's.
func importFromServerJobError(name string, job jobs.Job) error {
	if job.VersionID != nil || job.Status != jobs.StatusFailed || job.ErrorCode == "" {
		return importJobError(name, job)
	}

	return fmt.Errorf("the import job failed: %w; no project was created", jobFailure("import", job))
}

func runServerLinkList(ctx context.Context, s handle, name string, outputJSON bool) error {
	if err := local.CheckNameFormat(name); err != nil {
		return err
	}

	id, err := findProjectID(ctx, s, name)
	if err != nil {
		return err
	}

	links, err := s.ListServerLinks(ctx, id)
	if err != nil {
		return err
	}

	// --json prints the body of GET /projects/{id}/server-links.
	if outputJSON {
		return writeJSON(api.ServerLinkList{ServerLinks: links})
	}

	if len(links) == 0 {
		fmt.Fprintf(os.Stderr, "Project %q is not linked to a project on a server.\n", name)

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "SERVER\tSERVER PROJECT\tROLE\tSTATE\tVERSIONS READ")

	for _, l := range links {
		role := "-"
		if l.Role != nil {
			role = roleText(*l.Role)
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", terminalSafe(l.ServerURL), terminalSafe(l.ServerProjectName), role, linkStateText(l), timeText(l.SyncedAt))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the server links: %w", err)
	}

	return nil
}

// linkStateText says where a link is: gone or no longer shared, since
// when; not connected; or its sync state with the counts behind it.
func linkStateText(l api.ServerLink) string {
	switch l.Status {
	case api.ServerLinkGone:
		return "deleted on the server, since " + timeText(l.StatusAt)
	case api.ServerLinkDenied:
		return "no longer shared with you, since " + timeText(l.StatusAt)
	}

	if !l.Active || l.Sync == nil {
		return "not connected to this server"
	}

	st := l.Sync
	switch st.State {
	case "ahead":
		return fmt.Sprintf("ahead: %s to push", versionCount(st.Unpushed))
	case "behind":
		return fmt.Sprintf("behind: %s to pull", versionCount(st.Missing))
	case "diverged":
		return fmt.Sprintf("diverged: %s here and %s on the server", versionCount(st.Unpushed), versionCount(st.Missing))
	}

	return terminalSafe(st.State)
}

// versionCount is "1 version" or "n versions".
func versionCount(n int) string {
	if n == 1 {
		return "1 version"
	}

	return fmt.Sprintf("%d versions", n)
}

// errLinkChangedWhileConfirming: the project or its link changed while the
// command waited for the confirmation.
var errLinkChangedWhileConfirming = errors.New("the project or its server link changed while waiting for confirmation; run the command again")

// runServerLinkRemove removes a link of the project called name: the one to
// server, or its only link. Without force it first looks the links up,
// releases what it holds, and asks on stdin for confirmation, so it does
// not hold the owner lock while a person reads the prompt; it then opens
// the handle again and removes the link only if it is still the one that
// was confirmed.
func runServerLinkRemove(ctx context.Context, stdin io.Reader, name, server string, force bool) (err error) {
	if err := local.CheckNameFormat(name); err != nil {
		return err
	}

	want := ""
	if server != "" {
		if want, err = sdkserver.NormalizeURL(server); err != nil {
			return fmt.Errorf("--server: %w", err)
		}
	}

	var confirmed *api.ProjectServerLink
	if !force {
		_, link, err := lookUpLink(ctx, name, want)
		if err != nil {
			return err
		}

		if !stdinIsTerminal(stdin) {
			return fmt.Errorf("refusing to remove the link of project %q without confirmation, because the input is not a terminal; "+
				"add --force to remove it", name)
		}

		fmt.Fprintf(os.Stderr, "Remove the link of project %q to project %s on %s? Nothing is deleted here or on the server: "+
			"the project keeps its versions and is no longer linked to it. [y/N] ", name, terminalSafe(link.ServerProjectName), terminalSafe(link.ServerURL))

		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.TrimSpace(answer); a != "y" && a != "Y" {
			fmt.Fprintln(os.Stderr, "Aborted.")

			return nil
		}

		confirmed = &link
	}

	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	projectID, link, err := findLink(ctx, s, name, want)
	if err != nil {
		if confirmed != nil && (errors.Is(err, local.ErrNotFound) || errors.Is(err, sdkserver.ErrLinkNotFound)) {
			return errLinkChangedWhileConfirming
		}

		return err
	}

	if confirmed != nil && link.ID != confirmed.ID {
		return errLinkChangedWhileConfirming
	}

	linkID, err := uuid.Parse(link.ID)
	if err != nil {
		return fmt.Errorf("link id %q: %w", link.ID, err)
	}

	if err := s.RemoveServerLink(ctx, projectID, linkID); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Removed the link of project %q to project %s on %s. Nothing was deleted here or on the server.\n",
		name, terminalSafe(link.ServerProjectName), terminalSafe(link.ServerURL))

	return nil
}

// lookUpLink finds the link as findLink does, and releases what it opened
// to read it.
func lookUpLink(ctx context.Context, name, server string) (_ uuid.UUID, _ api.ProjectServerLink, err error) {
	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return uuid.Nil, api.ProjectServerLink{}, err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	return findLink(ctx, s, name, server)
}

// findLink returns the ID of the project called name and its link to the
// server at server, a normalized URL, or its only link when server is
// empty. It reads the project's server_links, which hold no sync state, so
// a link whose copy of the server's line cannot be read can be removed.
func findLink(ctx context.Context, s handle, name, server string) (uuid.UUID, api.ProjectServerLink, error) {
	p, err := findProject(ctx, s, name)
	if err != nil {
		return uuid.Nil, api.ProjectServerLink{}, err
	}

	id, err := uuid.Parse(p.ID)
	if err != nil {
		return uuid.Nil, api.ProjectServerLink{}, fmt.Errorf("project id %q: %w", p.ID, err)
	}

	links := p.ServerLinks

	urls := make([]string, len(links))
	for i, l := range links {
		urls[i] = l.ServerURL
	}

	switch {
	case len(links) == 0:
		return uuid.Nil, api.ProjectServerLink{}, fmt.Errorf("%w: project %q is not linked to a project on a server", sdkserver.ErrLinkNotFound, name)
	case server != "":
		for _, l := range links {
			if l.ServerURL == server {
				return id, l, nil
			}
		}

		return uuid.Nil, api.ProjectServerLink{}, fmt.Errorf("%w: project %q has no link to %s; its links are to %s",
			sdkserver.ErrLinkNotFound, name, terminalSafe(server), safeJoin(urls))
	case len(links) > 1:
		return uuid.Nil, api.ProjectServerLink{}, fmt.Errorf("project %q is linked to projects on %d servers (%s); name one with --server <url>",
			name, len(links), safeJoin(urls))
	}

	return id, links[0], nil
}

// localNames is the names of local projects, joined.
func localNames(refs []api.LocalProjectRef) string {
	names := make([]string, len(refs))
	for i, r := range refs {
		names[i] = r.Name
	}

	return safeJoin(names)
}

// clip cuts s to at most n characters, ending with "..." when it was cut.
func clip(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}

	r := []rune(s)

	return string(r[:n-3]) + "..."
}

// escapedError is an error whose text is escaped (terminalSafe), so text a
// server sent, in an error of the SDK or in a job's error, cannot reach a
// terminal as a control. errors.Is and errors.As see the error it wraps.
type escapedError struct{ err error }

func (e escapedError) Error() string { return terminalSafe(e.err.Error()) }
func (e escapedError) Unwrap() error { return e.err }

// escapeError is err escaped, or nil. The commands that read from a server
// return their errors through it.
func escapeError(err error) error {
	if err == nil {
		return nil
	}

	return escapedError{err: err}
}
