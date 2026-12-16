package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func newProjectVersionCmd() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "version",
		Short: "List, show, create, tag, delete, download and compare the versions of a project",
		Long: `List, show, create, tag, delete, download and compare the versions of a project.

A version is an immutable snapshot of a project's pixi.toml and pixi.lock. The
versions of a project are one chain: every new version is recorded on the
latest version and becomes the latest.

Wherever a command takes a version, it accepts latest, a tag, a full version ID
or a unique prefix of one of at least 4 characters. Output shows the first 7
characters of a version ID.`,
	}

	cmd.AddCommand(newProjectVersionListCmd())
	cmd.AddCommand(newProjectVersionShowCmd())
	cmd.AddCommand(newProjectVersionCreateCmd())
	cmd.AddCommand(newProjectVersionTagCmd())
	cmd.AddCommand(newProjectVersionDownloadCmd())
	cmd.AddCommand(newProjectVersionDeleteCmd())
	cmd.AddCommand(newProjectVersionCompareCmd())

	return cmd
}

func newProjectVersionListCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:     "list [project]",
		Aliases: []string{"ls"},
		Short:   "List the versions of a project",
		Long: `List the versions of a project, newest first: the latest version, then the
version it is recorded on, and so on back to the first version. Each row shows
the description, the tags (latest on the latest version), the short version ID,
how the version came to this machine, its author, when it was created, and
whether it is installed. Without a project, the project whose directory holds
the current directory is listed.

On a project linked to the connected server, the list also holds the versions
that are on the server only, and two more columns: SYNC says where each
version is (on server, to push, needs rebase or server only, with "newest" on
the server's latest version), and SERVER TAGS the server's tags on it. They
are read from this machine's copy of the server project: no server call is
made.

Usage:
  nebi project version list [project] [--json]

Examples:
  nebi project version list                    # The versions of the project in this directory
  nebi project version list myproject          # The versions of myproject
  nebi project version list myproject --json   # The same in JSON format`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project version list", func(ctx context.Context, s handle) error {
				return runProjectVersionList(ctx, s, args, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

// showMode is what 'nebi project version show' prints.
type showMode int

const (
	showDetails showMode = iota
	showManifest
	showLock
	showSpec
	showPackages
)

// showOptions are the flags of 'nebi project version show'. json prints
// the API's body of the details, the specification or the packages.
type showOptions struct {
	mode     showMode
	json     bool
	platform string
}

// errPlatformNeedsPackages: --platform was given without --packages.
var errPlatformNeedsPackages = errors.New("--platform needs --packages")

func newProjectVersionShowCmd() *cobra.Command {
	var (
		opts                           showOptions
		manifest, lock, spec, packages bool
	)

	cmd := &cobra.Command{
		Use:   "show <version> [project]",
		Short: "Show a version of a project, its environment, packages, pixi.toml or pixi.lock",
		Long: `Show a version of a project: its full ID, description, tags, the version it is
recorded on, how it came to this machine, its author, when it was created,
whether it is installed and its content hash. Without a project, the project
whose directory holds the current directory is used.

Instead of the version itself:
  --spec       prints its environment specification, read from its pixi.toml:
               the platforms, the channels and the requested packages of the
               default feature, and the tables it does not show.
  --packages   prints the packages its pixi.lock resolved, for each environment
               and platform, with their download sizes; --platform keeps one
               platform. A size pixi.lock does not record (PyPI packages
               usually have none) is shown as -, and the total is then a lower
               bound. Nothing is solved or downloaded.
  --manifest   prints its pixi.toml, as it was recorded.
  --lock       prints its pixi.lock, as it was recorded.
--json prints the version, the specification or the packages as JSON.

<version> is latest, a tag, a full version ID or a unique prefix of one. On a
project linked to the connected server it can also be a version that is only
on the server, named by its ID, a prefix or a server tag: --spec and
--packages read it from this machine's copy of the server's line, which a
refresh keeps, and make no server call.

Usage:
  nebi project version show <version> [project] [--json | --manifest | --lock]
  nebi project version show <version> [project] --spec [--json]
  nebi project version show <version> [project] --packages [--platform <platform>] [--json]

Examples:
  nebi project version show latest                  # The latest version of the project in this directory
  nebi project version show v1 myproject            # The version of myproject tagged v1
  nebi project version show 9f2c1e7 myproject --json
  nebi project version show v1 myproject --manifest > pixi.toml
  nebi project version show latest myproject --spec
  nebi project version show latest myproject --packages --platform linux-64`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cmd.Flags().Changed("platform") && !packages {
				return errPlatformNeedsPackages
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			switch {
			case manifest:
				opts.mode = showManifest
			case lock:
				opts.mode = showLock
			case spec:
				opts.mode = showSpec
			case packages:
				opts.mode = showPackages
			}

			return withHandle(cmd, "project version show", func(ctx context.Context, s handle) error {
				return runProjectVersionShow(ctx, s, args[0], args[1:], opts)
			})
		},
	}

	f := cmd.Flags()
	f.BoolVar(&opts.json, "json", false, "Output as JSON")
	f.BoolVar(&manifest, "manifest", false, "Print the version's pixi.toml")
	f.BoolVar(&lock, "lock", false, "Print the version's pixi.lock")
	f.BoolVar(&spec, "spec", false, "Print the version's environment specification")
	f.BoolVar(&packages, "packages", false, "Print the packages the version's pixi.lock resolved")
	f.StringVar(&opts.platform, "platform", "", "With --packages, only this platform, such as linux-64")
	cmd.MarkFlagsMutuallyExclusive("manifest", "lock", "spec", "packages")
	cmd.MarkFlagsMutuallyExclusive("json", "manifest", "lock")

	return cmd
}

// versionCreateOptions are the flags of 'nebi project version create'.
// from is nil without --from.
type versionCreateOptions struct {
	from           *string
	manifestFile   string
	description    string
	tags           []string
	install        bool
	allowOlderBase bool
}

// errFlagsNeedFrom: a flag of the create from a version was given without
// --from.
var errFlagsNeedFrom = errors.New("--manifest, --install and --allow-older-base need --from")

// errVersionDescriptionRequired: version create was given no description,
// or a blank one.
var errVersionDescriptionRequired = errors.New(`-m/--message is required: describe the new version, such as -m "Pinned numpy"`)

func newProjectVersionCreateCmd() *cobra.Command {
	var (
		opts versionCreateOptions
		from string
	)

	cmd := &cobra.Command{
		Use:   "create [project]",
		Short: "Create a new version of a project",
		Long: `Create a new version of a project. It is recorded on the latest version and
becomes the latest, whatever version it starts from. Without a project, the
project whose directory holds the current directory is used. -m is required:
the description names the version.

Without --from, pixi.toml and pixi.lock as they are in the project directory
are recorded, for a pixi.toml edited by hand and solved with pixi: pixi.lock
must match pixi.toml, so run 'pixi lock' or 'pixi install' first. The version
is not installed.

With --from, the new version starts from that version's files:
  - With --manifest, its pixi.toml is the given file. nebi solves it with
    pixi lock in the project directory, starting from the --from version's
    pixi.lock, puts the files there back, and records the version. The
    project directory must not hold changes that are in no version.
  - Without --manifest, the new version is an unchanged copy of the --from
    version, recorded at once. This is how an older version becomes the
    latest again.
When the --from version is not the latest and --manifest changes it, the new
version leaves out what later versions changed, so --allow-older-base must
confirm it. An unchanged copy needs no confirmation.

--install installs the new version once it is recorded. A create that solves
or installs waits for its job and prints its output; when the job fails or is
cancelled, it prints why and exits non-zero.

Usage:
  nebi project version create [project] -m <description> [--tag <tag>]...
  nebi project version create [project] --from <version> -m <description> [--manifest <file>]
                              [--tag <tag>]... [--install] [--allow-older-base]

Examples:
  nebi project version create -m "Pinned numpy by hand"                    # Record the project directory
  nebi project version create myproject --from latest --manifest pixi.toml -m "Added pandas"  # Solve an edited pixi.toml
  nebi project version create myproject --from v1 --tag v1-again -m "Back to v1"             # Make version v1 the latest again
  nebi project version create myproject --from v1 --manifest pixi.toml --allow-older-base -m "Pandas on v1"`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			if f.Changed("from") {
				opts.from = &from
			} else if f.Changed("manifest") || opts.install || opts.allowOlderBase {
				return errFlagsNeedFrom
			}

			if strings.TrimSpace(opts.description) == "" {
				return errVersionDescriptionRequired
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			// The SDK refuses an empty pixi.toml as well; refusing it here
			// names the file.
			var manifest *string
			if f.Changed("manifest") {
				data, err := os.ReadFile(opts.manifestFile)
				if err != nil {
					return fmt.Errorf("unable to read --manifest: %w", err)
				}

				text := string(data)
				if strings.TrimSpace(text) == "" {
					return fmt.Errorf("%w: %s is empty", local.ErrInvalidManifest, opts.manifestFile)
				}

				manifest = &text
			}

			return withHandle(cmd, "project version create", func(ctx context.Context, s handle) error {
				return runProjectVersionCreate(ctx, s, args, opts, manifest)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&from, "from", "", "Version the new one starts from: latest, a tag, a full version ID or a unique prefix of one (default: record the project directory)")
	f.StringVar(&opts.manifestFile, "manifest", "", "pixi.toml for the new version, solved by nebi; only with --from")
	f.StringVarP(&opts.description, "message", "m", "", "Description of the new version (required)")
	f.StringArrayVar(&opts.tags, "tag", nil, "Tag for the new version (may be repeated)")
	f.BoolVar(&opts.install, "install", false, "Install the new version once it is recorded; only with --from")
	f.BoolVar(&opts.allowOlderBase, "allow-older-base", false, "Confirm a changed version made from a version that is not the latest, which leaves out what later versions changed; only with --from")

	return cmd
}

// errNoTagChange: 'nebi project version tag' was given neither --add nor
// --remove.
var errNoTagChange = errors.New("give at least one --add or --remove")

func newProjectVersionTagCmd() *cobra.Command {
	var (
		add, remove []string
		move        bool
	)

	cmd := &cobra.Command{
		Use:   "tag <version> [project] [--add <tag>]... [--remove <tag>]... [--move]",
		Short: "Add tags to a version or remove them",
		Long: `Add tags to a version of a project, or remove them. A tag names one version of
the project: a tag that is on another version needs --move to move it to this
one. --remove fails when the tag is not on this version, and the version
stays. Tags are this machine's: the command makes no server call. latest is
reserved: it always names the latest version.

--add and --remove can be repeated and given together. The tags are added
first and then removed, one at a time, and each change is printed.

Tag names are up to 128 letters, digits, '_', '.' and '-', not starting with
'.' or '-', and not starting with sha-, which is reserved. Without a project,
the project whose directory holds the current directory is used.

Usage:
  nebi project version tag <version> [project] [--add <tag>]... [--remove <tag>]... [--move]

Examples:
  nebi project version tag latest --add stable                   # Tag the latest version stable
  nebi project version tag 9f2c1e7 myproject --add stable --move # Move stable to version 9f2c1e7
  nebi project version tag v1 myproject --remove v1              # Remove the tag v1`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			switch {
			case len(add) == 0 && len(remove) == 0:
				return errNoTagChange
			case move && len(add) == 0:
				return errors.New("--move needs --add")
			}

			add, remove = uniqueStrings(add), uniqueStrings(remove)
			for _, t := range add {
				if slices.Contains(remove, t) {
					return fmt.Errorf("tag %q is given to both --add and --remove", t)
				}
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			if err := checkTagNames(add, remove); err != nil {
				return fmt.Errorf("project version tag failed: %w", err)
			}

			return withHandle(cmd, "project version tag", func(ctx context.Context, s handle) error {
				return runProjectVersionTag(ctx, s, args[0], args[1:], add, remove, move)
			})
		},
	}

	f := cmd.Flags()
	f.StringArrayVar(&add, "add", nil, "Tag to put on the version (may be repeated)")
	f.StringArrayVar(&remove, "remove", nil, "Tag to remove from the version (may be repeated)")
	f.BoolVar(&move, "move", false, "Move an --add tag that is on another version to this one")

	return cmd
}

func newProjectTagsCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "tags [project]",
		Short: "List the tags of a project",
		Long: `List the tags of a project on this machine and the version each is on, newest
version first, with latest on the latest version. Without a project, the
project whose directory holds the current directory is listed.

Usage:
  nebi project tags [project] [--json]

Examples:
  nebi project tags myproject          # List the tags of myproject
  nebi project tags myproject --json   # The same in JSON format`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project tags", func(ctx context.Context, s handle) error {
				return runProjectTags(ctx, s, args, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

// versionColumn is one column of 'nebi project version list'.
type versionColumn struct {
	header string
	value  func(api.Version) string
}

// versionListColumns are the columns of 'nebi project version list', in
// order. The description leads, as the version's main label, with the tags
// next to it. A column is added by adding an entry.
var versionListColumns = []versionColumn{
	{"DESCRIPTION", func(v api.Version) string { return orDash(terminalSafe(oneLine(v.Description))) }},
	{"TAGS", func(v api.Version) string { return orDash(terminalSafe(strings.Join(v.Tags, ","))) }},
	{"VERSION", func(v api.Version) string { return local.ShortID(v.ID) }},
	{"ORIGIN", func(v api.Version) string { return orDash(v.Origin) }},
	{"AUTHOR", func(v api.Version) string { return orDash(terminalSafe(v.Author)) }},
	{"CREATED", func(v api.Version) string { return v.CreatedAt.Local().Format(time.DateTime) }},
	{"INSTALLED", func(v api.Version) string { return yesOrEmpty(v.Installed) }},
}

// versionSyncColumns are added after versionListColumns when the project
// is linked to the connected server: its versions then have a sync state.
var versionSyncColumns = []versionColumn{
	{"SYNC", syncText},
	{"SERVER TAGS", func(v api.Version) string { return orDash(terminalSafe(strings.Join(v.ServerTags, ","))) }},
}

// syncText is where a version is relative to the server.
func syncText(v api.Version) string {
	var s string

	switch v.SyncState {
	case "":
		return "-"
	case api.SyncOnServer:
		s = "on server"
	case api.SyncReadyToPush:
		s = "to push"
	case api.SyncNeedsRebase:
		s = "needs rebase"
	case api.SyncServerOnly:
		s = "server only"
	default:
		s = terminalSafe(v.SyncState)
	}

	if v.NewestOnServer {
		s += ", newest"
	}

	return s
}

func runProjectVersionList(ctx context.Context, s handle, args []string, outputJSON bool) error {
	_, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	list, err := s.ListVersions(ctx, id)
	if err != nil {
		return err
	}

	// --json prints the body of GET /projects/{id}/versions, the same on
	// both paths.
	if outputJSON {
		return writeJSON(api.VersionList{Versions: list})
	}

	if len(list) == 0 {
		fmt.Fprintln(os.Stderr, "No versions.")

		return nil
	}

	columns := versionListColumns
	if slices.ContainsFunc(list, func(v api.Version) bool { return v.SyncState != "" }) {
		columns = append(slices.Clone(columns), versionSyncColumns...)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	row := make([]string, len(columns))

	for i, c := range columns {
		row[i] = c.header
	}

	fmt.Fprintln(w, strings.Join(row, "\t"))

	for _, v := range list {
		for i, c := range columns {
			row[i] = c.value(v)
		}

		fmt.Fprintln(w, strings.Join(row, "\t"))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the versions: %w", err)
	}

	return nil
}

// versionField is one line of 'nebi project version show'.
type versionField struct {
	label string
	value func(api.Version) string
}

// versionShowFields are the lines of 'nebi project version show', in
// order. A line is added by adding an entry.
var versionShowFields = []versionField{
	{"Version", func(v api.Version) string { return v.ID }},
	{"Description", func(v api.Version) string { return orDash(terminalSafe(oneLine(v.Description))) }},
	{"Tags", func(v api.Version) string { return orDash(safeJoin(v.Tags)) }},
	{"Base", func(v api.Version) string { return versionText(v.BaseVersionID) }},
	{"Origin", func(v api.Version) string { return orDash(v.Origin) }},
	{"Author", func(v api.Version) string { return orDash(terminalSafe(v.Author)) }},
	{"Created", func(v api.Version) string { return v.CreatedAt.Local().Format(time.DateTime) }},
	{"Installed", func(v api.Version) string { return yesNo(v.Installed) }},
	{"Content hash", func(v api.Version) string { return v.ContentHash }},
}

// versionSyncFields are the lines 'nebi project version show' adds for a
// version of a project linked to the connected server.
var versionSyncFields = []versionField{
	{"Sync", syncText},
	{"Server tags", func(v api.Version) string { return orDash(safeJoin(v.ServerTags)) }},
	{"Pushed by", func(v api.Version) string { return orDash(terminalSafe(v.PushedBy)) }},
	{"Pushed", func(v api.Version) string {
		if v.PushedAt == nil {
			return "-"
		}

		return v.PushedAt.Local().Format(time.DateTime)
	}},
	{"Server publications", func(v api.Version) string {
		refs := make([]string, len(v.ServerPublications))
		for i, p := range v.ServerPublications {
			refs[i] = p.Host + "/" + p.Repository + ":" + p.Tag + " (by " + p.ReportedBy + ")"
		}

		return orDash(safeJoin(refs))
	}},
}

func runProjectVersionShow(ctx context.Context, s handle, ref string, args []string, opts showOptions) error {
	p, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	switch mode := opts.mode; mode {
	case showSpec:
		return showVersionSpec(ctx, s, p, id, ref, opts.json)
	case showPackages:
		return showVersionPackages(ctx, s, p, id, ref, opts.platform, opts.json)
	case showManifest, showLock:
		if err := checkVersionRef(p, ref); err != nil {
			return err
		}

		file := local.FileManifest
		if mode == showLock {
			file = local.FileLock
		}

		content, err := s.GetVersionFile(ctx, id, ref, file)
		if err != nil {
			return err
		}

		if _, err := os.Stdout.WriteString(content); err != nil {
			return fmt.Errorf("unable to write %s: %w", file, err)
		}

		return nil
	}

	v, err := resolveVersion(ctx, s, p, id, ref)
	if err != nil {
		return err
	}

	// --json prints the body of GET /projects/{id}/versions/{version}.
	if opts.json {
		return writeJSON(v)
	}

	fields := versionShowFields
	if v.SyncState != "" {
		fields = append(slices.Clone(fields), versionSyncFields...)
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	for _, f := range fields {
		fmt.Fprintf(w, "%s:\t%s\n", f.label, f.value(v))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the version: %w", err)
	}

	return nil
}

func runProjectVersionCreate(ctx context.Context, s handle, args []string, opts versionCreateOptions, manifest *string) error {
	p, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	if opts.from == nil {
		res, err := s.CreateResolvedVersion(ctx, id, opts.description, opts.tags)
		if err != nil {
			return withTagExistsHint(withBusyHint(err, p.Name))
		}

		fmt.Fprintf(os.Stderr, "Recorded the files in %s as version %s of project %q\n", p.Path, local.ShortID(res.Version.ID), p.Name)

		return nil
	}

	from, err := resolveHere(ctx, s, p, id, *opts.from)
	if err != nil {
		return err
	}

	res, err := s.CreateVersion(ctx, local.CreateVersionRequest{
		ProjectID: id, FromVersionID: from.ID, AllowOlderBase: opts.allowOlderBase,
		Manifest: manifest, Description: opts.description, Tags: opts.tags, Install: opts.install,
	})
	if err != nil {
		return createVersionError(err, p, from)
	}

	if res.Job == nil {
		fmt.Fprintf(os.Stderr, "Created version %s of project %q, a copy of version %s\n", local.ShortID(res.Version.ID), p.Name, local.ShortID(from.ID))

		if res.InstallError != nil {
			return errors.New(res.InstallError.Message)
		}

		return nil
	}

	if res.Version != nil {
		fmt.Fprintf(os.Stderr, "Created version %s of project %q, a copy of version %s\n", local.ShortID(res.Version.ID), p.Name, local.ShortID(from.ID))
		fmt.Fprintf(os.Stderr, "Installing version %s of project %q in %s\n", local.ShortID(res.Version.ID), p.Name, p.Path)
	} else {
		fmt.Fprintf(os.Stderr, "Creating a version of project %q from version %s\n", p.Name, local.ShortID(from.ID))
	}

	// Wait before s.close: on the in-process path the job runs in this
	// process's runner.
	final, err := waitForJob(ctx, s, *res.Job)
	if err != nil {
		return err
	}

	versionID := final.VersionID
	if res.Version != nil {
		versionID = &res.Version.ID
	}

	if final.Status != jobs.StatusCompleted {
		return createVersionJobError(p.Name, versionID, final)
	}

	if res.Version == nil {
		fmt.Fprintf(os.Stderr, "Created version %s of project %q\n", versionText(versionID), p.Name)
	}

	if opts.install {
		fmt.Fprintf(os.Stderr, "Installed version %s of project %q\n", versionText(versionID), p.Name)
	}

	return nil
}

// createVersionJobError is the error for a job of a create that failed or
// was cancelled. Once the version is recorded (versionID is set), only its
// install did not finish, and the error says so.
func createVersionJobError(name string, versionID *string, j jobs.Job) error {
	if versionID == nil {
		return jobOutcomeError("version create", j)
	}

	return fmt.Errorf("%w; version %s of project %q is recorded and is not installed", jobOutcomeError("install", j), local.ShortID(*versionID), name)
}

// createVersionError is the error for a create from a version that the SDK
// refused, with what to do about it.
func createVersionError(err error, p api.ProjectSummary, from api.Version) error {
	switch {
	case errors.Is(err, local.ErrOlderBase):
		return fmt.Errorf("%w; add --allow-older-base to confirm: the new version then starts from the files of version %s and leaves out what later versions changed",
			err, local.ShortID(from.ID))
	case errors.Is(err, local.ErrWorkingCopyModified):
		hint := fmt.Sprintf("'nebi project version create %s' records them as a version", shellWord(p.Name))

		if files := modifiedFiles(err); len(files) > 0 {
			return fmt.Errorf("%w: %s in %s; %s", local.ErrWorkingCopyModified, strings.Join(files, " and "), p.Path, hint)
		}

		return fmt.Errorf("%w; %s", err, hint)
	}

	return withTagExistsHint(withBusyHint(err, p.Name))
}

// withTagExistsHint adds to an ErrTagExists error of a create how to move
// the tag. Other errors are returned as they are.
func withTagExistsHint(err error) error {
	if !errors.Is(err, local.ErrTagExists) {
		return err
	}

	return fmt.Errorf("%w; create the version without it, then move it with 'nebi project version tag <version> --add <tag> --move'", err)
}

// tagChange is one change 'nebi project version tag' makes.
type tagChange struct {
	name   string
	remove bool
}

func runProjectVersionTag(ctx context.Context, s handle, ref string, args, add, remove []string, move bool) error {
	p, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	v, err := resolveHere(ctx, s, p, id, ref)
	if err != nil {
		return err
	}

	list, err := s.ListVersions(ctx, id)
	if err != nil {
		return err
	}

	// Where each tag is now. latest is left out: no name above is latest.
	tagged := map[string]string{}
	for _, lv := range list {
		for _, t := range lv.Tags {
			if t != local.LatestTag {
				tagged[t] = lv.ID
			}
		}
	}

	short := local.ShortID(v.ID)

	// The changes that the tags as they are now refuse are refused before
	// any is made.
	var changes []tagChange
	for _, t := range add {
		if on, ok := tagged[t]; ok && on != v.ID && !move {
			return fmt.Errorf("%w: %q is on version %s; add --move to move it to version %s", local.ErrTagExists, t, local.ShortID(on), short)
		}

		changes = append(changes, tagChange{name: t})
	}

	for _, t := range remove {
		if tagged[t] != v.ID {
			return fmt.Errorf("%w: tag %q is not on version %s of project %s", local.ErrNotFound, t, short, p.Name)
		}

		changes = append(changes, tagChange{name: t, remove: true})
	}

	for _, c := range changes {
		if c.remove {
			// The delete names the version, so a tag another process
			// moved since the list was read is not removed from where it
			// is now.
			if err := s.DeleteTag(ctx, local.DeleteTagRequest{ProjectID: id, Name: c.name, VersionID: v.ID}); err != nil {
				return err
			}

			fmt.Fprintf(os.Stderr, "Removed tag %s from version %s\n", c.name, short)

			continue
		}

		if _, err := s.SetTag(ctx, local.SetTagRequest{ProjectID: id, Name: c.name, VersionID: v.ID, Move: move}); err != nil {
			return err
		}

		switch on, ok := tagged[c.name]; {
		case !ok:
			fmt.Fprintf(os.Stderr, "Added tag %s to version %s\n", c.name, short)
		case on == v.ID:
			fmt.Fprintf(os.Stderr, "Tag %s is already on version %s\n", c.name, short)
		default:
			fmt.Fprintf(os.Stderr, "Moved tag %s from version %s to version %s\n", c.name, local.ShortID(on), short)
		}
	}

	return nil
}

// checkTagNames checks every name of a tag command with the SDK's own
// rules, before the command opens the database or calls the client API, so
// a command with one name that is sure to be refused makes no change and
// says the same on both paths. It also keeps "", "." and "..", which the
// HTTP router cleans out of the path, from reaching the API.
func checkTagNames(add, remove []string) error {
	for _, t := range add {
		if err := local.ValidateTagName(t); err != nil {
			return err
		}
	}

	for _, t := range remove {
		if err := local.ValidateTagDelete(t); err != nil {
			return err
		}
	}

	return nil
}

// tagList is what 'nebi project tags --json' prints: the project's tags,
// each as GET /projects/{id}/tags/{tag} returns it, in the order of the
// version list.
type tagList struct {
	Tags []api.ProjectTag `json:"tags"`
}

func runProjectTags(ctx context.Context, s handle, args []string, outputJSON bool) error {
	_, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	list, err := s.ListVersions(ctx, id)
	if err != nil {
		return err
	}

	out := tagList{Tags: []api.ProjectTag{}}
	descriptions := map[string]string{}

	for _, v := range list {
		descriptions[v.ID] = v.Description
		for _, t := range v.Tags {
			out.Tags = append(out.Tags, api.ProjectTag{Name: t, VersionID: v.ID})
		}
	}

	if outputJSON {
		return writeJSON(out)
	}

	if len(out.Tags) == 0 {
		fmt.Fprintln(os.Stderr, "No tags.")

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "TAG\tVERSION\tDESCRIPTION")

	for _, t := range out.Tags {
		fmt.Fprintf(w, "%s\t%s\t%s\n", terminalSafe(t.Name), local.ShortID(t.VersionID), orDash(terminalSafe(oneLine(descriptions[t.VersionID]))))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the tags: %w", err)
	}

	return nil
}

// uniqueStrings is list without repeats, in order.
func uniqueStrings(list []string) []string {
	var out []string
	for _, s := range list {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}

	return out
}

// oneLine is the first line of s, for a table cell.
func oneLine(s string) string {
	first, _, _ := strings.Cut(s, "\n")

	return strings.TrimSpace(first)
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}

	return "no"
}

func yesOrEmpty(b bool) string {
	if b {
		return "yes"
	}

	return ""
}
