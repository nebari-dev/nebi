package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/spf13/cobra"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// handle is what a command opens with openHandle: the SDKs in this process
// (service), or the client API of the process that owns the data directory
// (ownerAPI). Each resource's actions are an interface of their own,
// embedded here, so a command that needs several, such as a publish that
// names a project and a registry, opens one handle and takes the owner lock
// once. Both implementations return the client API's types and the SDKs'
// errors, so a command prints the same output and returns the same errors
// and exit codes on either path.
type handle interface {
	projects
	registries
	serverConnection
	publications
	imports
	jobActions
	installs
	versions
	versionEnvironment
	versionComparisons
	syncs
	serverProjects
	serverAccess
	// jobSource is where the jobs the actions start run, for Wait.
	jobSource() JobSource
	// close releases what the command holds: the owner lock and the
	// database on the in-process path. Wait for the jobs a command started
	// before it, because closing the runner cancels running jobs.
	close() error
}

// projects are the project actions of a handle.
type projects interface {
	CreateProject(ctx context.Context, req local.CreateProjectRequest) (api.Project, api.Job, error)
	AdoptProject(ctx context.Context, req local.AdoptProjectRequest) (api.Project, api.Job, error)
	ListProjects(ctx context.Context) ([]api.ProjectSummary, error)
	GetProject(ctx context.Context, id uuid.UUID) (api.ProjectDetail, error)
	RenameProject(ctx context.Context, id uuid.UUID, name string) (api.Project, error)
	// DeleteProject returns the job that removes the files with
	// opts.DeleteFiles, and nil without.
	DeleteProject(ctx context.Context, id uuid.UUID, opts local.DeleteProjectOptions) (*api.Job, error)
}

// ErrIncompatibleOwner: the process that owns the data directory speaks a
// client API version this CLI cannot use.
var ErrIncompatibleOwner = errors.New("incompatible nebi version")

// ownerPollInterval is how often openHandle looks at the owner again
// while it waits.
var ownerPollInterval = 200 * time.Millisecond

// ownerProbeTimeout bounds the request that checks whether the owner's
// client API answers.
const ownerProbeTimeout = 5 * time.Second

// openHandle returns where the command's actions run, as decided in #667:
//
//   - When it takes the owner lock, the SDK runs in this process.
//   - When the lock is held and owner.json gives an address that answers,
//     the actions go to that client API with the session token from
//     owner.json, after the client API versions are checked.
//   - When the lock is held and there is no address, or it does not answer
//     (the owner is a CLI command, an app that is starting or stopping, or
//     an owner that died), it waits, prints the PID it waits for to status
//     once per owner, and tries again until ctx ends.
//
// It never runs in-process while another process holds the lock.
func openHandle(ctx context.Context, status io.Writer) (handle, error) {
	dataDir, err := setup.DataDir()
	if err != nil {
		return nil, err
	}

	announced := 0
	for {
		// The lock comes before the database: a process that does not
		// get it must not open the database.
		owner, err := jobs.TryAcquireOwner(dataDir)
		if err == nil {
			return newService(ctx, owner)
		}

		if !errors.Is(err, jobs.ErrOwnerLockHeld) {
			return nil, err
		}

		info, err := jobs.ReadOwner(dataDir)
		switch {
		case errors.Is(err, jobs.ErrNoOwnerInfo):
			// The owner has not published yet.
		case errors.Is(err, jobs.ErrInvalidOwnerInfo):
			// A newer or older owner may write a file this CLI cannot
			// read: report its version first, when it gave one.
			if info.ClientAPIVersion != "" {
				if vErr := checkClientAPIVersion(info); vErr != nil {
					return nil, vErr
				}
			}

			return nil, err
		case err != nil:
			return nil, err
		default:
			if err := checkClientAPIVersion(info); err != nil {
				return nil, err
			}

			if info.Address != "" {
				// nebi-web started with a base path serves the API
				// under it, and nothing outside it.
				c := NewClient("http://"+info.Address+info.BasePath, info.Token, nil)
				ok, err := probeOwner(ctx, c)
				if err != nil {
					return nil, err
				}

				if ok {
					return &ownerAPI{c: c}, nil
				}
			}
		}

		if info.PID != 0 && info.PID != announced {
			announced = info.PID
			fmt.Fprintf(status, "Waiting for %s (PID %d), which is using the nebi data directory %s\n",
				ownerKindName(info.Kind), info.PID, dataDir)
		}

		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for the process that uses the nebi data directory: %w", ctx.Err())
		case <-time.After(ownerPollInterval):
		}
	}
}

// withHandle opens a handle for cmd, runs run with it and closes it. An
// error of run is wrapped as "<name> failed"; an error opening the handle
// is returned as it is, and an error closing it is joined to the result.
func withHandle(cmd *cobra.Command, name string, run func(ctx context.Context, s handle) error) (err error) {
	ctx := cmd.Context()

	s, err := openHandle(ctx, os.Stderr)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, s.close()) }()

	if err := run(ctx, s); err != nil {
		return fmt.Errorf("%s failed: %w", name, err)
	}

	return nil
}

// probeOwner reports whether the owner's client API answers with c's
// token. An address that refuses the connection, times out, or rejects the
// token can belong to an owner that has died or is stopping: that is not an
// error, the caller waits and tries again.
func probeOwner(ctx context.Context, c *Client) (bool, error) {
	probeCtx, cancel := context.WithTimeout(ctx, ownerProbeTimeout)
	defer cancel()

	_, err := c.Version(probeCtx)
	if err == nil {
		return true, nil
	}

	if ctx.Err() != nil {
		return false, ctx.Err()
	}

	var apiErr *APIError
	if errors.As(err, &apiErr) && apiErr.Status != http.StatusUnauthorized {
		return false, fmt.Errorf("checking the nebi app's client API: %w", err)
	}

	return false, nil
}

// ownerKindName names the kind of owner for the waiting message.
func ownerKindName(k jobs.OwnerKind) string {
	switch k {
	case jobs.OwnerCLI:
		return "another nebi command"
	case jobs.OwnerWeb:
		return "nebi-web"
	case jobs.OwnerDesktop:
		return "the nebi desktop app"
	default:
		return "another nebi process"
	}
}

// checkClientAPIVersion returns an error wrapping ErrIncompatibleOwner
// when the owner's client API version is one this CLI cannot use. A client
// works with an owner of the same major version and an equal or higher
// minor version (see api.ClientAPIVersion). The error names both versions
// and says which program to upgrade.
func checkClientAPIVersion(info jobs.OwnerInfo) error {
	wantMajor, wantMinor, ok := parseAPIVersion(api.ClientAPIVersion)
	if !ok {
		return fmt.Errorf("this nebi CLI's client API version %q is not major.minor", api.ClientAPIVersion)
	}

	haveMajor, haveMinor, ok := parseAPIVersion(info.ClientAPIVersion)

	var upgrade string
	switch {
	case !ok:
		upgrade = "this nebi CLI"
	case haveMajor == wantMajor && haveMinor >= wantMinor:
		return nil
	case haveMajor > wantMajor:
		upgrade = "this nebi CLI"
	default:
		upgrade = ownerProgram(info.Kind)
	}

	return fmt.Errorf("%w: %s (PID %d) speaks client API version %q, and this nebi CLI needs %q; upgrade %s so both come from the same nebi release",
		ErrIncompatibleOwner, ownerKindName(info.Kind), info.PID, info.ClientAPIVersion, api.ClientAPIVersion, upgrade)
}

// ownerProgram names the program to upgrade when the owner is too old.
func ownerProgram(k jobs.OwnerKind) string {
	switch k {
	case jobs.OwnerWeb:
		return "nebi-web"
	case jobs.OwnerDesktop:
		return "the nebi desktop app"
	default:
		return "the other nebi process"
	}
}

// parseAPIVersion parses "major.minor".
func parseAPIVersion(v string) (major, minor int, ok bool) {
	a, b, found := strings.Cut(v, ".")
	if !found {
		return 0, 0, false
	}

	major, errA := strconv.Atoi(a)
	minor, errB := strconv.Atoi(b)
	if errA != nil || errB != nil || major < 0 || minor < 0 {
		return 0, 0, false
	}

	return major, minor, true
}

// ownerAPI sends a command's actions to the owner's client API. The jobs
// they start run in the owner and keep running if this command exits. Its
// registry actions are in registry_owner.go, its server connection actions
// in server_owner.go.
type ownerAPI struct {
	c *Client
}

func (o *ownerAPI) CreateProject(ctx context.Context, req local.CreateProjectRequest) (api.Project, api.Job, error) {
	out, err := o.c.CreateProject(ctx, apiCreateProjectRequest(req))
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return out.Project, out.Job, nil
}

func (o *ownerAPI) AdoptProject(ctx context.Context, req local.AdoptProjectRequest) (api.Project, api.Job, error) {
	out, err := o.c.CreateProject(ctx, api.CreateProjectRequest{
		Name: req.Name, Path: req.Path, Description: req.Description, Tags: req.Tags, Install: req.Install, Adopt: true,
	})
	if err != nil {
		return api.Project{}, api.Job{}, err
	}

	return out.Project, out.Job, nil
}

func (o *ownerAPI) ListProjects(ctx context.Context) ([]api.ProjectSummary, error) {
	return o.c.ListProjects(ctx)
}

func (o *ownerAPI) GetProject(ctx context.Context, id uuid.UUID) (api.ProjectDetail, error) {
	return o.c.GetProject(ctx, id)
}

func (o *ownerAPI) RenameProject(ctx context.Context, id uuid.UUID, name string) (api.Project, error) {
	return o.c.RenameProject(ctx, id, name)
}

func (o *ownerAPI) DeleteProject(ctx context.Context, id uuid.UUID, opts local.DeleteProjectOptions) (*api.Job, error) {
	return o.c.DeleteProject(ctx, id, opts.DeleteFiles)
}

// jobSource is the owner: Ctrl-C detaches from its jobs, which keep
// running there.
func (o *ownerAPI) jobSource() JobSource { return Owner(o.c) }

func (o *ownerAPI) close() error { return nil }

// apiCreateProjectRequest is req as the body of POST /projects.
func apiCreateProjectRequest(req local.CreateProjectRequest) api.CreateProjectRequest {
	out := api.CreateProjectRequest{
		Name: req.Name, Path: req.Path, Manifest: req.Manifest,
		Description: req.Description, Tags: req.Tags, Install: req.Install,
	}

	out.Spec = apiProjectSpec(req.Spec)

	return out
}

// apiProjectSpec is spec as the client API's spec, or nil when it is nil.
func apiProjectSpec(spec *artifact.Spec) *api.ProjectSpec {
	if spec == nil {
		return nil
	}

	out := &api.ProjectSpec{
		Platforms: spec.Platforms,
		Channels:  spec.Channels,
		Packages:  make([]api.PackageSpec, len(spec.Packages)),
	}
	for i, p := range spec.Packages {
		out.Packages[i] = apiPackageSpec(p)
	}

	return out
}

func apiPackageSpec(p artifact.Package) api.PackageSpec {
	return api.PackageSpec{Name: p.Name, Operator: p.Operator, Constraint: p.Constraint}
}
