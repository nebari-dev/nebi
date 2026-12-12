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
