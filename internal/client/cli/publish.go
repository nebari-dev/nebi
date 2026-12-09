package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// Errors of the registry selection of publish.
var (
	// errNoRegistries: publish found no registry to publish to.
	errNoRegistries = errors.New("no registries; add one with 'nebi registry add'")
	// errChooseRegistry: several registries are configured and none was
	// named.
	errChooseRegistry = errors.New("several registries are configured; choose one or more with --registry")
	// errRefWithSeveralRegistries: --repo or --tag was given with more than
	// one --registry.
	errRefWithSeveralRegistries = errors.New("--repo and --tag cannot be used with more than one --registry, " +
		"since each registry may need its own; publish to one registry at a time")
)

// publishOptions are the flags of publish. repo and tag are nil when not
// given, so the defaults stay.
type publishOptions struct {
	version    string
	registries []string
	repo, tag  *string
}

func newPublishCmd() *cobra.Command {
	var (
		opts      publishOptions
		repo, tag string
	)

	cmd := &cobra.Command{
		Use:   "publish [project]",
		Short: "Publish a version of a project to OCI registries",
		Long: `Publish a recorded version of a project to one or more registries of this
machine, with the credentials stored here. The version's pixi.toml and
pixi.lock are published as they were recorded: changes on disk that are in no
version are not published. Without a project, the project whose directory
holds the current directory is published.

--version names the version: latest (the default), a tag, a full version ID or
a unique prefix of one. --registry names a registry and can be repeated to
publish to several. It can be left out when exactly one registry is
configured.

In each registry the version is published under the reference it already has
there, or by default <namespace>/<project name>:<short version ID>. --repo and
--tag override the repository and the tag. They are refused with more than one
--registry, since each registry may need its own: publish to one registry at a
time instead.

The command waits for the publish, then prints one line per registry with the
reference and the digest, or the error. It exits non-zero when any registry
failed; the others are published all the same.

Usage:
  nebi publish [project] [--version <ref>] [--registry <name>]... [--repo <repository>] [--tag <tag>]

Examples:
  nebi publish myproject                                        # Publish the latest version to the one registry
  nebi publish myproject --version v1 --registry ghcr           # Publish the version tagged v1 to ghcr
  nebi publish myproject --registry ghcr --registry quay        # Publish to two registries
  nebi publish myproject --registry ghcr --repo team/env --tag stable`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			f := cmd.Flags()
			if len(opts.registries) > 1 && (f.Changed("repo") || f.Changed("tag")) {
				return errRefWithSeveralRegistries
			}

			if f.Changed("repo") {
				opts.repo = &repo
			}

			if f.Changed("tag") {
				opts.tag = &tag
			}

			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "publish", func(ctx context.Context, s handle) error {
				return runPublish(ctx, s, args, opts)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&opts.version, "version", local.LatestTag, "Version to publish: latest, a tag, a full version ID or a unique prefix of one")
	f.StringArrayVar(&opts.registries, "registry", nil, "Name of a registry to publish to (may be repeated; required unless exactly one registry is configured)")
	f.StringVar(&repo, "repo", "", "Repository, with no host (default: <namespace>/<project name>); only with one registry")
	f.StringVar(&tag, "tag", "", "Tag (default: the short version ID); only with one registry")

	return cmd
}

func newUnpublishCmd() *cobra.Command {
	var (
		version, registryName string
		forget                bool
	)

	cmd := &cobra.Command{
		Use:   "unpublish [project] --version <ref> --registry <name>",
		Short: "Delete a published version from a registry",
		Long: `Delete a published version of a project from a registry, or with --forget,
only forget on this machine that it was published.

Unpublish deletes the published content from the registry by its digest, not
just the tag: every tag on that content, also tags that other machines or
tools added, and every pull by its digest stop working. It does not ask for
confirmation, in a terminal or in a script. Some registries do not allow
deletes; then the version stays published, and --forget drops the record.

--forget deletes this machine's record of the publication and leaves the
published content in the registry. It sends nothing to the registry, so it
also works when the registry was removed from this machine or cannot delete.

--version names the version: latest, a tag, a full version ID or a unique
prefix of one. --registry names the registry. For a publication whose registry
was removed from this machine, give its host, or its full reference, as
'nebi project publications' shows them. Without a project, the project whose
directory holds the current directory is used.

Usage:
  nebi unpublish [project] --version <ref> --registry <name> [--forget]

Examples:
  nebi unpublish myproject --version v1 --registry ghcr             # Delete version v1 from ghcr
  nebi unpublish myproject --version v1 --registry ghcr --forget    # Forget it and leave it in ghcr`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "unpublish", func(ctx context.Context, s handle) error {
				return runUnpublish(ctx, s, args, version, registryName, forget)
			})
		},
	}

	f := cmd.Flags()
	f.StringVar(&version, "version", "", "Version to unpublish: latest, a tag, a full version ID or a unique prefix of one (required)")
	f.StringVar(&registryName, "registry", "", "Name of the registry to unpublish from (required)")
	f.BoolVar(&forget, "forget", false, "Only delete this machine's record; the published content stays in the registry")
	_ = cmd.MarkFlagRequired("version")
	_ = cmd.MarkFlagRequired("registry")

	return cmd
}

func newProjectPublicationsCmd() *cobra.Command {
	var outputJSON bool

	cmd := &cobra.Command{
		Use:   "publications [project]",
		Short: "List where a project's versions are published",
		Long: `List the publications of every version of a project: the version's short ID,
the reference it was published under, the status and the digest. A failed
publication shows the code of its error. Without a project, the project whose
directory holds the current directory is listed.

Usage:
  nebi project publications [project] [--json]

Examples:
  nebi project publications myproject           # List publications
  nebi project publications myproject --json    # List publications in JSON format`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			cmd.SilenceUsage = true // flags and args are valid; later errors are not usage errors

			return withHandle(cmd, "project publications", func(ctx context.Context, s handle) error {
				return runProjectPublications(ctx, s, args, outputJSON)
			})
		},
	}

	cmd.Flags().BoolVar(&outputJSON, "json", false, "Output as JSON")

	return cmd
}

func runPublish(ctx context.Context, s handle, args []string, opts publishOptions) error {
	p, projectID, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	if err := checkVersionRef(p, opts.version); err != nil {
		return err
	}

	list, err := s.ListRegistries(ctx)
	if err != nil {
		return err
	}

	regs, err := chooseRegistries(list.Registries, opts.registries)
	if err != nil {
		return err
	}

	defaults, err := s.PublishDefaults(ctx, projectID, opts.version)
	if err != nil {
		return err
	}

	targets, err := publishTargets(regs, defaults, opts)
	if err != nil {
		return err
	}

	// The version is named by its full ID from here on, so a tag or latest
	// that moves meanwhile does not change what is published.
	job, err := s.Publish(ctx, registry.PublishRequest{ProjectID: projectID, VersionID: defaults.VersionID, Targets: targets})
	if err != nil {
		return withTargetRegistry(err, regs)
	}

	short := local.ShortID(defaults.VersionID)
	fmt.Fprintf(os.Stderr, "Publishing version %s of project %q to %s\n", short, p.Name, registryNames(regs))

	// Wait before s.close: on the in-process path the job runs in this
	// process's runner.
	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	// Ctrl-C ends ctx and cancels a job in this process. What each registry
	// ended as is still read and printed.
	pubs, err := s.ListPublications(context.WithoutCancel(ctx), projectID)
	if err != nil {
		return err
	}

	failed, err := printPublishResults(regs, defaults.VersionID, pubs)
	if err != nil {
		return err
	}

	switch {
	case final.Status == jobs.StatusCancelled:
		return errors.New("the publish job was cancelled")
	case len(failed) > 0:
		return fmt.Errorf("the publish to %s failed", strings.Join(failed, ", "))
	case final.Status != jobs.StatusCompleted:
		return fmt.Errorf("the publish job %s: %s", final.Status, final.Error)
	}

	fmt.Fprintf(os.Stderr, "Published version %s of project %q\n", short, p.Name)

	return nil
}

// chooseRegistries returns the registries named, in the order given. With
// no name it returns the one registry there is, and with none or several
// it fails and names them.
func chooseRegistries(all []api.Registry, names []string) ([]api.Registry, error) {
	if len(names) == 0 {
		switch len(all) {
		case 0:
			return nil, errNoRegistries
		case 1:
			return all, nil
		default:
			return nil, fmt.Errorf("%w: %s", errChooseRegistry, registryNames(all))
		}
	}

	out := make([]api.Registry, 0, len(names))

	for _, name := range names {
		reg, _, err := registryNamed(all, name)
		if err != nil {
			return nil, err
		}

		out = append(out, reg)
	}

	return out, nil
}

func registryNames(regs []api.Registry) string {
	names := make([]string, len(regs))
	for i, r := range regs {
		names[i] = r.Name
	}

	return strings.Join(names, ", ")
}

// publishTargets returns the target of each registry: its default, with
// --repo and --tag in place of the default's repository and tag.
func publishTargets(regs []api.Registry, defaults api.PublishDefaults, opts publishOptions) ([]registry.PublishTarget, error) {
	targets := make([]registry.PublishTarget, len(regs))

	for i, reg := range regs {
		var def *api.PublishTarget

		for j := range defaults.Targets {
			if defaults.Targets[j].RegistryID == reg.ID {
				def = &defaults.Targets[j]
			}
		}

		if def == nil {
			// The registry was removed since it was listed.
			return nil, fmt.Errorf("registry %q %w", reg.Name, registry.ErrNotFound)
		}

		id, err := uuid.Parse(reg.ID)
		if err != nil {
			return nil, fmt.Errorf("registry id %q: %w", reg.ID, err)
		}

		targets[i] = registry.PublishTarget{RegistryID: id, Repository: def.Repository, Tag: def.Tag}
		if opts.repo != nil {
			targets[i].Repository = *opts.repo
		}

		if opts.tag != nil {
			targets[i].Tag = *opts.tag
		}
	}

	return targets, nil
}

// withTargetRegistry names the registry of the target a refused publish
// is about. The SDK says which target by its index: in a
// *registry.TargetError in this process, and in the error's details from
// the client API.
func withTargetRegistry(err error, regs []api.Registry) error {
	index := -1

	var target *registry.TargetError

	var apiErr *APIError

	switch {
	case errors.As(err, &target):
		index = target.Index
	case errors.As(err, &apiErr):
		if v, ok := apiErr.Details["target"].(float64); ok {
			index = int(v)
		}
	}

	if index < 0 || index >= len(regs) {
		return err
	}

	return fmt.Errorf("registry %q: %w", regs[index].Name, err)
}

// printPublishResults prints one line per registry with the outcome of
// its publication of the version, and returns the names of the registries
// it failed in. It is called after the publish job ended, so an error code
// on a publication is this publish's: a publication that was published
// before stays published when a publish again fails, and is a failure
// here.
func printPublishResults(regs []api.Registry, versionID string, pubs []api.Publication) ([]string, error) {
	var failed []string

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)

	for _, reg := range regs {
		pub, ok := publicationIn(pubs, versionID, reg.ID)

		switch {
		case !ok:
			failed = append(failed, reg.Name)
			fmt.Fprintf(w, "%s\tfailed\t-\tno publication was recorded\n", reg.Name)
		case pub.Status == string(registry.PublicationPublished) && pub.ErrorCode != "":
			failed = append(failed, reg.Name)
			fmt.Fprintf(w, "%s\tfailed\t%s\t%s: %s (still published as %s)\n", reg.Name, reference(pub), pub.ErrorCode, pub.Error, pub.Digest)
		case pub.Status == string(registry.PublicationPublished):
			fmt.Fprintf(w, "%s\tpublished\t%s\t%s\n", reg.Name, reference(pub), pub.Digest)
		default:
			failed = append(failed, reg.Name)
			fmt.Fprintf(w, "%s\t%s\t%s\t%s: %s\n", reg.Name, pub.Status, reference(pub), pub.ErrorCode, pub.Error)
		}
	}

	if err := w.Flush(); err != nil {
		return nil, fmt.Errorf("unable to write the publish results: %w", err)
	}

	return failed, nil
}

// publicationIn returns the publication of the version in the registry.
// There is at most one.
func publicationIn(pubs []api.Publication, versionID, registryID string) (api.Publication, bool) {
	for _, p := range pubs {
		if p.VersionID == versionID && p.RegistryID != nil && *p.RegistryID == registryID {
			return p, true
		}
	}

	return api.Publication{}, false
}

// reference is the publication's full reference, host/repository:tag.
func reference(p api.Publication) string {
	return p.Host + "/" + p.Repository + ":" + p.Tag
}

func runUnpublish(ctx context.Context, s handle, args []string, ref, registryArg string, forget bool) error {
	p, projectID, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	if err := checkVersionRef(p, ref); err != nil {
		return err
	}

	defaults, err := s.PublishDefaults(ctx, projectID, ref)
	if err != nil {
		return err
	}

	short := local.ShortID(defaults.VersionID)

	pub, pubID, err := findPublication(ctx, s, projectID, defaults.VersionID, registryArg)
	if err != nil {
		return err
	}

	if forget {
		if err := s.ForgetPublication(ctx, pubID); err != nil {
			return err
		}

		fmt.Fprintf(os.Stderr, "Forgot the publication of version %s at %s; what was published stays in the registry\n", short, reference(pub))

		return nil
	}

	hint := fmt.Sprintf("to drop the record and leave the published content in the registry, run 'nebi unpublish %s --version %s --registry %s --forget'",
		shellWord(p.Name), shellWord(ref), shellWord(registryArg))

	job, err := s.Unpublish(ctx, pubID)
	if errors.Is(err, registry.ErrUnpublishUnsupported) || errors.Is(err, registry.ErrRegistryRemoved) {
		return fmt.Errorf("%w; %s", err, hint)
	}

	if err != nil {
		return err
	}

	fmt.Fprintf(os.Stderr, "Unpublishing version %s from %s\n", short, reference(pub))

	// Wait before s.close: on the in-process path the job runs in this
	// process's runner.
	final, err := waitForJob(ctx, s, job)
	if err != nil {
		return err
	}

	switch final.Status {
	case jobs.StatusCompleted:
		fmt.Fprintf(os.Stderr, "Unpublished version %s: %s@%s is deleted from the registry\n", short, pub.Host+"/"+pub.Repository, pub.Digest)

		return nil
	case jobs.StatusCancelled:
		return fmt.Errorf("the unpublish job was cancelled; version %s is still published at %s", short, reference(pub))
	}

	// A failed unpublish leaves the publication published with the code of
	// its error. Ctrl-C ends ctx and cancels a job in this process, so the
	// publication is read without it.
	pubs, err := s.ListPublications(context.WithoutCancel(ctx), projectID)
	if err != nil {
		return err
	}

	if i := slices.IndexFunc(pubs, func(p api.Publication) bool { return p.ID == pub.ID }); i >= 0 && pubs[i].ErrorCode == registry.CodeUnpublishUnsupported {
		return fmt.Errorf("the registry cannot delete published content, so version %s is still published at %s; %s", short, reference(pub), hint)
	}

	return fmt.Errorf("the unpublish job failed: %s; version %s is still published at %s", final.Error, short, reference(pub))
}

// findPublication returns the publication of the version in the registry
// called registryArg. When no registry has that name, it looks for a
// publication of the version whose registry was removed and whose host or
// full reference is registryArg: such a publication has no registry name
// left to give, and --forget is the way to drop it.
func findPublication(ctx context.Context, s handle, projectID uuid.UUID, versionID, registryArg string) (api.Publication, uuid.UUID, error) {
	regID, lookupErr := s.RegistryID(ctx, registryArg)
	if lookupErr != nil && !errors.Is(lookupErr, registry.ErrNotFound) {
		return api.Publication{}, uuid.Nil, lookupErr
	}

	pubs, err := s.ListPublications(ctx, projectID)
	if err != nil {
		return api.Publication{}, uuid.Nil, err
	}

	var matches []api.Publication

	switch {
	case lookupErr == nil:
		pub, ok := publicationIn(pubs, versionID, regID.String())
		if !ok {
			return api.Publication{}, uuid.Nil, fmt.Errorf("publication of version %s in registry %q %w",
				local.ShortID(versionID), registryArg, registry.ErrNotFound)
		}

		matches = append(matches, pub)
	default:
		for _, p := range pubs {
			if p.VersionID == versionID && p.RegistryID == nil && (p.Host == registryArg || reference(p) == registryArg) {
				matches = append(matches, p)
			}
		}
	}

	switch len(matches) {
	case 0:
		return api.Publication{}, uuid.Nil, fmt.Errorf("registry %q %w", registryArg, registry.ErrNotFound)
	case 1:
		id, err := uuid.Parse(matches[0].ID)
		if err != nil {
			return api.Publication{}, uuid.Nil, fmt.Errorf("publication id %q: %w", matches[0].ID, err)
		}

		return matches[0], id, nil
	default:
		refs := make([]string, len(matches))
		for i, m := range matches {
			refs[i] = reference(m)
		}

		return api.Publication{}, uuid.Nil, fmt.Errorf("version %s has several publications at %s whose registry was removed; give one of these references with --registry: %s",
			local.ShortID(versionID), registryArg, strings.Join(refs, ", "))
	}
}

// checkVersionRef refuses, before any request, a --version the API path
// can't carry: an empty one, and "." and "..", which the HTTP router cleans
// out of the path. It words the refusal as the project SDK does, so the
// command says the same in-process and routed.
func checkVersionRef(p api.ProjectSummary, ref string) error {
	switch ref {
	case "":
		return fmt.Errorf("%w: name a version by tag or ID", local.ErrInvalidRequest)
	case ".", "..":
		return fmt.Errorf("%w: no tag or version %q in project %s", local.ErrNotFound, ref, p.Name)
	}

	return nil
}

// shellWord quotes s for a POSIX shell command line when it holds
// characters a shell would split or interpret. It single-quotes, since a
// shell still expands $ and backquotes inside double quotes.
func shellWord(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`*?!;&|<>()[]{}#~") {
		return s
	}

	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func runProjectPublications(ctx context.Context, s handle, args []string, outputJSON bool) error {
	_, projectID, err := projectArg(ctx, s, args)
	if err != nil {
		return err
	}

	pubs, err := s.ListPublications(ctx, projectID)
	if err != nil {
		return err
	}

	// --json prints the client API's type, the body of
	// GET /projects/{id}/publications, the same on both paths.
	if outputJSON {
		return writeJSON(api.PublicationList{Publications: pubs})
	}

	if len(pubs) == 0 {
		fmt.Fprintln(os.Stderr, "No publications. Run 'nebi publish' to publish a version.")

		return nil
	}

	w := tabwriter.NewWriter(os.Stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "VERSION\tREFERENCE\tSTATUS\tDIGEST")

	for _, p := range pubs {
		status := p.Status
		if p.ErrorCode != "" {
			status += " (" + p.ErrorCode + ")"
		}

		fmt.Fprintf(w, "%s\t%s\t%s\t%s\n", local.ShortID(p.VersionID), reference(p), status, orDash(p.Digest))
	}

	if err := w.Flush(); err != nil {
		return fmt.Errorf("unable to write the publications: %w", err)
	}

	return nil
}

// projectArg returns the project a command that takes [project] acts on:
// the one called args[0], or without it the project whose directory is the
// current directory or one above it.
func projectArg(ctx context.Context, s projects, args []string) (api.ProjectSummary, uuid.UUID, error) {
	var (
		p   api.ProjectSummary
		err error
	)

	if len(args) > 0 {
		if err := local.CheckNameFormat(args[0]); err != nil {
			return api.ProjectSummary{}, uuid.Nil, err
		}

		p, err = findProject(ctx, s, args[0])
	} else {
		p, err = projectInWorkingDir(ctx, s)
	}

	if err != nil {
		return api.ProjectSummary{}, uuid.Nil, err
	}

	id, err := uuid.Parse(p.ID)
	if err != nil {
		return api.ProjectSummary{}, uuid.Nil, fmt.Errorf("project id %q: %w", p.ID, err)
	}

	return p, id, nil
}

// projectInWorkingDir returns the project whose directory is the current
// directory or the nearest one above it. Paths are compared with symbolic
// links resolved, so a directory reached through a link is found.
func projectInWorkingDir(ctx context.Context, s projects) (api.ProjectSummary, error) {
	wd, err := os.Getwd()
	if err != nil {
		return api.ProjectSummary{}, fmt.Errorf("unable to read the current directory: %w", err)
	}

	wd = realPath(wd)

	list, err := s.ListProjects(ctx)
	if err != nil {
		return api.ProjectSummary{}, err
	}

	best, bestLen := -1, -1

	for i, p := range list {
		dir := realPath(p.Path)
		if (wd == dir || strings.HasPrefix(wd, dir+string(filepath.Separator))) && len(dir) > bestLen {
			best, bestLen = i, len(dir)
		}
	}

	if best < 0 {
		return api.ProjectSummary{}, fmt.Errorf("no project is in %s or a directory above it; name the project: %w", wd, local.ErrNotFound)
	}

	return list[best], nil
}

// realPath is path with symbolic links resolved, or cleaned when it cannot
// be resolved.
func realPath(path string) string {
	if real, err := filepath.EvalSymlinks(path); err == nil {
		return real
	}

	return filepath.Clean(path)
}
