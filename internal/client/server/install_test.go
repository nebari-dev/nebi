package server

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

func installURL(projectID uuid.UUID) string {
	return api.Prefix + "/projects/" + projectID.String() + "/install"
}

func uninstallURL(projectID uuid.UUID) string {
	return api.Prefix + "/projects/" + projectID.String() + "/uninstall"
}

// installedVersion returns the project's installed version ID, or nil.
func (e jobEnv) installedVersion(t *testing.T, id uuid.UUID) *string {
	t.Helper()

	return decodeResponse[api.ProjectDetail](t, do(e.h, http.MethodGet, api.Prefix+"/projects/"+id.String()), http.StatusOK).InstalledVersionID
}

// POST /projects/{id}/install answers 202 with the install job, with and
// without version_id.
func TestInstallProject(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "install-me")
	first := *e.listedProjectLatest(t, p.ID)
	second := e.resolvedVersion(t, p, "second")

	for _, tt := range []struct {
		name, body, want string
	}{
		{"latest without version_id", `{}`, second},
		{"a given version", `{"version_id": "` + first + `"}`, first},
		{"the last installed without version_id", `{"force": false}`, first},
	} {
		t.Run(tt.name, func(t *testing.T) {
			out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodPost, installURL(p.ID), withBody(tt.body)), http.StatusAccepted)
			if out.Job.Type != string(jobs.TypeInstall) || out.Job.ProjectID != p.ID.String() || out.Job.ProjectName != "install-me" {
				t.Fatalf("job %+v, want the install job of install-me", out.Job)
			}

			// The job names the version it installs from the start, also
			// when no version_id was given.
			if out.Job.VersionID != tt.want {
				t.Fatalf("job version_id %q, want %s", out.Job.VersionID, tt.want)
			}

			if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
				t.Fatalf("install job %+v", j)
			}

			if j := decodeResponse[api.Job](t, do(e.h, http.MethodGet, api.Prefix+"/jobs/"+out.Job.ID), http.StatusOK); j.VersionID != tt.want {
				t.Errorf("finished job version_id %q, want %s", j.VersionID, tt.want)
			}

			if got := e.installedVersion(t, p.ID); got == nil || *got != tt.want {
				t.Errorf("installed version %v, want %s", got, tt.want)
			}
		})
	}
}

// POST /projects/{id}/uninstall answers 202 with the uninstall job, and
// 409 not_installed when there is nothing to remove.
func TestUninstallProject(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "uninstall-me")

	wantError(t, do(e.h, http.MethodPost, uninstallURL(p.ID)), http.StatusConflict, api.CodeNotInstalled)

	out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{}`)), http.StatusAccepted)
	e.wait(t, parseTestID(t, out.Job.ID))

	installed := e.installedVersion(t, p.ID)
	out = decodeResponse[api.JobResponse](t, do(e.h, http.MethodPost, uninstallURL(p.ID)), http.StatusAccepted)
	if out.Job.Type != string(jobs.TypeUninstall) || out.Job.ProjectID != p.ID.String() || out.Job.ProjectName != "uninstall-me" {
		t.Fatalf("job %+v, want the uninstall job of uninstall-me", out.Job)
	}
	if installed == nil || out.Job.VersionID != *installed {
		t.Fatalf("uninstall job version_id %q, want the installed version %v", out.Job.VersionID, installed)
	}

	if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
		t.Fatalf("uninstall job %+v", j)
	}

	if got := e.installedVersion(t, p.ID); got != nil {
		t.Errorf("installed version %s after uninstall, want none", *got)
	}

	wantError(t, do(e.h, http.MethodPost, uninstallURL(p.ID)), http.StatusConflict, api.CodeNotInstalled)
}

// lockFailsPixi is fakePixi whose lock fails, so a create job records no
// version.
type lockFailsPixi struct{ fakePixi }

func (lockFailsPixi) Lock(context.Context, string, io.Writer) error {
	return errors.New("no solution")
}

// Each typed error of install and uninstall maps to its status and code.
func TestInstallErrors(t *testing.T) {
	e := newJobEnv(t)
	p := e.createProject(t, "errors")
	manifestPath := filepath.Join(p.Path, artifact.ManifestFile)

	t.Run("not found", func(t *testing.T) {
		wantError(t, do(e.h, http.MethodPost, installURL(uuid.New()), withBody(`{}`)), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(e.h, http.MethodPost, api.Prefix+"/projects/nope/install", withBody(`{}`)), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{"version_id": "`+uuid.NewString()+`"}`)), http.StatusNotFound, api.CodeNotFound)
		wantError(t, do(e.h, http.MethodPost, uninstallURL(uuid.New())), http.StatusNotFound, api.CodeNotFound)
	})

	t.Run("bad body", func(t *testing.T) {
		wantError(t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{"version": "latest"}`)), http.StatusBadRequest, api.CodeInvalidBody)
		wantError(t, do(e.h, http.MethodPost, installURL(p.ID)), http.StatusBadRequest, api.CodeInvalidBody)
	})

	t.Run("working copy modified", func(t *testing.T) {
		manifest, err := os.ReadFile(manifestPath)
		if err != nil {
			t.Fatal(err)
		}

		if err := os.WriteFile(manifestPath, append(manifest, "# edit\n"...), 0o644); err != nil {
			t.Fatal(err)
		}

		t.Cleanup(func() { _ = os.WriteFile(manifestPath, manifest, 0o644) })

		body := wantError(t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{}`)), http.StatusConflict, api.CodeWorkingCopyModified)
		if files, _ := body.Details["files"].([]any); len(files) != 1 || files[0] != artifact.ManifestFile {
			t.Errorf("details %v, want files [%s]", body.Details, artifact.ManifestFile)
		}

		// force overwrites the edit.
		out := decodeResponse[api.JobResponse](t, do(e.h, http.MethodPost, installURL(p.ID), withBody(`{"force": true}`)), http.StatusAccepted)
		if j := e.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusCompleted {
			t.Fatalf("forced install %+v", j)
		}
	})

	t.Run("project busy", func(t *testing.T) {
		h := newHold()
		j := e.submit(t, p.ID, jobs.TypeInstall, h.body)
		h.waitStarted(t)

		for _, rec := range []*httptest.ResponseRecorder{
			do(e.h, http.MethodPost, installURL(p.ID), withBody(`{}`)),
			do(e.h, http.MethodPost, uninstallURL(p.ID)),
		} {
			body := wantError(t, rec, http.StatusConflict, api.CodeProjectBusy)
			if ids, _ := body.Details["job_ids"].([]any); len(ids) != 1 || ids[0] != j.ID.String() || body.Details["project_id"] != p.ID.String() {
				t.Errorf("details %v, want job_ids [%s] and project_id %s", body.Details, j.ID, p.ID)
			}
		}

		close(h.release)
		e.wait(t, j.ID)
	})

	t.Run("working copy missing", func(t *testing.T) {
		gone := e.createProject(t, "gone")
		if err := os.RemoveAll(gone.Path); err != nil {
			t.Fatal(err)
		}

		wantError(t, do(e.h, http.MethodPost, installURL(gone.ID), withBody(`{}`)), http.StatusConflict, api.CodeWorkingCopyMissing)
	})

	t.Run("no versions", func(t *testing.T) {
		opts := testOptionsWithPixi(t, jobs.Options{}, lockFailsPixi{})
		fe := jobEnv{opts: opts, h: newHandler(t, opts)}
		out := decodeResponse[api.CreatedProject](t, do(fe.h, http.MethodPost, api.Prefix+"/projects", withBody(createFakeProjectBody(t, "unsolved"))), http.StatusAccepted)
		if j := fe.wait(t, parseTestID(t, out.Job.ID)); j.Status != jobs.StatusFailed {
			t.Fatalf("create job %+v, want it failed", j)
		}

		wantError(t, do(fe.h, http.MethodPost, installURL(parseTestID(t, out.Project.ID)), withBody(`{}`)), http.StatusConflict, api.CodeNoVersions)
	})
}
