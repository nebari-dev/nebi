package cli

import (
	"context"
	"io"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The client reads every page of GET /jobs: more jobs than the largest
// page come back whole, in either sort, and with a filter.
func TestClientListJobsReadsEveryPage(t *testing.T) {
	o := newOwner(t)
	total := api.JobListMaxLimit + 20
	var oldest []string
	var installs []string
	for i := range total {
		typ := jobs.TypeUninstall
		if i%2 == 0 {
			typ = jobs.TypeInstall
		}
		// Each job is the latest of its project, so the runner keeps all.
		j, err := o.runner.Submit(context.Background(), uuid.New(), typ, func(context.Context, io.Writer) error { return nil })
		if err != nil {
			t.Fatal(err)
		}
		if _, err := o.runner.Wait(t.Context(), j.ID); err != nil {
			t.Fatal(err)
		}
		oldest = append(oldest, j.ID.String())
		if typ == jobs.TypeInstall {
			installs = append(installs, j.ID.String())
		}
	}
	newest := slices.Clone(oldest)
	slices.Reverse(newest)

	c := o.client()
	for _, tt := range []struct {
		filter jobs.ListFilter
		want   []string
	}{
		{jobs.ListFilter{}, newest},
		{jobs.ListFilter{Sort: jobs.SortOldest}, oldest},
		{jobs.ListFilter{Sort: jobs.SortOldest, Types: []jobs.Type{jobs.TypeInstall}}, installs},
	} {
		list, err := c.ListJobs(t.Context(), tt.filter)
		if err != nil {
			t.Fatal(err)
		}
		if got := jobIDs(list); !slices.Equal(got, tt.want) {
			t.Errorf("ListJobs(%+v) = %d jobs, want %d in order", tt.filter, len(got), len(tt.want))
		}
	}
}
