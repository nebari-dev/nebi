// Package cli holds the client CLI: the nebi command and its project,
// registry and server commands, Wait, which follows a job to its end in
// this process's runner or behind an owner's client API (issue #681), and
// Client, the small client of the job, project, registry and server
// endpoints the commands need.
//
// The package reads the client API's contract from internal/client/api. It
// must not import the API's server (internal/client/server), the
// composition roots and their startup (boot, web, desktop), the UI
// (internal/client/ui) or Wails, in its non-test files: that would link
// them into the CLI. TestImports checks it.
package cli

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/secrets"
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

// codeErrors maps the codes of the job, project, registry and server
// connection errors to the runner and SDK errors the server's error table
// maps to them. A code that several SDKs share, such as not_found, matches
// each of their errors: the command that got it knows which resource it
// asked for. It holds the codes of the routes Client calls: a route added
// to Client adds its codes here. server_error names no typed error:
// APIError.As gives its *sdkserver.ServerError.
var codeErrors = map[string][]error{
	api.CodeUnknownJob:               {jobs.ErrUnknownJob},
	api.CodeNotCancellable:           {jobs.ErrNotCancellable},
	api.CodeNotFound:                 {local.ErrNotFound, registry.ErrNotFound, sdkserver.ErrLinkNotFound, sdkserver.ErrAccessNotFound},
	api.CodeInvalidName:              {local.ErrInvalidName},
	api.CodeNoPlatform:               {local.ErrNoPlatform},
	api.CodeInvalidManifest:          {local.ErrInvalidManifest, artifact.ErrInvalid},
	api.CodeInvalidTag:               {local.ErrInvalidTag},
	api.CodeInvalidPath:              {local.ErrInvalidPath},
	api.CodeNameTaken:                {local.ErrNameTaken, registry.ErrNameTaken},
	api.CodePathTaken:                {local.ErrPathTaken},
	api.CodePathNotEmpty:             {local.ErrPathNotEmpty},
	api.CodeProtectedPath:            {local.ErrProtectedPath},
	api.CodeProjectBusy:              {local.ErrProjectBusy},
	api.CodeNoVersions:               {local.ErrNoVersions},
	api.CodeWorkingCopyModified:      {local.ErrWorkingCopyModified},
	api.CodeWorkingCopyMissing:       {local.ErrWorkingCopyMissing},
	api.CodeNotInstalled:             {local.ErrNotInstalled},
	api.CodeOlderBase:                {local.ErrOlderBase},
	api.CodeTagExists:                {local.ErrTagExists, registry.ErrTagExists},
	api.CodeLockStale:                {local.ErrLockStale},
	api.CodeLockCheckFailed:          {local.ErrLockCheckFailed},
	api.CodeLockFailed:               {local.ErrLockFailed},
	api.CodeInstallFailed:            {local.ErrInstallFailed},
	api.CodeWorkingCopyChanged:       {local.ErrWorkingCopyChanged},
	api.CodeProjectRetired:           {jobs.ErrProjectRetired},
	api.CodeRunnerClosed:             {jobs.ErrClosed},
	api.CodeInvalidRegistry:          {registry.ErrInvalidRegistry},
	api.CodeSecretStoreUnavailable:   {secrets.ErrSecretStore},
	api.CodeSecretStoreNotConfigured: {secrets.ErrNoSecretStore},
	api.CodeSecretKeyInvalid:         {secrets.ErrSecretKey},
	api.CodeRegistryAuthFailed:       {registry.ErrAuthFailed},
	api.CodeRegistryUnreachable:      {registry.ErrUnreachable},
	api.CodeInvalidReference:         {registry.ErrInvalidReference},
	api.CodeAmbiguousVersion:         {local.ErrAmbiguousVersion},
	api.CodeInvalidRequest:           {local.ErrInvalidRequest},
	api.CodeInvalidTarget:            {registry.ErrInvalidTarget},
	api.CodeReferenceTaken:           {registry.ErrReferenceTaken},
	api.CodeAlreadyPublished:         {registry.ErrAlreadyPublished},
	api.CodeNotPublished:             {registry.ErrNotPublished},
	api.CodeRegistryRemoved:          {registry.ErrRegistryRemoved},
	api.CodeUnpublishUnsupported:     {registry.ErrUnpublishUnsupported},
	api.CodeInvalidLock:              {artifact.ErrInvalidLock},
	api.CodeUnsupportedLockVersion:   {artifact.ErrUnsupportedLockVersion},
	api.CodeFilesNotFetched:          {sdkserver.ErrFilesNotFetched},

	api.CodeAmbiguousRegistry: {registry.ErrAmbiguousRegistry},
	api.CodeReferenceNotFound: {registry.ErrReferenceNotFound},
	api.CodeRegistryDenied:    {registry.ErrDenied},
	api.CodeNotNebiBundle:     {registry.ErrNotNebiBundle},
	api.CodeBundleTooLarge:    {registry.ErrBundleTooLarge},
	api.CodeBundleCorrupt:     {registry.ErrBundleCorrupt},
	api.CodeBrowseUnsupported: {registry.ErrBrowseUnsupported},

	api.CodeNotConnected:           {sdkserver.ErrNotConnected},
	api.CodeInvalidServerURL:       {sdkserver.ErrInvalidURL},
	api.CodeServerUnreachable:      {sdkserver.ErrUnreachable},
	api.CodeUnsupportedServer:      {sdkserver.ErrUnsupportedServer},
	api.CodeServerAuthRequired:     {sdkserver.ErrAuthRequired},
	api.CodeServerAuthNotSupported: {sdkserver.ErrAuthNotSupported},
	api.CodeServerAuthFailed:       {sdkserver.ErrAuthFailed},
	api.CodeServerAuthExpired:      {sdkserver.ErrAuthExpired},
	api.CodeSignInNotFound:         {sdkserver.ErrSignInNotFound},
	api.CodeSignInDenied:           {sdkserver.ErrSignInDenied},
	api.CodeSignInExpired:          {sdkserver.ErrSignInExpired},
	api.CodeSignInApproved:         {sdkserver.ErrSignInApproved},

	// Syncing a project with the server, and deleting a version: the
	// routes of syncs_client.go, and the codes of their failed jobs.
	api.CodeNotLinked:         {sdkserver.ErrNotLinked},
	api.CodeNotLatest:         {sdkserver.ErrNotLatest},
	api.CodeDiverged:          {sdkserver.ErrDiverged},
	api.CodeTagConflict:       {sdkserver.ErrTagConflict},
	api.CodeNothingToPush:     {sdkserver.ErrNothingToPush},
	api.CodeNothingToRebase:   {sdkserver.ErrNothingToRebase},
	api.CodeVersionInstalled:  {local.ErrVersionInstalled},
	api.CodeVersionRejected:   {sdkserver.ErrVersionRejected, local.ErrVersionIDMismatch},
	api.CodeServerNameTaken:   {sdkserver.ErrServerNameTaken},
	api.CodeServerProjectGone: {sdkserver.ErrServerProjectGone},
	api.CodeServerDenied:      {sdkserver.ErrForbidden},
	api.CodeVersionServerOnly: {sdkserver.ErrVersionServerOnly},
	api.CodeConcurrentChange:  {sdkserver.ErrConcurrentChange, local.ErrTagChanged, local.ErrBaseNotLatest, local.ErrRebaseMismatch},
	api.CodeVersionOnServer:   {local.ErrVersionOnServer},
	api.CodeVersionPublished:  {local.ErrVersionPublished},
	api.CodeVersionNotHead:    {local.ErrVersionNotHead},
	api.CodeOnlyVersion:       {local.ErrOnlyVersion},
	// The server project list, the import from a server and the server
	// links (https://github.com/nebari-dev/nebi/issues/734).
	api.CodeServerProjectNotFound: {sdkserver.ErrServerProjectNotFound},
	// Access to a server project
	// (https://github.com/nebari-dev/nebi/issues/742).
	api.CodeForbidden:        {sdkserver.ErrAccessForbidden},
	api.CodeLastOwner:        {sdkserver.ErrLastOwner},
	api.CodeInvalidParameter: {sdkserver.ErrInvalidParameter},
}

// Is reports whether target is a runner or SDK error for e's code.
func (e *APIError) Is(target error) bool {
	return slices.Contains(codeErrors[e.Code], target)
}

// As sets target, a **sdkserver.ServerError, to the server's answer that
// the details of server_error and unsupported_server name, so a caller
// finds it with errors.As on either path. It reports false for any other
// target, and when the details name no answer.
func (e *APIError) As(target any) bool {
	t, ok := target.(**sdkserver.ServerError)
	if !ok || (e.Code != api.CodeServerError && e.Code != api.CodeUnsupportedServer) {
		return false
	}

	host, okHost := e.Details["host"].(string)
	status, okStatus := e.Details["status"].(float64)
	code, _ := e.Details["server_code"].(string)
	if !okHost || !okStatus {
		return false
	}

	*t = &sdkserver.ServerError{Host: host, Status: int(status), Code: code}

	return true
}

func (c *Client) do(ctx context.Context, method, path string, header http.Header, body io.Reader) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, method, c.baseURL+api.Prefix+path, body)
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

// doJSON sends in, when it is not nil, as the JSON body of the request and
// decodes the response into out, when it is not nil and the response has a
// body. It returns the response's status.
func (c *Client) doJSON(ctx context.Context, method, path string, in, out any) (int, error) {
	var body io.Reader
	header := http.Header{"Accept": {"application/json"}}
	if in != nil {
		data, err := json.Marshal(in)
		if err != nil {
			return 0, fmt.Errorf("encoding the request: %w", err)
		}
		body = bytes.NewReader(data)
		header.Set("Content-Type", "application/json")
	}
	resp, err := c.do(ctx, method, path, header, body)
	if err != nil {
		return 0, err
	}
	defer resp.Body.Close()
	if out != nil && resp.StatusCode != http.StatusNoContent {
		if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
			return resp.StatusCode, fmt.Errorf("decoding the response of %s %s: %w", method, path, err)
		}
	}
	return resp.StatusCode, nil
}

// Version calls GET /version.
func (c *Client) Version(ctx context.Context) (api.VersionResponse, error) {
	var out api.VersionResponse
	_, err := c.doJSON(ctx, http.MethodGet, "/version", nil, &out)
	return out, err
}

// CreateProject calls POST /projects.
func (c *Client) CreateProject(ctx context.Context, req api.CreateProjectRequest) (api.CreatedProject, error) {
	var out api.CreatedProject
	_, err := c.doJSON(ctx, http.MethodPost, "/projects", req, &out)
	return out, err
}

// ListProjects calls GET /projects.
func (c *Client) ListProjects(ctx context.Context) ([]api.ProjectSummary, error) {
	var out api.ProjectList
	_, err := c.doJSON(ctx, http.MethodGet, "/projects", nil, &out)
	return out.Projects, err
}

// GetProject calls GET /projects/{id}.
func (c *Client) GetProject(ctx context.Context, id uuid.UUID) (api.ProjectDetail, error) {
	var out api.ProjectDetail
	_, err := c.doJSON(ctx, http.MethodGet, "/projects/"+id.String(), nil, &out)
	return out, err
}

// RenameProject calls PATCH /projects/{id}.
func (c *Client) RenameProject(ctx context.Context, id uuid.UUID, name string) (api.Project, error) {
	var out api.Project
	_, err := c.doJSON(ctx, http.MethodPatch, "/projects/"+id.String(), api.RenameProjectRequest{Name: name}, &out)
	return out, err
}

// DeleteProject calls DELETE /projects/{id}. It returns the job that
// removes the files with deleteFiles, and nil without.
func (c *Client) DeleteProject(ctx context.Context, id uuid.UUID, deleteFiles bool) (*api.Job, error) {
	path := "/projects/" + id.String()
	if deleteFiles {
		path += "?delete_files=true"
	}
	var out api.JobResponse
	status, err := c.doJSON(ctx, http.MethodDelete, path, nil, &out)
	if err != nil || status == http.StatusNoContent {
		return nil, err
	}
	return &out.Job, nil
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
	resp, err := c.do(ctx, http.MethodGet, "/jobs/"+id.String()+"/logs/stream", header, nil)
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
