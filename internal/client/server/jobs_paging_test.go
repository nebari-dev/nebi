package server

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/api/openapi"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// listPage reads one page of GET /jobs with query.
func listPage(t *testing.T, h http.Handler, query url.Values) api.JobList {
	t.Helper()
	rec := do(h, http.MethodGet, api.Prefix+"/jobs?"+query.Encode())
	var body struct {
		Jobs       []api.Job `json:"jobs"`
		NextCursor *string   `json:"next_cursor"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Jobs == nil || body.NextCursor == nil {
		t.Fatalf("GET /jobs?%s = %d %s, want jobs and next_cursor", query.Encode(), rec.Code, rec.Body)
	}
	return api.JobList{Jobs: body.Jobs, NextCursor: *body.NextCursor}
}

// listAll reads every page of GET /jobs with query, and returns the IDs and
// the number of pages.
func listAll(t *testing.T, h http.Handler, query url.Values) ([]string, int) {
	t.Helper()
	q := url.Values{}
	for k, v := range query {
		q[k] = slices.Clone(v)
	}
	var got []string
	for pages := 1; ; pages++ {
		page := listPage(t, h, q)
		for _, j := range page.Jobs {
			got = append(got, j.ID)
		}
		if page.NextCursor == "" {
			return got, pages
		}
		q.Set("cursor", page.NextCursor)
	}
}

func submitDone(t *testing.T, e jobEnv, projectID uuid.UUID, typ jobs.Type) string {
	t.Helper()
	j := e.submit(t, projectID, typ, func(context.Context, io.Writer) error { return nil })
	e.wait(t, j.ID)
	return j.ID.String()
}

// GET /jobs pages through more jobs than one page, in either sort, with
// next_cursor empty on the last page, and 100 jobs on a page by default.
func TestListJobsPages(t *testing.T) {
	e := newJobEnv(t)
	var oldest []string
	for range 101 {
		// Each job is the latest of its project, so the runner keeps all.
		oldest = append(oldest, submitDone(t, e, uuid.New(), jobs.TypeInstall))
	}
	newest := slices.Clone(oldest)
	slices.Reverse(newest)

	first := listPage(t, e.h, url.Values{})
	if len(first.Jobs) != api.JobListDefaultLimit || first.NextCursor == "" {
		t.Fatalf("the first page without a limit has %d jobs and next_cursor %q, want %d and a cursor",
			len(first.Jobs), first.NextCursor, api.JobListDefaultLimit)
	}

	for _, tt := range []struct {
		query url.Values
		want  []string
		pages int
	}{
		{url.Values{}, newest, 2},
		{url.Values{"limit": {"40"}}, newest, 3},
		{url.Values{"limit": {"40"}, "sort": {"newest"}}, newest, 3},
		{url.Values{"limit": {"40"}, "sort": {"oldest"}}, oldest, 3},
		{url.Values{"limit": {"101"}, "sort": {"oldest"}}, oldest, 1},
		{url.Values{"limit": {"500"}}, newest, 1},
	} {
		got, pages := listAll(t, e.h, tt.query)
		if !slices.Equal(got, tt.want) || pages != tt.pages {
			t.Errorf("%s: %d jobs in %d pages, want %d in %d, in order", tt.query.Encode(), len(got), pages, len(tt.want), tt.pages)
		}
	}
}

// Jobs that start and finish between two pages, and a job submitted
// between them, neither repeat nor skip a job: the cursor is a position
// in submission order. A page lists each job as it is when it is read.
func TestListJobsPagesWhileJobsFinish(t *testing.T) {
	for _, sort := range []string{api.JobSortNewest, api.JobSortOldest} {
		t.Run(sort, func(t *testing.T) {
			e := newJobEnvWith(t, jobs.Options{MaxRunning: 1})
			h := newHold()
			held := e.submit(t, uuid.New(), jobs.TypeInstall, h.body)
			h.waitStarted(t)
			var pending []jobs.Job
			for range 3 {
				pending = append(pending, e.submit(t, uuid.New(), jobs.TypeInstall, func(context.Context, io.Writer) error { return nil }))
			}

			page := listPage(t, e.h, url.Values{"sort": {sort}, "limit": {"2"}})
			close(h.release)
			for _, j := range pending {
				e.wait(t, j.ID)
			}
			late := submitDone(t, e, uuid.New(), jobs.TypeUninstall)

			rest, _ := listAll(t, e.h, url.Values{"sort": {sort}, "limit": {"2"}, "cursor": {page.NextCursor}})
			got := append([]string{page.Jobs[0].ID, page.Jobs[1].ID}, rest...)
			want := []string{held.ID.String(), pending[0].ID.String(), pending[1].ID.String(), pending[2].ID.String(), late}
			if sort == api.JobSortNewest {
				// The late job is newer than the first page: not on a later one.
				want = []string{pending[2].ID.String(), pending[1].ID.String(), pending[0].ID.String(), held.ID.String()}
			}
			if !slices.Equal(got, want) {
				t.Fatalf("paged %v, want %v", got, want)
			}
			for _, j := range page.Jobs {
				if j.Status != string(jobs.StatusRunning) && j.Status != string(jobs.StatusPending) {
					t.Errorf("the first page lists %s as %s, want it as it was", j.ID, j.Status)
				}
			}
		})
	}
}

// Every filter applies with a cursor: the page after it holds the jobs
// that match.
func TestListJobsFiltersWithCursor(t *testing.T) {
	e := newJobEnv(t)
	p := uuid.New()
	var installs []string // newest first
	for range 3 {
		submitDone(t, e, uuid.New(), jobs.TypeUninstall)
		installs = append([]string{submitDone(t, e, p, jobs.TypeInstall)}, installs...)
	}
	for _, query := range []url.Values{
		{"type": {"install"}},
		{"project_id": {p.String()}},
		{"status": {"completed"}, "type": {"install"}},
		{"status": {"completed"}, "type": {"install,create"}, "project_id": {p.String()}},
	} {
		query.Set("limit", "2")
		got, pages := listAll(t, e.h, query)
		if !slices.Equal(got, installs) || pages != 2 {
			t.Errorf("%s: %v in %d pages, want %v in 2", query.Encode(), got, pages, installs)
		}
		query.Set("sort", "oldest")
		got, _ = listAll(t, e.h, query)
		want := slices.Clone(installs)
		slices.Reverse(want)
		if !slices.Equal(got, want) {
			t.Errorf("%s: %v, want %v", query.Encode(), got, want)
		}
	}
	// A filter that matches nothing after the cursor gives an empty last
	// page.
	page := listPage(t, e.h, url.Values{"limit": {"1"}, "type": {"uninstall"}})
	rest := listPage(t, e.h, url.Values{"limit": {"5"}, "type": {"install"}, "status": {"failed"}, "cursor": {page.NextCursor}})
	if len(rest.Jobs) != 0 || rest.NextCursor != "" {
		t.Errorf("an empty page: %+v", rest)
	}
}

func TestListJobsRefusesBadPaging(t *testing.T) {
	e := newJobEnv(t)
	for range 3 {
		submitDone(t, e, uuid.New(), jobs.TypeInstall)
	}
	newestCursor := listPage(t, e.h, url.Values{"limit": {"1"}}).NextCursor
	oldestCursor := listPage(t, e.h, url.Values{"limit": {"1"}, "sort": {"oldest"}}).NextCursor
	crafted := func(body string) string { return base64.RawURLEncoding.EncodeToString([]byte(body)) }

	for _, tt := range []struct{ query, param, value string }{
		{"sort=bogus", "sort", "bogus"},
		{"sort=status", "sort", "status"},
		{"sort=newest&sort=oldest", "sort", "newest,oldest"},
		{"limit=0", "limit", "0"},
		{"limit=501", "limit", "501"},
		{"limit=-1", "limit", "-1"},
		{"cursor=nope!", "cursor", "nope!"},
		{"cursor=" + crafted(`{"s":"newest","p":0}`), "cursor", crafted(`{"s":"newest","p":0}`)},
		{"cursor=" + crafted(`{"s":"status","p":3}`), "cursor", crafted(`{"s":"status","p":3}`)},
		{"cursor=" + crafted(`[1]`), "cursor", crafted(`[1]`)},
		{"cursor=" + oldestCursor, "cursor", oldestCursor},
		{"sort=oldest&cursor=" + newestCursor, "cursor", newestCursor},
		{"cursor=" + newestCursor + "&cursor=" + newestCursor, "cursor", newestCursor + "," + newestCursor},
	} {
		t.Run(tt.query, func(t *testing.T) {
			body := wantError(t, do(e.h, http.MethodGet, api.Prefix+"/jobs?"+tt.query), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
			if body.Details["parameter"] != tt.param || body.Details["value"] != tt.value {
				t.Fatalf("error %+v, want parameter %s value %s", body, tt.param, tt.value)
			}
		})
	}
}

// The spec lists the sort values the runner has, and the API's names are
// the runner's.
func TestOpenAPISpecJobSorts(t *testing.T) {
	var spec struct {
		Paths map[string]map[string]struct {
			Parameters []struct {
				Name    string          `json:"name"`
				Enum    []string        `json:"enum"`
				Default json.RawMessage `json:"default"`
			} `json:"parameters"`
		} `json:"paths"`
	}
	if err := json.Unmarshal([]byte(openapi.SwaggerInfoclientapi.ReadDoc()), &spec); err != nil {
		t.Fatal(err)
	}
	var sorts []string
	for _, s := range jobs.Sorts() {
		sorts = append(sorts, string(s))
	}
	if !slices.Equal(sorts, []string{api.JobSortNewest, api.JobSortOldest}) {
		t.Fatalf("jobs.Sorts() %v, want the API's %s and %s", sorts, api.JobSortNewest, api.JobSortOldest)
	}
	for _, p := range spec.Paths["/jobs"]["get"].Parameters {
		if p.Name == "sort" {
			if !slices.Equal(p.Enum, sorts) || string(p.Default) != `"`+api.JobSortNewest+`"` {
				t.Fatalf("spec sort enum %v default %q, want %v default %s", p.Enum, p.Default, sorts, api.JobSortNewest)
			}
			return
		}
	}
	t.Fatal("the spec of GET /jobs has no sort parameter")
}
