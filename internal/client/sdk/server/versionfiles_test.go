package server

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// files is GetVersionFiles with the network forbidden while it runs: it
// reads the copy of the server's line and never the server.
func (h *linkHarness) files(projectID uuid.UUID, ref string) (*VersionFiles, error) {
	h.t.Helper()
	h.net.forbid.Store(true)
	defer h.net.forbid.Store(false)
	return h.svc.GetVersionFiles(ctxT(h.t), projectID, ref)
}

// mustFiles is files, failing the test on an error.
func (h *linkHarness) mustFiles(projectID uuid.UUID, ref string) *VersionFiles {
	h.t.Helper()
	f, err := h.files(projectID, ref)
	if err != nil {
		h.t.Fatalf("GetVersionFiles(%q): %v", ref, err)
	}
	return f
}

// wantLocalFiles fails the test unless f holds the files of v, read here.
func wantLocalFiles(t *testing.T, what string, f *VersionFiles, v *local.ProjectVersion) {
	t.Helper()
	if f.VersionID != v.ID || f.Manifest != v.Manifest || f.Lock != v.Lock || !f.CreatedAt.Equal(v.CreatedAt) || f.ServerOnly {
		t.Errorf("%s: files of %s (server only %v), want those of %s here", what, local.ShortID(f.VersionID), f.ServerOnly, local.ShortID(v.ID))
	}
}

// A project with no link reads its versions as sdk/local names them, with
// sdk/local's errors.
func TestGetVersionFilesNotLinked(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1 := h.createProject("demo", "python >=3.12")
	if _, err := h.local.SetTag(ctxT(t), local.SetTagRequest{ProjectID: p.ID, Name: "first", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	v2 := h.createVersion(p, "numpy >=2")

	for ref, want := range map[string]*local.ProjectVersion{"latest": v2, "first": v1, v1.ID: v1, v2.ID[:6]: v2, strings.ToUpper(v1.ID[:8]): v1} {
		f := h.mustFiles(p.ID, ref)
		wantLocalFiles(t, ref, f, want)
		if f.ProjectName != "demo" {
			t.Errorf("%s: project name %q", ref, f.ProjectName)
		}
	}

	_, err := h.files(p.ID, "nosuch")
	if !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), `no tag or version "nosuch" in project demo`) {
		t.Errorf("unknown tag: %v", err)
	}
	_, err = h.files(p.ID, "abc")
	mustErr(t, err, local.ErrInvalidRequest)
	_, err = h.files(p.ID, "")
	mustErr(t, err, local.ErrInvalidRequest)
	_, err = h.files(uuid.New(), "latest")
	mustErr(t, err, local.ErrNotFound)
}

// On a linked project a version on the server only is read from the copy
// of the server's line, named by its ID, a prefix or a server tag, with no
// network call. Once pulled, it is read from this machine.
func TestGetVersionFilesServerOnly(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "seaborn >=0.13"), "seaborn")
	h.fake.setTag(serverID, "stable", s2.ID)
	link := h.refresh(p.ID).Link

	wantServer := func(what string, f *VersionFiles) {
		t.Helper()
		if f.VersionID != s2.ID || f.Manifest != s2.manifest || f.Lock != s2.lock || !f.CreatedAt.Equal(s2.CreatedAt) || !f.ServerOnly || f.ProjectName != "demo" {
			t.Errorf("%s: %+v, want the files of server version %s from the copy", what, f, local.ShortID(s2.ID))
		}
	}
	for _, ref := range []string{s2.ID, s2.ID[:5], "stable"} {
		wantServer(ref, h.mustFiles(p.ID, ref))
	}
	// latest is this machine's latest version.
	wantLocalFiles(t, "latest", h.mustFiles(p.ID, "latest"), v1)
	wantLocalFiles(t, "v1", h.mustFiles(p.ID, v1.ID[:7]), v1)

	// A tag here comes before a server tag of the same name.
	if _, err := h.local.SetTag(ctxT(t), local.SetTagRequest{ProjectID: p.ID, Name: "stable", VersionID: v1.ID}); err != nil {
		t.Fatal(err)
	}
	wantLocalFiles(t, "stable here", h.mustFiles(p.ID, "stable"), v1)

	_, err := h.files(p.ID, "nosuch")
	if !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), `no tag or version "nosuch" here or on the server`) {
		t.Errorf("unknown tag: %v", err)
	}
	_, err = h.files(p.ID, strings.Repeat("0", 64))
	mustErr(t, err, local.ErrNotFound)
	_, err = h.files(p.ID, "ab")
	mustErr(t, err, local.ErrInvalidRequest)

	// Pulled, it is read from this machine; the copy holds no files.
	h.pull(p.ID, link.ID, s2.ID)
	f := h.mustFiles(p.ID, s2.ID)
	if f.ServerOnly || f.VersionID != s2.ID || f.Manifest != s2.manifest || f.Lock != s2.lock {
		t.Errorf("after the pull: %+v", f)
	}
	if h.copyRow(link.ID, s2.ID).Manifest != "" {
		t.Error("the copy still holds the pulled version's files")
	}
}

// A version on the server only whose files no refresh has fetched yet is
// ErrFilesNotFetched; the next refresh that fetches them makes it
// readable.
func TestGetVersionFilesNotFetched(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, _, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "numpy")
	h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
		if op == "getVersion" {
			return &refusal{status: http.StatusInternalServerError, code: apigen.ErrorCodeInternalError}
		}
		return nil
	})
	if _, err := h.svc.Refresh(ctxT(t), p.ID); err == nil {
		t.Fatal("the refresh did not fail")
	}
	_, err := h.files(p.ID, s2.ID)
	mustErr(t, err, ErrFilesNotFetched)
	if !strings.Contains(err.Error(), "refresh the project") {
		t.Errorf("error %q does not say to refresh", err)
	}

	h.fake.setRefuse(nil)
	h.refresh(p.ID)
	if f := h.mustFiles(p.ID, s2.ID); f.Manifest != s2.manifest || !f.ServerOnly {
		t.Errorf("after the refresh: %+v", f)
	}
}

// The copy of a link that the last refresh found gone or denied is kept,
// and its versions are still read from it. With no connection the link is
// inactive: a version on the server only is not found, and the versions
// here are read as on a project with no link.
func TestGetVersionFilesGoneDeniedDisconnected(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo", "python >=3.12")
	s2 := h.fake.commit(serverID, testManifest("demo", "python >=3.12", "numpy >=2"), "numpy")
	h.refresh(p.ID)

	h.fake.deny(serverID, true)
	_, err := h.svc.Refresh(ctxT(t), p.ID)
	mustErr(t, err, ErrForbidden)
	if f := h.mustFiles(p.ID, s2.ID[:8]); f.Manifest != s2.manifest || !f.ServerOnly {
		t.Errorf("denied: %+v", f)
	}

	h.fake.deny(serverID, false)
	h.fake.deleteProject(serverID)
	_, err = h.svc.Refresh(ctxT(t), p.ID)
	mustErr(t, err, ErrServerProjectGone)
	if h.sync(p.ID).State != StateGone {
		t.Fatal("the link is not gone")
	}
	if f := h.mustFiles(p.ID, s2.ID); f.Lock != s2.lock || !f.ServerOnly {
		t.Errorf("gone: %+v", f)
	}

	if err := h.svc.Disconnect(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	_, err = h.files(p.ID, s2.ID)
	if !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), "in project demo") {
		t.Errorf("disconnected, a version on the server only: %v", err)
	}
	wantLocalFiles(t, "disconnected", h.mustFiles(p.ID, "latest"), v1)
}

// resolveReadRef's order and refusals, on a view built by hand: two
// versions here and two on the server only, with IDs that share prefixes.
func TestResolveReadRef(t *testing.T) {
	t.Parallel()
	id := func(prefix string) string { return prefix + strings.Repeat("0", 64-len(prefix)) }
	here1, here2 := id("aaaa1"), id("bbbb1")
	server1, server2 := id("aaaa2"), id("cccc1")
	stableOnServer := server2
	v := &syncView{
		versions: []local.ProjectVersionSummary{
			{ProjectVersion: local.ProjectVersion{ID: here2, BaseVersionID: &here1}, Tags: []string{"latest", "mine"}},
			{ProjectVersion: local.ProjectVersion{ID: here1}, Tags: []string{"both"}},
		},
		link: &ProjectLink{},
		line: []ServerVersion{{ID: here1}, {ID: server1, BaseVersionID: &here1}, {ID: server2, BaseVersionID: &server1}},
		tags: []ServerTag{{Name: "both", VersionID: &stableOnServer}, {Name: "theirs", VersionID: &server1}, {Name: "gone"}},
	}
	v.index()

	for ref, want := range map[string]string{
		"latest": here2, "mine": here2, "both": here1, "theirs": server1,
		server2: server2, "cccc": server2, "AAAA2": server1, "bbbb": here2,
	} {
		got, err := resolveReadRef(v, ref)
		if err != nil || got != want {
			t.Errorf("%q = %s, %v; want %s", ref, got, err, want)
		}
	}
	for ref, wantErr := range map[string]error{
		"":                      local.ErrInvalidRequest,
		"aaa":                   local.ErrInvalidRequest,
		"aaaa":                  local.ErrAmbiguousVersion,
		"gone":                  local.ErrNotFound,
		"dddd":                  local.ErrNotFound,
		"not-a-tag":             local.ErrNotFound,
		strings.Repeat("a", 65): local.ErrNotFound,
	} {
		if _, err := resolveReadRef(v, ref); !errors.Is(err, wantErr) {
			t.Errorf("%q: error %v, want %v", ref, err, wantErr)
		}
	}

	empty := &syncView{link: &ProjectLink{}}
	empty.index()
	if _, err := resolveReadRef(empty, "latest"); !errors.Is(err, local.ErrNotFound) {
		t.Errorf("latest of a project with no versions here: %v", err)
	}
}
