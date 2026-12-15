package server

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// GetVersion names a version as GetVersionFiles does and returns its row
// of ListVersions, with no network call; ResolveHere names a version here
// the same way and refuses one on the server only; ProjectState is
// GetSync's state.
func TestGetVersionResolveHereProjectState(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)

	// Not linked: sdk/local's names and errors, no sync state.
	plain, pv := h.createProject("plain", "python >=3.12")
	h.net.forbid.Store(true)
	row, err := h.svc.GetVersion(ctxT(t), plain.ID, "latest")
	if err != nil || row.Version == nil || row.Version.ID != pv.ID || row.State != "" || row.ServerTags == nil || row.ServerPublications == nil {
		t.Fatalf("not linked: %+v %v", row, err)
	}
	if state, err := h.svc.ProjectState(ctxT(t), plain.ID); err != nil || state != StateNotLinked {
		t.Errorf("not linked state %q %v", state, err)
	}
	if st, err := h.svc.ProjectStatus(ctxT(t), plain.ID); err != nil || st != (ProjectStatus{State: StateNotLinked}) {
		t.Errorf("not linked status %+v %v", st, err)
	}
	if _, err := h.svc.ResolveHere(ctxT(t), plain.ID, "nosuch"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("ResolveHere of an unknown ref: %v", err)
	}
	h.net.forbid.Store(false)

	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "seaborn")
	h.fake.setTag(serverID, "stable", s2.ID)
	h.refresh(p.ID)

	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	for _, ref := range []string{s2.ID, s2.ID[:6], "stable"} {
		row, err := h.svc.GetVersion(ctxT(t), p.ID, ref)
		if err != nil || row.Version != nil || row.Server == nil || row.Server.ID != s2.ID || row.State != SyncServerOnly || !row.NewestOnServer {
			t.Errorf("%s: %+v %v", ref, row, err)
		}
		var so *VersionServerOnlyError
		if _, err := h.svc.ResolveHere(ctxT(t), p.ID, ref); !errors.As(err, &so) || so.VersionID != s2.ID || !errors.Is(err, ErrVersionServerOnly) {
			t.Errorf("ResolveHere(%s) = %v", ref, err)
		}
		if err := h.svc.CheckHere(ctxT(t), p.ID, ref); !errors.As(err, &so) || so.VersionID != s2.ID {
			t.Errorf("CheckHere(%s) = %v", ref, err)
		}
	}
	row, err = h.svc.GetVersion(ctxT(t), p.ID, "latest")
	if err != nil || row.Version == nil || row.Version.ID != v1.ID || row.State != SyncOnServer || row.Server == nil {
		t.Errorf("latest: %+v %v", row, err)
	}
	for _, ref := range []string{v1.ID, v1.ID[:6], "latest"} {
		if id, err := h.svc.ResolveHere(ctxT(t), p.ID, ref); err != nil || id != v1.ID {
			t.Errorf("ResolveHere(%s) of a version here: %s %v", ref, id, err)
		}
	}
	if _, err := h.svc.ResolveHere(ctxT(t), p.ID, "nosuch"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("ResolveHere of an unknown ref: %v", err)
	}
	if _, err := h.svc.GetVersion(ctxT(t), p.ID, "nosuch"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("unknown ref: %v", err)
	}
	if state, err := h.svc.ProjectState(ctxT(t), p.ID); err != nil || state != StateBehind {
		t.Errorf("state %q %v, want behind", state, err)
	}
	if _, err := h.svc.ProjectState(ctxT(t), uuid.New()); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
	if st, err := h.svc.ProjectStatus(ctxT(t), p.ID); err != nil || st != (ProjectStatus{State: StateBehind}) {
		t.Errorf("status %+v %v, want behind with no tag conflict", st, err)
	}
	if _, err := h.svc.ProjectStatus(ctxT(t), uuid.New()); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("unknown project: %v", err)
	}
}

// A prefix of one version here and one on the server only is ambiguous to
// ResolveHere, as to GetVersion: it never names the one here.
func TestResolveHereAmbiguousAcrossHereAndServer(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "")
	link := h.refresh(p.ID).Link

	// A server version whose ID starts as v1's does: the copy is changed
	// by hand, as no two real IDs are likely to share a prefix.
	twin := v1.ID[:8] + strings.Repeat("0", len(v1.ID)-8)
	if err := h.db.Model(&ServerVersion{}).Where("link_id = ? AND id = ?", link.ID, s2.ID).Update("id", twin).Error; err != nil {
		t.Fatal(err)
	}
	for _, get := range []func() error{
		func() error { _, err := h.svc.GetVersion(ctxT(t), p.ID, v1.ID[:8]); return err },
		func() error { _, err := h.svc.ResolveHere(ctxT(t), p.ID, v1.ID[:8]); return err },
	} {
		if err := get(); !errors.Is(err, local.ErrAmbiguousVersion) {
			t.Errorf("prefix of both: %v, want ErrAmbiguousVersion", err)
		}
	}
}
