package server

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// pushNow runs a push as its job does, in the test's goroutine, and
// returns the job's error as it is, so a test can match the typed error.
// The job's log goes to log when it is not nil.
func (h *linkHarness) pushNow(req PushRequest, log *bytes.Buffer) error {
	h.t.Helper()
	ctx := ctxT(h.t)
	c, err := h.svc.connected(ctx)
	if err != nil {
		return err
	}
	job, err := h.svc.preparePush(ctx, c, req)
	if err != nil {
		return err
	}
	if log == nil {
		log = &bytes.Buffer{}
	}
	return h.svc.runPush(ctx, log, job)
}

// pushJob pushes through Push and its job, waits for the job and returns
// it whatever its status.
func (h *linkHarness) pushJob(req PushRequest) jobs.Job {
	h.t.Helper()
	job, err := h.svc.Push(ctxT(h.t), req)
	if err != nil {
		h.t.Fatalf("Push: %v", err)
	}
	if job.Type != jobs.TypePush || job.ProjectID != req.ProjectID {
		h.t.Fatalf("Push returned job %+v", *job)
	}
	done, err := h.runner.Wait(ctxT(h.t), job.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return done
}

// mustPush pushes through Push and fails the test unless the job
// completes.
func (h *linkHarness) mustPush(req PushRequest) {
	h.t.Helper()
	if done := h.pushJob(req); done.Status != jobs.StatusCompleted {
		h.t.Fatalf("push job ended %s: %s", done.Status, done.Error)
	}
}

// linkOf returns the project's link to the connected server.
func (h *linkHarness) linkOf(projectID uuid.UUID) *ProjectLink {
	h.t.Helper()
	l, err := linkOn(h.db, projectID, h.row().URL)
	if err != nil {
		h.t.Fatal(err)
	}
	if l == nil {
		h.t.Fatalf("project %s has no link", projectID)
	}
	return l
}

// linkCount is how many links the project has.
func (h *linkHarness) linkCount(projectID uuid.UUID) int64 {
	h.t.Helper()
	var n int64
	if err := h.db.Model(&ProjectLink{}).Where("project_id = ?", projectID).Count(&n).Error; err != nil {
		h.t.Fatal(err)
	}
	return n
}

// localState is the project's versions and tags on this machine, to
// compare before and after a push, which must change none of them.
func (h *linkHarness) localState(projectID uuid.UUID) string {
	h.t.Helper()
	versions, err := h.local.ListVersions(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatal(err)
	}
	var b strings.Builder
	for _, v := range versions {
		fmt.Fprintf(&b, "%s %s %s %v %v\n", v.ID, deref(v.BaseVersionID), v.ContentHash, v.Tags, v.Installed)
	}
	return b.String()
}

// dirState lists every file under dir with its size and modification
// time, to show that a push writes nothing to a project directory.
func dirState(t *testing.T, dir string) string {
	t.Helper()
	var lines []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		lines = append(lines, fmt.Sprintf("%s %d %v %d", path, info.Size(), info.ModTime().UnixNano(), info.Mode()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// serverTags returns the fake server's tags of a project, as "name short-id".
func (h *linkHarness) serverTags(serverID string) []string {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	out := []string{}
	for name, t := range h.fake.projects[serverID].tags {
		out = append(out, name+" "+local.ShortID(t.VersionID))
	}
	sort.Strings(out)
	return out
}

// serverPubs returns the fake server's publication records of a project,
// as "host/repository:tag short-id digest".
func (h *linkHarness) serverPubs(serverID string) []string {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	out := []string{}
	for _, p := range h.fake.projects[serverID].pubs {
		out = append(out, fmt.Sprintf("%s/%s:%s %s %s", p.Host, p.Repository, p.Tag, local.ShortID(p.VersionID), p.Digest))
	}
	sort.Strings(out)
	return out
}

// copyPubs returns the copy's publication records of a link, as
// "host/repository:tag short-id digest sent-here".
func (h *linkHarness) copyPubs(linkID uuid.UUID) []string {
	h.t.Helper()
	var pubs []ServerPublication
	if err := h.db.Where("link_id = ?", linkID).Order("host, repository, tag").Find(&pubs).Error; err != nil {
		h.t.Fatal(err)
	}
	out := []string{}
	for _, p := range pubs {
		out = append(out, fmt.Sprintf("%s/%s:%s %s %s %v", p.Host, p.Repository, p.Tag, local.ShortID(p.VersionID), p.Digest, p.SentHere))
	}
	return out
}

// fakeProjectNamed returns the IDs of the fake server's projects with the
// name.
func (h *linkHarness) fakeProjectsNamed(name string) []string {
	h.fake.mu.Lock()
	defer h.fake.mu.Unlock()
	var out []string
	for id, p := range h.fake.projects {
		if p.name == name {
			out = append(out, id)
		}
	}
	return out
}

// onPush runs f before the nth request (counted from 1) whose method is
// method and whose path ends with suffix, and before none of the others.
func (h *linkHarness) onPush(method, suffix string, nth int32, f func(r *http.Request)) {
	var seen atomic.Int32
	h.net.onRequest(func(r *http.Request) {
		if r.Method != method || !strings.HasSuffix(r.URL.Path, suffix) {
			return
		}
		if seen.Add(1) == nth {
			f(r)
		}
	})
}

// ref is a publication reference of a version, with a digest made from its
// tag.
func ref(versionID, repository, tag string) PublishedRef {
	return PublishedRef{VersionID: versionID, Host: "ghcr.io", Repository: repository, Tag: tag, Digest: "sha256:" + strings.Repeat(tag[:1], 8)}
}

func joined(lines []string) string { return strings.Join(lines, "; ") }

// apiPushBody is a push request of the client as the server decodes it.
func apiPushBody(body serverapi.PushVersionRequest) apigen.PushVersionRequest {
	raw, err := json.Marshal(body)
	if err != nil {
		panic(err)
	}
	var out apigen.PushVersionRequest
	if err := json.Unmarshal(raw, &out); err != nil {
		panic(err)
	}
	return out
}

// newPushHarness is a linkHarness whose fake server checks creation times
// against the real clock: sdk/local dates the versions it records with the
// real clock, and the harness's clock stands still.
func newPushHarness(t *testing.T) *linkHarness {
	t.Helper()
	return realClock(newLinkHarness(t))
}

// realClock makes h's fake server use the real clock.
func realClock(h *linkHarness) *linkHarness {
	h.fake.mu.Lock()
	h.fake.now = time.Now
	h.fake.mu.Unlock()
	return h
}
