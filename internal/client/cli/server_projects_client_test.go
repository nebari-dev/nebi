package cli

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// The routed path reads every page of GET /server/projects, keeping the
// search, after both a list and a refresh, and returns one list with no
// next_cursor.
func TestClientReadsEveryServerProjectPage(t *testing.T) {
	var mu sync.Mutex
	var requests []string
	pages := map[string]api.ServerProjectList{
		"":   {Projects: []api.ServerProject{{Name: "a"}, {Name: "b"}}, NextCursor: "c1"},
		"c1": {Projects: []api.ServerProject{{Name: "c"}}, NextCursor: "c2"},
		"c2": {Projects: []api.ServerProject{{Name: "d"}}},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		requests = append(requests, r.Method+" "+r.URL.RequestURI())
		mu.Unlock()
		q := r.URL.Query()
		if r.Method == http.MethodGet && q.Get("limit") != "500" {
			http.Error(w, "limit", http.StatusBadRequest)
			return
		}
		page, ok := pages[q.Get("cursor")]
		if !ok {
			http.Error(w, "cursor", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(page)
	}))
	t.Cleanup(srv.Close)
	c := NewClient(srv.URL, "token", srv.Client())

	names := func(l api.ServerProjectList) []string {
		out := []string{}
		for _, p := range l.Projects {
			out = append(out, p.Name)
		}
		return out
	}
	want := []string{"a", "b", "c", "d"}

	list, err := c.ListServerProjects(context.Background(), "x y")
	if err != nil || !slices.Equal(names(list), want) || list.NextCursor != "" {
		t.Fatalf("list = %v %q, %v", names(list), list.NextCursor, err)
	}
	refreshed, err := c.RefreshServerProjects(context.Background())
	if err != nil || !slices.Equal(names(refreshed), want) || refreshed.NextCursor != "" {
		t.Fatalf("refresh = %v %q, %v", names(refreshed), refreshed.NextCursor, err)
	}

	wantRequests := []string{
		"GET " + api.Prefix + "/server/projects?limit=500&search=x+y",
		"GET " + api.Prefix + "/server/projects?cursor=c1&limit=500&search=x+y",
		"GET " + api.Prefix + "/server/projects?cursor=c2&limit=500&search=x+y",
		"POST " + api.Prefix + "/server/projects/refresh",
		"GET " + api.Prefix + "/server/projects?cursor=c1&limit=500",
		"GET " + api.Prefix + "/server/projects?cursor=c2&limit=500",
	}
	if !slices.Equal(requests, wantRequests) {
		t.Errorf("requests =\n%s\nwant\n%s", strings.Join(requests, "\n"), strings.Join(wantRequests, "\n"))
	}
}
