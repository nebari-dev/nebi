package jobs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"
)

func TestList(t *testing.T) {
	m := newRunner(t, Options{MaxRunning: 1})
	p1, p2 := uuid.New(), uuid.New()

	completed := mustSubmit(t, m, p1, TypeCreate, noop)
	mustWait(t, m, completed.ID)
	failed := mustSubmit(t, m, p2, TypeInstall, func(context.Context, io.Writer) error { return errors.New("boom") })
	mustWait(t, m, failed.ID)
	g := newGate()
	running := mustSubmit(t, m, p1, TypeInstall, g.body)
	g.waitStarted(t)
	pending := mustSubmit(t, m, p2, TypeUninstall, noop)
	t.Cleanup(g.open)

	tests := []struct {
		name   string
		filter ListFilter
		want   []*Job
	}{
		{"all, newest first", ListFilter{}, []*Job{pending, running, failed, completed}},
		{"one status", ListFilter{Statuses: []Status{StatusRunning}}, []*Job{running}},
		{"several statuses", ListFilter{Statuses: []Status{StatusCompleted, StatusFailed}}, []*Job{failed, completed}},
		{"one type", ListFilter{Types: []Type{TypeInstall}}, []*Job{running, failed}},
		{"several types", ListFilter{Types: []Type{TypeCreate, TypeUninstall}}, []*Job{pending, completed}},
		{"project", ListFilter{ProjectID: p1}, []*Job{running, completed}},
		{"combined", ListFilter{ProjectID: p2, Types: []Type{TypeInstall, TypeUninstall}, Statuses: []Status{StatusPending}}, []*Job{pending}},
		{"limit", ListFilter{Limit: 2}, []*Job{pending, running}},
		{"limit above count", ListFilter{Limit: 10}, []*Job{pending, running, failed, completed}},
		{"no match", ListFilter{ProjectID: uuid.New()}, nil},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := m.List(tt.filter)
			if got == nil {
				t.Fatal("List returned nil, want an empty slice")
			}
			want := make([]uuid.UUID, len(tt.want))
			for i, j := range tt.want {
				want[i] = j.ID
			}
			if !slices.Equal(ids(got), want) {
				t.Fatalf("List(%+v) = %v, want %v", tt.filter, ids(got), want)
			}
		})
	}

	// List returns snapshots with the current status.
	got := m.List(ListFilter{Statuses: []Status{StatusFailed}})
	if len(got) != 1 || got[0].Error != "boom" {
		t.Fatalf("failed job snapshot: %+v", got)
	}
}

// ListPage pages in submission order, newest or oldest first: each page
// starts right after the last job of the page before, and the last page
// says so with Next 0.
func TestListPage(t *testing.T) {
	m := newRunner(t, Options{})
	var submitted []uuid.UUID // oldest first
	for range 5 {
		j := mustSubmit(t, m, uuid.New(), TypeInstall, noop)
		mustWait(t, m, j.ID)
		submitted = append(submitted, j.ID)
	}
	newest := slices.Clone(submitted)
	slices.Reverse(newest)

	for _, tt := range []struct {
		sort Sort
		want []uuid.UUID
	}{{"", newest}, {SortNewest, newest}, {SortOldest, submitted}} {
		var got []uuid.UUID
		f := ListFilter{Sort: tt.sort, Limit: 2}
		for pages := 1; ; pages++ {
			page := m.ListPage(f)
			got = append(got, ids(page.Jobs)...)
			if page.Next == 0 {
				if pages != 3 {
					t.Errorf("sort %q: %d pages, want 3", tt.sort, pages)
				}
				break
			}
			f.After = page.Next
		}
		if !slices.Equal(got, tt.want) {
			t.Errorf("sort %q: paged %v, want %v", tt.sort, got, tt.want)
		}
	}

	// A page exactly as long as the rest is the last one.
	if page := m.ListPage(ListFilter{Limit: 5}); len(page.Jobs) != 5 || page.Next != 0 {
		t.Errorf("a full last page: %d jobs, next %d", len(page.Jobs), page.Next)
	}
	if !SortNewest.Valid() || !SortOldest.Valid() || Sort("").Valid() || Sort("status").Valid() || len(Sorts()) != 2 {
		t.Errorf("Sorts() = %v", Sorts())
	}
}

// A cursor stays right between two pages while jobs start, finish, are
// submitted and are dropped: no job is repeated or skipped.
func TestListPageStableWhileJobsChange(t *testing.T) {
	for _, sort := range Sorts() {
		t.Run(string(sort), func(t *testing.T) {
			m := newRunner(t, Options{MaxRunning: 1, KeepFinished: 1})
			// Finished jobs of deleted projects, of which only the most
			// recent is kept, and pending jobs behind a running one.
			gone := uuid.New()
			first := mustSubmit(t, m, gone, TypeDeleteFiles, noop)
			mustWait(t, m, first.ID)
			if err := m.ProjectDeleted(context.Background(), gone); err != nil {
				t.Fatal(err)
			}
			g := newGate()
			running := mustSubmit(t, m, uuid.New(), TypeInstall, g.body)
			g.waitStarted(t)
			var pending []*Job
			for range 4 {
				pending = append(pending, mustSubmit(t, m, uuid.New(), TypeInstall, noop))
			}

			page := m.ListPage(ListFilter{Sort: sort, Limit: 3})
			seen := ids(page.Jobs)

			// Between the pages every pending job runs and finishes, a new
			// job is submitted, and the first job is dropped by a newer
			// finished job of a deleted project.
			g.open()
			for _, j := range pending {
				mustWait(t, m, j.ID)
			}
			gone2 := uuid.New()
			late := mustSubmit(t, m, gone2, TypeDeleteFiles, noop)
			mustWait(t, m, late.ID)
			if err := m.ProjectDeleted(context.Background(), gone2); err != nil {
				t.Fatal(err)
			}
			if _, err := m.Get(first.ID); !errors.Is(err, ErrUnknownJob) {
				t.Fatalf("the first job is still kept: %v", err)
			}

			rest := m.ListPage(ListFilter{Sort: sort, After: page.Next})
			if rest.Next != 0 {
				t.Fatalf("the rest has a next page: %d", rest.Next)
			}
			all := append(seen, ids(rest.Jobs)...)

			var want []uuid.UUID
			switch sort {
			case SortNewest:
				// The first page: the three newest when it was read. The late
				// job is newer than the cursor, and the first job is gone.
				want = []uuid.UUID{pending[3].ID, pending[2].ID, pending[1].ID, pending[0].ID, running.ID}
			case SortOldest:
				// The first page holds the first job, read before it was
				// dropped; the late job comes last.
				want = []uuid.UUID{first.ID, running.ID, pending[0].ID, pending[1].ID, pending[2].ID, pending[3].ID, late.ID}
			}
			if !slices.Equal(all, want) {
				t.Fatalf("paged %v, want %v", all, want)
			}
			// Each job is listed as it is when its page is read.
			for _, j := range rest.Jobs {
				if j.Active() {
					t.Errorf("job %s is listed %s after it finished", j.ID, j.Status)
				}
			}
		})
	}
}

// Filters apply with a cursor: a page holds the matching jobs after it.
func TestListPageFiltersWithCursor(t *testing.T) {
	m := newRunner(t, Options{})
	p := uuid.New()
	var installs []uuid.UUID // newest first
	for range 4 {
		other := mustSubmit(t, m, uuid.New(), TypeUninstall, noop)
		mustWait(t, m, other.ID)
		j := mustSubmit(t, m, p, TypeInstall, noop)
		mustWait(t, m, j.ID)
		installs = append([]uuid.UUID{j.ID}, installs...)
	}
	for _, f := range []ListFilter{
		{Types: []Type{TypeInstall}, Limit: 3},
		{ProjectID: p, Limit: 3},
		{Statuses: []Status{StatusCompleted}, Types: []Type{TypeInstall}, ProjectID: p, Limit: 3},
	} {
		page := m.ListPage(f)
		if !slices.Equal(ids(page.Jobs), installs[:3]) || page.Next == 0 {
			t.Fatalf("%+v: first page %v next %d", f, ids(page.Jobs), page.Next)
		}
		f.After = page.Next
		if rest := m.ListPage(f); !slices.Equal(ids(rest.Jobs), installs[3:]) || rest.Next != 0 {
			t.Fatalf("%+v: second page %v next %d", f, ids(rest.Jobs), rest.Next)
		}
	}
}

func TestListLeavesOutDroppedJobs(t *testing.T) {
	m := newRunner(t, Options{KeepFinished: 1})
	// Jobs of deleted projects are not pinned, so only the most recently
	// finished one is kept.
	var last *Job
	for range 3 {
		p := uuid.New()
		last = mustSubmit(t, m, p, TypeDeleteFiles, noop)
		mustWait(t, m, last.ID)
		if err := m.ProjectDeleted(context.Background(), p); err != nil {
			t.Fatal(err)
		}
	}
	if got := ids(m.List(ListFilter{})); !slices.Equal(got, []uuid.UUID{last.ID}) {
		t.Fatalf("List = %v, want only %v", got, last.ID)
	}
}

func TestStatusAndTypeValid(t *testing.T) {
	for _, s := range Statuses() {
		if !s.Valid() {
			t.Errorf("%q.Valid() = false", s)
		}
	}
	for _, typ := range Types() {
		if !typ.Valid() {
			t.Errorf("%q.Valid() = false", typ)
		}
	}
	if len(Statuses()) != 5 || len(Types()) != 13 {
		t.Errorf("Statuses() = %v, Types() = %v", Statuses(), Types())
	}
	if Status("done").Valid() || Status("").Valid() {
		t.Error("an unknown status is valid")
	}
	if Type("rollback").Valid() || Type("").Valid() {
		t.Error("an unknown type is valid")
	}
}

// stepBody is a job body that writes each string sent on steps, and
// completes when steps is closed. It stops when cancelled, so a test that
// fails before closing steps does not hang the runner's Close.
func stepBody(steps <-chan string) Func {
	return func(ctx context.Context, log io.Writer) error {
		for {
			select {
			case s, ok := <-steps:
				if !ok {
					return nil
				}
				io.WriteString(log, s)
			case <-ctx.Done():
				return ctx.Err()
			}
		}
	}
}

// collector gathers the chunks FollowLogsFrom delivers and can stop the
// follow after a number of bytes.
type collector struct {
	data    bytes.Buffer
	skipped int64
	next    int64
	stopAt  int // stop once this many bytes arrived; 0 never stops
}

var errStop = errors.New("stop")

func (c *collector) chunk(ch LogChunk) error {
	if ch.Next < c.next {
		return errors.New("offset went backwards")
	}
	c.data.Write(ch.Data)
	c.skipped += ch.Skipped
	c.next = ch.Next
	if c.stopAt > 0 && c.data.Len() >= c.stopAt {
		return errStop
	}
	return nil
}

func TestFollowLogsFromResumesWithoutDuplicates(t *testing.T) {
	m := newRunner(t, Options{})
	steps := make(chan string)
	j := mustSubmit(t, m, uuid.New(), TypeInstall, stepBody(steps))

	// The first reader stops after "one\n", while the job is still writing.
	first := &collector{stopAt: 4}
	done := make(chan error, 1)
	go func() {
		_, err := m.FollowLogsFrom(context.Background(), j.ID, -1, first.chunk)
		done <- err
	}()
	steps <- "one\n"
	if err := recv(t, done); !errors.Is(err, errStop) {
		t.Fatalf("FollowLogsFrom = %v, want the callback's error", err)
	}
	if first.data.String() != "one\n" || first.next != 4 {
		t.Fatalf("first reader: %q next %d", first.data.String(), first.next)
	}

	// The job writes more before and while the second reader resumes.
	steps <- "two\n"
	second := &collector{next: first.next}
	result := make(chan Job, 1)
	go func() {
		final, err := m.FollowLogsFrom(context.Background(), j.ID, first.next, second.chunk)
		if err != nil {
			t.Errorf("FollowLogsFrom: %v", err)
		}
		result <- final
	}()
	steps <- "three\n"
	close(steps)
	final := recv(t, result)

	if got := first.data.String() + second.data.String(); got != "one\ntwo\nthree\n" {
		t.Fatalf("resumed output %q", got)
	}
	if second.skipped != 0 || second.next != int64(len("one\ntwo\nthree\n")) {
		t.Fatalf("second reader skipped %d, next %d", second.skipped, second.next)
	}
	if final.ID != j.ID || final.Status != StatusCompleted || final.FinishedAt == nil {
		t.Fatalf("final job %+v", final)
	}
}

func TestFollowLogsFromReportsSkippedOutput(t *testing.T) {
	const limit = 10
	m := newRunner(t, Options{LogLimit: limit})
	out := strings.Repeat("0123456789", 3)
	j := mustSubmit(t, m, uuid.New(), TypeInstall, func(_ context.Context, log io.Writer) error {
		io.WriteString(log, out)
		return errors.New("failed at the end")
	})
	mustWait(t, m, j.ID)

	tests := []struct {
		name        string
		off         int64
		wantData    string
		wantSkipped int64
	}{
		{"oldest kept", -1, out[20:], 0},
		{"from zero", 0, out[20:], 20},
		{"inside the kept output", 25, out[25:], 0},
		{"at the end", 30, "", 0},
		{"past the end", 99, "", 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			c := &collector{}
			final, err := m.FollowLogsFrom(waitCtx(t), j.ID, tt.off, c.chunk)
			if err != nil {
				t.Fatal(err)
			}
			if c.data.String() != tt.wantData || c.skipped != tt.wantSkipped {
				t.Fatalf("data %q skipped %d, want %q skipped %d", c.data.String(), c.skipped, tt.wantData, tt.wantSkipped)
			}
			if final.Status != StatusFailed || final.Error != "failed at the end" {
				t.Fatalf("final job %+v", final)
			}
		})
	}
}

func TestFollowLogsFromStopsWithContext(t *testing.T) {
	m := newRunner(t, Options{})
	g := newGate()
	j := mustSubmit(t, m, uuid.New(), TypeInstall, g.body)
	t.Cleanup(g.open)
	g.waitStarted(t)

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := m.FollowLogsFrom(ctx, j.ID, -1, (&collector{}).chunk)
		done <- err
	}()
	cancel()
	if err := recv(t, done); !errors.Is(err, context.Canceled) {
		t.Fatalf("FollowLogsFrom = %v, want context.Canceled", err)
	}
}

// A follower whose context ends as the job ends still gets the rest of the
// output and the final job. That is the order at shutdown: the owner
// cancels its requests once its jobs have ended.
func TestFollowLogsFromFinishedJobWinsOverContext(t *testing.T) {
	m := newRunner(t, Options{})
	type result struct {
		job Job
		err error
	}
	// The job's end and the context's end are both ready when the follower
	// next waits, and a select picks between them at random: repeat, so
	// that a follower that can pick the context is caught.
	for range 20 {
		steps := make(chan string)
		j := mustSubmit(t, m, uuid.New(), TypeInstall, stepBody(steps))
		ctx, cancel := context.WithCancel(context.Background())
		var got bytes.Buffer
		first := true
		done := make(chan result, 1)
		go func() {
			final, err := m.FollowLogsFrom(ctx, j.ID, -1, func(c LogChunk) error {
				got.Write(c.Data)
				if !first {
					return nil
				}
				first = false
				// While the follower is in its callback, the job writes its
				// last output and ends, and then the context ends.
				steps <- "two\n"
				close(steps)
				if _, err := m.Wait(context.Background(), j.ID); err != nil {
					return err
				}
				cancel()
				return nil
			})
			done <- result{final, err}
		}()
		steps <- "one\n"
		r := recv(t, done)
		cancel()
		if r.err != nil {
			t.Fatalf("FollowLogsFrom = %v, want the final job", r.err)
		}
		if got.String() != "one\ntwo\n" || r.job.ID != j.ID || r.job.Status != StatusCompleted {
			t.Fatalf("output %q, final job %+v", got.String(), r.job)
		}
	}
}

func TestFollowLogsFromUnknownJob(t *testing.T) {
	m := newRunner(t, Options{})
	_, err := m.FollowLogsFrom(waitCtx(t), uuid.New(), -1, (&collector{}).chunk)
	if !errors.Is(err, ErrUnknownJob) {
		t.Fatalf("FollowLogsFrom = %v, want ErrUnknownJob", err)
	}
}
