package server

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// getJobBody reads GET /jobs/{id} as the client API's job.
func getJobBody(t *testing.T, h http.Handler, id string) api.Job {
	t.Helper()
	rec := do(h, http.MethodGet, api.Prefix+"/jobs/"+id)
	if rec.Code != http.StatusOK {
		t.Fatalf("GET /jobs/%s: %d %s", id, rec.Code, rec.Body)
	}
	var j api.Job
	if err := json.Unmarshal(rec.Body.Bytes(), &j); err != nil {
		t.Fatal(err)
	}
	return j
}

// A failed job carries the code and the details of its error, as a request
// that failed the same way answers, through GET /jobs/{id}; a job whose
// error no mapping names carries none, and a completed job its result.
func TestJobErrorCodeAndDetails(t *testing.T) {
	t.Parallel()
	e := newJobEnv(t)
	p := e.createProject(t, "demo")
	id := strings.Repeat("c", 64)

	notLatest := e.submit(t, p.ID, jobs.TypePush, func(context.Context, io.Writer) error {
		return &sdkserver.NotLatestError{Host: "nebi.example", LatestVersionID: id, MissingCount: 2, Missing: []sdkserver.MissingVersion{
			{ServerVersion: sdkserver.ServerVersion{ID: id, Author: "bob", Description: "Added seaborn", PushedBy: "bob"}, Added: []string{"seaborn"}},
		}}
	})
	e.wait(t, notLatest.ID)
	j := getJobBody(t, e.h, notLatest.ID.String())
	if j.Status != string(jobs.StatusFailed) || j.ErrorCode != api.CodeNotLatest {
		t.Fatalf("not latest job: %+v", j)
	}
	if j.ErrorDetails["host"] != "nebi.example" || j.ErrorDetails["latest_version_id"] != id || j.ErrorDetails["missing_count"] != float64(2) {
		t.Errorf("details %v", j.ErrorDetails)
	}
	missing, _ := j.ErrorDetails["missing"].([]any)
	if len(missing) != 1 || missing[0].(map[string]any)["pushed_by"] != "bob" || !reflect.DeepEqual(missing[0].(map[string]any)["added"], []any{"seaborn"}) {
		t.Errorf("missing %v", j.ErrorDetails["missing"])
	}

	// The job's code is the one a request gets for the same error.
	published := e.submit(t, p.ID, jobs.TypeResetToServer, func(context.Context, io.Writer) error {
		return &local.VersionPublishedError{ProjectID: p.ID, VersionID: id}
	})
	e.wait(t, published.ID)
	if j := getJobBody(t, e.h, published.ID.String()); j.ErrorCode != api.CodeVersionPublished || j.ErrorDetails["version_id"] != id {
		t.Errorf("published job: %+v", j)
	}

	plain := e.submit(t, p.ID, jobs.TypePull, func(context.Context, io.Writer) error { return errors.New("boom") })
	e.wait(t, plain.ID)
	if j := getJobBody(t, e.h, plain.ID.String()); j.ErrorCode != "" || j.ErrorDetails != nil || j.Error != "boom" {
		t.Errorf("uncoded job: %+v", j)
	}

	rebased := e.submit(t, p.ID, jobs.TypeRebase, func(ctx context.Context, _ io.Writer) error {
		return jobs.ReportResult(ctx, sdkserver.RebaseResult{Rebased: []local.RebasedVersion{{OldID: id, NewID: strings.Repeat("d", 64)}}})
	})
	e.wait(t, rebased.ID)
	j = getJobBody(t, e.h, rebased.ID.String())
	if r := j.Result; r == nil || r.Rebase == nil || len(r.Rebase.Rebased) != 1 || r.Rebase.Rebased[0].OldID != id || r.Push != nil || j.ErrorCode != "" {
		t.Errorf("rebase job: %+v", j)
	}
}
