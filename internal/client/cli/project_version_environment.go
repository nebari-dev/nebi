package cli

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"text/tabwriter"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The environment specification, resolved packages and download archive of
// a version (https://github.com/nebari-dev/nebi/issues/733, "Rows that need
// no server"): 'nebi project version show --spec' and '--packages', and
// 'nebi project version download'.

// errArchiveToStdout: -o - was given. The design names a file only.
var errArchiveToStdout = errors.New("-o -: the archive is written to a file only; name one")

func newProjectVersionDownloadCmd() *cobra.Command {
	var output string

	cmd := &cobra.Command{
		Use:   "download <version> [project] [-o <file>]",
		Short: "Write a zip of a version's pixi.toml and pixi.lock",
		Long: `Write a zip with the pixi.toml and pixi.lock of a version of a project, to the
file -o names or, without -o, to <project>-<short version ID>.zip in the current
directory. It is not the installed environment. An existing file is never
overwritten, and a download that fails or is interrupted leaves no file
behind. Without a project, the project whose directory holds the current
directory is used.

<version> is latest, a tag, a full version ID or a unique prefix of one. On a
project linked to the connected server it can also be a version that is only
on the server, named by its ID, a prefix or a server tag: its files are read
from this machine's copy of the server's line, with no server call.

Usage:
  nebi project version download <version> [project] [-o <file>]

Examples:
  nebi project version download latest                      # Writes <project>-<short ID>.zip here
  nebi project version download v1 myproject -o myproject-v1.zip`,
		Args: cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if output == "-" {
				return errArchiveToStdout
			}

			if cmd.Flags().Changed("output") && output == "" {
				return errors.New("-o needs a file name")
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project version download", func(ctx context.Context, s handle) error {
				return runProjectVersionDownload(ctx, s, args[0], args[1:], output)
			})
		},
	}

	cmd.Flags().StringVarP(&output, "output", "o", "", "File to write the zip to (default: <project>-<short version ID>.zip in the current directory)")

	return cmd
}

// errFileExists: the file the archive would be written to exists.
var errFileExists = errors.New("file already exists")

// runProjectVersionDownload writes the archive to a temporary file next to
// its destination and moves it there once it is whole, without replacing a
// file that is there by then. The temporary file is removed on every
// failure, an interrupt (ctx ending) included: ctx is checked once more
// before the move, since a write in this process does not stop when ctx
// ends. The file is created with the mode any new file gets (0o666 less
// the umask).
func runProjectVersionDownload(ctx context.Context, s handle, ref string, args []string, output string) (err error) {
	p, id, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	if err := checkVersionRef(p, ref); err != nil {
		return err
	}

	dir := "."
	if output != "" {
		dir = filepath.Dir(output)
		if err := refuseExisting(output); err != nil {
			return err
		}
	}

	tmp, err := createTemp(dir, ".nebi-download-", ".zip.part")
	if err != nil {
		return fmt.Errorf("unable to create a file in %s: %w", dir, err)
	}

	defer func() {
		_ = tmp.Close()
		if rmErr := os.Remove(tmp.Name()); rmErr != nil && !errors.Is(rmErr, fs.ErrNotExist) && err == nil {
			err = fmt.Errorf("unable to remove %s: %w", tmp.Name(), rmErr)
		}
	}()

	archive, err := s.WriteVersionArchive(ctx, id, ref, tmp)
	if err != nil {
		return err
	}

	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("unable to write %s: %w", tmp.Name(), err)
	}

	if err := tmp.Close(); err != nil {
		return fmt.Errorf("unable to write %s: %w", tmp.Name(), err)
	}

	if err := ctx.Err(); err != nil {
		return err
	}

	dest := output
	if dest == "" {
		dest = archive.Name
	}

	if err := moveNoReplace(tmp.Name(), dest); err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Wrote pixi.toml and pixi.lock of version %s of project %q to %s\n", local.ShortID(archive.VersionID), p.Name, dest)

	return nil
}

// createTemp creates a new file in dir named prefix, a random number and
// suffix, as os.CreateTemp does, but with mode 0o666 less the umask, the
// mode of any file a program creates, and not os.CreateTemp's 0o600: the
// download is moved into place as it is, and must not end up readable by
// fewer users, or more, than another file the user creates there.
func createTemp(dir, prefix, suffix string) (*os.File, error) {
	for range 10000 {
		name := filepath.Join(dir, prefix+strconv.FormatUint(uint64(rand.Uint32()), 10)+suffix)

		f, err := os.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o666)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}

	return nil, &fs.PathError{Op: "createtemp", Path: filepath.Join(dir, prefix+"*"+suffix), Err: fs.ErrExist}
}

// refuseExisting returns errFileExists, with what to do, when path exists.
func refuseExisting(path string) error {
	_, err := os.Lstat(path)

	switch {
	case err == nil:
		return fmt.Errorf("%w: %s; remove it or name another file with -o", errFileExists, path)
	case errors.Is(err, fs.ErrNotExist):
		return nil
	default:
		return fmt.Errorf("unable to check %s: %w", path, err)
	}
}

// moveNoReplace moves the file from to the path to, and refuses when to
// exists. A hard link fails when to exists, in the same step as the move;
// on a file system without hard links, the check and the rename are two
// steps.
func moveNoReplace(from, to string) error {
	err := os.Link(from, to)
	if errors.Is(err, fs.ErrExist) {
		return refuseExisting(to)
	}

	if err != nil {
		if err := refuseExisting(to); err != nil {
			return err
		}

		if err := os.Rename(from, to); err != nil {
			return fmt.Errorf("unable to write %s: %w", to, err)
		}
	}

	return nil
}

// showVersionSpec prints the version's environment specification: with
// json, the body of GET /projects/{id}/versions/{version}/spec.
func showVersionSpec(ctx context.Context, s handle, p api.ProjectSummary, id uuid.UUID, ref string, json bool) error {
	if err := checkVersionRef(p, ref); err != nil {
		return err
	}

	spec, err := s.GetVersionSpec(ctx, id, ref)
	if err != nil {
		return err
	}

	if json {
		return writeJSON(spec)
	}

	// Every value below but the version ID and the counts comes from the
	// version's pixi.toml, which a teammate may have written: each is
	// printed through terminalSafe.
	channels := make([]string, len(spec.Channels))
	for i, c := range spec.Channels {
		channels[i] = terminalSafe(c.Name)
		if c.Priority != nil {
			channels[i] += fmt.Sprintf(" (priority %d)", *c.Priority)
		}
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Version:\t%s\n", spec.VersionID)
	fmt.Fprintf(w, "Name:\t%s\n", orDash(terminalSafe(spec.Name)))
	fmt.Fprintf(w, "Description:\t%s\n", orDash(terminalSafe(oneLine(spec.Description))))
	fmt.Fprintf(w, "Platforms:\t%s\n", orDash(safeJoin(spec.Platforms)))
	fmt.Fprintf(w, "Channels:\t%s\n", orDash(strings.Join(channels, ", ")))

	if len(spec.Dependencies) == 0 {
		fmt.Fprintf(w, "Packages:\t-\n")
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the specification: %w", err)
	}

	if len(spec.Dependencies) > 0 {
		fmt.Fprintln(os.Stdout)

		w = tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "PACKAGE\tKIND\tSPEC")

		for _, d := range spec.Dependencies {
			fmt.Fprintf(w, "%s\t%s\t%s\n", terminalSafe(d.Name), terminalSafe(string(d.Kind)), orAny(terminalSafe(d.Spec)))
		}

		if err := w.Flush(); err != nil {
			return fmt.Errorf("unable to write the specification: %w", err)
		}
	}

	if len(spec.UnreadTables) > 0 {
		fmt.Fprintf(os.Stdout, "\nNot shown: %s\n", safeJoin(spec.UnreadTables))
	}

	return nil
}

// showVersionPackages prints the version's resolved packages: with json,
// the body of GET /projects/{id}/versions/{version}/packages.
func showVersionPackages(ctx context.Context, s handle, p api.ProjectSummary, id uuid.UUID, ref, platform string, json bool) error {
	if err := checkVersionRef(p, ref); err != nil {
		return err
	}

	pkgs, err := s.GetVersionPackages(ctx, id, ref, platform)
	if err != nil {
		return err
	}

	if json {
		return writeJSON(pkgs)
	}

	// Every value below but the version ID, the lock format, the counts
	// and the sizes comes from the version's pixi.lock, which a teammate
	// may have written: each is printed through terminalSafe.
	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintf(w, "Version:\t%s\n", pkgs.VersionID)
	fmt.Fprintf(w, "Lock format:\t%d\n", pkgs.LockVersion)
	fmt.Fprintf(w, "Environments:\t%s\n", orDash(safeJoin(pkgs.Environments)))
	fmt.Fprintf(w, "Platforms:\t%s\n", orDash(safeJoin(pkgs.Platforms)))

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the packages: %w", err)
	}

	for _, pp := range pkgs.Packages {
		fmt.Fprintf(os.Stdout, "\n%s on %s: %s\n", terminalSafe(pp.Environment), terminalSafe(pp.Platform), packagesSummary(pp))

		if len(pp.Packages) == 0 {
			continue
		}

		w = tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
		fmt.Fprintln(w, "NAME\tVERSION\tBUILD\tKIND\tFROM\tSIZE")

		for _, rp := range pp.Packages {
			size := "-"
			if rp.Size != nil {
				size = byteSize(*rp.Size)
			}

			fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\t%s\n", terminalSafe(rp.Name), orDash(terminalSafe(rp.Version)), orDash(terminalSafe(rp.Build)),
				terminalSafe(string(rp.Kind)), orDash(terminalSafe(packageOrigin(rp))), size)
		}

		if err := w.Flush(); err != nil {
			return fmt.Errorf("unable to write the packages: %w", err)
		}
	}

	return nil
}

// safeJoin is the values, each through terminalSafe, joined by ", ".
func safeJoin(values []string) string {
	out := make([]string, len(values))
	for i, v := range values {
		out[i] = terminalSafe(v)
	}

	return strings.Join(out, ", ")
}

// packagesSummary is the line above the packages of one environment and
// platform: how many, and how much they download. A total that leaves out
// packages with no recorded size says it is a lower bound.
func packagesSummary(pp api.PlatformPackages) string {
	n := fmt.Sprintf("%d packages", len(pp.Packages))
	if len(pp.Packages) == 1 {
		n = "1 package"
	}

	if !pp.DownloadSizeIsLowerBound {
		return fmt.Sprintf("%s, %s to download", n, byteSize(pp.DownloadSize))
	}

	unknown := fmt.Sprintf("%d have", pp.UnknownSizes)
	if pp.UnknownSizes == 1 {
		unknown = "1 has"
	}

	return fmt.Sprintf("%s, at least %s to download (%s no size in pixi.lock)", n, byteSize(pp.DownloadSize), unknown)
}

// condaChannelPrefix is the host of the conda channels named by their name
// alone, as pixi.toml writes them.
const condaChannelPrefix = "https://conda.anaconda.org/"

// packageOrigin is the channel or index a resolved package came from, with
// a channel on conda.anaconda.org shown by its name. A package from
// neither, such as a PyPI package from git or a local path, shows where
// pixi.lock says it is.
func packageOrigin(rp api.ResolvedPackage) string {
	switch {
	case rp.Channel != "":
		return strings.TrimSuffix(strings.TrimPrefix(rp.Channel, condaChannelPrefix), "/")
	case rp.Index != "":
		return rp.Index
	default:
		return rp.Location
	}
}

// byteSize is n bytes in binary units, as "512 B", "28.3 KiB" or "1.2 GiB".
func byteSize(n int64) string {
	const unit = 1024
	if n < unit {
		return fmt.Sprintf("%d B", n)
	}

	div, exp := int64(unit), 0
	for m := n / unit; m >= unit && exp < 5; m /= unit {
		div *= unit
		exp++
	}

	return fmt.Sprintf("%.1f %ciB", float64(n)/float64(div), "KMGTPE"[exp])
}

// orAny is s, or "*" (any version) when it is empty.
func orAny(s string) string {
	if s == "" {
		return "*"
	}

	return s
}
