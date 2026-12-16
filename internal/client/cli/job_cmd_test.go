package cli

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// startGatedOwnerHelper starts the owner helper with a gatedPixi and
// returns its gate directory and a client of its API.
func startGatedOwnerHelper(t *testing.T, dataDir string) (gateDir string, c *Client) {
	t.Helper()

	gateDir = t.TempDir()
	startOwnerHelper(t, ownerHelperGateEnv+"="+gateDir)

	return gateDir, ownerClient(t, dataDir)
}

// ownerClient is a client of the API of the process that owns dataDir.
func ownerClient(t *testing.T, dataDir string) *Client {
	t.Helper()

	info, err := jobs.ReadOwner(dataDir)
	if err != nil {
		t.Fatal(err)
	}

	return NewClient("http://"+info.Address, info.Token, nil)
}

// hold makes the gatedPixi of a project wait (see gatedPixi).
func hold(t *testing.T, gateDir, name string) {
	t.Helper()

	if err := os.WriteFile(filepath.Join(gateDir, name), nil, 0o644); err != nil {
		t.Fatal(err)
	}
}

// release lets the gatedPixi of a project go on.
func release(t *testing.T, gateDir, name string) {
	t.Helper()

	if err := os.Remove(filepath.Join(gateDir, name)); err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
}

// waitJobStatus polls the job until it has the status.
func waitJobStatus(t *testing.T, c *Client, id string, status jobs.Status) api.Job {
	t.Helper()

	deadline := time.Now().Add(timeout)
	for {
		j, err := c.GetJob(t.Context(), uuid.MustParse(id))
		if err != nil {
			t.Fatal(err)
		}

		if j.Status == string(status) {
			return j
		}

		if time.Now().After(deadline) {
			t.Fatalf("job %s is %s, want %s", id, j.Status, status)
		}

		time.Sleep(10 * time.Millisecond)
	}
}

// createHeld creates a project through the owner's API whose create job
// waits at its gate, and returns the job once it runs.
func createHeld(t *testing.T, c *Client, gateDir, name string, status jobs.Status) api.Job {
	t.Helper()

	if status == jobs.StatusRunning {
		hold(t, gateDir, name)
	}

	out, err := c.CreateProject(t.Context(), api.CreateProjectRequest{
		Description: "First version",
		Name:        name, Spec: &api.ProjectSpec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
	})
	if err != nil {
		t.Fatal(err)
	}

	return waitJobStatus(t, c, out.Job.ID, status)
}

// listJobsJSON returns what job list --json prints for args.
func listJobsJSON(t *testing.T, args ...string) []api.Job {
	t.Helper()

	stdout, _ := mustRun(t, append([]string{"job", "list", "--json"}, args...)...)

	var list api.JobList
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		t.Fatalf("job list --json %v wrote %q: %v", args, stdout, err)
	}

	return list.Jobs
}

func jobIDs(list []api.Job) []string {
	ids := make([]string, len(list))
	for i, j := range list {
		ids[i] = j.ID
	}

	return ids
}

// TestJobCommandsNoOwner: with no nebi app running, the command takes the
// lock and its own runner is empty: list prints nothing, and show, logs
// and cancel fail with the message about how long jobs are kept.
func TestJobCommandsNoOwner(t *testing.T) {
	dataDir := setupCLI(t)
	createDemo(t, "demo")

	for _, args := range [][]string{{"job", "list"}, {"job", "list", "--project", "demo", "--status", "running"}} {
		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)
		if err != nil || stdout != "" || stderr != "" {
			t.Errorf("%v: stdout %q, stderr %q, error %v, want nothing", args, stdout, stderr, err)
		}
	}

	if got := listJobsJSON(t); got == nil || len(got) != 0 {
		t.Errorf("job list --json = %#v, want an empty list", got)
	}

	if stdout, _ := mustRun(t, "job", "list", "--json"); !strings.Contains(stdout, `"jobs": []`) {
		t.Errorf("job list --json wrote %q, want an empty array, not null", stdout)
	}

	id := uuid.NewString()
	for _, args := range [][]string{
		{"job", "show", id}, {"job", "logs", id}, {"job", "logs", "--follow", id}, {"job", "cancel", id},
	} {
		_, printed, err := runCLI(t, args...)
		if !errors.Is(err, jobs.ErrUnknownJob) {
			t.Errorf("%v: error %v, want ErrUnknownJob", args, err)

			continue
		}

		if !strings.Contains(err.Error(), "no nebi app is running, and a job is kept only while the process that ran it is alive") {
			t.Errorf("%v: error %q does not say how long jobs are kept", args, err)
		}

		if strings.Contains(printed, "Usage:") {
			t.Errorf("%v: not a usage error, but cobra printed:\n%s", args, printed)
		}
	}

	if _, _, err := runCLI(t, "job", "list", "--project", "nosuch"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("job list --project nosuch: error %v, want ErrNotFound", err)
	}

	// Every command released the lock.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatalf("the owner lock is still held after the commands: %v", err)
	}

	if err := owner.Release(); err != nil {
		t.Fatal(err)
	}
}

// TestJobCommandsRefuseBadInput: an unknown --status or --type, and a job
// ID that is not a UUID, fail before any request: the command does not
// take the lock or open the database.
func TestJobCommandsRefuseBadInput(t *testing.T) {
	dataDir := setupCLI(t)

	for _, tt := range []struct {
		args      []string
		want      string
		wantUsage bool
	}{
		{[]string{"job", "list", "--status", "bogus"}, `unknown --status "bogus": use one of pending, running, completed, failed, cancelled`, true},
		{[]string{"job", "list", "--status", "running,bogus"}, `unknown --status "bogus"`, true},
		{[]string{"job", "list", "--type", "install", "--type", "nope"}, `unknown --type "nope": use one of create, create_version, install`, true},
		{[]string{"job", "list", "--sort", "status"}, `unknown --sort "status": use one of newest, oldest`, true},
		{[]string{"job", "show", "abc"}, `job show failed: unknown job: "abc" is not a job ID`, false},
		{[]string{"job", "logs", "abc"}, `job logs failed: unknown job: "abc" is not a job ID`, false},
		{[]string{"job", "cancel", "abc"}, `job cancel failed: unknown job: "abc" is not a job ID`, false},
	} {
		_, printed, err := runCLI(t, tt.args...)
		if err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%v: error %v, want %q", tt.args, err, tt.want)
		}

		if got := strings.Contains(printed, "Usage:"); got != tt.wantUsage {
			t.Errorf("%v: usage printed = %v, want %v", tt.args, got, tt.wantUsage)
		}
	}

	if _, err := os.Stat(filepath.Join(dataDir, setup.DatabaseFile)); !os.IsNotExist(err) {
		t.Errorf("a job command with bad input opened the database: %v", err)
	}
}

// TestJobHelpExplainsLifetime: 'nebi job --help' says how long jobs are
// kept.
func TestJobHelpExplainsLifetime(t *testing.T) {
	setupCLI(t)

	_, printed, err := runCLI(t, "job", "--help")
	if err != nil {
		t.Fatal(err)
	}

	for _, want := range []string{
		"kept in the memory of the process that runs it",
		"the latest finished job of each type for each project, and the 200 most",
		"When the app exits",
		"With no nebi app running",
		"'nebi job list' then lists nothing",
	} {
		if !strings.Contains(strings.Join(strings.Fields(printed), " "), want) {
			t.Errorf("job --help lacks %q:\n%s", want, printed)
		}
	}
}

// TestJobCommandsRouted: while an app owns the database, every job command
// goes through its client API, in a second process: the filters alone and
// combined, show, logs, logs --follow with its exit codes and Ctrl-C, and
// cancel of pending, running, finished and non-cancellable jobs.
func TestJobCommandsRouted(t *testing.T) {
	dataDir := setupCLI(t)
	gateDir, c := startGatedOwnerHelper(t, dataDir)

	alpha := createDemo(t, "alpha")
	createDemo(t, "gamma")
	createDemo(t, "delme")
	mustRun(t, "project", "delete", "gamma", "--delete-files", "--force")

	all := listJobsJSON(t)
	if len(all) != 4 {
		t.Fatalf("jobs %+v, want the three create jobs and the removal", all)
	}

	removal, alphaCreate := all[0], all[3]
	if removal.Type != string(jobs.TypeDeleteFiles) || alphaCreate.ProjectName != "alpha" || alphaCreate.ProjectID != alpha.ID {
		t.Fatalf("jobs %+v, want the removal first and alpha's create last", all)
	}

	// Two held creates take both of the runner's slots, so the next job
	// waits.
	held1 := createHeld(t, c, gateDir, "held1", jobs.StatusRunning)
	held2 := createHeld(t, c, gateDir, "held2", jobs.StatusRunning)
	pending := createHeld(t, c, gateDir, "pend", jobs.StatusPending)

	t.Cleanup(func() {
		for _, name := range []string{"held1", "held2", "held3"} {
			release(t, gateDir, name)
		}
	})

	delme := showProject(t, "delme")
	removeJob, err := c.DeleteProject(t.Context(), uuid.MustParse(delme.ID), true)
	if err != nil || removeJob == nil {
		t.Fatalf("delete delme: %v, %v", removeJob, err)
	}

	waitJobStatus(t, c, removeJob.ID, jobs.StatusPending)

	// The table, newest first.
	stdout, _ := mustRun(t, "job", "list")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 9 || !strings.HasPrefix(lines[0], "ID") {
		t.Fatalf("job list wrote %q, want a header and eight jobs", stdout)
	}

	for i, id := range []string{removeJob.ID, pending.ID, held2.ID, held1.ID} {
		if !strings.HasPrefix(lines[i+1], id) {
			t.Errorf("job list line %d is %q, want job %s", i+1, lines[i+1], id)
		}
	}

	wantContains(t, "job list", lines[4], "create", "running", "held1")

	for _, tt := range []struct {
		args []string
		want []string
	}{
		{[]string{"--status", "running"}, []string{held2.ID, held1.ID}},
		{[]string{"--status", "pending"}, []string{removeJob.ID, pending.ID}},
		{[]string{"--type", "delete_files"}, []string{removeJob.ID, removal.ID}},
		{[]string{"--project", "alpha"}, []string{alphaCreate.ID}},
		{[]string{"--status", "pending", "--type", "create"}, []string{pending.ID}},
		{[]string{"--status", "running,pending", "--type", "create", "--project", "held1"}, []string{held1.ID}},
		{[]string{"--status", "completed", "--type", "install"}, []string{}},
	} {
		if got := jobIDs(listJobsJSON(t, tt.args...)); !slices.Equal(got, tt.want) {
			t.Errorf("job list %v = %v, want %v", tt.args, got, tt.want)
		}
	}

	if _, _, err := runCLI(t, "job", "list", "--project", "nosuch"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("job list --project nosuch: error %v, want ErrNotFound", err)
	}

	// --sort oldest is the same list the other way round, also filtered.
	newest := jobIDs(listJobsJSON(t))
	slices.Reverse(newest)
	if got := jobIDs(listJobsJSON(t, "--sort", "oldest")); !slices.Equal(got, newest) {
		t.Errorf("job list --sort oldest = %v, want %v", got, newest)
	}
	if got := jobIDs(listJobsJSON(t, "--sort", "oldest", "--status", "running")); !slices.Equal(got, []string{held1.ID, held2.ID}) {
		t.Errorf("job list --sort oldest --status running = %v, want %v", got, []string{held1.ID, held2.ID})
	}

	// show and logs.
	stdout, _ = mustRun(t, "job", "show", held1.ID)
	wantContains(t, "job show", stdout, "ID:        "+held1.ID, "Type:      create", "Project:   held1 ("+held1.ProjectID+")",
		"Status:    running", "Stage:     lock", "Error:     -", "Finished:  -")

	stdout, _ = mustRun(t, "job", "show", held1.ID, "--json")
	var shown api.Job
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil || shown.ID != held1.ID || shown.Status != "running" {
		t.Errorf("job show --json wrote %q (%v), want the running job", stdout, err)
	}

	if stdout, _ = mustRun(t, "job", "logs", held1.ID); stdout != "lock held1: waiting\n" {
		t.Errorf("job logs wrote %q, want the kept output", stdout)
	}

	// cancel: pending, finished, non-cancellable, running.
	_, stderr := mustRun(t, "job", "cancel", pending.ID)
	wantContains(t, "cancel of a pending job", stderr, "Job "+pending.ID+" (create, project pend) is cancelled")

	_, stderr = mustRun(t, "job", "cancel", alphaCreate.ID)
	wantContains(t, "cancel of a finished job", stderr, "had already finished, so nothing was cancelled: it is completed")

	_, _, err = runCLI(t, "job", "cancel", removeJob.ID)
	if !errors.Is(err, jobs.ErrNotCancellable) || !strings.Contains(err.Error(), "removes the files of a deleted project") {
		t.Errorf("cancel of a file removal: error %v, want ErrNotCancellable that says why", err)
	}

	// The gatedPixi stops at once when cancelled, so the job may already
	// be cancelled when the call returns.
	_, stderr = mustRun(t, "job", "cancel", held2.ID)
	if !strings.Contains(stderr, "is still running: it is stopping") && !strings.Contains(stderr, "(create, project held2) is cancelled") {
		t.Errorf("cancel of a running job printed %q", stderr)
	}

	waitJobStatus(t, c, held2.ID, jobs.StatusCancelled)

	// logs --follow of finished jobs exits with the job's code.
	if _, _, err := runCLI(t, "job", "logs", "--follow", alphaCreate.ID); err != nil {
		t.Errorf("logs --follow of a completed job: %v", err)
	}

	var exitErr *ExitError
	if _, _, err := runCLI(t, "job", "logs", "--follow", held2.ID); !errors.As(err, &exitErr) || exitErr.Code != ExitFailed ||
		!strings.Contains(err.Error(), "was cancelled") {
		t.Errorf("logs --follow of a cancelled job: error %v, want exit code %d", err, ExitFailed)
	}

	// logs --follow prints the kept output, then the live output, until
	// the job finishes. It runs through the real routing, with writers the
	// test can read while it runs.
	s, err := openHandle(t.Context(), io.Discard)
	if err != nil {
		t.Fatal(err)
	}

	if _, ok := s.(*ownerAPI); !ok {
		t.Fatalf("handle %T, want the owner's API", s)
	}

	out := newSyncBuffer()
	done := make(chan error, 1)
	go func() { done <- runJobLogs(t.Context(), s, uuid.MustParse(held1.ID), true, out, io.Discard) }()

	out.waitFor(t, "lock held1: waiting\n")
	release(t, gateDir, "held1")

	select {
	case err := <-done:
		if err != nil {
			t.Errorf("logs --follow of a job that completed: %v", err)
		}
	case <-time.After(timeout):
		t.Fatal("logs --follow did not end when the job did")
	}

	if got := out.String(); got != "lock held1: waiting\nlock held1: released\n" {
		t.Errorf("logs --follow wrote %q, want the kept and then the live output", got)
	}

	// Ctrl-C stops following and leaves the job running.
	held3 := createHeld(t, c, gateDir, "held3", jobs.StatusRunning)
	ctx, cancel := context.WithCancel(t.Context())
	out, errOut := newSyncBuffer(), newSyncBuffer()
	go func() { done <- runJobLogs(ctx, s, uuid.MustParse(held3.ID), true, out, errOut) }()

	out.waitFor(t, "lock held3: waiting\n")
	cancel()

	select {
	case err := <-done:
		if !errors.As(err, &exitErr) || exitErr.Code != ExitDetached {
			t.Errorf("logs --follow on Ctrl-C: error %v, want exit code %d", err, ExitDetached)
		}
	case <-time.After(timeout):
		t.Fatal("logs --follow did not stop on Ctrl-C")
	}

	wantContains(t, "logs --follow on Ctrl-C", errOut.String(), "Detached. The job keeps running")

	if j, err := c.GetJob(t.Context(), uuid.MustParse(held3.ID)); err != nil || j.Status != string(jobs.StatusRunning) {
		t.Errorf("job after Ctrl-C: %+v, %v, want it still running", j, err)
	}

	// An unknown job.
	_, _, err = runCLI(t, "job", "show", uuid.NewString())
	if !errors.Is(err, jobs.ErrUnknownJob) || !strings.Contains(err.Error(), "the nebi app keeps a job only while it runs") {
		t.Errorf("show of an unknown job: error %v, want ErrUnknownJob that says how long jobs are kept", err)
	}

	// The routed commands never opened this process's database.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// TestJobCancelOutputs: what cancel prints for a pending, a running, a
// finished and a non-cancellable job, against an owner whose running job
// stops only when the test lets it, so the output for a job that is still
// running after the call is certain.
func TestJobCancelOutputs(t *testing.T) {
	o := newOwner(t)
	s := &ownerAPI{c: o.client()}
	ctx := waitCtx(t)

	stop := make(chan struct{})
	var once sync.Once
	letGo := func() { once.Do(func() { close(stop) }) }
	t.Cleanup(letGo)
	// ignoresCancel is a body that returns only when the test lets it.
	ignoresCancel := func(context.Context, io.Writer) error {
		<-stop

		return errors.New("stopped")
	}

	running := submit(t, o.runner, ignoresCancel)
	removal, err := o.runner.Submit(ctx, uuid.New(), jobs.TypeDeleteFiles, ignoresCancel)
	if err != nil {
		t.Fatal(err)
	}

	pending := submit(t, o.runner, ignoresCancel)
	finished := submit(t, o.runner, func(context.Context, io.Writer) error { return nil })

	for _, id := range []uuid.UUID{running, removal.ID} {
		if j, _ := o.runner.Get(id); j.Status != jobs.StatusRunning {
			t.Fatalf("job %s is %s, want running", id, j.Status)
		}
	}

	cancelOut := func(id uuid.UUID) (string, error) {
		var b strings.Builder
		err := runJobCancel(ctx, s, id, &b)

		return b.String(), err
	}

	if got, err := cancelOut(pending); err != nil || got != "Job "+pending.String()+" (install) is cancelled\n" {
		t.Errorf("cancel of a pending job: %q, %v", got, err)
	}

	if got, err := cancelOut(running); err != nil || !strings.Contains(got, "is still running: it is stopping, and ends as cancelled once its work has stopped") {
		t.Errorf("cancel of a running job: %q, %v", got, err)
	}

	if j, _ := o.runner.Get(running); j.Status != jobs.StatusRunning {
		t.Errorf("the running job is %s after cancel, want still running", j.Status)
	}

	// The finished job is not in the runner's slots, so it may still be
	// pending behind the others: let them go first.
	letGo()

	if _, err := o.runner.Wait(ctx, finished); err != nil {
		t.Fatal(err)
	}

	if got, err := cancelOut(finished); err != nil || !strings.Contains(got, "had already finished, so nothing was cancelled: it is completed") {
		t.Errorf("cancel of a finished job: %q, %v", got, err)
	}

	if _, err := cancelOut(uuid.New()); !errors.Is(err, jobs.ErrUnknownJob) {
		t.Errorf("cancel of an unknown job: %v, want ErrUnknownJob", err)
	}
}

// TestJobCancelNotCancellable: cancel of an active file removal fails and
// says why, and the removal keeps running.
func TestJobCancelNotCancellable(t *testing.T) {
	o := newOwner(t)
	s := &ownerAPI{c: o.client()}
	ctx := waitCtx(t)

	stop := make(chan struct{})
	t.Cleanup(func() { close(stop) })

	removal, err := o.runner.Submit(ctx, uuid.New(), jobs.TypeDeleteFiles, func(context.Context, io.Writer) error {
		<-stop

		return nil
	})
	if err != nil {
		t.Fatal(err)
	}

	var b strings.Builder
	err = runJobCancel(ctx, s, removal.ID, &b)
	if !errors.Is(err, jobs.ErrNotCancellable) || !strings.Contains(err.Error(), "it keeps running until it finishes") || b.Len() != 0 {
		t.Errorf("cancel of a removal: %v, printed %q", err, b.String())
	}

	if j, _ := o.runner.Get(removal.ID); !j.Active() {
		t.Errorf("the removal is %s after cancel, want it active", j.Status)
	}
}

// TestJobLogsFollowExitCodes: logs --follow exits 0 for a completed job
// and 1 for a failed or cancelled one, with the job's error.
func TestJobLogsFollowExitCodes(t *testing.T) {
	o := newOwner(t)
	s := &ownerAPI{c: o.client()}
	ctx := waitCtx(t)

	for _, tt := range []struct {
		name     string
		body     jobs.Func
		cancel   bool
		wantCode int
		wantErr  string
	}{
		{"completed", func(_ context.Context, log io.Writer) error { _, err := io.WriteString(log, "done\n"); return err }, false, ExitCompleted, ""},
		{"failed", func(_ context.Context, log io.Writer) error {
			io.WriteString(log, "trying\n")
			return errors.New("pixi broke")
		}, false, ExitFailed, "failed: pixi broke"},
		{"cancelled", func(ctx context.Context, _ io.Writer) error { <-ctx.Done(); return ctx.Err() }, true, ExitFailed, "was cancelled"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id := submit(t, o.runner, tt.body)
			if tt.cancel {
				if err := o.runner.Cancel(ctx, id); err != nil {
					t.Fatal(err)
				}
			}

			out := newSyncBuffer()
			err := runJobLogs(ctx, s, id, true, out, io.Discard)

			var exitErr *ExitError
			switch {
			case tt.wantCode == ExitCompleted && err != nil:
				t.Errorf("error %v, want none", err)
			case tt.wantCode != ExitCompleted && (!errors.As(err, &exitErr) || exitErr.Code != tt.wantCode || !strings.Contains(err.Error(), tt.wantErr)):
				t.Errorf("error %v, want exit code %d with %q", err, tt.wantCode, tt.wantErr)
			}
		})
	}
}
