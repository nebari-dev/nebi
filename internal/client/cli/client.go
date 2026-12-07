// Package cli holds the client CLI's shared pieces. Wait follows a job to
// its end, in this process's runner or behind an owner's client API, and
// Client is the small client of the job endpoints it needs (issue #681).
//
// The package reads the client API's contract from internal/client/api. It
// must not import the API's server (internal/client/server), the
// composition roots and their startup (boot, web, desktop), the UI
// (internal/client/ui) or Wails, in its non-test files: that would link
// them into the CLI. TestImports checks it.
package cli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// Client calls the job endpoints of an owner's client API.
type Client struct {
	baseURL string
	token   string
	http    *http.Client
}

// NewClient returns a client for the API at baseURL, such as
// "http://127.0.0.1:8460", authenticated with the session token from
// owner.json. A nil httpClient means http.DefaultClient.
func NewClient(baseURL, token string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	return &Client{baseURL: strings.TrimSuffix(baseURL, "/"), token: token, http: httpClient}
}

// APIError is an error response of the client API. It matches, with
// errors.Is, the runner error the server maps to its code (see
// codeErrors), so a caller handles it like the error the runner returns in
// this process.
type APIError struct {
	Status int
	Code   string
	// Message is the server's message, which is the text of the error the
	// handler returned.
	Message string
	// Details carries the error's extra data, such as job IDs.
	Details map[string]any
}

func (e *APIError) Error() string { return e.Message }

// codeErrors maps the codes of the job errors to the runner errors the
// server's error table maps to them. It holds the codes of the routes
// Client calls: a route added to Client adds its codes here.
var codeErrors = map[string]error{
	api.CodeUnknownJob: jobs.ErrUnknownJob,
}

// Is reports whether target is the runner error for e's code.
func (e *APIError) Is(target error) bool {
	err, ok := codeErrors[e.Code]
	return ok && err == target
}

func (c *Client) do(ctx context.Context, method, path string, header http.Header) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+api.Prefix+path, nil)
	if err != nil {
		return nil, err
	}
	for k, v := range header {
		req.Header[k] = v
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode >= 400 {
		defer resp.Body.Close()
		var body api.ErrorResponse
		if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&body); err != nil || body.Error.Code == "" {
			return nil, &APIError{Status: resp.StatusCode, Message: resp.Status}
		}
		return nil, &APIError{Status: resp.StatusCode, Code: body.Error.Code, Message: body.Error.Message, Details: body.Error.Details}
	}
	return resp, nil
}

// ErrOwnerUnreachable: FollowJobLogs lost the owner's log stream and could
// not reconnect, as when the owner exits. Its jobs end with it.
var ErrOwnerUnreachable = errors.New("lost the connection to the nebi app that runs the job")

// errStreamEnded: the stream closed before its done event.
var errStreamEnded = errors.New("the log stream ended before the job finished")

// retryableError marks a failure of the connection, not of the job or the
// API: FollowJobLogs reconnects after it.
type retryableError struct{ err error }

func (e retryableError) Error() string { return e.err.Error() }
func (e retryableError) Unwrap() error { return e.err }

// Reconnect limits of FollowJobLogs.
const (
	// maxIdleReconnects is how many connections in a row may deliver
	// nothing and still be followed by a reconnect: FollowJobLogs gives up
	// when maxIdleReconnects+1 connections in a row have delivered nothing.
	maxIdleReconnects = 3
	// reconnectDelay is the wait before a reconnect, multiplied by the
	// number of connections in a row that have delivered nothing. The
	// reconnect after a connection that delivered output is immediate, and
	// the ones after it wait 250, 500 and 750 ms.
	reconnectDelay = 250 * time.Millisecond
)

// FollowJobLogs follows the job's log stream from byte offset off (negative
// for the oldest kept output) and calls fn with each chunk, like
// jobs.Memory.FollowLogsFrom. When the connection fails or the stream
// closes before the job finishes, it reconnects from the last offset it
// received, so fn gets no byte twice. After maxIdleReconnects+1 connections
// in a row that deliver nothing, which is 1.5 s of waiting, or when a
// reconnect is refused its token, as when another owner has started in its
// place, it returns ErrOwnerUnreachable. It returns ErrOwnerUnreachable
// too, not ctx's error, when ctx ends while it waits to reconnect: the
// connection was lost before ctx ended. It returns the final job.
func (c *Client) FollowJobLogs(ctx context.Context, id uuid.UUID, off int64, fn func(jobs.LogChunk) error) (api.Job, error) {
	idle := 0
	for reconnect := false; ; reconnect = true {
		final, next, err := c.followOnce(ctx, id, off, fn)
		var apiErr *APIError
		if reconnect && errors.As(err, &apiErr) && apiErr.Status == http.StatusUnauthorized {
			return api.Job{}, fmt.Errorf("%w: %w", ErrOwnerUnreachable, err)
		}
		var retry retryableError
		if err == nil || !errors.As(err, &retry) {
			return final, err
		}
		if next != off {
			idle = 0
		} else if idle++; idle > maxIdleReconnects {
			return api.Job{}, fmt.Errorf("%w: %w", ErrOwnerUnreachable, err)
		}
		off = next
		select {
		case <-time.After(time.Duration(idle) * reconnectDelay):
		case <-ctx.Done():
			// The connection is lost and no reconnect has shown that the
			// owner is still there. A caller that takes ctx's error for a
			// follow that worked until it was stopped, as Wait does to
			// report a detach, would say the job keeps running.
			return api.Job{}, fmt.Errorf("%w: %w", ErrOwnerUnreachable, err)
		}
	}
}

// followOnce reads one connection of the stream. It returns the offset
// after the last chunk it delivered. A failed connection, or a stream that
// ends before its done event, is a retryableError.
func (c *Client) followOnce(ctx context.Context, id uuid.UUID, off int64, fn func(jobs.LogChunk) error) (api.Job, int64, error) {
	header := http.Header{"Accept": {"text/event-stream"}}
	if off >= 0 {
		header.Set("Last-Event-ID", strconv.FormatInt(off, 10))
	}
	resp, err := c.do(ctx, http.MethodGet, "/jobs/"+id.String()+"/logs/stream", header)
	var apiErr *APIError
	switch {
	case err != nil && ctx.Err() != nil:
		return api.Job{}, off, ctx.Err()
	case errors.As(err, &apiErr):
		return api.Job{}, off, err
	case err != nil:
		return api.Job{}, off, retryableError{err}
	}
	defer resp.Body.Close()

	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 64*1024), 16<<20)
	var name, eventID string
	var data []string
	for sc.Scan() {
		line := sc.Text()
		if line != "" {
			field, value, _ := strings.Cut(line, ":")
			value = strings.TrimPrefix(value, " ")
			switch field {
			case "event":
				name = value
			case "data":
				data = append(data, value)
			case "id":
				eventID = value
			}
			continue
		}
		next := off
		if eventID != "" {
			n, err := strconv.ParseInt(eventID, 10, 64)
			if err != nil {
				return api.Job{}, off, fmt.Errorf("event id %q is not an offset", eventID)
			}
			next = n
		}
		payload := strings.Join(data, "\n")
		switch name {
		case "log":
			var text string
			if err := json.Unmarshal([]byte(payload), &text); err != nil {
				return api.Job{}, off, fmt.Errorf("decoding a log event: %w", err)
			}
			if err := fn(jobs.LogChunk{Data: []byte(text), Next: next}); err != nil {
				return api.Job{}, off, err
			}
			off = next
		case "skipped":
			n, err := strconv.ParseInt(payload, 10, 64)
			if err != nil {
				return api.Job{}, off, fmt.Errorf("decoding a skipped event: %w", err)
			}
			if err := fn(jobs.LogChunk{Skipped: n, Next: next}); err != nil {
				return api.Job{}, off, err
			}
			off = next
		case "done":
			var j api.Job
			if err := json.Unmarshal([]byte(payload), &j); err != nil {
				return api.Job{}, off, fmt.Errorf("decoding the done event: %w", err)
			}
			return j, off, nil
		}
		name, eventID, data = "", "", nil
	}
	if err := ctx.Err(); err != nil {
		return api.Job{}, off, err
	}
	if err := sc.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return api.Job{}, off, fmt.Errorf("reading the log stream: %w", err)
		}
		return api.Job{}, off, retryableError{fmt.Errorf("reading the log stream: %w", err)}
	}
	return api.Job{}, off, retryableError{errStreamEnded}
}
