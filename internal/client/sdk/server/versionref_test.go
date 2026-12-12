package server

import (
	"errors"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// GetVersion names a version as GetVersionFiles does and returns its row
// of ListVersions, with no network call; CheckHere says which refs name a
// version on the server only; ProjectState is GetSync's state.
func TestGetVersionCheckHereProjectState(t *testing.T) {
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
	if err := h.svc.CheckHere(ctxT(t), plain.ID, "nosuch"); err != nil {
		t.Errorf("CheckHere of an unknown ref: %v", err)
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
		if err := h.svc.CheckHere(ctxT(t), p.ID, ref); !errors.As(err, &so) || so.VersionID != s2.ID || !errors.Is(err, ErrVersionServerOnly) {
			t.Errorf("CheckHere(%s) = %v", ref, err)
		}
	}
	row, err = h.svc.GetVersion(ctxT(t), p.ID, "latest")
	if err != nil || row.Version == nil || row.Version.ID != v1.ID || row.State != SyncOnServer || row.Server == nil {
		t.Errorf("latest: %+v %v", row, err)
	}
	if err := h.svc.CheckHere(ctxT(t), p.ID, v1.ID); err != nil {
		t.Errorf("CheckHere of a version here: %v", err)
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
}
