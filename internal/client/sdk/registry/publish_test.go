package registry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// The published pixi.toml and pixi.lock are the version's, byte for byte,
// also when the files in the project directory differ.
func TestPublishSendsTheVersionNotTheWorkingCopy(t *testing.T) {
	e := newTestEnv(t)
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "team")
	for name, data := range map[string]string{"pixi.toml": testManifest("edited"), "pixi.lock": "not the version's lock\n"} {
		if err := os.WriteFile(filepath.Join(p.Path, name), []byte(data), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "team/env", Tag: "v1"})
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("publish ended %s: %s", done.Status, done.Error)
	}
	if done.VersionID == nil || *done.VersionID != v.ID {
		t.Errorf("the publish job names version %v, want %s", done.VersionID, v.ID)
	}
	got, _, err := mem.Get(context.Background(), Ref{Repository: "team/env", Tag: "v1"})
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got.Manifest, []byte(v.Manifest)) || !bytes.Equal(got.Lock, []byte(v.Lock)) {
		t.Errorf("published %q / %q, want the version's %q / %q", got.Manifest, got.Lock, v.Manifest, v.Lock)
	}
}

// One call publishes one version to two registries under different
// references, through one Registry value per target.
func TestPublishToSeveralRegistries(t *testing.T) {
	e := newTestEnv(t)
	p, v := e.createProject("env")
	a, memA := e.addMemRegistry("a", "a.example", "team")
	b, memB := e.addMemRegistry("b", "b.example", "")
	built := len(e.configs())

	done := e.publish(p.ID, v.ID,
		PublishTarget{RegistryID: a.ID, Repository: "team/env", Tag: "one"},
		PublishTarget{RegistryID: b.ID, Repository: "other/name", Tag: "two"},
	)
	if done.Status != jobs.StatusCompleted || done.Type != jobs.TypePublish {
		t.Fatalf("publish job = %+v", done)
	}
	if n := len(e.configs()) - built; n != 2 {
		t.Errorf("the job built %d Registry values, want one per target", n)
	}
	for _, c := range []struct {
		reg  *RegistrySummary
		mem  *MemoryRegistry
		repo string
		tag  string
	}{{a, memA, "team/env", "one"}, {b, memB, "other/name", "two"}} {
		row := e.row(p.ID, v.ID, c.reg.ID)
		obj, err := c.mem.Stat(context.Background(), Ref{Repository: c.repo, Tag: c.tag})
		if err != nil {
			t.Fatalf("%s: %v", c.reg.Name, err)
		}
		if row.Status != PublicationPublished || row.Digest != obj.ID || row.Host != c.reg.Host ||
			row.Repository != c.repo || row.Tag != c.tag || row.ErrorCode != "" || row.JobID == nil || *row.JobID != done.ID {
			t.Errorf("%s: row = %+v, object %s", c.reg.Name, row, obj.ID)
		}
	}
	list, err := e.svc.ListPublications(context.Background(), p.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListPublications = %d rows, %v", len(list), err)
	}
	if logs := e.logs(done.ID); !strings.Contains(logs, "stored team/env:one") || !strings.Contains(logs, "stored other/name:two") {
		t.Errorf("the push progress is not in the job log:\n%s", logs)
	}
}

func TestPublishDefaults(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("my-env")
	withNS, _ := e.addMemRegistry("a", "a.example", "nebari-dev")
	noNS, _ := e.addMemRegistry("b", "b.example", "")
	edited, _ := e.addMemRegistry("c", "c.example", "team")

	defaults, err := e.svc.PublishDefaults(ctx, p.ID, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	got := defaults.Targets
	short := local.ShortID(v.ID)
	want := []PublishTarget{
		{RegistryID: withNS.ID, Repository: "nebari-dev/my-env", Tag: short},
		{RegistryID: noNS.ID, Repository: "my-env", Tag: short},
		{RegistryID: edited.ID, Repository: "team/my-env", Tag: short},
	}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("defaults = %+v, want %+v", got, want)
	}
	if len(short) != 7 {
		t.Errorf("short ID %q", short)
	}

	// Where the version is already published, its reference is the default.
	e.publish(p.ID, v.ID, PublishTarget{RegistryID: edited.ID, Repository: "elsewhere/env", Tag: "stable"})
	defaults, err = e.svc.PublishDefaults(ctx, p.ID, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	got = defaults.Targets
	want[2] = PublishTarget{RegistryID: edited.ID, Repository: "elsewhere/env", Tag: "stable"}
	if fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("defaults after a publish = %+v, want %+v", got, want)
	}

	if _, err := e.svc.PublishDefaults(ctx, uuid.New(), v.ID); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	if _, err := e.svc.PublishDefaults(ctx, p.ID, strings.Repeat("0", 64)); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("unknown version: %v", err)
	}
}

// Every error of Publish's table is returned before any job or row is
// created.
func TestPublishValidation(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	other, otherV := e.createProject("other")
	a, _ := e.addMemRegistry("a", "a.example", "team")
	b, _ := e.addMemRegistry("b", "b.example", "team")
	sameHost := e.addRegistry(AddRegistryRequest{Name: "a again", URL: "a.example"})
	target := func(reg *RegistrySummary, repo, tag string) PublishTarget {
		return PublishTarget{RegistryID: reg.ID, Repository: repo, Tag: tag}
	}

	// Rows the checks find: another version holds b.example/team/taken:v1,
	// and this version is published to a under team/env:v1.
	if done := e.publish(other.ID, otherV.ID, target(b, "team/taken", "v1")); done.Status != jobs.StatusCompleted {
		t.Fatal(done.Error)
	}
	if done := e.publish(p.ID, v.ID, target(a, "team/env", "v1")); done.Status != jobs.StatusCompleted {
		t.Fatal(done.Error)
	}
	rowsBefore := len(e.rows())
	jobsBefore := len(e.jobsOfType(jobs.TypePublish))

	cases := []struct {
		name    string
		req     PublishRequest
		want    error
		index   int // -1: not a TargetError
		wantErr func(error) bool
	}{
		{"unknown project", PublishRequest{ProjectID: uuid.New(), VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "v1")}}, local.ErrNotFound, -1, nil},
		{"unknown version", PublishRequest{ProjectID: p.ID, VersionID: strings.Repeat("0", 64), Targets: []PublishTarget{target(b, "team/env", "v1")}}, local.ErrNotFound, -1, nil},
		{"unknown registry", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "v1"), {RegistryID: uuid.New(), Repository: "team/env", Tag: "v1"}}}, ErrNotFound, 1, nil},
		{"no targets", PublishRequest{ProjectID: p.ID, VersionID: v.ID}, ErrInvalidTarget, -1, nil},
		{"registry named twice", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "v1"), target(b, "team/env", "v2")}}, ErrInvalidTarget, 1, nil},
		{"reference named twice", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "v1"), target(sameHost, "team/x", "v2"), target(a, "team/x", "v2")}}, ErrInvalidTarget, 2, nil},
		{"invalid repository", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "v1"), target(sameHost, "Team/Env", "v1")}}, ErrInvalidReference, 1, nil},
		{"invalid tag", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "-v1")}}, ErrInvalidReference, 0, nil},
		{"reference taken", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/taken", "v1")}}, ErrReferenceTaken, 0, nil},
		{"reference taken through another registry of the host", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(sameHost, "team/env", "v1")}}, ErrReferenceTaken, 0, nil},
		{"already published elsewhere", PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{target(b, "team/env", "v9"), target(a, "team/env", "v2")}}, ErrAlreadyPublished, 1, nil},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			job, err := e.svc.Publish(ctx, c.req)
			if !errors.Is(err, c.want) || job != nil {
				t.Fatalf("Publish = %v, %v; want %v", job, err, c.want)
			}
			var te *TargetError
			switch {
			case c.index < 0 && errors.As(err, &te):
				t.Errorf("a TargetError for a request-wide error: %v", err)
			case c.index >= 0 && (!errors.As(err, &te) || te.Index != c.index):
				t.Errorf("error %v: want a TargetError for target %d", err, c.index)
			}
			if n := len(e.rows()); n != rowsBefore {
				t.Errorf("%d rows, want %d", n, rowsBefore)
			}
			if n := len(e.jobsOfType(jobs.TypePublish)); n != jobsBefore {
				t.Errorf("%d publish jobs, want %d", n, jobsBefore)
			}
		})
	}

	t.Run("busy", func(t *testing.T) {
		mem := e.registry("a.example")
		started, release := mem.Hold("Put")
		defer release()
		running := e.startPublish(other.ID, otherV.ID, target(a, "team/busy", "v1"))
		<-started
		rows := len(e.rows())
		job, err := e.svc.Publish(ctx, PublishRequest{ProjectID: other.ID, VersionID: otherV.ID, Targets: []PublishTarget{target(b, "team/taken", "v2")}})
		var busy *local.BusyError
		if !errors.As(err, &busy) || !errors.Is(err, local.ErrProjectBusy) || job != nil || len(busy.JobIDs) != 1 || busy.JobIDs[0] != running.ID {
			t.Fatalf("Publish while busy = %v, %v; want a BusyError naming %s", job, err, running.ID)
		}
		if n := len(e.rows()); n != rows {
			t.Errorf("a refused publish wrote rows: %d, want %d", n, rows)
		}
		release()
		e.wait(running)
	})
}

// Each target's row ends published with a digest or failed with a code,
// and a target that fails does not stop the others. The job fails, naming
// the failed registries.
func TestPublishResults(t *testing.T) {
	e := newTestEnv(t)
	p, v := e.createProject("env")
	codes := []struct {
		err  error
		code string
	}{
		{fmt.Errorf("%w: 401", ErrAuthFailed), CodeAuthFailed},
		{fmt.Errorf("%w: 403", ErrDenied), CodeDenied},
		{fmt.Errorf("%w: dial", ErrUnreachable), CodeUnreachable},
		{errors.New("something else"), CodeFailed},
	}
	var targets []PublishTarget
	var regs []*RegistrySummary
	ok, okMem := e.addMemRegistry("ok-first", "ok1.example", "")
	targets = append(targets, PublishTarget{RegistryID: ok.ID, Repository: "env", Tag: "v1"})
	for i, c := range codes {
		reg, mem := e.addMemRegistry(fmt.Sprintf("bad-%d", i), fmt.Sprintf("bad%d.example", i), "")
		mem.Fail("Put", c.err)
		regs = append(regs, reg)
		targets = append(targets, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"})
	}
	last, lastMem := e.addMemRegistry("ok-last", "ok2.example", "")
	targets = append(targets, PublishTarget{RegistryID: last.ID, Repository: "env", Tag: "v1"})

	done := e.publish(p.ID, v.ID, targets...)
	if done.Status != jobs.StatusFailed {
		t.Fatalf("job ended %s, want failed", done.Status)
	}
	// The job's error wraps the first failed target's, so its code is that
	// target's cause.
	if done.ErrorCode != CodeAuthFailed {
		t.Errorf("job error code %q, want the first failed target's %s", done.ErrorCode, CodeAuthFailed)
	}
	for i, c := range codes {
		row := e.row(p.ID, v.ID, regs[i].ID)
		if row.Status != PublicationFailed || row.ErrorCode != c.code || row.Digest != "" || !strings.Contains(row.Error, c.err.Error()) {
			t.Errorf("%s: row = %+v, want failed with %s", regs[i].Name, row, c.code)
		}
		if want := fmt.Sprintf("%s (%s)", regs[i].Name, c.code); !strings.Contains(done.Error, want) {
			t.Errorf("job error %q does not name %s", done.Error, want)
		}
	}
	for _, c := range []struct {
		reg *RegistrySummary
		mem *MemoryRegistry
	}{{ok, okMem}, {last, lastMem}} {
		row := e.row(p.ID, v.ID, c.reg.ID)
		obj, err := c.mem.Stat(context.Background(), Ref{Repository: "env", Tag: "v1"})
		if err != nil || row.Status != PublicationPublished || row.Digest != obj.ID {
			t.Errorf("%s: row = %+v, stat %v", c.reg.Name, row, err)
		}
		if strings.Contains(done.Error, c.reg.Name+" (") {
			t.Errorf("job error %q names %s, which succeeded", done.Error, c.reg.Name)
		}
	}
	if !strings.Contains(e.logs(done.ID), "publish to bad1.example/env:v1 failed: denied") {
		t.Errorf("the job log does not say why a target failed:\n%s", e.logs(done.ID))
	}
}

// A tag that holds other content fails with tag_exists and is not
// overwritten; a tag that holds the same files succeeds without a push.
func TestPublishExistingTag(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "")

	other, err := mem.Put(ctx, "env", "taken", Bundle{Manifest: []byte("other"), Lock: []byte("other")}, nil)
	if err != nil {
		t.Fatal(err)
	}
	same, err := mem.Put(ctx, "env", "same", Bundle{Manifest: []byte(v.Manifest), Lock: []byte(v.Lock)}, nil)
	if err != nil {
		t.Fatal(err)
	}

	puts := len(callsOf(mem, "Put"))
	done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "taken"})
	row := e.row(p.ID, v.ID, reg.ID)
	if done.Status != jobs.StatusFailed || row.Status != PublicationFailed || row.ErrorCode != CodeTagExists {
		t.Fatalf("job %s, row %+v; want failed with tag_exists", done.Status, row)
	}
	if obj, _ := mem.Stat(ctx, Ref{Repository: "env", Tag: "taken"}); obj == nil || obj.ID != other.ID {
		t.Errorf("the tag was overwritten: %+v", obj)
	}

	// The failed row is retried under another reference.
	done = e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "same"})
	row = e.row(p.ID, v.ID, reg.ID)
	if done.Status != jobs.StatusCompleted || row.Status != PublicationPublished || row.Digest != same.ID || row.Tag != "same" || row.ErrorCode != "" || row.Error != "" {
		t.Fatalf("job %s, row %+v; want published as %s", done.Status, row, same.ID)
	}
	if n := len(callsOf(mem, "Put")) - puts; n != 0 {
		t.Errorf("%d pushes, want none", n)
	}
	if !strings.Contains(e.logs(done.ID), "nothing to push") {
		t.Errorf("the job log does not say nothing was pushed:\n%s", e.logs(done.ID))
	}

	t.Run("not a nebi bundle", func(t *testing.T) {
		q, qv := e.createProject("q")
		mem.Fail("Stat", fmt.Errorf("%w: config media type", ErrNotNebiBundle))
		defer mem.Fail("Stat", nil)
		done := e.publish(q.ID, qv.ID, PublishTarget{RegistryID: reg.ID, Repository: "q", Tag: "v1"})
		if row := e.row(q.ID, qv.ID, reg.ID); done.Status != jobs.StatusFailed || row.ErrorCode != CodeTagExists {
			t.Errorf("row %+v; want tag_exists", row)
		}
		if n := len(callsOf(mem, "Put")) - puts; n != 0 {
			t.Errorf("%d pushes, want none", n)
		}
	})
}

// Publishing again to the same reference is allowed: it repairs a tag that
// was deleted in the registry.
func TestPublishAgainToTheSameReference(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "")
	target := PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"}
	e.publish(p.ID, v.ID, target)
	first := e.row(p.ID, v.ID, reg.ID)
	if err := mem.Delete(ctx, "env", first.Digest); err != nil {
		t.Fatal(err)
	}

	if done := e.publish(p.ID, v.ID, target); done.Status != jobs.StatusCompleted {
		t.Fatalf("republish ended %s: %s", done.Status, done.Error)
	}
	row := e.row(p.ID, v.ID, reg.ID)
	obj, err := mem.Stat(ctx, Ref{Repository: "env", Tag: "v1"})
	if err != nil || row.ID != first.ID || row.Status != PublicationPublished || row.Digest != obj.ID {
		t.Errorf("row %+v, stat %+v %v", row, obj, err)
	}
	if n := len(e.rows()); n != 1 {
		t.Errorf("%d rows, want 1", n)
	}
}

// Publish creates nothing in the registry but the target's tag: no latest
// and no project tags.
func TestPublishCreatesOneTag(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	if _, err := e.local.SetTag(ctx, local.SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v.ID}); err != nil {
		t.Fatal(err)
	}
	reg, mem := e.addMemRegistry("a", "a.example", "")
	e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"})

	tags, _, err := mem.ListTags(ctx, "env", Page{})
	if err != nil || len(tags) != 1 || tags[0].Name != "v1" {
		t.Errorf("tags = %+v, %v; want only v1", tags, err)
	}
	for _, c := range callsOf(mem, "Put") {
		if c.Tag != "v1" {
			t.Errorf("pushed tag %s", c.Tag)
		}
	}
}

// A cancelled publish keeps the targets that finished, and marks the one
// in flight and those not started failed with cancelled.
func TestPublishCancel(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	first, _ := e.addMemRegistry("first", "first.example", "")
	held, heldMem := e.addMemRegistry("held", "held.example", "")
	later, laterMem := e.addMemRegistry("later", "later.example", "")
	started, release := heldMem.Hold("Put")
	defer release()

	job := e.startPublish(p.ID, v.ID,
		PublishTarget{RegistryID: first.ID, Repository: "env", Tag: "v1"},
		PublishTarget{RegistryID: held.ID, Repository: "env", Tag: "v1"},
		PublishTarget{RegistryID: later.ID, Repository: "env", Tag: "v1"},
	)
	<-started
	if err := e.runner.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if done := e.wait(job); done.Status != jobs.StatusCancelled {
		t.Fatalf("job ended %s (%s), want cancelled", done.Status, done.Error)
	}
	if row := e.row(p.ID, v.ID, first.ID); row.Status != PublicationPublished || row.Digest == "" {
		t.Errorf("finished target: %+v", row)
	}
	for _, reg := range []*RegistrySummary{held, later} {
		if row := e.row(p.ID, v.ID, reg.ID); row.Status != PublicationFailed || row.ErrorCode != CodeCancelled {
			t.Errorf("%s: %+v, want failed with cancelled", reg.Name, row)
		}
	}
	if n := len(callsOf(laterMem, "Put")); n != 0 {
		t.Errorf("a target after the cancel was pushed")
	}
}

// A publish cancelled before it started never ran its body. Its rows are
// repaired the next time they are read, so none stays publishing.
func TestPublishCancelledWhilePending(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, _ := e.addMemRegistry("a", "a.example", "")
	release := e.occupyRunner()
	defer release()

	job := e.startPublish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"})
	if job.Status != jobs.StatusPending {
		t.Fatalf("job is %s, want pending", job.Status)
	}
	if job.VersionID == nil || *job.VersionID != v.ID {
		t.Fatalf("a pending publish job names version %v, want %s", job.VersionID, v.ID)
	}
	if err := e.runner.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	if done := e.wait(job); done.VersionID == nil || *done.VersionID != v.ID {
		t.Errorf("a cancelled publish job names version %v, want %s", done.VersionID, v.ID)
	}
	list, err := e.svc.ListPublications(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 1 || list[0].Status != PublicationFailed || list[0].ErrorCode != CodeCancelled || list[0].JobID == nil || *list[0].JobID != job.ID {
		t.Errorf("publications = %+v, want one failed with cancelled", list)
	}
}

// RecoverPublications repairs rows left by jobs that no longer exist, and
// leaves alone the rows of an active job.
func TestRecoverPublications(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "")
	q, qv := e.createProject("q")
	dead := uuid.New()

	publishing := newPublication(p.ID, v.ID, &reg.ID, reg.Host, "env", "v1")
	publishing.Status, publishing.Digest, publishing.JobID = PublicationPublishing, "", &dead
	unpublishing := newPublication(p.ID, "other", nil, reg.Host, "env", "v2")
	unpublishing.Status = PublicationUnpublishing
	for _, row := range []*Publication{&publishing, &unpublishing} {
		if err := e.db.Create(row).Error; err != nil {
			t.Fatal(err)
		}
	}
	// A publish of another project that is running.
	started, release := mem.Hold("Put")
	defer release()
	running := e.startPublish(q.ID, qv.ID, PublishTarget{RegistryID: reg.ID, Repository: "q", Tag: "v1"})
	<-started

	// A row of that project whose job ID was never recorded belongs to its
	// active job.
	noJobID := newPublication(q.ID, qv.ID, nil, "old.example", "q", "v1")
	noJobID.Status = PublicationPublishing
	if err := e.db.Create(&noJobID).Error; err != nil {
		t.Fatal(err)
	}

	if err := e.svc.RecoverPublications(ctx); err != nil {
		t.Fatal(err)
	}
	read := func(id uuid.UUID) Publication {
		var p Publication
		if err := e.db.Take(&p, "id = ?", id).Error; err != nil {
			t.Fatal(err)
		}
		return p
	}
	got := read(publishing.ID)
	if got.Status != PublicationFailed || got.ErrorCode != CodeInterrupted {
		t.Errorf("publishing row = %+v, want failed with interrupted", got)
	}
	got = read(unpublishing.ID)
	if got.Status != PublicationPublished || got.ErrorCode != CodeInterrupted || got.Digest != unpublishing.Digest {
		t.Errorf("unpublishing row = %+v, want published with interrupted", got)
	}
	if row := e.row(q.ID, qv.ID, reg.ID); row.Status != PublicationPublishing {
		t.Errorf("the running job's row = %+v, want it left publishing", row)
	}
	if got := read(noJobID.ID); got.Status != PublicationPublishing {
		t.Errorf("a row without a job ID in a busy project = %+v, want it left publishing", got)
	}
	release()
	if done := e.wait(running); done.Status != jobs.StatusCompleted {
		t.Fatal(done.Error)
	}
}

// Removing a registry keeps its publications, with RegistryID nil. The
// same version published again to the same reference through a registry
// added again takes the row over, also when a failed publish through that
// registry left the version a row there.
func TestRemoveRegistryKeepsPublications(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, _ := e.addMemRegistry("a", "a.example", "")
	keep, _ := e.addMemRegistry("b", "b.example", "")
	e.publish(p.ID, v.ID,
		PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"},
		PublishTarget{RegistryID: keep.ID, Repository: "env", Tag: "v1"},
	)
	before := e.row(p.ID, v.ID, reg.ID)

	if err := e.svc.RemoveRegistry(ctx, reg.ID); err != nil {
		t.Fatal(err)
	}
	list, err := e.svc.ListPublications(ctx, p.ID)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListPublications = %+v, %v", list, err)
	}
	for _, row := range list {
		switch row.ID {
		case before.ID:
			if row.RegistryID != nil || row.Host != "a.example" || row.Repository != "env" || row.Tag != "v1" || row.Status != PublicationPublished || row.Digest != before.Digest {
				t.Errorf("the removed registry's row = %+v", row)
			}
		default:
			if row.RegistryID == nil || *row.RegistryID != keep.ID {
				t.Errorf("the other registry's row = %+v", row)
			}
		}
	}

	again, againMem := e.addMemRegistry("a again", "a.example", "")
	againMem.Fail("Put", fmt.Errorf("%w: dial", ErrUnreachable))
	if done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: again.ID, Repository: "env", Tag: "other"}); done.Status != jobs.StatusFailed {
		t.Fatalf("publish with a failing Put ended %s", done.Status)
	}
	againMem.Fail("Put", nil)
	if done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: again.ID, Repository: "env", Tag: "v1"}); done.Status != jobs.StatusCompleted {
		t.Fatal(done.Error)
	}
	if row := e.row(p.ID, v.ID, again.ID); row.ID != before.ID || row.Status != PublicationPublished {
		t.Errorf("a new row %+v, want the removed registry's row taken over", row)
	}
	if n := len(e.rows()); n != 2 {
		t.Errorf("%d rows, want 2", n)
	}
}

// A registry removed while a publish runs fails its target with
// registry_removed, and its row is kept.
func TestPublishRegistryRemovedWhileRunning(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	first, firstMem := e.addMemRegistry("first", "first.example", "")
	gone, goneMem := e.addMemRegistry("gone", "gone.example", "")
	started, release := firstMem.Hold("Put")
	defer release()
	job := e.startPublish(p.ID, v.ID,
		PublishTarget{RegistryID: first.ID, Repository: "env", Tag: "v1"},
		PublishTarget{RegistryID: gone.ID, Repository: "env", Tag: "v1"},
	)
	<-started
	if err := e.svc.RemoveRegistry(ctx, gone.ID); err != nil {
		t.Fatal(err)
	}
	release()
	if done := e.wait(job); done.Status != jobs.StatusFailed || !strings.Contains(done.Error, "gone ("+CodeRegistryRemoved+")") {
		t.Fatalf("job = %s: %s", done.Status, done.Error)
	}
	var row Publication
	if err := e.db.Take(&row, "host = ?", "gone.example").Error; err != nil {
		t.Fatal(err)
	}
	if row.RegistryID != nil || row.Status != PublicationFailed || row.ErrorCode != CodeRegistryRemoved {
		t.Errorf("row = %+v", row)
	}
	if n := len(goneMem.Calls()); n != 0 {
		t.Errorf("the removed registry got %d calls", n)
	}
}

// Deleting a project deletes the rows of its publications, and leaves the
// registry alone.
func TestDeleteProjectAfterPublish(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "")
	e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"})
	calls := len(mem.Calls())

	job, err := e.local.DeleteProject(ctx, p.ID, local.DeleteProjectOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if job != nil {
		e.wait(job)
	}
	if n := len(e.rows()); n != 0 {
		t.Errorf("%d publication rows left", n)
	}
	if n := len(mem.Calls()); n != calls {
		t.Errorf("deleting the project made %d registry calls", n-calls)
	}
	if _, err := e.svc.ListPublications(ctx, p.ID); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("ListPublications of a deleted project = %v", err)
	}
}

// A publish or unpublish is not a create or install job: ListProjects
// reports the same state and job before, during and after it.
func TestPublishKeepsProjectState(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	install, err := e.local.InstallVersion(ctx, local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	e.wait(install)
	reg, mem := e.addMemRegistry("a", "a.example", "")

	state, jobID := e.projectState(p.ID)
	if state != local.StateInstalled {
		t.Fatalf("state %s, want installed", state)
	}
	check := func(when string) {
		t.Helper()
		got, gotJob := e.projectState(p.ID)
		if got != state || fmt.Sprint(gotJob) != fmt.Sprint(jobID) {
			t.Errorf("%s: state %s job %v, want %s job %v", when, got, gotJob, state, jobID)
		}
	}

	started, release := mem.Hold("Put")
	job := e.startPublish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"})
	<-started
	check("during a publish")
	release()
	e.wait(job)
	check("after a publish")

	pub := e.row(p.ID, v.ID, reg.ID)
	started, release = mem.Hold("Delete")
	unpub, err := e.svc.Unpublish(ctx, pub.ID)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	check("during an unpublish")
	release()
	e.wait(unpub)
	check("after an unpublish")
}

// Publish, Unpublish and ForgetPublication refuse while the project has an
// active job of any kind, with its ID.
func TestPublishRefusedWhileInstalling(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, _ := e.addMemRegistry("a", "a.example", "")
	e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"})
	pub := e.row(p.ID, v.ID, reg.ID)

	gate := make(chan struct{})
	startedInstall := make(chan struct{}, 1)
	e.pixi.mu.Lock()
	e.pixi.installGate, e.pixi.installStarted = gate, startedInstall
	e.pixi.mu.Unlock()
	install, err := e.local.InstallVersion(ctx, local.InstallRequest{ProjectID: p.ID})
	if err != nil {
		t.Fatal(err)
	}
	<-startedInstall

	busyWith := func(name string, err error) {
		t.Helper()
		var busy *local.BusyError
		if !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != install.ID {
			t.Errorf("%s = %v; want a BusyError naming %s", name, err, install.ID)
		}
	}
	_, err = e.svc.Publish(ctx, PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{{RegistryID: reg.ID, Repository: "env", Tag: "v1"}}})
	busyWith("Publish", err)
	_, err = e.svc.Unpublish(ctx, pub.ID)
	busyWith("Unpublish", err)
	busyWith("ForgetPublication", e.svc.ForgetPublication(ctx, pub.ID))
	if row := e.row(p.ID, v.ID, reg.ID); row.Status != PublicationPublished || row.UpdatedAt != pub.UpdatedAt {
		t.Errorf("a refused call changed the row: %+v", row)
	}
	close(gate)
	e.wait(install)
}

// Publish submits its job only once the busy check has passed, under the
// project SDK's lock: of many concurrent publishes and installs, the ones
// that start never overlap.
func TestPublishBusyCheckDoesNotRace(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, _ := e.addMemRegistry("a", "a.example", "")

	results := make(chan *jobs.Job, 20)
	var wg sync.WaitGroup
	for i := range 20 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			var job *jobs.Job
			if i%2 == 0 {
				job, _ = e.svc.Publish(ctx, PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{{RegistryID: reg.ID, Repository: "env", Tag: "v1"}}})
			} else {
				job, _ = e.local.InstallVersion(ctx, local.InstallRequest{ProjectID: p.ID})
			}
			results <- job
		}()
	}
	wg.Wait()
	close(results)
	var started []jobs.Job
	for job := range results {
		if job != nil {
			started = append(started, e.wait(job))
		}
	}
	if len(started) == 0 {
		t.Fatal("no job started")
	}
	// A job submitted while another was active would have waited for it,
	// pending, so its body would start after the other finished. The busy
	// check refuses instead, so no two accepted jobs overlap in time.
	for i, a := range started {
		for _, b := range started[i+1:] {
			if a.CreatedAt.Before(*b.FinishedAt) && b.CreatedAt.Before(*a.FinishedAt) {
				t.Errorf("jobs %s (%s) and %s (%s) were both accepted while the other was active", a.ID, a.Type, b.ID, b.Type)
			}
		}
	}
}

// A refused lookup of the tag stops the publish to that target: a tag that
// can't be read can't be checked, so nothing is pushed over it.
func TestPublishWhenTheTagLookupIsRefused(t *testing.T) {
	for _, c := range []struct {
		refusal error
		code    string
	}{{ErrDenied, CodeDenied}, {ErrAuthFailed, CodeAuthFailed}} {
		t.Run(c.refusal.Error(), func(t *testing.T) {
			e := newTestEnv(t)
			p, v := e.createProject("env")
			reg, mem := e.addMemRegistry("a", "a.example", "")
			target := PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"}
			mem.Fail("Stat", fmt.Errorf("%w: refused the lookup", c.refusal))

			done := e.publish(p.ID, v.ID, target)
			row := e.row(p.ID, v.ID, reg.ID)
			if done.Status != jobs.StatusFailed || row.Status != PublicationFailed || row.ErrorCode != c.code || !strings.Contains(row.Error, "refused the lookup") {
				t.Fatalf("job %s (%s), row %+v; want failed with %s", done.Status, done.Error, row, c.code)
			}
			if n := len(callsOf(mem, "Put")); n != 0 {
				t.Errorf("%d pushes after a refused lookup, want none", n)
			}
		})
	}
}

// A publish again that fails does not lose the publication: what was
// published is still in the registry as far as anyone knows, so the row is
// published again, with its digest and the error of the attempt, and can
// still be unpublished.
func TestFailedPublishAgainKeepsThePublication(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "")
	target := PublishTarget{RegistryID: reg.ID, Repository: "env", Tag: "v1"}
	e.publish(p.ID, v.ID, target)
	first := e.row(p.ID, v.ID, reg.ID)

	mem.Fail("Stat", fmt.Errorf("%w: no route to host", ErrUnreachable))
	done := e.publish(p.ID, v.ID, target)
	row := e.row(p.ID, v.ID, reg.ID)
	if done.Status != jobs.StatusFailed || !strings.Contains(done.Error, CodeUnreachable) {
		t.Fatalf("job %s: %s; want failed with unreachable", done.Status, done.Error)
	}
	if row.ID != first.ID || row.Status != PublicationPublished || row.Digest != first.Digest || row.ErrorCode != CodeUnreachable || row.Error == "" {
		t.Fatalf("row %+v; want published as %s with unreachable", row, first.Digest)
	}

	// Cancelled before the job ran.
	release := e.occupyRunner()
	job := e.startPublish(p.ID, v.ID, target)
	if err := e.runner.Cancel(ctx, job.ID); err != nil {
		t.Fatal(err)
	}
	release()
	e.wait(job)
	pubs, err := e.svc.ListPublications(ctx, p.ID)
	if err != nil || len(pubs) != 1 || pubs[0].Status != PublicationPublished || pubs[0].Digest != first.Digest || pubs[0].ErrorCode != CodeCancelled {
		t.Fatalf("after a cancelled publish again: %+v, %v; want published as %s with cancelled", pubs, err, first.Digest)
	}

	// The next success clears the error.
	mem.Fail("Stat", nil)
	if done := e.publish(p.ID, v.ID, target); done.Status != jobs.StatusCompleted {
		t.Fatalf("job %s: %s", done.Status, done.Error)
	}
	if row := e.row(p.ID, v.ID, reg.ID); row.Status != PublicationPublished || row.Digest != first.Digest || row.ErrorCode != "" || row.Error != "" {
		t.Errorf("row %+v; want published with no error", row)
	}
	if done := e.unpublish(first.ID); done.Status != jobs.StatusCompleted {
		t.Errorf("unpublish ended %s: %s", done.Status, done.Error)
	}
}

// A reference another project took between planPublish and writePlan, as
// an import job recording its source does without the service's lock, is
// ErrReferenceTaken for that target, and no row is written.
func TestWritePlanReferenceTakenMeanwhile(t *testing.T) {
	e := newTestEnv(t)
	ctx := context.Background()
	p, v := e.createProject("env")
	other, ov := e.createProject("other")
	a, _ := e.addMemRegistry("a", "a.example", "")
	b, _ := e.addMemRegistry("b", "b.example", "")

	plan, err := e.svc.planPublish(ctx, p.ID, v.ID, []PublishTarget{
		{RegistryID: a.ID, Repository: "env", Tag: "v1"},
		{RegistryID: b.ID, Repository: "env", Tag: "v1"},
	})
	if err != nil {
		t.Fatal(err)
	}
	taken := Publication{ID: uuid.New(), ProjectID: other.ID, VersionID: ov.ID, Host: "b.example", Repository: "env", Tag: "v1", Status: PublicationPublished, Digest: "sha256:x"}
	if err := e.db.Create(&taken).Error; err != nil {
		t.Fatal(err)
	}

	err = e.svc.writePlan(ctx, plan)
	var target *TargetError
	if !errors.As(err, &target) || target.Index != 1 || !errors.Is(err, ErrReferenceTaken) || !strings.Contains(err.Error(), "b.example/env:v1") {
		t.Fatalf("writePlan = %v, want target 1 ErrReferenceTaken naming b.example/env:v1", err)
	}
	if rows := e.rows(); len(rows) != 1 || rows[0].ID != taken.ID {
		t.Errorf("rows %+v, want only the one taken meanwhile", rows)
	}
}
