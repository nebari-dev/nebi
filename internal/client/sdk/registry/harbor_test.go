package registry

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// fakeHarbor serves what harborRepositories uses of Harbor: the bearer
// challenge on /v2/, and the repository listings of its API with page,
// page_size, sort=name and the q filters name=~X (contains) and name=[X~]
// (from X on).
type fakeHarbor struct {
	t     *testing.T
	url   string
	repos []string
	// user and pass are the credentials the API takes; empty takes any.
	user, pass string
	// status, when set, answers every API request.
	status int
	// ignorePage serves the first page whatever page is asked for.
	ignorePage bool

	mu    sync.Mutex
	pings int
	auths []string
}

func newFakeHarbor(t *testing.T, repos ...string) *fakeHarbor {
	t.Helper()
	h := &fakeHarbor{t: t, repos: repos}
	srv := httptest.NewServer(http.HandlerFunc(h.serve))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

func (h *fakeHarbor) serve(w http.ResponseWriter, req *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if req.URL.Path == "/v2/" {
		h.pings++
		w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/service/token",service="harbor-registry"`, h.url))
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	h.auths = append(h.auths, req.Header.Get("Authorization"))
	if h.status != 0 {
		w.WriteHeader(h.status)
		return
	}
	if user, pass, _ := req.BasicAuth(); h.user != "" && (user != h.user || pass != h.pass) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	var names []string
	switch project, ok := strings.CutPrefix(req.URL.Path, "/api/v2.0/projects/"); {
	case req.URL.Path == "/api/v2.0/repositories":
		names = slices.Clone(h.repos)
	case ok && strings.HasSuffix(project, "/repositories"):
		project = strings.TrimSuffix(project, "/repositories")
		for _, name := range h.repos {
			if strings.HasPrefix(name, project+"/") {
				names = append(names, name)
			}
		}
		if names == nil {
			w.WriteHeader(http.StatusNotFound)
			fmt.Fprintf(w, `{"errors":[{"code":"NOT_FOUND","message":"project %s not found"}]}`, project)
			return
		}
	default:
		w.WriteHeader(http.StatusNotFound)
		return
	}
	q := req.URL.Query()
	if q.Get("sort") != "name" {
		h.t.Errorf("listing without sort=name: %s", req.URL)
	}
	if filters := q.Get("q"); filters != "" {
		for _, f := range strings.Split(filters, ",") {
			switch {
			case strings.HasPrefix(f, "name=~"):
				names = slices.DeleteFunc(names, func(n string) bool { return !strings.Contains(n, f[len("name=~"):]) })
			case strings.HasPrefix(f, "name=[") && strings.HasSuffix(f, "~]"):
				from := f[len("name=[") : len(f)-len("~]")]
				names = slices.DeleteFunc(names, func(n string) bool { return n < from })
			default:
				h.t.Errorf("unknown filter %q", f)
			}
		}
	}
	slices.Sort(names)
	page, _ := strconv.Atoi(q.Get("page"))
	size, _ := strconv.Atoi(q.Get("page_size"))
	if page < 1 || size < 1 || size > harborPageSize {
		h.t.Errorf("page %q, page_size %q", q.Get("page"), q.Get("page_size"))
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	if h.ignorePage {
		page = 1
	}
	start := min((page-1)*size, len(names))
	type entry struct {
		Name string `json:"name"`
	}
	out := []entry{}
	for _, n := range names[start:min(start+size, len(names))] {
		out = append(out, entry{n})
	}
	_ = json.NewEncoder(w).Encode(out)
}

func (h *fakeHarbor) open(t *testing.T, user, pass string) *ociRegistry {
	t.Helper()
	cfg := RegistryConfig{Kind: KindOCI, Host: strings.TrimPrefix(h.url, "http://"), PlainHTTP: true, Username: user, Secret: pass}
	b, err := newOCIRegistry(cfg, &http.Client{})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// harborList lists namespace's repositories through b, in pages of limit.
func harborList(t *testing.T, b *ociRegistry, namespace string, limit int) []string {
	t.Helper()
	return listAll(t, limit, func(p Page) ([]string, string, error) {
		return b.ListRepositories(context.Background(), namespace, p)
	})
}

// A Harbor registry's repositories are listed through Harbor's API, by
// project, in name order, with the last name as the cursor.
func TestHarborListRepositories(t *testing.T) {
	var team []string
	for i := range 230 {
		team = append(team, fmt.Sprintf("team/env-%03d", i))
	}
	sub := []string{"team/sub/a", "team/sub/b", "team/sub/c"}
	repos := slices.Concat(team, sub, []string{"team/sub-x/a", "team/subway", "other/env", "teamx/env"})
	h := newFakeHarbor(t, repos...)
	h.user, h.pass = "u", "p"
	b := h.open(t, "u", "p")

	wantAll := slices.Sorted(slices.Values(slices.Concat(team, sub, []string{"team/sub-x/a", "team/subway"})))
	for _, limit := range []int{3, 7, 100, 101, 1001} {
		if got := harborList(t, b, "team", limit); !slices.Equal(got, wantAll) {
			t.Errorf("limit %d: listed %d names, want %d", limit, len(got), len(wantAll))
		}
	}
	if got := harborList(t, b, "team/sub", 2); !slices.Equal(got, sub) {
		t.Errorf("team/sub: %q; want %q", got, sub)
	}
	if got := harborList(t, b, "", 50); !slices.Equal(got, slices.Sorted(slices.Values(repos))) {
		t.Errorf("no namespace: %d names, want %d", len(got), len(repos))
	}
	if got := harborList(t, b, "missing", 10); len(got) != 0 {
		t.Errorf("a project that does not exist: %q; want an empty listing", got)
	}
	if _, _, err := b.ListRepositories(context.Background(), "team", Page{After: "team/x~]"}); err == nil {
		t.Error("a cursor that is not a repository name was put in the query")
	}

	h.mu.Lock()
	defer h.mu.Unlock()
	// One value is one session: Harbor is recognised once.
	if h.pings != 1 {
		t.Errorf("GET /v2/ %d times, want once", h.pings)
	}
	for _, a := range h.auths {
		if a == "" {
			t.Fatal("an API request went without the credentials")
		}
	}
}

// What Harbor's API refuses maps to the errors of every other request, and
// anonymous access sends no credentials.
func TestHarborListRepositoriesErrors(t *testing.T) {
	h := newFakeHarbor(t, "team/env")
	h.user, h.pass = "u", "right"
	_, _, err := h.open(t, "u", "wrong").ListRepositories(context.Background(), "team", Page{})
	wantErr(t, "wrong credentials", err, ErrAuthFailed)

	for status, want := range map[int]error{
		http.StatusForbidden:          ErrDenied,
		http.StatusUnauthorized:       ErrAuthFailed,
		http.StatusServiceUnavailable: ErrUnreachable,
		http.StatusTooManyRequests:    ErrUnreachable,
	} {
		h := newFakeHarbor(t, "team/env")
		h.status = status
		_, _, err := h.open(t, "u", "p").ListRepositories(context.Background(), "team", Page{})
		wantErr(t, fmt.Sprintf("status %d", status), err, want)
	}

	anon := newFakeHarbor(t, "team/env")
	got, _, err := anon.open(t, "", "").ListRepositories(context.Background(), "team", Page{})
	if err != nil || !slices.Equal(got, []string{"team/env"}) {
		t.Errorf("anonymous: %q, %v", got, err)
	}
	for _, a := range anon.auths {
		if a != "" {
			t.Errorf("anonymous request sent Authorization %q", a)
		}
	}

	// An API that ignores page is not followed for ever.
	loop := newFakeHarbor(t)
	for i := range 300 {
		loop.repos = append(loop.repos, fmt.Sprintf("team/env-%03d", i))
	}
	loop.ignorePage = true
	if _, _, err := loop.open(t, "", "").ListRepositories(context.Background(), "team", Page{Limit: 250}); err == nil {
		t.Error("a repeated page was taken for the next one")
	}
}
