package server

import (
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// readServerProjectPage reads one page of GET /server/projects with query.
func readServerProjectPage(t *testing.T, h http.Handler, query url.Values) api.ServerProjectList {
	t.Helper()
	rec := do(h, http.MethodGet, api.Prefix+"/server/projects?"+query.Encode())
	var body struct {
		Projects   []api.ServerProject `json:"projects"`
		NextCursor *string             `json:"next_cursor"`
	}
	if rec.Code != http.StatusOK || json.Unmarshal(rec.Body.Bytes(), &body) != nil || body.Projects == nil || body.NextCursor == nil {
		t.Fatalf("GET /server/projects?%s = %d %s, want projects and next_cursor", query.Encode(), rec.Code, rec.Body)
	}
	return api.ServerProjectList{Projects: body.Projects, NextCursor: *body.NextCursor}
}

// readServerProjectNames reads every page of GET /server/projects with
// query, and returns the names and the number of pages.
func readServerProjectNames(t *testing.T, h http.Handler, query url.Values) ([]string, int) {
	t.Helper()
	q := url.Values{}
	for k, v := range query {
		q[k] = slices.Clone(v)
	}
	var got []string
	for pages := 1; ; pages++ {
		page := readServerProjectPage(t, h, q)
		for _, p := range page.Projects {
			got = append(got, p.Name)
		}
		if page.NextCursor == "" {
			return got, pages
		}
		q.Set("cursor", page.NextCursor)
	}
}

// GET /server/projects pages this machine's copy as GET /jobs pages: in
// each sort, a page at a time, with next_cursor empty on the last page, a
// search kept across pages, and a refresh between two pages neither
// repeating nor skipping a project. Its parameters are refused as GET
// /jobs refuses them.
func TestServerProjectListPages(t *testing.T) {
	srv := startRealServer(t)
	token := srv.Token("alice")
	meet(t, srv, token)
	alice := realUser(t, srv, "alice")
	// Names are lowercase on the server, so "E" below tests the case of the
	// search. Pushed in this order, an hour apart, so pushed_newest is the
	// reverse.
	pushed := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	for i, name := range []string{"beta", "alpha", "delta", "charlie", "echo", "foxtrot"} {
		id := serverProject(t, srv, name, alice, 1)
		at := pushed.Add(time.Duration(i) * time.Hour)
		if err := srv.DB.Exec("UPDATE project_versions SET pushed_at = ? WHERE project_id = ?", at, id).Error; err != nil {
			t.Fatal(err)
		}
	}

	e := newServerProjectsEnv(t, blockingPixi{})
	h := e.h
	if rec := postJSON(h, "/api/v1/server/connect", `{"url":"`+srv.URL+`","token":"`+token+`"}`); rec.Code != http.StatusOK {
		t.Fatalf("connect = %d %s", rec.Code, rec.Body)
	}

	byName := []string{"alpha", "beta", "charlie", "delta", "echo", "foxtrot"}
	byNameDesc := slices.Clone(byName)
	slices.Reverse(byNameDesc)
	for _, tt := range []struct {
		sort string
		want []string
	}{
		{"", byName},
		{"name_asc", byName},
		{"name_desc", byNameDesc},
		{"pushed_newest", []string{"foxtrot", "echo", "charlie", "delta", "alpha", "beta"}},
		{"pushed_oldest", []string{"beta", "alpha", "delta", "charlie", "echo", "foxtrot"}},
	} {
		q := url.Values{"limit": {"4"}}
		if tt.sort != "" {
			q.Set("sort", tt.sort)
		}
		e.gate.offline(func() {
			got, pages := readServerProjectNames(t, h, q)
			if !slices.Equal(got, tt.want) || pages != 2 {
				t.Errorf("sort %q = %v in %d pages, want %v in 2", tt.sort, got, pages, tt.want)
			}
			// One page at a time.
			q.Set("limit", "1")
			if got, pages := readServerProjectNames(t, h, q); !slices.Equal(got, tt.want) || pages != len(tt.want) {
				t.Errorf("sort %q by one = %v in %d pages", tt.sort, got, pages)
			}
		})
	}

	// The search is kept on every page.
	e.gate.offline(func() {
		got, pages := readServerProjectNames(t, h, url.Values{"search": {"E"}, "limit": {"2"}})
		if want := []string{"beta", "charlie", "delta", "echo"}; !slices.Equal(got, want) || pages != 2 {
			t.Errorf("search E = %v in %d pages, want %v in 2", got, pages, want)
		}
	})

	// A refresh between two pages that removes a project already listed
	// and adds one before and one after the cursor: the next page starts
	// right after the cursor's project.
	first := readServerProjectPage(t, h, url.Values{"limit": {"2"}})
	if names := []string{first.Projects[0].Name, first.Projects[1].Name}; !slices.Equal(names, []string{"alpha", "beta"}) {
		t.Fatalf("first page = %v", names)
	}
	if err := srv.DB.Exec("DELETE FROM projects WHERE name = ?", "alpha").Error; err != nil {
		t.Fatal(err)
	}
	serverProject(t, srv, "aardvark", alice, 1)
	serverProject(t, srv, "bravo", alice, 1)
	if rec := do(h, http.MethodPost, api.Prefix+"/server/projects/refresh"); rec.Code != http.StatusOK {
		t.Fatalf("refresh = %d %s", rec.Code, rec.Body)
	}
	got, _ := readServerProjectNames(t, h, url.Values{"limit": {"2"}, "cursor": {first.NextCursor}})
	if want := []string{"bravo", "charlie", "delta", "echo", "foxtrot"}; !slices.Equal(got, want) {
		t.Errorf("after the refresh = %v, want %v", got, want)
	}

	// The refresh answers the first page, with the cursor of the next.
	refreshed := decodeResponse[api.ServerProjectList](t, do(h, http.MethodPost, api.Prefix+"/server/projects/refresh"), http.StatusOK)
	if len(refreshed.Projects) != 7 || refreshed.NextCursor != "" {
		t.Errorf("refresh = %d projects, next_cursor %q", len(refreshed.Projects), refreshed.NextCursor)
	}

	// Refused as GET /jobs refuses.
	newest := readServerProjectPage(t, h, url.Values{"sort": {"pushed_newest"}, "limit": {"1"}})
	foreign := base64.RawURLEncoding.EncodeToString([]byte(`{"s":"newest","p":42}`))
	for _, q := range []string{
		"sort=newest",
		"limit=0",
		"limit=501",
		"limit=x",
		"cursor=not-a-cursor",
		"cursor=" + foreign,
		"cursor=" + newest.NextCursor,
		"sort=name_asc&cursor=" + newest.NextCursor,
		"search=a&search=b",
		"sort=name_asc&sort=name_desc",
		"limit=1&limit=2",
		"cursor=" + first.NextCursor + "&cursor=" + first.NextCursor,
	} {
		wantError(t, do(h, http.MethodGet, api.Prefix+"/server/projects?"+q), http.StatusUnprocessableEntity, api.CodeInvalidParameter)
	}
	// The cursor of another sort says which sort it was issued for.
	rec := do(h, http.MethodGet, api.Prefix+"/server/projects?cursor="+newest.NextCursor)
	if body := rec.Body.String(); !strings.Contains(body, "issued for sort=pushed_newest") {
		t.Errorf("cursor of another sort = %s", body)
	}
}
