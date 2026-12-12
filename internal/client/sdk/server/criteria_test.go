package server

import (
	"context"
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// TestRefreshRefusesALineThatIsNotOneChain: a whole line read through
// Refresh that forks, cycles or lists a version twice fails with
// ErrUnsupportedServer, and the copy is unchanged.
func TestRefreshRefusesALineThatIsNotOneChain(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	ver := func(base *string, deps string) fakeVersion {
		m := testManifest("demo", deps)
		return newFakeVersion(base, m, fakeLockFor(m), "carol", "", at)
	}
	for _, tc := range []struct {
		name string
		line func() []apigen.Version
	}{
		{"a fork", func() []apigen.Version {
			a := ver(nil, "")
			b, c := ver(&a.ID, "numpy >=1"), ver(&a.ID, "numpy >=2")
			return []apigen.Version{a.Version, b.Version, c.Version}
		}},
		{"a cycle", func() []apigen.Version {
			a := ver(nil, "")
			b := ver(&a.ID, "numpy >=1")
			c := ver(&b.ID, "numpy >=2")
			// b's base is c: b and c form a cycle after a.
			b.BaseVersionID = &c.ID
			return []apigen.Version{a.Version, b.Version, c.Version}
		}},
		{"a version twice", func() []apigen.Version {
			a := ver(nil, "")
			b := ver(&a.ID, "numpy >=1")
			return []apigen.Version{a.Version, b.Version, b.Version}
		}},
		{"two first versions", func() []apigen.Version {
			return []apigen.Version{ver(nil, "").Version, ver(nil, "numpy >=1").Version}
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			h := newLinkHarness(t)
			p, _, _ := h.linkedProject("demo")
			link := h.sync(p.ID).Link
			before := h.snapshot(link.ID)
			line := tc.line()
			h.ts.stub.ListVersionsFunc = func(_ context.Context, req apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
				if req.Params.After != nil {
					// The copy's last version is not in this line.
					r := &refusal{status: 404, code: apigen.ErrorCodeNotFound, details: map[string]any{"version_id": *req.Params.After}}
					return apigen.ListVersionsdefaultJSONResponse{StatusCode: r.status, Body: r.body()}, nil
				}
				return apigen.ListVersions200JSONResponse{Versions: line}, nil
			}
			_, err := h.svc.Refresh(ctxT(t), p.ID)
			mustErr(t, err, ErrUnsupportedServer)
			if after := h.snapshot(link.ID); after != before {
				t.Fatalf("the copy changed:\n%s\nwas\n%s", after, before)
			}
		})
	}
}

// dirState is every file under dir with a hash of its content, its mode
// and its modification time.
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
		line := fmt.Sprintf("%s %v %v", path, info.Mode(), info.ModTime().UnixNano())
		if !d.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			line += fmt.Sprintf(" %x", sha256.Sum256(data))
		}
		lines = append(lines, line)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(lines)
	return strings.Join(lines, "\n")
}

// TestRefreshWritesNoProjectFile: the "No install" criterion for a
// refresh. A refresh that records server versions, tags and records and
// fetches their files writes nothing under the projects directory.
func TestRefreshWritesNoProjectFile(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo")
	for i := 0; i < 3; i++ {
		h.fake.commit(serverID, testManifest("demo", fmt.Sprintf("numpy >=%d", i+2)), "")
	}
	h.fake.setTag(serverID, "stable", v1.ID)
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: "acme/demo", Tag: "1", Digest: "sha256:1"}, v1.ID)
	root := filepath.Dir(p.Path)
	before := dirState(t, root)
	ps := h.refresh(p.ID)
	if ps.State != StateBehind || len(ps.Missing) != 3 {
		t.Fatalf("after the refresh: %+v", ps)
	}
	if after := dirState(t, root); after != before {
		t.Fatalf("the refresh wrote under the projects directory:\n%s\nwas\n%s", after, before)
	}
}

// TestRefreshOrdersByBaseNotCreationTime: the "Order" criterion for the
// copy. Server versions whose creation times run backwards are in the
// copy, the version list and Missing in the order of their bases, and
// the latest is the one no version is based on.
func TestRefreshOrdersByBaseNotCreationTime(t *testing.T) {
	t.Parallel()
	h := newLinkHarness(t)
	p, v1, serverID := h.linkedProject("demo")
	ids := []string{v1.ID}
	base := v1.ID
	at := h.clock.Now().Add(-time.Hour)
	for i := 0; i < 4; i++ {
		m := testManifest("demo", fmt.Sprintf("numpy >=%d", i+2))
		b := base
		// Each version is dated a day before the one it is based on.
		v := newFakeVersion(&b, m, fakeLockFor(m), "carol", "", at.Add(-time.Duration(i+1)*24*time.Hour))
		if r := h.fake.accept(serverID, v); r != nil {
			t.Fatalf("accept: %+v", *r)
		}
		ids = append(ids, v.ID)
		base = v.ID
	}
	ps := h.refresh(p.ID)
	link := ps.Link
	if got := h.copyIDs(link.ID); !equal(got, ids) {
		t.Fatalf("copy order: %v, want %v", got, ids)
	}
	if *link.LatestVersionID != ids[4] {
		t.Fatalf("latest: %s", *link.LatestVersionID)
	}
	for i, mv := range ps.Missing {
		if mv.ID != ids[i+1] {
			t.Fatalf("missing %d is %s, want %s", i, mv.ID, ids[i+1])
		}
	}
	if got := states(h.rows(p.ID)); !equal(got, want(ids[4], SyncServerOnly, ids[3], SyncServerOnly, ids[2], SyncServerOnly, ids[1], SyncServerOnly, ids[0], SyncOnServer)) {
		t.Fatalf("rows: %v", got)
	}
}
