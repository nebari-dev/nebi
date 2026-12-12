package server

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"path/filepath"
	"testing"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// otherLink records a link of the project to a project on another server,
// at url, whose copy of the line is versions, the first first, as a push to
// that server and a refresh while it was the connected one leave it. The
// link is inactive while the harness is connected to its own server.
func (h *linkHarness) otherLink(projectID uuid.UUID, url string, versions ...*local.ProjectVersion) *ProjectLink {
	h.t.Helper()
	var l *ProjectLink
	h.withDB(func(tx *gorm.DB) error {
		var err error
		l, err = createLink(tx, newLink{ProjectID: projectID, ServerURL: url, ServerProjectID: uuid.NewString(), ServerProjectName: "elsewhere"}, h.clock.Now())
		if err != nil {
			return err
		}
		line := make([]ServerVersion, len(versions))
		for i, v := range versions {
			line[i] = ServerVersion{
				ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
				Description: v.Description, CreatedAt: v.CreatedAt, PushedBy: v.Author, PushedAt: v.CreatedAt,
			}
		}
		_, err = applyLine(tx, l, nil, line)
		return err
	})
	return l
}

// copyRowOther returns one row of a link's copy of the line, without its
// files.
func (h *linkHarness) copyRowOther(linkID uuid.UUID, id string) ServerVersion {
	h.t.Helper()
	sv := h.copyRow(linkID, id)
	sv.Manifest, sv.Lock = "", ""
	return sv
}

// testPublication is one reference a version is published under on this
// machine, as sdk/registry keeps it in client_publications: the harness's
// Options.Publications reads them, and its delete check and version hook
// (publicationCheck, movePublications) do what registry.CheckVersionDelete
// and registry.MovePublications do, in the transaction of the delete or
// the rebase, as the composition roots wire them.
type testPublication struct {
	ID         uint      `gorm:"primaryKey"`
	ProjectID  uuid.UUID `gorm:"type:text;index"`
	VersionID  string
	Host       string
	Repository string
	Tag        string
	Digest     string
}

func (testPublication) TableName() string { return "test_publications" }

// newLocal gives h a project SDK over its database, whose user records
// versions as author, with this package's hooks and the stand-ins for
// sdk/registry's in its options, in the order the composition roots use.
func (h *linkHarness) newLocal(author string) {
	h.t.Helper()
	h.newLocalWith(h.runner, fakePixi{}, author)
}

// newLocalWith is newLocal with the job runner and the pixi the project
// SDK uses: a test that needs a job's own error or a failing install
// passes its own.
func (h *linkHarness) newLocalWith(runner local.JobRunner, pixi local.PixiRunner, author string) {
	t := h.t
	t.Helper()
	svc := newLocalService(t, h.harness, runner, pixi, author)
	t.Cleanup(h.runner.Close)
	h.local = svc
	h.publications = func(ctx context.Context, projectID uuid.UUID) ([]PublishedRef, error) {
		var rows []testPublication
		if err := h.db.WithContext(ctx).Where("project_id = ?", projectID).Order("id").Find(&rows).Error; err != nil {
			return nil, err
		}
		out := make([]PublishedRef, len(rows))
		for i, r := range rows {
			out[i] = PublishedRef{VersionID: r.VersionID, Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest}
		}
		return out, nil
	}
}

// newLocalService returns a project SDK over h's database with the options
// newLocal gives it, and closes it when the test ends. A test that needs a
// second one over the same database, as after a restart, calls it itself.
func newLocalService(t *testing.T, h *harness, runner local.JobRunner, pixi local.PixiRunner, author string) *local.Service {
	t.Helper()
	if err := h.db.AutoMigrate(&testPublication{}); err != nil {
		t.Fatal(err)
	}
	svc, err := local.New(local.Options{
		DB:                  h.db,
		Jobs:                runner,
		Pixi:                pixi,
		DataDir:             t.TempDir(),
		ProjectsDir:         filepath.Join(t.TempDir(), "projects"),
		Author:              author,
		DeleteHooks:         []local.DeleteHook{DeleteLinks},
		VersionDeleteChecks: []local.VersionDeleteCheck{CheckVersionDelete, publicationCheck},
		VersionHooks:        []local.VersionHook{movePublications, VersionChanged},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(svc.Close)
	return svc
}

// publicationCheck refuses the delete of a version with publications,
// unless the request forgets them, as registry.CheckVersionDelete does.
func publicationCheck(tx *gorm.DB, req local.DeleteVersionRequest) error {
	if req.ForgetPublications {
		return nil
	}
	var rows []testPublication
	if err := tx.Where("project_id = ? AND version_id = ?", req.ProjectID, req.VersionID).Order("id").Find(&rows).Error; err != nil {
		return err
	}
	if len(rows) == 0 {
		return nil
	}
	pubs := make([]local.VersionPublication, len(rows))
	for i, r := range rows {
		pubs[i] = local.VersionPublication{Host: r.Host, Repository: r.Repository, Tag: r.Tag, Digest: r.Digest, Status: "published"}
	}
	return &local.VersionPublishedError{ProjectID: req.ProjectID, VersionID: req.VersionID, Publications: pubs}
}

// movePublications moves a rebased version's publications to its new ID
// and deletes a deleted version's, as registry.MovePublications does.
func movePublications(tx *gorm.DB, projectID uuid.UUID, oldID, newID string) error {
	q := tx.Model(&testPublication{}).Where("project_id = ? AND version_id = ?", projectID, oldID)
	if newID == "" {
		return q.Delete(&testPublication{}).Error
	}
	return q.Update("version_id", newID).Error
}

// publishedHere returns the project's publications on this machine as
// "host/repository:tag short-id".
func (h *linkHarness) publishedHere(projectID uuid.UUID) []string {
	h.t.Helper()
	refs, err := h.publications(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatal(err)
	}
	out := []string{}
	for _, r := range refs {
		out = append(out, fmt.Sprintf("%s/%s:%s %s", r.Host, r.Repository, r.Tag, local.ShortID(r.VersionID)))
	}
	return out
}

// rebaseNow runs a rebase as its job does, in the test's goroutine, and
// returns the job's error as it is, so a test can match the typed error.
func (h *linkHarness) rebaseNow(projectID uuid.UUID, log io.Writer) error {
	h.t.Helper()
	ctx := ctxT(h.t)
	url, err := h.svc.prepareSyncJob(ctx, projectID)
	if err != nil {
		return err
	}
	if log == nil {
		log = io.Discard
	}
	return h.svc.runRebase(ctx, log, projectID, url)
}

// rebaseJob rebases through Rebase and its job, waits for the job and
// returns it whatever its status.
func (h *linkHarness) rebaseJob(projectID uuid.UUID) jobs.Job {
	h.t.Helper()
	job, err := h.svc.Rebase(ctxT(h.t), projectID)
	if err != nil {
		h.t.Fatalf("Rebase: %v", err)
	}
	if job.Type != jobs.TypeRebase || job.ProjectID != projectID {
		h.t.Fatalf("Rebase returned job %+v", *job)
	}
	done, err := h.runner.Wait(ctxT(h.t), job.ID)
	if err != nil {
		h.t.Fatal(err)
	}
	return done
}

// mustRebase rebases through Rebase and returns what moved, failing the
// test unless the job completes.
func (h *linkHarness) mustRebase(projectID uuid.UUID) []local.RebasedVersion {
	h.t.Helper()
	done := h.rebaseJob(projectID)
	if done.Status != jobs.StatusCompleted {
		h.t.Fatalf("rebase job ended %s: %s", done.Status, done.Error)
	}
	var moved []local.RebasedVersion
	if err := json.Unmarshal(done.Result, &moved); err != nil {
		h.t.Fatalf("the rebase job's result %s: %v", done.Result, err)
	}
	return moved
}

// recordAt records a version of the project on its latest, with manifest
// and the creation time at, as sdk/local records a pulled one. It stands
// for a version made here while this machine's clock read at: sdk/local
// dates the versions it makes with the system clock, which a test cannot
// set from this package. Nothing about it is on a server.
func (h *linkHarness) recordAt(p *local.Project, manifest string, at time.Time) *local.ProjectVersion {
	h.t.Helper()
	latest := h.version(p.ID, "latest")
	lock := fakeLockFor(manifest)
	at = at.UTC().Truncate(time.Microsecond)
	pv := local.PulledVersion{
		ID:                       artifact.VersionID(artifact.VersionInputs{Base: &latest.ID, Manifest: manifest, Lock: lock, Author: latest.Author, CreatedAt: at}),
		BaseVersionID:            &latest.ID,
		EnvironmentSpecification: local.EnvironmentSpecification{Manifest: manifest, Lock: lock},
		Author:                   latest.Author,
		CreatedAt:                at,
	}
	v, err := h.local.RecordPulledVersion(ctxT(h.t), p.ID, pv, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return v
}
