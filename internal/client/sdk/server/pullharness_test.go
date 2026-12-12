package server

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/server/serverapi"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// pullNow runs a pull as its job does, in the test's goroutine, and returns
// the job's error as it is, so a test can match the typed error. The job's
// log goes to log when it is not nil.
func (h *linkHarness) pullNow(req PullRequest, log *bytes.Buffer) error {
	h.t.Helper()
	ctx := ctxT(h.t)
	c, err := h.svc.connected(ctx)
	if err != nil {
		return err
	}
	job, err := h.svc.preparePull(ctx, c, req)
	if err != nil {
		return err
	}
	if log == nil {
		log = &bytes.Buffer{}
	}
	return h.svc.runPull(ctx, log, job)
}

// pullJob pulls through Pull and its job, waits for the job and returns it
// whatever its status.
func (h *linkHarness) pullJob(req PullRequest) jobs.Job {
	h.t.Helper()
	job, err := h.svc.Pull(ctxT(h.t), req)
	if err != nil {
		h.t.Fatalf("Pull: %v", err)
	}
	if job.Type != jobs.TypePull || job.ProjectID != req.ProjectID {
		h.t.Fatalf("Pull returned job %+v", *job)
	}
	done, err := h.runner.Wait(ctxT(h.t), job.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return done
}

// mustPull pulls through Pull and fails the test unless the job completes.
func (h *linkHarness) mustPull(req PullRequest) {
	h.t.Helper()
	if done := h.pullJob(req); done.Status != jobs.StatusCompleted {
		h.t.Fatalf("pull job ended %s: %s", done.Status, done.Error)
	}
}

// teammate is a second machine, with a database of its own, whose user
// records versions as author, connected to h's server: h's fake server, or
// the real server when h has none. On a server with oidc it signs in with
// a token of its own.
func (h *linkHarness) teammate(author string, token string) *linkHarness {
	t := h.t
	t.Helper()
	m := &linkHarness{harness: newHarness(t), runner: jobs.NewMemory(jobs.Options{}), ts: h.ts, fake: h.fake, token: token, refs: map[uuid.UUID][]PublishedRef{}}
	svc, err := local.New(local.Options{
		DB:                  m.db,
		Jobs:                m.runner,
		Pixi:                fakePixi{},
		DataDir:             t.TempDir(),
		ProjectsDir:         filepath.Join(t.TempDir(), "projects"),
		Author:              author,
		DeleteHooks:         []local.DeleteHook{DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{CheckVersionDelete},
		VersionHooks:        []local.VersionHook{VersionChanged},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		m.runner.Close()
		svc.Close()
	})
	m.local = svc
	m.publications = func(_ context.Context, projectID uuid.UUID) ([]PublishedRef, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		return append([]PublishedRef(nil), m.refs[projectID]...), nil
	}
	m.svc = m.newService()
	if _, err := m.svc.Connect(ctxT(t), ConnectRequest{URL: h.row().URL, Token: token}); err != nil {
		t.Fatal(err)
	}
	return m
}

// importServer imports the server project's whole line as a new local
// project called name, as an import from a server does (the import itself
// is a later part of https://github.com/nebari-dev/nebi/issues/734), links
// the two and refreshes the link.
func (h *linkHarness) importServer(serverID, name string) *local.Project {
	h.t.Helper()
	ctx := ctxT(h.t)
	c, err := h.svc.connected(ctx)
	if err != nil {
		h.t.Fatal(err)
	}
	p, job, err := h.local.ImportProject(ctx, local.ImportRequest{
		Name:    name,
		JobType: jobs.TypeServerImport,
		FetchLine: func(ctx context.Context, _ io.Writer, record func(local.PulledVersion) error) (string, error) {
			line, err := h.svc.readVersions(ctx, c, serverID, nil)
			if err != nil {
				return "", err
			}
			if len(line) == 0 {
				return "", fmt.Errorf("server project %s has no versions", serverID)
			}
			for _, sv := range line {
				resp, err := c.api.GetVersionWithResponse(ctx, serverID, sv.ID)
				got, err := decoded(c, resp, err, func() *serverapi.VersionWithFiles { return resp.JSON200 })
				if err != nil {
					return "", err
				}
				sv.Manifest, sv.Lock = got.Manifest, got.Lock
				if err := record(pulledVersionOf(sv)); err != nil {
					return "", err
				}
			}
			return line[len(line)-1].ID, nil
		},
	})
	if err != nil {
		h.t.Fatal(err)
	}
	h.wait(job)
	h.link(p, serverID)
	return p
}

// project returns the project's row.
func (h *linkHarness) project(id uuid.UUID) local.Project {
	h.t.Helper()
	var p local.Project
	if err := h.db.Where("id = ?", id).First(&p).Error; err != nil {
		h.t.Fatal(err)
	}
	return p
}

// tagsHere returns the project's tags on this machine, by name.
func (h *linkHarness) tagsHere(projectID uuid.UUID) map[string]string {
	h.t.Helper()
	var tags []local.ProjectTag
	if err := h.db.Where("project_id = ?", projectID).Find(&tags).Error; err != nil {
		h.t.Fatal(err)
	}
	out := map[string]string{}
	for _, t := range tags {
		out[t.Name] = t.VersionID
	}
	return out
}

// copyTags returns the copy's tag rows of a link as "name server synced",
// with short IDs and "-" for no version.
func (h *linkHarness) copyTags(linkID uuid.UUID) []string {
	h.t.Helper()
	var rows []ServerTag
	if err := h.db.Where("link_id = ?", linkID).Order("name").Find(&rows).Error; err != nil {
		h.t.Fatal(err)
	}
	short := func(id *string) string {
		if id == nil {
			return "-"
		}
		return local.ShortID(*id)
	}
	out := []string{}
	for _, r := range rows {
		out = append(out, fmt.Sprintf("%s %s %s", r.Name, short(r.VersionID), short(r.SyncedVersionID)))
	}
	return out
}

// newPullHarness is newPushHarness: a linkHarness whose fake server checks
// creation times against the real clock.
func newPullHarness(t *testing.T) *linkHarness {
	t.Helper()
	return newPushHarness(t)
}

// newPullHarnessAuth is newPullHarness on a server with authentication.
func newPullHarnessAuth(t *testing.T, auth apigen.AuthType) *linkHarness {
	t.Helper()
	return realClock(newLinkHarnessAuth(t, auth))
}

// withDB runs f in a transaction of the harness's database, failing the
// test on an error.
func (h *linkHarness) withDB(f func(tx *gorm.DB) error) {
	h.t.Helper()
	if err := h.db.Transaction(f); err != nil {
		h.t.Fatal(err)
	}
}
