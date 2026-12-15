package registry

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// unpublishEnv is a project whose version is published to one in-memory
// registry.
type unpublishEnv struct {
	*testEnv
	project *local.Project
	version *local.ProjectVersion
	reg     *RegistrySummary
	mem     *MemoryRegistry
	pub     Publication
}

func newUnpublishEnv(t *testing.T) *unpublishEnv {
	t.Helper()
	e := newTestEnv(t)
	p, v := e.createProject("env")
	reg, mem := e.addMemRegistry("a", "a.example", "team")
	reg.Unpublish = Unknown
	e.db.Model(&RegistryRecord{}).Where("id = ?", reg.ID).Update("unpublish", Unknown)
	if done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: reg.ID, Repository: "team/env", Tag: "v1"}); done.Status != jobs.StatusCompleted {
		t.Fatalf("publish: %s", done.Error)
	}
	return &unpublishEnv{testEnv: e, project: p, version: v, reg: reg, mem: mem, pub: e.row(p.ID, v.ID, reg.ID)}
}

// gone reports whether ref no longer resolves in the registry.
func (e *unpublishEnv) gone(ref Ref) bool {
	_, err := e.mem.Stat(context.Background(), ref)
	return errors.Is(err, ErrReferenceNotFound)
}

func (e *unpublishEnv) rowGone() bool {
	var n int64
	e.db.Model(&Publication{}).Where("id = ?", e.pub.ID).Count(&n)
	return n == 0
}

// Unpublish deletes the manifest by its recorded ID, so the tag, the ID and
// every other tag on it stop resolving, removes the row, and marks the
// registry supported. No delete names a tag.
func TestUnpublish(t *testing.T) {
	e := newUnpublishEnv(t)
	tagObject(t, e.mem, "team/env", "added-elsewhere", e.pub.Digest)

	done := e.unpublish(e.pub.ID)
	if done.Status != jobs.StatusCompleted || done.Type != jobs.TypeUnpublish {
		t.Fatalf("unpublish job = %+v", done)
	}
	if done.VersionID == nil || *done.VersionID != e.version.ID {
		t.Errorf("the unpublish job names version %v, want %s", done.VersionID, e.version.ID)
	}
	for _, ref := range []Ref{
		{Repository: "team/env", Tag: "v1"},
		{Repository: "team/env", ID: e.pub.Digest},
		{Repository: "team/env", Tag: "added-elsewhere"},
	} {
		if !e.gone(ref) {
			t.Errorf("%s still resolves", refString(ref))
		}
	}
	if !e.rowGone() {
		t.Error("the publication row is still there")
	}
	if got := e.record(e.reg.ID).Unpublish; got != Supported {
		t.Errorf("registry Unpublish = %s, want supported", got)
	}
	deletes := callsOf(e.mem, "Delete")
	if len(deletes) != 1 || deletes[0].ID != e.pub.Digest || deletes[0].Tag != "" || deletes[0].Repository != "team/env" {
		t.Errorf("deletes = %+v, want one by the recorded ID", deletes)
	}
	if !strings.Contains(e.logs(done.ID), "deleted a.example/team/env@"+e.pub.Digest) {
		t.Errorf("job log:\n%s", e.logs(done.ID))
	}
}

// An object that is no longer in the registry is already unpublished: the
// job completes and removes the row, and sends no delete.
func TestUnpublishAlreadyGone(t *testing.T) {
	e := newUnpublishEnv(t)
	if err := e.mem.Delete(context.Background(), "team/env", e.pub.Digest); err != nil {
		t.Fatal(err)
	}
	deletes := len(callsOf(e.mem, "Delete"))

	if done := e.unpublish(e.pub.ID); done.Status != jobs.StatusCompleted {
		t.Fatalf("job ended %s: %s", done.Status, done.Error)
	}
	if !e.rowGone() {
		t.Error("the publication row is still there")
	}
	if n := len(callsOf(e.mem, "Delete")) - deletes; n != 0 {
		t.Errorf("%d deletes sent for an object that is gone", n)
	}
}

// When the tag has moved to another manifest, the recorded one is deleted,
// the other stays, and the job log says so.
func TestUnpublishMovedTag(t *testing.T) {
	e := newUnpublishEnv(t)
	ctx := context.Background()
	moved, err := e.mem.Put(ctx, "team/env", "v1", Bundle{Manifest: []byte("other"), Lock: []byte("other")}, nil)
	if err != nil {
		t.Fatal(err)
	}

	done := e.unpublish(e.pub.ID)
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("job ended %s: %s", done.Status, done.Error)
	}
	if !e.gone(Ref{Repository: "team/env", ID: e.pub.Digest}) {
		t.Error("the recorded manifest is still there")
	}
	if obj, err := e.mem.Stat(ctx, Ref{Repository: "team/env", Tag: "v1"}); err != nil || obj.ID != moved.ID {
		t.Errorf("the tag = %+v, %v; want it still on %s", obj, err, moved.ID)
	}
	if logs := e.logs(done.ID); !strings.Contains(logs, "has moved to "+moved.ID) || !strings.Contains(logs, "keeps resolving") {
		t.Errorf("the job log does not report the moved tag:\n%s", logs)
	}
}

// A registry that refuses to delete is marked unsupported, the job fails
// with unpublish_unsupported, and later unpublishes are refused without a
// call to the registry.
func TestUnpublishUnsupported(t *testing.T) {
	e := newUnpublishEnv(t)
	ctx := context.Background()
	e.mem.Fail("Delete", fmt.Errorf("%w: 405 UNSUPPORTED", ErrDeleteUnsupported))

	done := e.unpublish(e.pub.ID)
	if done.Status != jobs.StatusFailed || !strings.HasPrefix(done.Error, CodeUnpublishUnsupported+":") {
		t.Fatalf("job = %s: %q, want failed with unpublish_unsupported", done.Status, done.Error)
	}
	if got := e.record(e.reg.ID).Unpublish; got != Unsupported {
		t.Errorf("registry Unpublish = %s, want unsupported", got)
	}
	row := e.row(e.project.ID, e.version.ID, e.reg.ID)
	if row.Status != PublicationPublished || row.ErrorCode != CodeUnpublishUnsupported || row.Digest != e.pub.Digest {
		t.Errorf("row = %+v, want published with unpublish_unsupported", row)
	}

	calls := len(e.mem.Calls())
	if _, err := e.svc.Unpublish(ctx, e.pub.ID); !errors.Is(err, ErrUnpublishUnsupported) {
		t.Errorf("Unpublish = %v, want ErrUnpublishUnsupported", err)
	}
	if n := len(e.mem.Calls()) - calls; n != 0 {
		t.Errorf("a refused unpublish made %d registry calls", n)
	}

	// A manual reset lets it be tried again.
	if _, err := e.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: e.reg.ID, ResetUnpublish: true}); err != nil {
		t.Fatal(err)
	}
	if got := e.record(e.reg.ID).Unpublish; got != Unknown {
		t.Errorf("after the reset Unpublish = %s, want unknown", got)
	}
	e.mem.Fail("Delete", nil)
	if done := e.unpublish(e.pub.ID); done.Status != jobs.StatusCompleted {
		t.Errorf("unpublish after the reset ended %s: %s", done.Status, done.Error)
	}
}

// Any failed, cancelled or interrupted unpublish puts the row back to
// published, with the code on the row and at the start of the job's error.
func TestUnpublishFailure(t *testing.T) {
	cases := []struct {
		method string
		err    error
		code   string
	}{
		{"Delete", fmt.Errorf("%w: 401", ErrAuthFailed), CodeAuthFailed},
		{"Delete", fmt.Errorf("%w: 403", ErrDenied), CodeDenied},
		{"Stat", fmt.Errorf("%w: dial", ErrUnreachable), CodeUnreachable},
		{"Delete", errors.New("500 something"), CodeFailed},
	}
	for _, c := range cases {
		t.Run(c.code, func(t *testing.T) {
			e := newUnpublishEnv(t)
			e.mem.Fail(c.method, c.err)
			done := e.unpublish(e.pub.ID)
			if done.Status != jobs.StatusFailed || !strings.HasPrefix(done.Error, c.code+":") {
				t.Errorf("job = %s: %q", done.Status, done.Error)
			}
			if done.VersionID == nil || *done.VersionID != e.version.ID {
				t.Errorf("a failed unpublish job names version %v, want %s", done.VersionID, e.version.ID)
			}
			row := e.row(e.project.ID, e.version.ID, e.reg.ID)
			if row.Status != PublicationPublished || row.ErrorCode != c.code || row.Digest != e.pub.Digest || row.JobID == nil || *row.JobID != done.ID {
				t.Errorf("row = %+v, want published with %s", row, c.code)
			}
			if got := e.record(e.reg.ID).Unpublish; got != Unknown {
				t.Errorf("registry Unpublish = %s, want it left unknown", got)
			}
		})
	}

	t.Run("cancelled", func(t *testing.T) {
		e := newUnpublishEnv(t)
		started, release := e.mem.Hold("Delete")
		defer release()
		job, err := e.svc.Unpublish(context.Background(), e.pub.ID)
		if err != nil {
			t.Fatal(err)
		}
		<-started
		if row := e.row(e.project.ID, e.version.ID, e.reg.ID); row.Status != PublicationUnpublishing || row.JobID == nil || *row.JobID != job.ID {
			t.Errorf("row while the job runs = %+v", row)
		}
		if err := e.runner.Cancel(context.Background(), job.ID); err != nil {
			t.Fatal(err)
		}
		if done := e.wait(job); done.Status != jobs.StatusCancelled {
			t.Errorf("job ended %s", done.Status)
		}
		if row := e.row(e.project.ID, e.version.ID, e.reg.ID); row.Status != PublicationPublished || row.ErrorCode != CodeCancelled {
			t.Errorf("row = %+v, want published with cancelled", row)
		}
		if e.gone(Ref{Repository: "team/env", ID: e.pub.Digest}) {
			t.Error("the cancelled unpublish deleted the object")
		}
	})

	t.Run("cancelled while pending", func(t *testing.T) {
		e := newUnpublishEnv(t)
		release := e.occupyRunner()
		defer release()
		job, err := e.svc.Unpublish(context.Background(), e.pub.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.runner.Cancel(context.Background(), job.ID); err != nil {
			t.Fatal(err)
		}
		e.wait(job)
		list, err := e.svc.ListPublications(context.Background(), e.project.ID)
		if err != nil || len(list) != 1 || list[0].Status != PublicationPublished || list[0].ErrorCode != CodeCancelled {
			t.Errorf("publications = %+v, %v; want published with cancelled", list, err)
		}
	})

	t.Run("interrupted", func(t *testing.T) {
		e := newUnpublishEnv(t)
		dead := uuid.New()
		e.db.Model(&Publication{}).Where("id = ?", e.pub.ID).Updates(map[string]any{"status": PublicationUnpublishing, "job_id": dead})
		if err := e.svc.RecoverPublications(context.Background()); err != nil {
			t.Fatal(err)
		}
		if row := e.row(e.project.ID, e.version.ID, e.reg.ID); row.Status != PublicationPublished || row.ErrorCode != CodeInterrupted {
			t.Errorf("row = %+v, want published with interrupted", row)
		}
	})

	t.Run("registry removed while queued", func(t *testing.T) {
		e := newUnpublishEnv(t)
		release := e.occupyRunner()
		defer release()
		job, err := e.svc.Unpublish(context.Background(), e.pub.ID)
		if err != nil {
			t.Fatal(err)
		}
		if err := e.svc.RemoveRegistry(context.Background(), e.reg.ID); err != nil {
			t.Fatal(err)
		}
		release()
		if done := e.wait(job); done.Status != jobs.StatusFailed || !strings.HasPrefix(done.Error, CodeRegistryRemoved+":") {
			t.Errorf("job = %s: %q", done.Status, done.Error)
		}
		var row Publication
		e.db.Take(&row, "id = ?", e.pub.ID)
		if row.Status != PublicationPublished || row.ErrorCode != CodeRegistryRemoved || row.RegistryID != nil {
			t.Errorf("row = %+v", row)
		}
	})
}

// Every error of Unpublish's table is returned before a job starts, and
// changes nothing.
func TestUnpublishErrors(t *testing.T) {
	e := newUnpublishEnv(t)
	ctx := context.Background()
	b, bMem := e.addMemRegistry("b", "b.example", "")
	bMem.Fail("Put", ErrDenied)
	e.publish(e.project.ID, e.version.ID, PublishTarget{RegistryID: b.ID, Repository: "env", Tag: "v1"})
	failed := e.row(e.project.ID, e.version.ID, b.ID)
	c, _ := e.addMemRegistry("c", "c.example", "")
	e.publish(e.project.ID, e.version.ID, PublishTarget{RegistryID: c.ID, Repository: "env", Tag: "v1"})
	removed := e.row(e.project.ID, e.version.ID, c.ID)
	if err := e.svc.RemoveRegistry(ctx, c.ID); err != nil {
		t.Fatal(err)
	}
	q, qv := e.createProject("q")
	d, dMem := e.addMemRegistry("d", "d.example", "")
	e.publish(q.ID, qv.ID, PublishTarget{RegistryID: d.ID, Repository: "q", Tag: "v1"})
	unsupported := e.row(q.ID, qv.ID, d.ID)
	e.db.Model(&RegistryRecord{}).Where("id = ?", d.ID).Update("unpublish", Unsupported)
	jobsBefore := len(e.jobsOfType(jobs.TypeUnpublish))
	rowsBefore := fmt.Sprint(e.rows())
	calls := len(e.mem.Calls()) + len(dMem.Calls())

	for _, c := range []struct {
		name string
		id   uuid.UUID
		want error
	}{
		{"unknown", uuid.New(), ErrNotFound},
		{"not published", failed.ID, ErrNotPublished},
		{"registry removed", removed.ID, ErrRegistryRemoved},
		{"unsupported", unsupported.ID, ErrUnpublishUnsupported},
	} {
		if job, err := e.svc.Unpublish(ctx, c.id); !errors.Is(err, c.want) || job != nil {
			t.Errorf("%s: Unpublish = %v, %v; want %v", c.name, job, err, c.want)
		}
	}
	if got := fmt.Sprint(e.rows()); got != rowsBefore {
		t.Errorf("a refused unpublish changed the rows:\n%s\nwant\n%s", got, rowsBefore)
	}
	if n := len(e.mem.Calls()) + len(dMem.Calls()) - calls; n != 0 {
		t.Errorf("a refused unpublish made %d registry calls", n)
	}

	started, release := e.mem.Hold("Delete")
	defer release()
	running, err := e.svc.Unpublish(ctx, e.pub.ID)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	_, err = e.svc.Unpublish(ctx, failed.ID)
	var busy *local.BusyError
	if !errors.As(err, &busy) || len(busy.JobIDs) != 1 || busy.JobIDs[0] != running.ID {
		t.Errorf("Unpublish while unpublishing = %v, want a BusyError naming %s", err, running.ID)
	}
	release()
	e.wait(running)

	if n := len(e.jobsOfType(jobs.TypeUnpublish)) - jobsBefore; n != 1 {
		t.Errorf("%d unpublish jobs, want only the one that ran", n)
	}
}

// ForgetPublication deletes the row in any settled status and never asks
// the registry.
func TestForgetPublication(t *testing.T) {
	e := newUnpublishEnv(t)
	ctx := context.Background()
	b, bMem := e.addMemRegistry("b", "b.example", "")
	bMem.Fail("Put", ErrDenied)
	e.publish(e.project.ID, e.version.ID, PublishTarget{RegistryID: b.ID, Repository: "env", Tag: "v1"})
	failed := e.row(e.project.ID, e.version.ID, b.ID)
	calls := len(e.mem.Calls()) + len(bMem.Calls())

	for _, id := range []uuid.UUID{e.pub.ID, failed.ID} {
		if err := e.svc.ForgetPublication(ctx, id); err != nil {
			t.Fatalf("ForgetPublication: %v", err)
		}
	}
	if n := len(e.rows()); n != 0 {
		t.Errorf("%d rows left", n)
	}
	if n := len(e.mem.Calls()) + len(bMem.Calls()) - calls; n != 0 {
		t.Errorf("ForgetPublication made %d registry calls", n)
	}
	if e.gone(Ref{Repository: "team/env", Tag: "v1"}) {
		t.Error("the published content was removed")
	}
	if err := e.svc.ForgetPublication(ctx, e.pub.ID); !errors.Is(err, ErrNotFound) {
		t.Errorf("ForgetPublication of an unknown publication = %v", err)
	}
}

// AddRegistry takes Unpublish from the implementation's capabilities, and
// UpdateRegistry can reset it to unknown and otherwise leaves it alone.
func TestRegistryUnpublishSupport(t *testing.T) {
	ctx := context.Background()

	t.Run("in-memory", func(t *testing.T) {
		e := newTestEnv(t)
		for host, caps := range map[string]Support{"yes.example": Supported, "no.example": Unsupported, "maybe.example": Unknown, "odd.example": "something"} {
			e.registry(host).SetCapabilities(Capabilities{Delete: caps, Browse: Unknown})
			reg := e.addRegistry(AddRegistryRequest{Name: host, URL: host})
			want := caps
			if caps == "something" {
				want = Unknown
			}
			if reg.Unpublish != want || e.record(reg.ID).Unpublish != want {
				t.Errorf("%s: Unpublish = %s, stored %s, want %s", host, reg.Unpublish, e.record(reg.ID).Unpublish, want)
			}
		}
	})

	t.Run("OCI known hosts", func(t *testing.T) {
		svc, _, db := newTestService(t)
		withKnownHost(t, "known.example", Unsupported)
		for host, want := range map[string]Support{"known.example": Unsupported, "unknown.example": Unknown} {
			reg, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: host, URL: host})
			if err != nil {
				t.Fatal(err)
			}
			var rec RegistryRecord
			db.Take(&rec, "id = ?", reg.ID)
			if reg.Unpublish != want || rec.Unpublish != want {
				t.Errorf("%s: Unpublish = %s, stored %s, want %s", host, reg.Unpublish, rec.Unpublish, want)
			}
		}
	})

	t.Run("update", func(t *testing.T) {
		e := newTestEnv(t)
		e.registry("a.example").SetCapabilities(Capabilities{Delete: Unsupported, Browse: Unknown})
		reg := e.addRegistry(AddRegistryRequest{Name: "a", URL: "a.example"})
		if got, err := e.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: reg.ID, Name: ptr("renamed")}); err != nil || got.Unpublish != Unsupported || e.record(reg.ID).Unpublish != Unsupported {
			t.Errorf("an update without the reset changed Unpublish: %+v, %v", got, err)
		}
		if got, err := e.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: reg.ID, ResetUnpublish: true}); err != nil || got.Unpublish != Unknown || e.record(reg.ID).Unpublish != Unknown {
			t.Errorf("the reset = %+v, %v", got, err)
		}
		if got := fmt.Sprint(UpdateRegistryRequest{ID: reg.ID, ResetUnpublish: true}); !strings.Contains(got, "ResetUnpublish:true") {
			t.Errorf("a printed request does not show the reset: %s", got)
		}
	})
}
