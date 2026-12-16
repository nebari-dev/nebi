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

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// serverAccess are the actions of a handle on who has access to a project
// on the connected server, and the user and group searches that find whom
// to give it to (https://github.com/nebari-dev/nebi/issues/742). Each asks
// the server and stores nothing. service runs them with the server SDK
// (server_access_service.go), ownerAPI through the owner's client API
// (server_access_owner.go). Both return the client API's types and the
// SDK's errors.
type serverAccess interface {
	ListServerAccess(ctx context.Context, serverProjectID string) (api.ServerAccess, error)
	SetServerAccess(ctx context.Context, serverProjectID, kind, subjectID, role string) (api.ServerAccessWrite, error)
	RemoveServerAccess(ctx context.Context, serverProjectID, kind, subjectID string) (api.ServerAccessWrite, error)
	SearchServerUsers(ctx context.Context, req sdkserver.SearchRequest) (api.ServerUserList, error)
	SearchServerGroups(ctx context.Context, req sdkserver.SearchRequest) (api.ServerGroupList, error)
}

func newServerProjectAccessCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "access",
		Short: "List and change who has access to a project on the connected server",
		Long: `List and change who has access to a project on the connected server.

A user or a group has one of three roles on a project: Owner (owner), Can edit
(edit) or Can view (view). A user has the highest role of their own and their
groups'. Owners and server admins change who has access; anyone can remove their
own. A project always keeps an owner, a user or a group.

Each command asks the server: nothing is kept on this machine. A server project
is named by its name or its ID, as in 'nebi server project show'.`,
	}

	cmd.AddCommand(newServerAccessListCmd())
	cmd.AddCommand(newServerAccessSetCmd())
	cmd.AddCommand(newServerAccessRemoveCmd())

	return cmd
}

func newServerAccessListCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "list <project>",
		Short: "List who has access to a project on the connected server",
		Long: `List who has access to the server project <project>: each user and group with
its role, who gave it and when, users first; then your role, and whether you
can change who has access.

Usage:
  nebi server project access list <project> [--json]

Examples:
  nebi server project access list data-science
  nebi server project access list data-science --json`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return escapeError(withHandle(cmd, "server project access list", func(ctx context.Context, s handle) error {
				return runServerAccessList(ctx, s, args[0], outputJSON)
			}))
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newServerAccessSetCmd() *cobra.Command {
	var group, outputJSON bool

	cmd := &cobra.Command{
		Use:   "set <project> <name> <role>",
		Short: "Give a user or a group a role on a project on the connected server",
		Long: `Give the user <name>, or the group <name> with --group, the role <role> on the
server project <project>, or change the role they have. <role> is owner (Owner),
edit (Can edit) or view (Can view). Only an owner of the project or a server
admin can.

<name> is a username or a group name, exactly as the server has it. Only a user
who has signed in to the server once, and a group a sign-in listed, can be
found. A name that several users or groups have is named by its ID instead.

Lowering the project's last owner is refused: give Owner to another user or
group first.

Usage:
  nebi server project access set <project> <name> <role> [--group] [--json]

Examples:
  nebi server project access set data-science alice edit
  nebi server project access set data-science data-team view --group
  nebi server project access set data-science bob owner --json`,
		Args: cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			role, err := parseRole(args[2])
			if err != nil {
				return err
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return escapeError(withHandle(cmd, "server project access set", func(ctx context.Context, s handle) error {
				return runServerAccessSet(ctx, s, args[0], subjectKind(group), args[1], role, outputJSON)
			}))
		},
	}

	cmd.Flags().BoolVar(&group, "group", false, "<name> is a group, not a user")
	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func newServerAccessRemoveCmd() *cobra.Command {
	var group, force bool

	cmd := &cobra.Command{
		Use:   "remove <project> <name>",
		Short: "Remove a user's or a group's access to a project on the connected server",
		Long: `Remove the role of the user <name>, or of the group <name> with --group, on the
server project <project>. Only an owner of the project or a server admin can,
except for your own role, which you can always remove. A user keeps the roles
their groups have. Removing the project's last owner is refused.

<name> is found as for 'nebi server project access set'. Nothing changes on this
machine: a local project linked to the server project stays linked.

Confirmation is requested first; --force skips it. When the input is not a
terminal, the command refuses unless --force is given.

Usage:
  nebi server project access remove <project> <name> [--group] [--force]

Examples:
  nebi server project access remove data-science alice
  nebi server project access remove data-science data-team --group --force`,
		Args: cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if err := runServerAccessRemove(cmd.Context(), cmd.InOrStdin(), args[0], subjectKind(group), args[1], force); err != nil {
				return escapeError(fmt.Errorf("server project access remove failed: %w", err))
			}

			return nil
		},
	}

	cmd.Flags().BoolVar(&group, "group", false, "<name> is a group, not a user")
	cmd.Flags().BoolVarP(&force, "force", "f", false, "Skip the confirmation prompt")

	return cmd
}

// subjectKind is the kind --group says.
func subjectKind(group bool) string {
	if group {
		return api.ServerSubjectGroup
	}

	return api.ServerSubjectUser
}

// parseRole returns the role arg names: owner, edit or view, in any case.
func parseRole(arg string) (string, error) {
	switch r := strings.ToLower(arg); r {
	case api.ServerRoleOwner, api.ServerRoleEdit, api.ServerRoleView:
		return r, nil
	}

	return "", fmt.Errorf("role %q: the role is owner (Owner), edit (Can edit) or view (Can view)", terminalSafe(arg))
}

// roleText is a role as the UI shows it: Owner, Can edit or Can view.
func roleText(role string) string {
	switch role {
	case api.ServerRoleOwner:
		return "Owner"
	case api.ServerRoleEdit:
		return "Can edit"
	case api.ServerRoleView:
		return "Can view"
	}

	return terminalSafe(role)
}

// subjectText names a user or a group: "user alice" or "group data-team",
// by its ID when the server has no name for it.
func subjectText(s api.ServerSubject) string {
	if s.Name == "" {
		return terminalSafe(s.Kind) + " with the ID " + terminalSafe(s.ID)
	}

	return terminalSafe(s.Kind) + " " + terminalSafe(s.Name)
}

// ownersText is the owners of a server project: names, with "(group)"
// after a group's.
func ownersText(owners []api.ServerSubject) string {
	names := make([]string, len(owners))
	for i, o := range owners {
		name := o.Name
		if name == "" {
			name = o.ID
		}

		if o.Kind == api.ServerSubjectGroup {
			name += " (group)"
		}

		names[i] = name
	}

	return safeJoin(names)
}

func runServerAccessList(ctx context.Context, s handle, arg string, outputJSON bool) error {
	p, err := resolveServerProject(ctx, s, arg)
	if err != nil {
		return err
	}

	a, err := s.ListServerAccess(ctx, p.ID)
	if err != nil {
		return withExpiredHint(ctx, s, err)
	}

	// --json prints the client API's type, the body of GET
	// /server/projects/{id}/access, the same on both paths.
	if outputJSON {
		return writeJSON(a)
	}

	if err := printShares(os.Stdout, a.Shares); err != nil {
		return err
	}

	if a.CanManage {
		fmt.Fprintf(os.Stderr, "Your role on server project %s: %s. You can change who has access.\n", terminalSafe(p.Name), roleText(a.Role))
	} else {
		fmt.Fprintf(os.Stderr, "Your role on server project %s: %s. Only an owner of the project or a server admin can change who has access.\n",
			terminalSafe(p.Name), roleText(a.Role))
	}

	return nil
}

// printShares writes the shares as a table. Every value that came from the
// server is escaped (terminalSafe).
func printShares(out io.Writer, shares []api.ServerShare) error {
	w := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tKIND\tROLE\tGIVEN BY\tGIVEN")

	for _, sh := range shares {
		name := terminalSafe(sh.Subject.Name)
		if name == "" {
			name = "(ID " + terminalSafe(sh.Subject.ID) + ")"
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", name, terminalSafe(sh.Subject.Kind), roleText(sh.Role),
			orDash(terminalSafe(sh.GivenBy.Username)), timeText(&sh.GivenAt))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the access list: %w", err)
	}

	return nil
}

func runServerAccessSet(ctx context.Context, s handle, arg, kind, name, role string, outputJSON bool) error {
	p, err := resolveServerProject(ctx, s, arg)
	if err != nil {
		return err
	}

	subject, err := resolveSubject(ctx, s, kind, name)
	if err != nil {
		return err
	}

	out, err := s.SetServerAccess(ctx, p.ID, subject.Kind, subject.ID, role)
	if err != nil {
		return withExpiredHint(ctx, s, err)
	}

	if outputJSON {
		return writeJSON(out)
	}

	if out.Share == nil {
		return fmt.Errorf("the client API answered the write with no share")
	}
	who, granted := subjectText(out.Share.Subject), roleText(out.Share.Role)
	switch {
	case !out.Changed:
		fmt.Fprintf(os.Stderr, "The %s already has %s on server project %s; nothing changed.\n", who, granted, terminalSafe(p.Name))
	case out.PreviousRole == nil:
		fmt.Fprintf(os.Stderr, "Gave the %s %s on server project %s.\n", who, granted, terminalSafe(p.Name))
	default:
		fmt.Fprintf(os.Stderr, "Changed the role of the %s on server project %s from %s to %s.\n",
			who, terminalSafe(p.Name), roleText(*out.PreviousRole), granted)
	}

	return nil
}

// accessToRemove is what a remove found: the server project, the subject
// and its share, nil when it has none.
type accessToRemove struct {
	project api.ServerProject
	subject api.ServerSubject
	share   *api.ServerShare
	// own is true when the subject is the signed-in user.
	own bool
}

// findAccess resolves the project and the subject of a remove, and asks
// the server for the subject's share.
func findAccess(ctx context.Context, s handle, arg, kind, name string) (accessToRemove, error) {
	var out accessToRemove

	var err error
	if out.project, err = resolveServerProject(ctx, s, arg); err != nil {
		return out, err
	}

	if out.subject, err = resolveSubject(ctx, s, kind, name); err != nil {
		return out, err
	}

	a, err := s.ListServerAccess(ctx, out.project.ID)
	if err != nil {
		return out, withExpiredHint(ctx, s, err)
	}

	for i, sh := range a.Shares {
		if sh.Subject.Kind == out.subject.Kind && strings.EqualFold(sh.Subject.ID, out.subject.ID) {
			out.share = &a.Shares[i]
			break
		}
	}

	if kind == api.ServerSubjectUser {
		if st, err := s.GetServer(ctx); err == nil && st.Connection != nil && st.Connection.Username == out.subject.Name {
			out.own = true
		}
	}

	return out, nil
}

// lookUpAccess finds the access as findAccess does, and releases what it
// opened to read it.
func lookUpAccess(ctx context.Context, arg, kind, name string) (_ accessToRemove, err error) {
	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return accessToRemove{}, err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	return findAccess(ctx, s, arg, kind, name)
}

// runServerAccessRemove removes the share of the subject name on the
// server project arg names. Without force it first looks the share up,
// releases what it holds, and asks on stdin for confirmation, so it does
// not hold the owner lock while a person reads the prompt; it then opens
// the handle again, looks the share up again and removes it.
func runServerAccessRemove(ctx context.Context, stdin io.Reader, arg, kind, name string, force bool) (err error) {
	if !force {
		found, err := lookUpAccess(ctx, arg, kind, name)
		if err != nil {
			return err
		}

		if found.share == nil {
			printNoShare(found)

			return nil
		}

		if !stdinIsTerminal(stdin) {
			return fmt.Errorf("refusing to remove the access of the %s without confirmation, because the input is not a terminal; add --force to remove it",
				subjectText(found.subject))
		}

		warning := ""
		if found.own {
			warning = " This is your own role: unless a group gives you one, you will no longer be able to view the project."
		}

		fmt.Fprintf(os.Stderr, "Remove the role %s of the %s on server project %s?%s [y/N] ",
			roleText(found.share.Role), subjectText(found.subject), terminalSafe(found.project.Name), warning)

		answer, _ := bufio.NewReader(stdin).ReadString('\n')
		if a := strings.TrimSpace(answer); a != "y" && a != "Y" {
			fmt.Fprintln(os.Stderr, "Aborted.")

			return nil
		}
	}

	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	found, err := findAccess(ctx, s, arg, kind, name)
	if err != nil {
		return err
	}

	if found.share == nil {
		printNoShare(found)

		return nil
	}

	out, err := s.RemoveServerAccess(ctx, found.project.ID, found.subject.Kind, found.subject.ID)
	if err != nil {
		return withExpiredHint(ctx, s, err)
	}

	fmt.Fprintf(os.Stderr, "Removed the role %s of the %s on server project %s.\n",
		roleText(found.share.Role), subjectText(found.subject), terminalSafe(found.project.Name))
	// The answer has no access list when the user can no longer view the
	// project.
	if out.Access == nil {
		fmt.Fprintln(os.Stderr, "You can no longer view the project.")
	}

	return nil
}

// printNoShare says that the subject has no role of its own to remove.
func printNoShare(found accessToRemove) {
	fmt.Fprintf(os.Stderr, "The %s has no role on server project %s; nothing to remove.\n",
		subjectText(found.subject), terminalSafe(found.project.Name))
}

// The errors of a user or a group name that resolveSubject cannot use.
var (
	errNoSubjectNamed   = errors.New("no user or group on the server has that name")
	errAmbiguousSubject = errors.New("several users or groups on the server have that name")
)

// maxSubjectPages bounds the pages of a search resolveSubject reads.
const maxSubjectPages = 20

// subjectPageLimit is the size of the pages it asks for: the most the
// server answers.
const subjectPageLimit = 500

// resolveSubject returns the user or the group, as kind says, named name:
// the one the server has under exactly that name. A name no one has, but
// that is the ID of one, is taken as that ID, so a user or a group that
// shares its name with another, or has none, can be named. Errors name
// name as it was typed.
func resolveSubject(ctx context.Context, s handle, kind, name string) (api.ServerSubject, error) {
	if name == "" {
		return api.ServerSubject{}, fmt.Errorf("%w: give a %s name", errNoSubjectNamed, kind)
	}

	var exact, folded []api.ServerSubject

	req := sdkserver.SearchRequest{Search: name, Limit: subjectPageLimit}
	for range maxSubjectPages {
		page, next, err := searchSubjects(ctx, s, kind, req)
		if err != nil {
			return api.ServerSubject{}, withExpiredHint(ctx, s, err)
		}

		for _, sub := range page {
			switch {
			case sub.Name == name:
				exact = append(exact, sub)
			case strings.EqualFold(sub.Name, name):
				folded = append(folded, sub)
			}
		}

		if next == "" {
			break
		}

		req.Cursor = next
	}

	switch {
	case len(exact) == 1:
		return exact[0], nil
	case len(exact) > 1:
		ids := make([]string, len(exact))
		for i, sub := range exact {
			ids[i] = sub.ID
		}

		return api.ServerSubject{}, fmt.Errorf("%w: %d %ss are named %q (IDs %s); name one by its ID",
			errAmbiguousSubject, len(exact), kind, terminalSafe(name), safeJoin(ids))
	}

	if id, err := uuid.Parse(name); err == nil {
		return api.ServerSubject{Kind: kind, ID: id.String()}, nil
	}

	if len(folded) > 0 {
		names := make([]string, 0, len(folded))
		for _, sub := range folded[:min(len(folded), 5)] {
			names = append(names, sub.Name)
		}

		return api.ServerSubject{}, fmt.Errorf("%w: no %s is named %q; names are exact, did you mean %s?",
			errNoSubjectNamed, kind, terminalSafe(name), safeJoin(names))
	}

	who := "only a user who has signed in to the server once can be found"
	if kind == api.ServerSubjectGroup {
		who = "only a group that a sign-in to the server listed can be found"
	}

	return api.ServerSubject{}, fmt.Errorf("%w: no %s is named %q; %s", errNoSubjectNamed, kind, terminalSafe(name), who)
}

// searchSubjects reads one page of the user or the group search, as
// subjects, and the cursor of the next page.
func searchSubjects(ctx context.Context, s handle, kind string, req sdkserver.SearchRequest) ([]api.ServerSubject, string, error) {
	if kind == api.ServerSubjectGroup {
		page, err := s.SearchServerGroups(ctx, req)
		if err != nil {
			return nil, "", err
		}

		out := make([]api.ServerSubject, len(page.Groups))
		for i, g := range page.Groups {
			out[i] = api.ServerSubject{Kind: kind, ID: g.ID, Name: g.Name}
		}

		return out, page.NextCursor, nil
	}

	page, err := s.SearchServerUsers(ctx, req)
	if err != nil {
		return nil, "", err
	}

	out := make([]api.ServerSubject, len(page.Users))
	for i, u := range page.Users {
		out[i] = api.ServerSubject{Kind: kind, ID: u.ID, Name: u.Username}
	}

	return out, page.NextCursor, nil
}
