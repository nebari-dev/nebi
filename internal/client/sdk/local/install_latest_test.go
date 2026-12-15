package local

import (
	"context"
	"errors"
	"reflect"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"gorm.io/gorm"
)

// The tests here cover backend change 1 of
// https://github.com/nebari-dev/nebi/issues/740: an older version installed
// on purpose is remembered, and the projects list says whether it offers
// Install latest, with the installed and the latest version of each project
// (assumption 13 of https://github.com/nebari-dev/nebi/issues/745).

// wantOffer checks OfferInstallLatest of the project in GetProject and in
// ListProjects.
func (h *harness) wantOffer(p *Project, want bool) {
	h.t.Helper()
	if got := h.detail(p.ID).OfferInstallLatest; got != want {
		h.t.Fatalf("GetProject: OfferInstallLatest = %v, want %v", got, want)
	}
	list, err := h.svc.ListProjects(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	for _, s := range list {
		if s.ID == p.ID && s.OfferInstallLatest != want {
			h.t.Fatalf("ListProjects: OfferInstallLatest = %v, want %v", s.OfferInstallLatest, want)
		}
	}
}

// wantPassedOver checks the project's PassedOverVersionID.
func (h *harness) wantPassedOver(p *Project, want *string) {
	h.t.Helper()
	if got := h.projectRow(p.ID).PassedOverVersionID; !sameVersion(got, want) {
		h.t.Fatalf("PassedOverVersionID = %v, want %v", deref(got), deref(want))
	}
}

// installed installs version id of p and requires the install to complete.
func (h *harness) installed(p *Project, id string) {
	h.t.Helper()
	if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &id}); job.Status != jobs.StatusCompleted {
		h.t.Fatalf("install of %s: %+v", ShortID(id), job)
	}
}

func TestInstallLatestIsOfferedForANewerVersion(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("offer", true)
	h.wantOffer(p, false)

	// A version made on this machine is newer than the installed one.
	v2 := h.copyOf(p, v1.ID, "second")
	h.wantOffer(p, true)

	// Installing the latest version takes the offer away.
	h.installed(p, v2.ID)
	h.wantOffer(p, false)
	h.wantPassedOver(p, nil)
}

func TestAnOlderVersionInstalledOnPurposeIsRemembered(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("on-purpose", true)
	v2 := h.copyOf(p, v1.ID, "second")
	v3 := h.copyOf(p, v1.ID, "third")
	h.installed(p, v3.ID)

	// Installing an older version passes the latest over: the row shows
	// Uninstall again.
	h.installed(p, v1.ID)
	h.wantPassedOver(p, &v3.ID)
	h.wantOffer(p, false)

	// Installing another older version keeps remembering the latest.
	h.installed(p, v2.ID)
	h.wantPassedOver(p, &v3.ID)
	h.wantOffer(p, false)

	// A version newer than the remembered one brings the offer back.
	v4 := h.copyOf(p, v1.ID, "fourth")
	h.wantOffer(p, true)
	if d := h.detail(p.ID); d.LatestVersion == nil || d.LatestVersion.ID != v4.ID || d.InstalledVersion == nil || d.InstalledVersion.ID != v2.ID {
		t.Fatalf("installed %+v, latest %+v, want version 2 and version 4", d.InstalledVersion, d.LatestVersion)
	}

	// Installing the newest clears what was remembered.
	h.installed(p, v4.ID)
	h.wantPassedOver(p, nil)
	h.wantOffer(p, false)
}

func TestAPulledVersionBringsTheOfferBack(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("pulled", true)
	v2 := h.copyOf(p, v1.ID, "second")
	h.installed(p, v1.ID)
	h.wantOffer(p, false)

	pv := pulledOn(&v2.ID, "teammate", "alice", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	if _, err := h.svc.RecordPulledVersion(context.Background(), p.ID, pv, nil); err != nil {
		t.Fatal(err)
	}
	h.wantOffer(p, true)
}

func TestNothingInstalledOffersNoInstallLatest(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("nothing", false)
	h.copyOf(p, v1.ID, "second")
	h.wantOffer(p, false)
	d := h.detail(p.ID)
	if d.State != StateNotInstalled || d.InstalledVersion != nil || d.LatestVersion == nil {
		t.Fatalf("state %s, installed %+v, latest %+v: want not_installed, none and the latest", d.State, d.InstalledVersion, d.LatestVersion)
	}
}

func TestUninstallAndReinstallKeepTheRememberedVersion(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("reinstall", true)
	v2 := h.copyOf(p, v1.ID, "second")
	h.installed(p, v1.ID)
	h.wantPassedOver(p, &v2.ID)

	if job := h.uninstall(p.ID); job.Status != jobs.StatusCompleted {
		t.Fatalf("uninstall: %+v", job)
	}
	// Nothing is installed: the row offers Install, not Install latest.
	h.wantOffer(p, false)
	h.wantPassedOver(p, &v2.ID)
	if d := h.detail(p.ID); d.InstalledVersion != nil || d.InstalledVersionID != nil {
		t.Fatalf("after an uninstall installed = %+v", d.InstalledVersion)
	}

	// An install with no version installs the last installed one, version
	// 1, which is not the latest: it is on purpose too.
	if job := h.install(InstallRequest{ProjectID: p.ID}); job.Status != jobs.StatusCompleted {
		t.Fatalf("reinstall: %+v", job)
	}
	h.wantInstalled(p, v1)
	h.wantPassedOver(p, &v2.ID)
	h.wantOffer(p, false)
}

func TestAFailedInstallChangesNothingRemembered(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("failed", true)
	v2 := h.copyOf(p, v1.ID, "second")
	h.installed(p, v1.ID)
	h.wantPassedOver(p, &v2.ID)

	// A failed install of the latest version does not clear it.
	h.setPixi(func(f *fakePixi) { f.installErr = errors.New("download failed") })
	if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v2.ID}); job.Status != jobs.StatusFailed {
		t.Fatalf("install: %+v, want it failed", job)
	}
	h.wantPassedOver(p, &v2.ID)
	// Nothing is installed after a failed install: no Install latest.
	h.wantOffer(p, false)

	// A failed install of an older version does not set it either.
	h.setPixi(func(f *fakePixi) { f.installErr = nil })
	h.installed(p, v2.ID)
	h.wantPassedOver(p, nil)
	h.setPixi(func(f *fakePixi) { f.installErr = errors.New("download failed") })
	if job := h.install(InstallRequest{ProjectID: p.ID, VersionID: &v1.ID}); job.Status != jobs.StatusFailed {
		t.Fatalf("install: %+v, want it failed", job)
	}
	h.wantPassedOver(p, nil)
	h.wantOffer(p, false)
}

// Deleting the version that was passed over moves the memory to its base,
// the new latest version, which was passed over with it.
func TestDeletingTheRememberedVersion(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("deleted", true)
	v2 := h.copyOf(p, v1.ID, "second")
	v3 := h.copyOf(p, v1.ID, "third")
	h.installed(p, v1.ID)
	h.wantPassedOver(p, &v3.ID)

	if err := h.svc.DeleteVersion(context.Background(), DeleteVersionRequest{ProjectID: p.ID, VersionID: v3.ID}); err != nil {
		t.Fatal(err)
	}
	h.wantPassedOver(p, &v2.ID)
	h.wantOffer(p, false)

	// Deleting down to the installed version leaves nothing to offer.
	if err := h.svc.DeleteVersion(context.Background(), DeleteVersionRequest{ProjectID: p.ID, VersionID: v2.ID}); err != nil {
		t.Fatal(err)
	}
	h.wantPassedOver(p, &v1.ID)
	h.wantOffer(p, false)

	h.copyOf(p, v1.ID, "fourth")
	h.wantOffer(p, true)
}

// Taking the server's versions deletes the unpushed versions and records
// the server's: a server version is newer than what was passed over.
func TestTakingTheServersVersionsChangesTheLatest(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("reset", true)
	u1 := h.copyOf(p, v1.ID, "unpushed")
	h.installed(p, v1.ID)
	h.wantPassedOver(p, &u1.ID)

	if err := h.svc.DeleteVersions(context.Background(), DeleteVersionsRequest{ProjectID: p.ID, VersionIDs: []string{u1.ID}}); err != nil {
		t.Fatal(err)
	}
	h.wantPassedOver(p, &v1.ID)
	h.wantOffer(p, false)

	pv := pulledOn(&v1.ID, "server", "alice", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	if _, err := h.svc.RecordPulledVersion(context.Background(), p.ID, pv, nil); err != nil {
		t.Fatal(err)
	}
	h.wantOffer(p, true)
}

// A rebase records the passed-over version again under a new ID, with the
// same files, and the memory follows it.
func TestARebaseMovesTheRememberedVersion(t *testing.T) {
	h := newHarness(t)
	p, v1 := h.newProject("rebase", true)
	u1 := h.copyOf(p, v1.ID, "unpushed")
	h.installed(p, v1.ID)

	s1 := pulledOn(&v1.ID, "server", "alice", time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC))
	moved, err := h.svc.RebaseVersions(context.Background(), RebaseRequest{
		ProjectID: p.ID, ServerVersions: []PulledVersion{s1}, Unpushed: []string{u1.ID}, Onto: s1.ID,
	})
	if err != nil {
		t.Fatal(err)
	}
	h.wantPassedOver(p, &moved[0].NewID)
	h.wantOffer(p, false)
	if d := h.detail(p.ID); d.LatestVersion == nil || d.LatestVersion.ID != moved[0].NewID {
		t.Fatalf("latest = %+v, want the rebased version %s", d.LatestVersion, ShortID(moved[0].NewID))
	}
}

func TestAProjectWithNoVersionsOffersNothing(t *testing.T) {
	h := newHarness(t)
	h.setPixi(func(f *fakePixi) { f.lockErr = errors.New("unsolvable") })
	p, job := h.mustCreate(specRequest("no-versions"))
	if job.Status != jobs.StatusFailed {
		t.Fatalf("create: %+v, want it failed", job)
	}
	d := h.detail(p.ID)
	if d.State != StateLockFailed || d.LatestVersion != nil || d.InstalledVersion != nil || d.OfferInstallLatest {
		t.Fatalf("got %+v, want lock_failed with no versions and no offer", d.ProjectSummary)
	}
}

func TestTheListCarriesTheInstalledAndLatestVersion(t *testing.T) {
	h := newHarness(t)
	a, a1 := h.newProject("alpha", true)
	if _, err := h.svc.SetTag(context.Background(), SetTagRequest{ProjectID: a.ID, Name: "v1", VersionID: a1.ID}); err != nil {
		t.Fatal(err)
	}
	a2 := h.copyOf(a, a1.ID, "Added seaborn", "stable", "gpu")
	b, b1 := h.newProject("beta", false)

	list, err := h.svc.ListProjects(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(list) != 2 {
		t.Fatalf("got %d projects, want 2", len(list))
	}
	want := map[uuid.UUID][2]*VersionBrief{
		a.ID: {
			{ID: a1.ID, Description: a1.Description, Tags: []string{"v1"}, CreatedAt: a1.CreatedAt},
			{ID: a2.ID, Description: "Added seaborn", Tags: []string{LatestTag, "gpu", "stable"}, CreatedAt: a2.CreatedAt},
		},
		b.ID: {nil, {ID: b1.ID, Description: b1.Description, Tags: []string{LatestTag}, CreatedAt: b1.CreatedAt}},
	}
	for _, s := range list {
		w := want[s.ID]
		if !reflect.DeepEqual(s.InstalledVersion, w[0]) {
			t.Errorf("%s: installed = %+v, want %+v", s.Name, s.InstalledVersion, w[0])
		}
		if !reflect.DeepEqual(s.LatestVersion, w[1]) {
			t.Errorf("%s: latest = %+v, want %+v", s.Name, s.LatestVersion, w[1])
		}
	}
}

// The versions and tags of the list are read for the whole list at once,
// not once per project.
func TestTheListReadsTagsOnce(t *testing.T) {
	h := newHarness(t)
	for _, name := range []string{"one", "two", "three"} {
		p, v1 := h.newProject(name, true)
		h.copyOf(p, v1.ID, "second", "t")
	}
	var reads atomic.Int64
	if err := h.db.Callback().Query().Before("gorm:query").Register("test:count_tags", func(tx *gorm.DB) {
		if tx.Statement.Table == "client_project_tags" {
			reads.Add(1)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := h.svc.ListProjects(context.Background()); err != nil {
		t.Fatal(err)
	}
	if n := reads.Load(); n != 1 {
		t.Fatalf("the list read the tags %d times, want once", n)
	}
}
