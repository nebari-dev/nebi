package api

import "time"

// Codes of the job errors.
const (
	// CodeUnknownJob: the runner does not know the job ID. Jobs live in the
	// serving process's memory, so this includes every job from before a
	// restart and every finished job the runner has dropped.
	CodeUnknownJob = "unknown_job"
	// CodeNotCancellable: the job is a file removal, which cannot stop part
	// way. Details carry job_id and type.
	CodeNotCancellable = "not_cancellable"
	// CodeProjectRetired: the route would start a job for a project that
	// no longer accepts jobs, because it is being deleted.
	CodeProjectRetired = "project_retired"
	// CodeRunnerClosed: the route would start a job, and the serving
	// process's job runner is closed, because the process is shutting
	// down. A 503.
	CodeRunnerClosed = "runner_closed"
)

// Job is a background job: the payload of every job route, and of the
// routes that start a job.
type Job struct {
	ID string `json:"id" format:"uuid" example:"8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21"`
	// ProjectID is the project the job works on.
	ProjectID string `json:"project_id" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	// ProjectName is the project's name, recorded on the job when it was
	// submitted. A rename of the project changes it on all the project's
	// jobs, running and ended; a deleted project's jobs keep the name it
	// had last. Absent for a job submitted with no name, such as the file
	// removal that resumes a delete after a restart.
	ProjectName string `json:"project_name,omitempty" example:"data-science"`
	// Type is what the job does.
	Type string `json:"type" enums:"create,create_version,install,uninstall,delete_files,publish,unpublish,registry_import,server_import,push,pull,rebase,reset_to_server" example:"install"`
	// Status is where the job is in its life cycle.
	Status string `json:"status" enums:"pending,running,completed,failed,cancelled" example:"running"`
	// Stage is the last step the job reported, such as "lock" or "install".
	Stage string `json:"stage,omitempty" example:"install"`
	// Error is why a failed job failed.
	Error string `json:"error,omitempty" example:""`
	// ErrorCode is the code of a failed job's error, the one a request that
	// failed the same way answers, such as not_latest. Absent when the job
	// did not fail or its error has no code.
	ErrorCode string `json:"error_code,omitempty" example:"not_latest"`
	// ErrorDetails are the details that go with ErrorCode, the same as in an
	// error response: for not_latest the missing versions. Absent when
	// there are none.
	ErrorDetails map[string]any `json:"error_details,omitempty"`
	// VersionID is the ID of the project version the job recorded or acts
	// on: the version's hash, 64 lowercase hex characters. A job that acts
	// on one version names it from the start, while it is pending too, and
	// still does when it fails or is cancelled: install, the version it
	// installs; uninstall, the version whose environment it removes (the
	// installed one, or else the one whose install did not finish; absent
	// for an environment nebi did not install); publish and unpublish, the
	// version published or unpublished; push, the version it brings the
	// server up to (the one asked for, or the newest when the push was
	// asked for). A create, create_version, registry_import or
	// server_import job names the version it recorded (for a
	// server_import, the one it writes into the project directory), once
	// it has; with install that is also the version it installs. Absent
	// for delete_files, pull, rebase and reset_to_server jobs.
	VersionID string `json:"version_id,omitempty" example:"9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"`
	// Install is true for a create, create_version, registry_import or
	// server_import job that also installs the version it records, as its
	// request asked, from the job's start. False for every other job, an
	// install job included.
	Install bool `json:"install" example:"false"`
	// Progress is how far the job's current stage has got, while it runs
	// and when the stage can tell; absent otherwise. Only the install
	// stage reports it: the conda and PyPI packages of the environment
	// that are in place, of those the lock resolves for this machine, and
	// the one put in place last. pixi reports no step or package while it
	// installs, so this is read from the environment's records of its
	// packages (conda-meta, and the .dist-info directories of
	// site-packages). pixi installs the PyPI packages after the conda ones,
	// all at once when they are downloaded.
	Progress *JobProgress `json:"progress,omitempty"`
	// Result is what a push, pull, rebase or reset_to_server job did, once
	// it completed. Absent for other job types, and until then.
	Result    *JobResult `json:"result,omitempty"`
	CreatedAt time.Time  `json:"created_at" example:"2026-11-30T10:00:00Z"`
	// StartedAt is absent until the job starts, and for a job cancelled
	// while pending.
	StartedAt *time.Time `json:"started_at,omitempty" example:"2026-11-30T10:00:01Z"`
	// FinishedAt is absent until the job finishes.
	FinishedAt *time.Time `json:"finished_at,omitempty" example:"2026-11-30T10:02:30Z"`
}

// JobProgress is how far a running job's stage has got.
type JobProgress struct {
	// Done of Total of the stage's items are done: for an install, the
	// conda and PyPI packages in place.
	Done  int `json:"done" example:"12"`
	Total int `json:"total" example:"26"`
	// Package is the package put in place last; null before the first.
	Package *JobProgressPackage `json:"package" extensions:"x-nullable"`
}

// JobProgressPackage is a package an install put in place, as the lock
// records it.
type JobProgressPackage struct {
	Name    string `json:"name" example:"numpy"`
	Version string `json:"version" example:"2.1.3"`
	Kind    string `json:"kind" enums:"conda,pypi" example:"conda"`
	// Channel is the URL of the conda channel it was resolved from; empty
	// for a PyPI package.
	Channel string `json:"channel" example:"https://conda.anaconda.org/conda-forge/"`
	// Size is its download size in bytes, null when the lock records none.
	Size *int64 `json:"size" example:"7900000" extensions:"x-nullable"`
}

// JobResult is what a job did. One field is set, the one of the job's
// type.
type JobResult struct {
	Push          *PushResult   `json:"push,omitempty"`
	Pull          *PullResult   `json:"pull,omitempty"`
	Rebase        *RebaseResult `json:"rebase,omitempty"`
	ResetToServer *ResetResult  `json:"reset_to_server,omitempty"`
}

// The paging of GET /jobs, which follows the paging rule of the team
// server's lists (https://github.com/nebari-dev/nebi/issues/737).
const (
	// JobListDefaultLimit is the limit of a page of GET /jobs when none is
	// given.
	JobListDefaultLimit = 100
	// JobListMaxLimit is the highest limit a page of GET /jobs may have.
	JobListMaxLimit = 500
)

// The sort values of GET /jobs. Both orders are by submission, the order
// of created_at.
const (
	// JobSortNewest lists the most recently created job first. The default.
	JobSortNewest = "newest"
	// JobSortOldest lists the earliest created job first.
	JobSortOldest = "oldest"
)

// JobList is the body of GET /jobs.
type JobList struct {
	// Jobs are the matching jobs of this page, in the order sort asks for.
	Jobs []Job `json:"jobs"`
	// NextCursor is the cursor of the next page: send it as cursor, with
	// the same filters and sort. Empty on the last page. Opaque to the
	// client.
	NextCursor string `json:"next_cursor" example:"eyJzIjoibmV3ZXN0IiwicCI6NDJ9"`
}

// JobResponse is the body of a route that starts a job and returns only
// that job.
type JobResponse struct {
	Job Job `json:"job"`
}
