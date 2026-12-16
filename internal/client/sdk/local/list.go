package local

import (
	"context"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// State is a project's environment state. It is derived on every read from
// the version count, the project's jobs, InstalledVersionID,
// InstallingVersionID and the presence of .pixi/envs, and never stored.
type State string

const (
	// StateCreating: the create job, or the import job of a project made
	// by ImportProject, is pending or running.
	StateCreating State = "creating"
	// StateLockFailed: the project has no versions because the create job
	// failed or was cancelled (or did not survive a restart). JobID is that
	// job, when known. An import that fails removes its project, so a
	// project being imported reports it only while that removal is still
	// to happen: after its job ended without running and before
	// ImportProject's clean-up, after a restart until RecoverImports runs,
	// or when the removal itself failed, until it is deleted or
	// RecoverImports runs at the next start. Such a project reads as
	// lock_failed also when its import had recorded versions, and every
	// write to it but DeleteProject is refused (see BusyError).
	StateLockFailed State = "lock_failed"
	// StateInstalling: an install is pending or running.
	StateInstalling State = "installing"
	// StateUninstalling: an uninstall is pending or running.
	StateUninstalling State = "uninstalling"
	// StateInstallFailed: the last install failed, was cancelled or was
	// interrupted by a restart. JobID is that job, when the runner still
	// keeps it; after a restart there is none.
	StateInstallFailed State = "install_failed"
	// StateInstalled: nebi installed a version (InstalledVersionID is set)
	// and its environment is on disk (.pixi/envs exists).
	StateInstalled State = "installed"
	// StateNotInstalled: there are versions but no environment that nebi
	// installed. This includes a .pixi/envs created by running pixi outside
	// nebi: nebi does not know which version, if any, is on disk.
	StateNotInstalled State = "not_installed"
)

// ProjectSummary is one row of the project list. A project's links to
// server projects are not in it: they belong to sdk/server, which this
// package does not import, and its ProjectLinks returns them.
type ProjectSummary struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
	Path string    `json:"path"`

	State State `json:"state"`
	// JobID is the job behind State: the active create, import,
	// create_version, install or uninstall job, or the failed one for
	// StateLockFailed and StateInstallFailed while the runner keeps it. A
	// failure from before a restart has no job.
	JobID *uuid.UUID `json:"job_id,omitempty"`

	// InstalledVersionID is the ID of the version nebi last recorded as
	// installed (Project.InstalledVersionID); nil when none is recorded.
	// It is kept when the environment is no longer on disk, so check State
	// to know whether it is installed now.
	InstalledVersionID *string `json:"installed_version_id"`
	// LastInstalledVersionID is the ID of the version most recently
	// installed with success (Project.LastInstalledVersionID); nil when
	// none was. Unlike InstalledVersionID it is kept by an uninstall and a
	// failed install, so the list can offer to install it again.
	LastInstalledVersionID *string `json:"last_installed_version_id"`
	// LatestVersionID is the latest version's ID, the one no other version
	// of the project is based on; nil when there are no versions.
	LatestVersionID *string `json:"latest_version_id"`
	// InstalledVersion and LatestVersion are the versions InstalledVersionID
	// and LatestVersionID name, as the list shows them; nil when the ID is
	// nil. They are read for the whole list at once (see readProjects).
	InstalledVersion *VersionBrief `json:"installed_version"`
	LatestVersion    *VersionBrief `json:"latest_version"`
	// OfferInstallLatest says whether the list offers to install the
	// latest version in place of uninstalling: the project is installed
	// (State is StateInstalled), its latest version is not the installed
	// one, and the latest version is not the one the user passed over by
	// installing an older version on purpose (Project.PassedOverVersionID).
	// Only versions on this machine count: a version that is on a server
	// only becomes the latest once it is pulled.
	OfferInstallLatest bool `json:"offer_install_latest"`

	// SizeBytes is the cached size of Path on disk. Nil until it has been
	// computed: sizes are computed in the background, so a project's first
	// listing has no size.
	SizeBytes *int64 `json:"size_bytes"`

	CreatedAt time.Time `json:"created_at"`
}

// VersionBrief is a version as the project list shows it, with no files.
type VersionBrief struct {
	ID          string `json:"id"`
	Description string `json:"description"`
	// Tags are the version's tags ordered by name, with "latest" first on
	// the latest version, as ListVersions has them. Never nil.
	Tags      []string  `json:"tags"`
	CreatedAt time.Time `json:"created_at"`
}

// ProjectDetail is one project with everything the list shows and more.
type ProjectDetail struct {
	ProjectSummary
	VersionCount int `json:"version_count"`
}

// ListProjects returns every local project, ordered by name. It only reads:
// sizes come from the cache, and missing or stale ones are recomputed in
// the background, so listing never waits for a walk of .pixi.
//
// Projects are read with readProjects, so a job that starts or finishes
// during the list does not tear the state the job writes, within the
// limits readProjects describes. A project created after the list starts
// is left out; the next list shows it.
func (s *Service) ListProjects(ctx context.Context) ([]ProjectSummary, error) {
	var ids []uuid.UUID
	if err := s.db.WithContext(ctx).Model(&Project{}).Pluck("id", &ids).Error; err != nil {
		return nil, fmt.Errorf("listing projects: %w", err)
	}
	reads, err := s.readProjects(ctx, ids)
	if err != nil {
		return nil, err
	}
	out := make([]ProjectSummary, len(reads))
	projects := make([]Project, len(reads))
	for i, r := range reads {
		out[i] = r.detail.ProjectSummary
		projects[i] = r.project
	}
	s.refreshSizes(projects)
	return out, nil
}

// ProjectNames returns the names of the projects with the given IDs, in
// one query. IDs of projects that do not exist are left out of the map.
// It reads nothing else, so callers that only show a project's name, such
// as a job list, need not read the project's state.
func (s *Service) ProjectNames(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID]string, error) {
	names := make(map[uuid.UUID]string, len(ids))
	seen := make(map[uuid.UUID]bool, len(ids))
	unique := make([]uuid.UUID, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			unique = append(unique, id)
		}
	}
	if len(unique) == 0 {
		return names, nil
	}
	var rows []Project
	if err := s.db.WithContext(ctx).Select("id", "name").Where("id IN ?", unique).Find(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading project names: %w", err)
	}
	for _, p := range rows {
		names[p.ID] = p.Name
	}
	return names, nil
}

// GetProject returns one project. Like ListProjects it only reads, its
// size comes from the cache, and it is read with readProjects.
func (s *Service) GetProject(ctx context.Context, id uuid.UUID) (*ProjectDetail, error) {
	reads, err := s.readProjects(ctx, []uuid.UUID{id})
	if err != nil {
		return nil, err
	}
	if len(reads) == 0 {
		return nil, fmt.Errorf("%w: project %s", ErrNotFound, id)
	}
	s.refreshSizes([]Project{reads[0].project})
	return reads[0].detail, nil
}

// maxReadAttempts bounds how many times readProjects reads a project whose
// jobs keep changing during the read.
const maxReadAttempts = 5

// projectRead is a project row and the detail readProjects built from it.
type projectRead struct {
	project Project
	detail  *ProjectDetail
}

// readProjects reads the projects with the given IDs, ordered by name as
// of their first read, and leaves out those that do not exist. It is the
// only way project state is read, so every read path gets the same
// guarantee for the state a job writes.
//
// A project's state comes from two sources that change independently: its
// jobs, in the JobRunner, and its row, versions and .pixi/envs, which a
// job writes. Reading them one after the other can tear in either
// direction. A job that finishes between the reads pairs a row from before
// its writes with the job already finished (not_installed for a project
// that was just installed); a job that starts between them pairs a row it
// has already changed (an install clears InstalledVersionID first) with
// jobs that do not show it (not_installed for a project being installed).
//
// So each project's jobs are read before and after its row, versions and
// disk. The job list changes only when a job is submitted, before its body
// writes anything, and when it finishes, after its body has written
// everything (see JobRunner.ProjectJobs). When the two job reads match, no
// job started or finished during the row read, and the row is consistent
// with the jobs. When they differ, the project is read again, up to
// maxReadAttempts times; if its jobs still change on the last attempt,
// that attempt is returned as read, unchecked.
//
// The guarantee covers only what a job writes. State written outside a
// job is not bracketed by the two job reads:
//   - CreateProject and ImportProject insert the row before they submit
//     the create or import job, so a read in between sees the row with no
//     job.
//   - An import job that ends without running (cancelled while pending)
//     has its project removed after it has ended (see watchImport), so a
//     read in between reports lock_failed linked to that job; the next
//     read returns ErrNotFound.
//   - DeleteProject deletes the row and versions in a transaction, not a
//     job, so a read that loads the row before the delete commits and the
//     versions after it reports lock_failed linked to the create job; the
//     next read returns ErrNotFound.
func (s *Service) readProjects(ctx context.Context, ids []uuid.UUID) ([]projectRead, error) {
	var out []projectRead
	index := make(map[uuid.UUID]int, len(ids))
	gone := map[uuid.UUID]bool{}
	pending := ids
	for attempt := 1; len(pending) > 0; attempt++ {
		before, err := s.projectJobs(ctx, pending)
		if err != nil {
			return nil, err
		}
		var rows []Project
		if err := s.db.WithContext(ctx).Where("id IN ?", pending).Order("name COLLATE NOCASE ASC").Find(&rows).Error; err != nil {
			return nil, fmt.Errorf("loading projects: %w", err)
		}
		details := make([]*ProjectDetail, len(rows))
		for i := range rows {
			if details[i], err = s.describe(ctx, &rows[i], before[rows[i].ID]); err != nil {
				return nil, err
			}
		}
		if err := s.versionBriefs(ctx, details); err != nil {
			return nil, err
		}
		after, err := s.projectJobs(ctx, pending)
		if err != nil {
			return nil, err
		}

		found := make(map[uuid.UUID]bool, len(rows))
		var retry []uuid.UUID
		for i := range rows {
			id := rows[i].ID
			found[id] = true
			r := projectRead{project: rows[i], detail: details[i]}
			if j, ok := index[id]; ok {
				out[j] = r
			} else {
				index[id] = len(out)
				out = append(out, r)
			}
			if attempt < maxReadAttempts && !sameJobs(before[id], after[id]) {
				retry = append(retry, id)
			}
		}
		// A project deleted since an earlier attempt read it is gone.
		for _, id := range pending {
			if !found[id] {
				gone[id] = true
			}
		}
		pending = retry
	}
	if len(gone) == 0 {
		return out, nil
	}
	kept := out[:0]
	for _, r := range out {
		if !gone[r.project.ID] {
			kept = append(kept, r)
		}
	}
	return kept, nil
}

// versionBriefs sets InstalledVersion and LatestVersion of each detail
// from its InstalledVersionID and LatestVersionID, with two queries for
// all of them: one for the versions and one for their tags. A version
// deleted since the IDs were read leaves its brief nil.
func (s *Service) versionBriefs(ctx context.Context, details []*ProjectDetail) error {
	type key struct {
		project uuid.UUID
		id      string
	}
	var projectIDs []uuid.UUID
	var versionIDs []string
	for _, d := range details {
		for _, id := range []*string{d.InstalledVersionID, d.LatestVersionID} {
			if id != nil {
				projectIDs = append(projectIDs, d.ID)
				versionIDs = append(versionIDs, *id)
			}
		}
	}
	if len(versionIDs) == 0 {
		return nil
	}
	db := s.db.WithContext(ctx)
	// The two IN lists select a superset of the pairs wanted; the maps
	// keep only the versions of the right projects.
	var rows []ProjectVersion
	if err := db.Select("id", "project_id", "description", "created_at").
		Where("project_id IN ? AND id IN ?", projectIDs, versionIDs).Find(&rows).Error; err != nil {
		return fmt.Errorf("reading the installed and latest versions: %w", err)
	}
	versions := make(map[key]ProjectVersion, len(rows))
	for _, v := range rows {
		versions[key{v.ProjectID, v.ID}] = v
	}
	var tags []ProjectTag
	if err := db.Where("project_id IN ? AND version_id IN ?", projectIDs, versionIDs).
		Order("name").Find(&tags).Error; err != nil {
		return fmt.Errorf("reading the tags of the installed and latest versions: %w", err)
	}
	tagged := make(map[key][]string)
	for _, t := range tags {
		k := key{t.ProjectID, t.VersionID}
		tagged[k] = append(tagged[k], t.Name)
	}
	brief := func(d *ProjectDetail, id *string) *VersionBrief {
		if id == nil {
			return nil
		}
		v, ok := versions[key{d.ID, *id}]
		if !ok {
			return nil
		}
		names := []string{}
		if d.LatestVersionID != nil && *d.LatestVersionID == v.ID {
			names = append(names, LatestTag)
		}
		names = append(names, tagged[key{d.ID, v.ID}]...)
		return &VersionBrief{ID: v.ID, Description: v.Description, Tags: names, CreatedAt: v.CreatedAt}
	}
	for _, d := range details {
		d.InstalledVersion = brief(d, d.InstalledVersionID)
		d.LatestVersion = brief(d, d.LatestVersionID)
	}
	return nil
}

// projectJobs reads the jobs of each project.
func (s *Service) projectJobs(ctx context.Context, ids []uuid.UUID) (map[uuid.UUID][]jobs.Job, error) {
	out := make(map[uuid.UUID][]jobs.Job, len(ids))
	for _, id := range ids {
		list, err := s.jobs.ProjectJobs(ctx, id)
		if err != nil {
			return nil, fmt.Errorf("reading jobs of project %s: %w", id, err)
		}
		out[id] = list
	}
	return out, nil
}

// sameJobs reports whether two reads of a project's jobs list the same jobs
// with the same statuses.
func sameJobs(a, b []jobs.Job) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].ID != b[i].ID || a[i].Status != b[i].Status {
			return false
		}
	}
	return true
}

// ProjectSize walks the project directory, caches its size and returns it.
// A missing directory has size 0.
func (s *Service) ProjectSize(ctx context.Context, id uuid.UUID) (int64, error) {
	p, err := s.loadProject(ctx, id)
	if err != nil {
		return 0, err
	}
	size, err := s.measureDir(ctx, p.Path)
	if err != nil {
		return 0, fmt.Errorf("measuring %s: %w", p.Path, err)
	}
	s.sizes.store(p.ID, size, s.now())
	return size, nil
}

// describe builds a project's detail from its row p and projectJobs, the
// project's jobs. Call it through readProjects, which reads the jobs on
// both sides of the row so the two are consistent.
func (s *Service) describe(ctx context.Context, p *Project, projectJobs []jobs.Job) (*ProjectDetail, error) {
	info, err := s.versionCounts(ctx, p.ID)
	if err != nil {
		return nil, fmt.Errorf("reading versions of %s: %w", p.Name, err)
	}
	unfinished, err := importUnfinished(s.db.WithContext(ctx), p.ID)
	if err != nil {
		return nil, err
	}
	state, jobID := deriveState(info.Count, unfinished, projectJobs, p.InstalledVersionID != nil, p.InstallingVersionID != nil, envInstalled(p.Path))

	var size *int64
	if bytes, _, ok := s.sizes.get(p.ID); ok {
		size = &bytes
	}
	return &ProjectDetail{
		ProjectSummary: ProjectSummary{
			ID:                     p.ID,
			Name:                   p.Name,
			Path:                   p.Path,
			State:                  state,
			JobID:                  jobID,
			InstalledVersionID:     p.InstalledVersionID,
			LastInstalledVersionID: p.LastInstalledVersionID,
			LatestVersionID:        info.Latest,
			OfferInstallLatest:     offerInstallLatest(state, p.InstalledVersionID, info.Latest, p.PassedOverVersionID),
			SizeBytes:              size,
			CreatedAt:              p.CreatedAt,
		},
		VersionCount: info.Count,
	}, nil
}

// offerInstallLatest is ProjectSummary.OfferInstallLatest for a project in
// state, with installed, latest and passedOver its InstalledVersionID,
// latest version and PassedOverVersionID.
func offerInstallLatest(state State, installed, latest, passedOver *string) bool {
	return state == StateInstalled && installed != nil && latest != nil &&
		*installed != *latest && !sameVersion(passedOver, latest)
}

// envInstalled reports whether the project has an environment on disk.
func envInstalled(dir string) bool {
	info, err := os.Stat(envsDir(dir))
	return err == nil && info.IsDir()
}

// deriveState computes a project's State from its version count, whether
// it has a pendingImport record (importUnfinished), its jobs (oldest
// first), whether InstalledVersionID is set (hasInstalledVersion), whether
// InstallingVersionID is set (installUnfinished) and whether .pixi/envs
// exists (envOnDisk), and returns the job the state refers to.
//
// An active (pending or running) create job wins, and so does an import
// job (see creatingJob), which plays the create job's part for a project
// made by ImportProject. A project with no versions is lock_failed, and so
// is one whose import has not ended with no import job active: the import
// failed or was interrupted and was not undone, and the project is not
// usable, although an import of a line may have recorded versions (see
// checkNotImporting). An active install or uninstall comes next; then
// a failed or cancelled last install wins over what is on disk, because
// pixi can leave a partial .pixi/envs behind when it stops early. An
// install or uninstall cancelled while pending never ran pixi, so it is
// skipped and the job before it decides, as is a finished install job
// that stopped before StageInstall: it refused before touching anything,
// so whatever was installed still is.
//
// Jobs live in memory, so after a restart a failed or interrupted install
// leaves no job behind. installUnfinished, set when an install starts and
// cleared when it succeeds or the project is uninstalled, then reports it
// as install_failed, with no job. Otherwise the project is installed only
// when both hasInstalledVersion and envOnDisk hold: InstalledVersionID,
// set only after an install succeeds, is what tells a real install apart
// from a .pixi/envs created by running pixi outside nebi.
func deriveState(versionCount int, importUnfinished bool, projectJobs []jobs.Job, hasInstalledVersion, installUnfinished, envOnDisk bool) (State, *uuid.UUID) {
	create := latestJob(projectJobs, func(j jobs.Job) bool { return creatingJob(j.Type) })
	if create != nil && create.Active() {
		return StateCreating, &create.ID
	}
	if versionCount == 0 || importUnfinished {
		if create != nil {
			return StateLockFailed, &create.ID
		}
		return StateLockFailed, nil
	}

	// The environment jobs: installs, uninstalls, and create, import and
	// create_version jobs that got as far as installing.
	env := latestJob(projectJobs, func(j jobs.Job) bool {
		if !j.Active() && !j.Started() {
			return false // cancelled while pending: it changed nothing
		}
		if j.Type == jobs.TypeInstall {
			return j.Active() || j.Stage == StageInstall
		}
		return j.Type == jobs.TypeUninstall ||
			((creatingJob(j.Type) || j.Type == jobs.TypeCreateVersion) && j.Stage == StageInstall)
	})
	if env != nil && env.Active() {
		if env.Type == jobs.TypeUninstall {
			return StateUninstalling, &env.ID
		}
		return StateInstalling, &env.ID
	}
	if env != nil && (env.Status == jobs.StatusFailed || env.Status == jobs.StatusCancelled) && env.Type != jobs.TypeUninstall {
		return StateInstallFailed, &env.ID
	}
	if installUnfinished {
		return StateInstallFailed, nil
	}
	if hasInstalledVersion && envOnDisk {
		return StateInstalled, nil
	}
	return StateNotInstalled, nil
}

func latestJob(list []jobs.Job, match func(jobs.Job) bool) *jobs.Job {
	for i := len(list) - 1; i >= 0; i-- {
		if match(list[i]) {
			return &list[i]
		}
	}
	return nil
}
