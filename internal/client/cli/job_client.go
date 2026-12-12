package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// ListJobs calls GET /jobs with the filter f. Each status and type goes
// as a parameter of its own.
func (c *Client) ListJobs(ctx context.Context, f jobs.ListFilter) ([]api.Job, error) {
	q := url.Values{}
	for _, s := range f.Statuses {
		q.Add("status", string(s))
	}
	for _, t := range f.Types {
		q.Add("type", string(t))
	}
	if f.ProjectID != uuid.Nil {
		q.Set("project_id", f.ProjectID.String())
	}
	if f.Limit > 0 {
		q.Set("limit", strconv.Itoa(f.Limit))
	}

	path := "/jobs"
	if len(q) > 0 {
		path += "?" + q.Encode()
	}

	var out api.JobList
	_, err := c.doJSON(ctx, http.MethodGet, path, nil, &out)
	return out.Jobs, err
}

// GetJob calls GET /jobs/{id}.
func (c *Client) GetJob(ctx context.Context, id uuid.UUID) (api.Job, error) {
	var out api.Job
	_, err := c.doJSON(ctx, http.MethodGet, "/jobs/"+id.String(), nil, &out)
	return out, err
}

// JobLogs calls GET /jobs/{id}/logs and returns the job's kept output.
func (c *Client) JobLogs(ctx context.Context, id uuid.UUID) ([]byte, error) {
	resp, err := c.do(ctx, http.MethodGet, "/jobs/"+id.String()+"/logs", http.Header{"Accept": {"text/plain"}}, nil)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	data, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("reading the output of job %s: %w", id, err)
	}
	return data, nil
}

// CancelJob calls POST /jobs/{id}/cancel and returns the job as it is
// after the call.
func (c *Client) CancelJob(ctx context.Context, id uuid.UUID) (api.Job, error) {
	var out api.Job
	_, err := c.doJSON(ctx, http.MethodPost, "/jobs/"+id.String()+"/cancel", nil, &out)
	return out, err
}
