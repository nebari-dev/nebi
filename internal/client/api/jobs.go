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
	// CodeInvalidLastEventID: the Last-Event-ID header of a log stream is
	// not a byte offset.
	CodeInvalidLastEventID = "invalid_last_event_id"
)

// Job is a background job: the payload of every job route, and of the
// routes that start a job.
type Job struct {
	ID string `json:"id" format:"uuid" example:"8c4f7a52-5d0e-4c43-9a4f-0b7d0c1e6f21"`
	// ProjectID is the project the job works on.
	ProjectID string `json:"project_id" format:"uuid" example:"1f0e3c2b-7a65-4d1e-8f3a-2c9b8d7e6f50"`
	// ProjectName is the project's name, when the project still exists.
	ProjectName string `json:"project_name,omitempty" example:"data-science"`
	// Type is what the job does.
	Type string `json:"type" enums:"create,create_version,install,uninstall,delete_files" example:"install"`
	// Status is where the job is in its life cycle.
	Status string `json:"status" enums:"pending,running,completed,failed,cancelled" example:"running"`
	// Stage is the last step the job reported, such as "lock" or "install".
	Stage string `json:"stage,omitempty" example:"install"`
	// Error is why a failed job failed.
	Error string `json:"error,omitempty" example:""`
	// VersionID is the project version the job recorded, once it has.
	VersionID string    `json:"version_id,omitempty" format:"uuid"`
	CreatedAt time.Time `json:"created_at" example:"2026-11-30T10:00:00Z"`
	// StartedAt is absent until the job starts, and for a job cancelled
	// while pending.
	StartedAt *time.Time `json:"started_at,omitempty" example:"2026-11-30T10:00:01Z"`
	// FinishedAt is absent until the job finishes.
	FinishedAt *time.Time `json:"finished_at,omitempty" example:"2026-11-30T10:02:30Z"`
}

// JobList is the body of GET /jobs.
type JobList struct {
	// Jobs are the matching jobs, newest first.
	Jobs []Job `json:"jobs"`
}

// JobResponse is the body of a route that starts a job and returns only
// that job.
type JobResponse struct {
	Job Job `json:"job"`
}
