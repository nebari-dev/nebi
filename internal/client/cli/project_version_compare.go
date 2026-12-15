package cli

import (
	"context"
	"fmt"
	"io"
	"os"
	"text/tabwriter"

	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// compareOptions are the flags of 'nebi project version compare'.
type compareOptions struct {
	platform  string
	requested bool
	json      bool
}

func newProjectVersionCompareCmd() *cobra.Command {
	var opts compareOptions

	cmd := &cobra.Command{
		Use:   "compare [project] <base> <to>",
		Short: "Compare two versions of a project",
		Long: `Compare two versions of a project: what <to> has that <base> does not. Without a
project, the project whose directory holds the current directory is used.

The comparison has two parts:
  Requested   what the two pixi.toml files ask for: the requested packages of
              the default feature added, removed and changed, with the
              requirement on each side, and the channels and platforms added
              and removed. When the files also differ in what is not compared
              (other features, environments, per-platform dependencies, tasks
              and so on), it says so.
  Resolved    what the two pixi.lock files pin, for each environment and
              platform: a line of counts and the change in download size, then
              the packages added, removed and changed. A lock that cannot be
              read is reported, and the requested part is still shown. A size
              pixi.lock does not record (PyPI packages usually have none) is
              left out of the change in download size, and the line says how
              many packages that leaves out.
--requested prints the requested part only, --platform keeps one platform of
the resolved part, and --json prints the comparison as JSON. Nothing is solved
or downloaded.

<base> and <to> are each latest, a tag, a full version ID or a unique prefix of
one. On a project linked to the connected server either can also be a version
that is only on the server, named by its ID, a prefix or a server tag: its files
are read from this machine's copy of the server's line, which a refresh keeps,
and no server call is made. The two can be any versions of the project, in
either order.

Usage:
  nebi project version compare [project] <base> <to> [--platform <platform>] [--json]
  nebi project version compare [project] <base> <to> --requested

Examples:
  nebi project version compare v1 latest               # What changed from v1 to the latest version
  nebi project version compare myproject v1 v2 --requested
  nebi project version compare myproject 9f2c1e7 latest --platform linux-64
  nebi project version compare myproject v1 v2 --json`,
		Args: cobra.RangeArgs(2, 3),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			project, refs := args[:len(args)-2], args[len(args)-2:]

			return withHandle(cmd, "project version compare", func(ctx context.Context, s handle) error {
				return runProjectVersionCompare(ctx, s, project, refs[0], refs[1], opts)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.platform, "platform", "", "Only this platform in the resolved part, such as linux-64")
	f.BoolVar(&opts.requested, "requested", false, "Print the requested part only")
	f.BoolVar(&opts.json, "json", false, "Output as JSON")
	cmd.MarkFlagsMutuallyExclusive("requested", "platform")
	cmd.MarkFlagsMutuallyExclusive("requested", "json")

	return cmd
}

func runProjectVersionCompare(ctx context.Context, s handle, args []string, base, to string, opts compareOptions) error {
	p, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	for _, ref := range []string{base, to} {
		if err := checkVersionRef(p, ref); err != nil {
			return err
		}
	}

	c, err := s.CompareVersions(ctx, id, base, to, opts.platform)
	if err != nil {
		return err
	}

	// --json prints the body of GET /projects/{id}/compare.
	if opts.json {
		return writeJSON(c)
	}

	w := os.Stdout
	fmt.Fprintf(w, "Base: %s\nTo:   %s\n", c.BaseVersionID, c.ToVersionID)

	if err := printRequestedComparison(w, c.Requested); err != nil {
		return err
	}

	if opts.requested {
		return nil
	}

	return printResolvedComparison(w, c.Resolved, opts.platform)
}

// printRequestedComparison prints the requested part of a comparison: a
// line of counts, the packages that differ, the channels and platforms
// added and removed, and a note when the files differ in what is not
// compared. Every name and requirement comes from a pixi.toml, which a
// teammate may have written: each is printed through terminalSafe.
func printRequestedComparison(w io.Writer, r api.RequestedComparison) error {
	fmt.Fprintf(w, "\nRequested packages: %s\n", countsText(r.Counts))

	if rows := len(r.Added) + len(r.Removed) + len(r.Changed); rows > 0 {
		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CHANGE\tPACKAGE\tKIND\tBASE\tTO")

		for _, part := range []struct {
			change string
			list   []api.RequirementChange
		}{{"added", r.Added}, {"removed", r.Removed}, {"changed", r.Changed}} {
			for _, rc := range part.list {
				fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", part.change, terminalSafe(rc.Name), terminalSafe(rc.Kind),
					requirementText(rc.Base), requirementText(rc.To))
			}
		}

		if err := tw.Flush(); err != nil {
			return fmt.Errorf("unable to write the comparison: %w", err)
		}
	}

	for _, l := range []struct {
		label string
		list  []string
	}{
		{"Channels added", r.ChannelsAdded}, {"Channels removed", r.ChannelsRemoved},
		{"Platforms added", r.PlatformsAdded}, {"Platforms removed", r.PlatformsRemoved},
	} {
		if len(l.list) > 0 {
			fmt.Fprintf(w, "%s: %s\n", l.label, safeJoin(l.list))
		}
	}

	if r.OtherChanges {
		fmt.Fprintln(w, "The pixi.toml files also differ in what is not compared here, such as another feature, an environment, per-platform dependencies, tasks or workspace settings.")
	}

	return nil
}

// printResolvedComparison prints the resolved part of a comparison: the
// lock that could not be read, or for each environment and platform a
// line of counts and the change in download size, then the packages that
// differ. Every name, version and build comes from a pixi.lock: each is
// printed through terminalSafe.
func printResolvedComparison(w io.Writer, r api.ResolvedComparison, platform string) error {
	fmt.Fprintln(w, "\nResolved packages:")

	if r.Problems.Base != nil || r.Problems.To != nil {
		for _, side := range []struct {
			name    string
			problem *api.LockProblem
		}{{"base", r.Problems.Base}, {"to", r.Problems.To}} {
			if side.problem != nil {
				fmt.Fprintf(w, "The pixi.lock of the %s version could not be read (%s): %s\n", side.name, side.problem.Code, terminalSafe(side.problem.Message))
			}
		}

		fmt.Fprintln(w, "The resolved packages are not compared.")

		return nil
	}

	if len(r.Platforms) == 0 {
		if platform != "" {
			fmt.Fprintf(w, "Neither version's pixi.lock holds platform %s.\n", terminalSafe(platform))
		} else {
			fmt.Fprintln(w, "Neither version's pixi.lock holds a platform.")
		}

		return nil
	}

	for _, pc := range r.Platforms {
		where := terminalSafe(pc.Environment) + " on " + terminalSafe(pc.Platform)

		switch pc.Status {
		case api.PlatformAdded:
			fmt.Fprintf(w, "%s: only in the pixi.lock of the to version\n", where)

			continue
		case api.PlatformRemoved:
			fmt.Fprintf(w, "%s: only in the pixi.lock of the base version\n", where)

			continue
		}

		fmt.Fprintf(w, "%s: %s; %s\n", where, countsText(pc.Counts), sizeChangeText(pc))

		if len(pc.Added)+len(pc.Removed)+len(pc.Changed) == 0 {
			continue
		}

		tw := tabwriter.NewWriter(w, 0, 0, 2, ' ', 0)
		fmt.Fprintln(tw, "CHANGE\tNAME\tKIND\tBASE\tTO")

		for _, rp := range pc.Added {
			fmt.Fprintf(tw, "added\t%s\t%s\t-\t%s\n", terminalSafe(rp.Name), terminalSafe(rp.Kind), resolvedText(rp))
		}

		for _, rp := range pc.Removed {
			fmt.Fprintf(tw, "removed\t%s\t%s\t%s\t-\n", terminalSafe(rp.Name), terminalSafe(rp.Kind), resolvedText(rp))
		}

		for _, rc := range pc.Changed {
			change := "changed"
			if rc.BuildOnly {
				change = "build only"
			}

			fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%s\n", change, terminalSafe(rc.Name), terminalSafe(rc.Kind), resolvedText(rc.Base), resolvedText(rc.To))
		}

		if err := tw.Flush(); err != nil {
			return fmt.Errorf("unable to write the comparison: %w", err)
		}
	}

	return nil
}

// countsText is the counts of one part of a comparison, as "1 added, 0
// removed, 2 changed, 40 unchanged".
func countsText(c api.ChangeCounts) string {
	return fmt.Sprintf("%d added, %d removed, %d changed, %d unchanged", c.Added, c.Removed, c.Changed, c.Unchanged)
}

// requirementText is a requested package's requirement on one side: its
// spec, "*" for any version, or "-" on the side that does not request it.
func requirementText(r *api.RequestedPackage) string {
	if r == nil {
		return "-"
	}

	return orAny(terminalSafe(r.Spec))
}

// resolvedText is a resolved package's version and build, "-" for a
// package the lock records no version for.
func resolvedText(rp api.ResolvedPackage) string {
	text := orDash(terminalSafe(rp.Version))
	if rp.Build != "" {
		text += " " + terminalSafe(rp.Build)
	}

	return text
}

// sizeChangeText words the change in download size of one environment and
// platform by the rules of https://github.com/nebari-dev/nebi/issues/736:
// a size pixi.lock does not record is never counted as 0, a change that
// leaves packages out says how many, and one with no recorded size at all
// gives no number. The change is worded "at least" only when it is a lower
// bound: when every package left out was added, so the real change can
// only be larger. A removed or changed package left out can make it
// smaller, and then the line says what is not counted instead.
func sizeChangeText(pc api.PlatformChanges) string {
	differ := pc.Counts.Added + pc.Counts.Removed + pc.Counts.Changed

	switch {
	case pc.UnknownSizes == 0 && pc.DownloadSizeChange == 0:
		return "download size unchanged"
	case pc.UnknownSizes == 0:
		return "download size " + signedByteSize(pc.DownloadSizeChange)
	case pc.UnknownSizes == differ:
		return "download size change not recorded (pixi.lock has no size for the packages that differ)"
	}

	if onlyAddedUnknown(pc) {
		return fmt.Sprintf("download size at least %s (%d of %d packages that differ have no size in pixi.lock)",
			signedByteSize(pc.DownloadSizeChange), pc.UnknownSizes, differ)
	}

	return fmt.Sprintf("download size %s, not counting %d of %d packages that differ, which have no size in pixi.lock",
		signedByteSize(pc.DownloadSizeChange), pc.UnknownSizes, differ)
}

// onlyAddedUnknown reports whether every package left out of the change in
// download size was added: no removed package and no changed package lacks
// a size.
func onlyAddedUnknown(pc api.PlatformChanges) bool {
	for _, rp := range pc.Removed {
		if rp.Size == nil {
			return false
		}
	}

	for _, rc := range pc.Changed {
		if rc.Base.Size == nil || rc.To.Size == nil {
			return false
		}
	}

	return true
}

// signedByteSize is n bytes as byteSize words it, with its sign: "+1.2
// MiB" or "-512 B".
func signedByteSize(n int64) string {
	if n < 0 {
		// -n overflows for the smallest int64 only, which is no download.
		return "-" + byteSize(-n)
	}

	return "+" + byteSize(n)
}
