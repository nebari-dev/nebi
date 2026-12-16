package server

import (
	"slices"
	"testing"
	"time"
)

// pageProjects sorts, starts after a position, whether or not a project
// is still there, and says where the next page starts.
func TestPageProjects(t *testing.T) {
	at := func(h int) time.Time { return time.Date(2026, 12, 1, h, 0, 0, 0, time.UTC) }
	rows := func() []ServerProject {
		return []ServerProject{
			{ID: "4", Name: "delta", LatestPushedAt: at(9)},
			{ID: "1", Name: "alpha", LatestPushedAt: at(11)},
			{ID: "3", Name: "charlie"},
			{ID: "2", Name: "Beta", LatestPushedAt: at(10)},
			{ID: "5", Name: "beta", LatestPushedAt: at(10)},
		}
	}
	ids := func(rs []ServerProject) []string {
		out := make([]string, len(rs))
		for i, r := range rs {
			out[i] = r.ID
		}
		return out
	}

	for _, tt := range []struct {
		sort ServerProjectSort
		want []string
	}{
		// Names ignoring case, then IDs.
		{"", []string{"1", "2", "5", "3", "4"}},
		{SortNameAsc, []string{"1", "2", "5", "3", "4"}},
		{SortNameDesc, []string{"4", "3", "2", "5", "1"}},
		// A project with no push time is last both ways; a tie goes by ID.
		{SortPushedNewest, []string{"1", "2", "5", "4", "3"}},
		{SortPushedOldest, []string{"4", "2", "5", "1", "3"}},
	} {
		all, next := pageProjects(rows(), ListServerProjectsOptions{Sort: tt.sort})
		if !slices.Equal(ids(all), tt.want) || next != nil {
			t.Errorf("sort %q = %v next %v, want %v", tt.sort, ids(all), next, tt.want)
		}
		// Two at a time, each page after the last one's position.
		var got []string
		opts := ListServerProjectsOptions{Sort: tt.sort, Limit: 2}
		for pages := 0; pages < 10; pages++ {
			page, next := pageProjects(rows(), opts)
			got = append(got, ids(page)...)
			if next == nil {
				break
			}
			if *next != positionOf(page[len(page)-1]) {
				t.Errorf("sort %q next = %+v, want the last project's position", tt.sort, *next)
			}
			opts.After = next
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("sort %q by two = %v, want %v", tt.sort, got, tt.want)
		}
	}

	// After a position whose project is gone: the page starts where it was.
	gone := ServerProjectPosition{Name: "bz", ID: "9"}
	page, next := pageProjects(rows(), ListServerProjectsOptions{After: &gone, Limit: 5})
	if want := []string{"3", "4"}; !slices.Equal(ids(page), want) || next != nil {
		t.Errorf("after a gone project = %v next %v, want %v", ids(page), next, want)
	}
	// A full last page has no next.
	if _, next := pageProjects(rows(), ListServerProjectsOptions{Limit: 5}); next != nil {
		t.Errorf("a page of exactly the rest has next %+v", next)
	}
}
