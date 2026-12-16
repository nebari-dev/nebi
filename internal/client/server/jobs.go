package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"strconv"
	"strings"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// withNames returns the jobs with the names of their projects. The name is
// only shown, so when it cannot be read the jobs go out without it rather
// than fail the request, which for a cancel has already taken effect.
func (s *server) withNames(r *http.Request, list ...jobs.Job) []api.Job {
	ids := make([]uuid.UUID, 0, len(list))
	for _, j := range list {
		ids = append(ids, j.ProjectID)
	}
	names, err := s.opts.Service.ProjectNames(r.Context(), ids)
	if err != nil {
		s.opts.Logger.Warn("jobs: reading project names", "error", err)
	}
	out := make([]api.Job, len(list))
	for i, j := range list {
		out[i] = apiconv.Job(j, names[j.ProjectID])
	}
	return out
}

func (s *server) withName(r *http.Request, j jobs.Job) api.Job {
	return s.withNames(r, j)[0]
}

// jobID returns the job ID in the path. An ID that is not a UUID was never
// issued, so it is an unknown job.
func jobID(r *http.Request) (uuid.UUID, error) {
	return parseJobID(r.PathValue("id"))
}

// parseJobID parses a job ID as a request gives it, in the path or the
// body. An ID that is not a UUID was never issued: an unknown job.
func parseJobID(raw string) (uuid.UUID, error) {
	id, err := uuid.Parse(raw)
	if err != nil {
		return uuid.Nil, fmt.Errorf("%w: %q", jobs.ErrUnknownJob, raw)
	}
	return id, nil
}

// lastEventID returns the byte offset in the Last-Event-ID header, or -1,
// the oldest kept byte, when there is none.
func lastEventID(r *http.Request) (int64, error) {
	v := r.Header.Get("Last-Event-ID")
	if v == "" {
		return -1, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < 0 {
		return 0, invalidParameter("Last-Event-ID", v, "not a byte offset")
	}
	return n, nil
}

// listFilter decodes the query of GET /jobs. status and type may also be
// repeated, as URLSearchParams.append sends a list; project_id, sort,
// limit and cursor take one value.
func listFilter(r *http.Request) (jobs.ListFilter, error) {
	q := r.URL.Query()
	f := jobs.ListFilter{Sort: jobs.SortNewest, Limit: api.JobListDefaultLimit}
	for _, name := range []string{"project_id", "sort", "limit", "cursor"} {
		if v := q[name]; len(v) > 1 {
			return f, invalidParameter(name, strings.Join(v, ","), "given more than once")
		}
	}
	for _, s := range splitList(strings.Join(q["status"], ",")) {
		if !jobs.Status(s).Valid() {
			return f, invalidParameter("status", s, "not a job status")
		}
		f.Statuses = append(f.Statuses, jobs.Status(s))
	}
	for _, t := range splitList(strings.Join(q["type"], ",")) {
		if !jobs.Type(t).Valid() {
			return f, invalidParameter("type", t, "not a job type")
		}
		f.Types = append(f.Types, jobs.Type(t))
	}
	if v := q.Get("project_id"); v != "" {
		id, err := uuid.Parse(v)
		if err != nil {
			return f, invalidParameter("project_id", v, "not a UUID")
		}
		if id == uuid.Nil {
			return f, invalidParameter("project_id", v, "not a project ID")
		}
		f.ProjectID = id
	}
	if v := q.Get("sort"); v != "" {
		if !jobs.Sort(v).Valid() {
			return f, invalidParameter("sort", v, "use "+api.JobSortNewest+" or "+api.JobSortOldest)
		}
		f.Sort = jobs.Sort(v)
	}
	if v := q.Get("limit"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > api.JobListMaxLimit {
			return f, invalidParameter("limit", v, "the limit is 1 to "+strconv.Itoa(api.JobListMaxLimit))
		}
		f.Limit = n
	}
	if v := q.Get("cursor"); v != "" {
		after, err := decodeJobCursor(v, f.Sort)
		if err != nil {
			return f, err
		}
		f.After = after
	}
	return f, nil
}

// A cursor of GET /jobs is opaque to clients. It holds the sort it was
// issued for and the position, in submission order, of the last job of its
// page (jobs.Page.Next). It is not signed: a client that crafts one can
// only choose where a list it may read anyway starts.
type jobCursor struct {
	Sort     jobs.Sort `json:"s"`
	Position uint64    `json:"p"`
}

func encodeJobCursor(sort jobs.Sort, position uint64) string {
	if position == 0 {
		return ""
	}
	raw, _ := json.Marshal(jobCursor{Sort: sort, Position: position})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// decodeJobCursor returns the position in cursor, which must have been
// issued for sort.
func decodeJobCursor(cursor string, sort jobs.Sort) (uint64, error) {
	raw, err := base64.RawURLEncoding.DecodeString(cursor)
	var c jobCursor
	if err != nil || json.Unmarshal(raw, &c) != nil || !c.Sort.Valid() || c.Position == 0 {
		return 0, invalidParameter("cursor", cursor, "not a cursor this list issued")
	}
	if c.Sort != sort {
		return 0, invalidParameter("cursor", cursor, "issued for sort="+string(c.Sort)+": send the sort the cursor was issued for")
	}
	return c.Position, nil
}

// splitList splits a comma-separated query value, dropping empty items.
func splitList(v string) []string {
	var out []string
	for _, s := range strings.Split(v, ",") {
		if s = strings.TrimSpace(s); s != "" {
			out = append(out, s)
		}
	}
	return out
}

// listJobs godoc
//
//	@Summary		List jobs
//	@Description	Returns the jobs the serving process keeps, across every project, without their output, one page at a time. The filters combine; status and type take comma-separated lists, and may be repeated. An unknown status, type, project_id or sort value, a limit outside 1 to 500, a cursor this list did not issue or that was issued for the other sort, or a project_id, sort, limit or cursor given more than once, is 422 invalid_parameter, not an empty list.
//	@Description
//	@Description	sort is newest (the default), the most recently created job first, or oldest, the earliest created first. Both follow the order the jobs were created in, which never changes for a job.
//	@Description
//	@Description	Paging: the first page is read without cursor. next_cursor asks for the page after it, and is empty on the last page; send it as cursor with the same filters and sort. A cursor is the position, in creation order, of the last job of its page, and the next page starts right after it, whatever happened in between: no job is listed on two pages, and no job is skipped because another job started, finished, was cancelled, was dropped or was created. Each page shows its jobs as they are when it is read, so a job whose status changed between two pages is on its page only if it matches the status filter then, and a job dropped before its page is read is not on it. A job created after the first page was read is not on a later page with sort newest (read the first page again to see it), and is on the last pages with sort oldest. A cursor stays valid for as long as the process runs.
//	@Description
//	@Description	Jobs live in the memory of the serving process. It keeps every pending and running job, the latest finished job of each type for each project, and the 200 most recently finished others. When the process exits, all of its jobs are gone.
//	@Tags			jobs
//	@Produce		json
//	@Security		SessionToken
//	@Param			status		query		string	false	"Comma-separated statuses, and may be repeated: pending, running, completed, failed, cancelled"
//	@Param			type		query		string	false	"Comma-separated types, and may be repeated: create, create_version, install, uninstall, delete_files, publish, unpublish, registry_import, server_import, push, pull, rebase, reset_to_server"
//	@Param			project_id	query		string	false	"Only the jobs of this project"																format(uuid)
//	@Param			sort		query		string	false	"newest: the most recently created job first; oldest: the earliest created first"	Enums(newest, oldest)	default(newest)
//	@Param			limit		query		int		false	"The most jobs on the page"																	minimum(1)				maximum(500)	default(100)
//	@Param			cursor		query		string	false	"Where the page starts: the next_cursor of the page before. Not given for the first page"
//	@Success		200			{object}	api.JobList
//	@Failure		401			{object}	api.ErrorResponse
//	@Failure		403			{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		422			{object}	api.ErrorResponse	"invalid_parameter"
//	@Router			/jobs [get]
func (s *server) listJobs(w http.ResponseWriter, r *http.Request) error {
	f, err := listFilter(r)
	if err != nil {
		return err
	}
	page := s.opts.Jobs.ListPage(f)
	writeJSON(w, http.StatusOK, api.JobList{
		Jobs:       s.withNames(r, page.Jobs...),
		NextCursor: encodeJobCursor(f.Sort, page.Next),
	})
	return nil
}

// getJob godoc
//
//	@Summary		Get a job
//	@Description	Returns the job's status and times. The client computes the duration from started_at and finished_at.
//	@Description
//	@Description	Jobs live in the memory of the serving process. It keeps every pending and running job, the latest finished job of each type for each project, and the 200 most recently finished others. When the process exits, all of its jobs are gone. A job ID from before a restart, or of a job dropped since, returns 404 unknown_job.
//	@Tags			jobs
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Job ID"	format(uuid)
//	@Success		200	{object}	api.Job
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"unknown_job"
//	@Router			/jobs/{id} [get]
func (s *server) getJob(w http.ResponseWriter, r *http.Request) error {
	id, err := jobID(r)
	if err != nil {
		return err
	}
	j, err := s.opts.Jobs.Get(id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, s.withName(r, j))
	return nil
}

// cancelJob godoc
//
//	@Summary		Cancel a job
//	@Description	Cancels the job and returns it as it is after the call. A pending job ends as cancelled. A running job has its work stopped and may still be running in the response; it ends as cancelled. A finished job is returned unchanged. A file removal job cannot be cancelled while it is active: 409 not_cancellable.
//	@Description
//	@Description	Jobs live in the memory of the serving process. It keeps every pending and running job, the latest finished job of each type for each project, and the 200 most recently finished others. When the process exits, all of its jobs are gone. A job ID from before a restart, or of a job dropped since, returns 404 unknown_job.
//	@Tags			jobs
//	@Produce		json
//	@Security		SessionToken
//	@Param			id	path		string	true	"Job ID"	format(uuid)
//	@Success		200	{object}	api.Job
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"unknown_job"
//	@Failure		409	{object}	api.ErrorResponse	"not_cancellable; details carry job_id and type"
//	@Router			/jobs/{id}/cancel [post]
func (s *server) cancelJob(w http.ResponseWriter, r *http.Request) error {
	id, err := jobID(r)
	if err != nil {
		return err
	}
	if err := s.opts.Jobs.Cancel(r.Context(), id); err != nil {
		return err
	}
	j, err := s.opts.Jobs.Get(id)
	if err != nil {
		return err
	}
	writeJSON(w, http.StatusOK, s.withName(r, j))
	return nil
}

// jobLogs godoc
//
//	@Summary		Get a job's output
//	@Description	Returns the output the job has kept so far, as plain text: the last 1 MiB it wrote. Use it to download the log, as <project>-<type>-<short job ID>.log in Content-Disposition (job-<type>-<short job ID>.log when the project is gone); GET /jobs/{id}/logs/stream follows a running job. In the desktop app, POST /desktop/save-file saves it through the native dialog instead.
//	@Description
//	@Description	Jobs live in the memory of the serving process. It keeps every pending and running job, the latest finished job of each type for each project, and the 200 most recently finished others. When the process exits, all of its jobs are gone. A job ID from before a restart, or of a job dropped since, returns 404 unknown_job.
//	@Tags			jobs
//	@Produce		plain
//	@Security		SessionToken
//	@Param			id	path		string	true	"Job ID"	format(uuid)
//	@Success		200	{string}	string				"The kept output"
//	@Header			200	{string}	Content-Disposition	"attachment; filename=<project>-<type>-<short job ID>.log"
//	@Failure		401	{object}	api.ErrorResponse
//	@Failure		403	{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404	{object}	api.ErrorResponse	"unknown_job"
//	@Router			/jobs/{id}/logs [get]
func (s *server) jobLogs(w http.ResponseWriter, r *http.Request) error {
	id, err := jobID(r)
	if err != nil {
		return err
	}
	j, err := s.opts.Jobs.Get(id)
	if err != nil {
		return err
	}
	data, err := s.opts.Jobs.Logs(id)
	if err != nil {
		return err
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition", mime.FormatMediaType("attachment",
		map[string]string{"filename": apiconv.JobLogName(j, s.projectName(r.Context(), j.ProjectID))}))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
	return nil
}

// streamJobLogs godoc
//
//	@Summary		Follow a job's output
//	@Description	Streams the job's output as server-sent events: the kept output first, then new output as the job writes it. Several clients can follow one job. Following a finished job sends its kept output and then done.
//	@Description
//	@Description	Events:
//	@Description	- log: a chunk of output. The data is the text as a JSON string, which keeps carriage returns. A chunk never ends inside a UTF-8 character; bytes that are not UTF-8 arrive as U+FFFD. The event id is the byte offset after the chunk.
//	@Description	- skipped: the reader fell behind the output the job keeps (its last 1 MiB). The data is the number of bytes dropped.
//	@Description	- done: the job finished. The data is the final Job as JSON, and the server then closes the stream. A client must stop following on done (EventSource.close()); a reconnect gets done again.
//	@Description
//	@Description	A request with Last-Event-ID continues after that byte offset, so a reconnecting client receives no byte twice. A request without it starts from the oldest kept output, so a client that reconnects without it must replace the output it shows, not append to it.
//	@Description
//	@Description	Jobs live in the memory of the serving process. It keeps every pending and running job, the latest finished job of each type for each project, and the 200 most recently finished others. When the process exits, all of its jobs are gone. A job ID from before a restart, or of a job dropped since, returns 404 unknown_job.
//	@Tags			jobs
//	@Produce		text/event-stream
//	@Security		SessionToken
//	@Param			id				path		string	true	"Job ID"	format(uuid)
//	@Param			Last-Event-ID	header		int		false	"The id of the last event received: the byte offset to continue after"
//	@Success		200				{string}	string	"An event stream"
//	@Failure		401				{object}	api.ErrorResponse
//	@Failure		403				{object}	api.ErrorResponse	"forbidden_host, or forbidden_origin for a request from a page that is not allowed"
//	@Failure		404				{object}	api.ErrorResponse	"unknown_job"
//	@Failure		422				{object}	api.ErrorResponse	"invalid_parameter"
//	@Router			/jobs/{id}/logs/stream [get]
func (s *server) streamJobLogs(w http.ResponseWriter, r *http.Request) error {
	id, err := jobID(r)
	if err != nil {
		return err
	}
	if _, err := s.opts.Jobs.Get(id); err != nil {
		return err
	}
	off, err := lastEventID(r)
	if err != nil {
		return err
	}
	es := startEventStream(w)
	if r.Method == http.MethodHead {
		return nil
	}
	final, err := s.opts.Jobs.FollowLogsFrom(r.Context(), id, off, es.chunk)
	if err != nil {
		// The response has started, so the error cannot be sent: the stream
		// closes. Either the client went away, or the runner dropped the job,
		// which the client's reconnect gets as 404 unknown_job.
		return nil
	}
	// At shutdown the owner cancels its requests once its jobs have ended,
	// so r's context is usually done by now. The name is read without that
	// cancel, or done would go out without project_name.
	es.done(s.withName(r.WithContext(context.WithoutCancel(r.Context())), final))
	return nil
}
