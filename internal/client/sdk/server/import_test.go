package server

import (
	"context"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// The tests here cover the import of a server project as a new local
// project, the "Import from a server in the SDK" part of
// https://github.com/nebari-dev/nebi/issues/734.

// fakeLine returns the fake server's line of a project, the first first,
// with files.
func (fs *fakeServer) fakeLine(id string) []fakeVersion {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	return append([]fakeVersion(nil), fs.projects[id].line...)
}

// publish records a publication record of the version on the fake server.
func (h *linkHarness) publish(serverID, versionID, repository, tag string) {
	h.fake.setPublication(serverID, apigen.PublicationReference{Host: "ghcr.io", Repository: repository, Tag: tag, Digest: "sha256:" + strings.Repeat("d", 8)}, versionID)
}

// demoProject is a server project called demo with three versions, the
// tag stable on the first, the tag beta on the last, and a publication
// record of the second.
func (h *importHarness) demoProject() (string, []fakeVersion) {
	h.t.Helper()
	id := h.serverProject("demo", 3)
	line := h.fake.fakeLine(id)
	h.fake.setTag(id, "stable", line[0].ID)
	h.fake.setTag(id, "beta", line[2].ID)
	h.publish(id, line[1].ID, "acme/demo", "v2")
	return id, line
}

// wantLine fails the test unless the project's versions are the server's
// line, each with the fields the server holds and origin pulled.
func (h *linkHarness) wantLine(projectID uuid.UUID, line []fakeVersion) {
	h.t.Helper()
	want := lineOf(line)
	slices.Reverse(want)
	if got := h.chainIDs(projectID); !reflect.DeepEqual(got, want) {
		h.t.Fatalf("chain here, newest first = %v, want the server's line %v", got, want)
	}
	for _, sv := range line {
		var v local.ProjectVersion
		if err := h.db.Where("project_id = ? AND id = ?", projectID, sv.ID).First(&v).Error; err != nil {
			h.t.Fatal(err)
		}
		if !sameID(v.BaseVersionID, sv.BaseVersionID) || v.Author != sv.Author || v.Description != sv.Description ||
			!v.CreatedAt.Equal(sv.CreatedAt) || v.ContentHash != sv.ContentHash || v.Origin != local.OriginPulled ||
			v.Manifest != sv.manifest || v.Lock != sv.lock {
			h.t.Fatalf("version %s here = %+v, want the server's %+v", local.ShortID(sv.ID), v, sv.Version)
		}
	}
}

// lineOf returns the IDs of a fake line, the first first.
func lineOf(line []fakeVersion) []string {
	out := make([]string, len(line))
	for i, v := range line {
		out[i] = v.ID
	}
	return out
}

// wantOnDisk fails the test unless the directory holds the version's
// pixi.toml and pixi.lock.
func wantOnDisk(t *testing.T, dir string, v fakeVersion) {
	t.Helper()
	for name, want := range map[string]string{artifact.ManifestFile: v.manifest, artifact.LockFile: v.lock} {
		got, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil || string(got) != want {
			t.Fatalf("%s in %s is not version %s's (%v)", name, dir, local.ShortID(v.ID), err)
		}
	}
}

// The import records the whole line with the identity the server gives
// each version, writes the latest version to the directory, installs
// nothing, and ends with the link, the copy of the line, the tags (here and
// in the copy, agreed) and the publication records. Straight after it the
// project is in sync, with no request to say so, and a refresh, a push and
// a pull find nothing to do. Nothing is sent to the server.
func TestImportServerProject(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, line := h.demoProject()
	var listRefreshes atomic.Int32
	h.svc.refreshProjects = func(ctx context.Context) error {
		listRefreshes.Add(1)
		return h.svc.refreshProjectsAfterConnect(ctx)
	}

	p, job := h.startImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
	if p.Name != "mine" {
		t.Fatalf("project %+v", p)
	}
	done, err := h.finish(job)
	if err != nil || done.Status != jobs.StatusCompleted {
		t.Fatalf("import job %s: %v", done.Status, err)
	}
	latest := line[2]
	if done.VersionID == nil || *done.VersionID != latest.ID {
		t.Fatalf("job version %v, want the server's latest", done.VersionID)
	}

	h.wantLine(p.ID, line)
	wantOnDisk(t, p.Path, latest)
	if _, err := os.Stat(filepath.Join(p.Path, ".pixi")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an import without Install installed something: %v", err)
	}
	detail, err := h.local.GetProject(ctxT(t), p.ID)
	if err != nil || detail.State != local.StateNotInstalled {
		t.Fatalf("project %+v, %v", detail, err)
	}

	link := h.linkOf(p.ID)
	if link.ServerURL != h.row().URL || link.ServerProjectID != serverID || link.ServerProjectName != "demo" ||
		deref(link.LatestVersionID) != latest.ID || link.SyncedAt == nil || link.Status != linkOK || link.StatusAt == nil {
		t.Fatalf("link %+v", *link)
	}
	if got := h.copyIDs(link.ID); !reflect.DeepEqual(got, lineOf(line)) {
		t.Fatalf("copy %v", got)
	}
	var withFiles int64
	h.db.Model(&ServerVersion{}).Where("link_id = ? AND (manifest <> '' OR lock <> '')", link.ID).Count(&withFiles)
	if withFiles != 0 {
		t.Fatalf("the copy keeps the files of %d versions that are on this machine", withFiles)
	}
	for i, sv := range line {
		row := h.copyRow(link.ID, sv.ID)
		if row.PushedBy != "bob" || !row.PushedAt.Equal(sv.PushedAt) || row.Description != sv.Description {
			t.Fatalf("copy row %d %+v", i, row)
		}
	}
	short := local.ShortID
	if got, want := h.copyTags(link.ID), []string{"beta " + short(line[2].ID) + " " + short(line[2].ID), "stable " + short(line[0].ID) + " " + short(line[0].ID)}; !reflect.DeepEqual(got, want) {
		t.Fatalf("copy tags %v, want %v", got, want)
	}
	if got := h.tagsHere(p.ID); !reflect.DeepEqual(got, map[string]string{"stable": line[0].ID, "beta": line[2].ID}) {
		t.Fatalf("tags here %v", got)
	}
	if got := h.copyPubs(link.ID); !reflect.DeepEqual(got, []string{"ghcr.io/acme/demo:v2 " + short(line[1].ID) + " sha256:dddddddd false"}) {
		t.Fatalf("copy records %v", got)
	}

	ps := h.sync(p.ID)
	if ps.State != StateInSync || ps.Unpushed != 0 || len(ps.Missing) != 0 || len(ps.Tags) != 0 || ps.TagsDiverged || ps.PublicationsToSend != 0 {
		t.Fatalf("sync right after the import: %+v", ps)
	}
	rows := h.rows(p.ID)
	if got := states(rows); !reflect.DeepEqual(got, want(line[2].ID, SyncOnServer, line[1].ID, SyncOnServer, line[0].ID, SyncOnServer)) {
		t.Fatalf("rows %v", got)
	}
	if !rows[0].NewestOnServer || !reflect.DeepEqual(rows[0].ServerTags, []string{"beta"}) || len(rows[1].ServerPublications) != 1 {
		t.Fatalf("rows %+v", rows)
	}
	if listRefreshes.Load() != 1 {
		t.Fatalf("the server project list was refreshed %d times by the import, want once", listRefreshes.Load())
	}
	list := h.listed("")
	if len(list.Projects) != 1 || !reflect.DeepEqual(list.Projects[0].LocalProjects, []LocalProjectRef{{ID: p.ID, Name: "mine"}}) {
		t.Fatalf("server project list %+v", list.Projects)
	}
	logs, _ := h.runner.Logs(job.ID)
	for _, want := range []string{"importing project demo", "pulled version " + short(line[0].ID) + " (1 of 3)", "linked to project demo with 3 versions, 2 tags and 1 publication record\n"} {
		if !strings.Contains(string(logs), want) {
			t.Errorf("job log lacks %q:\n%s", want, logs)
		}
	}
	if n := h.writes(); n != 0 {
		t.Fatalf("the import sent %d writes to the server", n)
	}

	// A refresh changes nothing, and a push and a pull find nothing to do.
	before := h.localState(p.ID)
	if ps := h.refresh(p.ID); ps.State != StateInSync || len(ps.Tags) != 0 || ps.PublicationsToSend != 0 {
		t.Fatalf("refresh after the import: %+v", ps)
	}
	if err := h.pushNow(PushRequest{ProjectID: p.ID}, nil); !errors.Is(err, ErrNothingToPush) {
		t.Fatalf("push after the import = %v, want ErrNothingToPush", err)
	}
	h.mustPull(PullRequest{ProjectID: p.ID})
	if h.localState(p.ID) != before {
		t.Fatal("a pull after the import changed the versions or tags")
	}
	if n := h.writes(); n != 0 {
		t.Fatalf("%d writes sent to the server", n)
	}
}

// The version written to the directory, and installed with Install, can
// be named by a server tag, an ID or a unique prefix of one; every
// version of the line is recorded either way. A name that matches no
// version fails before any file is fetched, and leaves nothing behind.
func TestImportServerProjectVersion(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, line := h.demoProject()
	for i, c := range []struct {
		ref  string
		want fakeVersion
	}{
		{"stable", line[0]},
		{line[1].ID, line[1]},
		{strings.ToUpper(line[1].ID[:10]), line[1]},
		{"latest", line[2]},
	} {
		p := h.mustImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "copy-" + string(rune('a'+i)), Version: c.ref, Install: true})
		h.wantLine(p.ID, line)
		wantOnDisk(t, p.Path, c.want)
		d, err := h.local.GetProject(ctxT(t), p.ID)
		if err != nil || d.State != local.StateInstalled || deref(d.InstalledVersionID) != c.want.ID {
			t.Fatalf("%q: project %+v, %v", c.ref, d, err)
		}
		if ps := h.sync(p.ID); ps.State != StateInSync {
			t.Fatalf("%q: sync %+v", c.ref, ps)
		}
	}

	fetched := h.fake.count("getVersion")
	for _, c := range []struct {
		ref  string
		want error
	}{
		{"nightly", local.ErrNotFound},
		{"abc", local.ErrInvalidRequest},
		{strings.Repeat("0", 12), local.ErrNotFound},
	} {
		p, err := h.importNow(ImportServerProjectRequest{ServerProjectID: serverID, Name: "bad", Version: c.ref})
		mustErr(t, err, c.want)
		h.assertNothingLeft(p)
	}
	if n := h.fake.count("getVersion"); n != fetched {
		t.Fatalf("an import of a version that is not in the line fetched %d files", n-fetched)
	}
}

// resolveImportRef resolves an ID before a tag of the same name, a tag
// before a prefix, and refuses a prefix of several versions.
func TestResolveImportRef(t *testing.T) {
	t.Parallel()
	a := "abcd1" + strings.Repeat("0", 59)
	b := "abcd2" + strings.Repeat("0", 59)
	c := "ffff" + strings.Repeat("1", 60)
	read := &serverRead{
		versions: []ServerVersion{{ID: a}, {ID: b, BaseVersionID: &a}, {ID: c, BaseVersionID: &b}},
		tags:     map[string]string{"abcd2": a, "stable": b},
	}
	for ref, want := range map[string]string{"": c, "latest": c, "stable": b, "abcd2": a, "ABCD1": a, "fff": "", "abcd": "", b: b} {
		got, err := resolveImportRef(read, ref)
		switch {
		case want == "" && ref == "abcd":
			mustErr(t, err, local.ErrAmbiguousVersion)
		case want == "":
			mustErr(t, err, local.ErrInvalidRequest)
		case err != nil || got != want:
			t.Errorf("resolveImportRef(%q) = %s, %v; want %s", ref, got, err, want)
		}
	}
}

// The call checks the connection, the server project ID, the name and the
// path, and makes no request to the server; a refused call reserves
// nothing.
func TestImportServerProjectCallRefusals(t *testing.T) {
	t.Parallel()
	h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
	serverID, _ := h.demoProject()
	taken, _ := h.createProject("taken")
	full := t.TempDir()
	if err := os.WriteFile(filepath.Join(full, artifact.ManifestFile), []byte(testManifest("x")), 0o644); err != nil {
		t.Fatal(err)
	}
	var projects int64
	h.db.Model(&local.Project{}).Count(&projects)

	call := func(req ImportServerProjectRequest) error {
		t.Helper()
		h.net.forbid.Store(true)
		defer h.net.forbid.Store(false)
		p, job, err := h.svc.ImportServerProject(ctxT(t), req)
		if err == nil {
			t.Fatalf("ImportServerProject(%+v) = %+v, %+v", req, p, job)
		}
		return err
	}
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: serverID, Name: "taken"}), local.ErrNameTaken)
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: serverID, Name: ""}), local.ErrInvalidName)
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: serverID, Name: "Not Valid"}), local.ErrInvalidName)
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: serverID, Name: "elsewhere", Path: full}), local.ErrPathNotEmpty)
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: serverID, Name: "elsewhere", Path: taken.Path}), local.ErrPathTaken)
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: "demo", Name: "elsewhere"}), ErrServerProjectNotFound)
	mustErr(t, call(ImportServerProjectRequest{Name: "elsewhere"}), ErrServerProjectNotFound)
	if err := h.svc.Disconnect(ctxT(t)); err != nil {
		t.Fatal(err)
	}
	mustErr(t, call(ImportServerProjectRequest{ServerProjectID: serverID, Name: "elsewhere"}), ErrNotConnected)

	var after int64
	h.db.Model(&local.Project{}).Count(&after)
	if after != projects {
		t.Fatalf("refused calls left %d projects", after-projects)
	}
	if n := h.fake.count("getProject") + h.fake.count("listVersions"); n != 0 {
		t.Fatalf("refused calls made %d requests", n)
	}
}

// Failures inside the job are the job's error, and leave nothing behind:
// a project that does not exist or is not shared, a proxy's answer, expired
// credentials, an unreachable server, a version whose files do not match
// its ID, a line that is not one chain, and a stale lock. The name is free
// again afterwards.
func TestImportServerProjectJobRefusals(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name  string
		auth  apigen.AuthType
		setup func(h *importHarness, serverID string, line []fakeVersion) (id string)
		want  error
		check func(t *testing.T, err error)
	}{
		{name: "project gone", want: ErrServerProjectNotFound,
			setup: func(h *importHarness, _ string, _ []fakeVersion) string { return uuid.NewString() }},
		{name: "deleted after the project was read", want: ErrServerProjectNotFound,
			setup: func(h *importHarness, id string, _ []fakeVersion) string {
				h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
					if op == "listTags" {
						// fs.mu is held while refuse runs.
						delete(h.fake.projects, id)
					}
					return nil
				})
				return id
			}},
		{name: "not shared", want: ErrForbidden,
			setup: func(h *importHarness, id string, _ []fakeVersion) string { h.fake.deny(id, true); return id }},
		{name: "not shared any more during the read", want: ErrForbidden,
			setup: func(h *importHarness, id string, _ []fakeVersion) string {
				h.fake.setRefuse(func(op, _ string, _ *string) *refusal {
					if op == "getVersion" {
						return &refusal{status: http.StatusForbidden, code: apigen.ErrorCodeForbidden}
					}
					return nil
				})
				return id
			}},
		{name: "a proxy's 404",
			setup: func(h *importHarness, id string, _ []fakeVersion) string {
				h.ts.answer(func(w http.ResponseWriter, _ *http.Request) {
					http.Error(w, "no such route", http.StatusNotFound)
				})
				return id
			},
			check: func(t *testing.T, err error) {
				var se *ServerError
				if !errors.As(err, &se) || se.Status != http.StatusNotFound || errors.Is(err, ErrServerProjectNotFound) || errors.Is(err, ErrForbidden) {
					t.Fatalf("import through a proxy's 404 = %v, want the *ServerError", err)
				}
			}},
		{name: "sign-in expired", auth: apigen.AuthTypeOIDC, want: ErrAuthExpired,
			setup: func(h *importHarness, id string, _ []fakeVersion) string { h.ts.revoke(h.token); return id }},
		{name: "unreachable", want: ErrUnreachable,
			setup: func(h *importHarness, id string, _ []fakeVersion) string { h.ts.down.Store(true); return id }},
		{name: "hash mismatch", want: ErrVersionRejected,
			setup: func(h *importHarness, id string, line []fakeVersion) string {
				h.fake.setTamper(func(v *apigen.VersionWithFiles) {
					if v.ID == line[1].ID {
						v.Lock += "# changed on the way\n"
					}
				})
				return id
			}},
		{name: "broken chain", want: ErrUnsupportedServer,
			setup: func(h *importHarness, id string, line []fakeVersion) string {
				h.fake.replaceLine(id, []fakeVersion{line[0], line[2]})
				return id
			}},
		{name: "stale lock", want: local.ErrLockStale,
			setup: func(h *importHarness, id string, line []fakeVersion) string {
				manifest := testManifest("demo", "pandas >=2")
				base := line[2].ID
				if r := h.fake.accept(id, newFakeVersion(&base, manifest, "version: 6\n# stale\n", "bob", "", h.clock.Now())); r != nil {
					t.Fatalf("accept: %+v", *r)
				}
				return id
			}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			auth := c.auth
			if auth == "" {
				auth = apigen.AuthTypeDummy
			}
			h := newImportHarness(t, auth, fakePixi{})
			serverID, line := h.demoProject()
			id := c.setup(h, serverID, line)
			p, err := h.importNow(ImportServerProjectRequest{ServerProjectID: id, Name: "mine"})
			if c.check != nil {
				c.check(t, err)
			} else {
				mustErr(t, err, c.want)
			}
			h.assertNothingLeft(p)
		})
	}
}

// The server project list is refreshed once an import has succeeded
// (assumption 36 of https://github.com/nebari-dev/nebi/issues/734): once,
// after the project and its link exist. An import that fails refreshes
// nothing, and a refresh that fails does not fail the import.
func TestImportRefreshesTheListOnceItEnds(t *testing.T) {
	t.Parallel()

	t.Run("after the import", func(t *testing.T) {
		t.Parallel()
		h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
		serverID, _ := h.demoProject()
		var refreshes atomic.Int32
		var linked atomic.Bool
		var p *local.Project
		ready := make(chan struct{})
		h.svc.refreshProjects = func(ctx context.Context) error {
			<-ready
			refreshes.Add(1)
			var n int64
			if err := h.db.Model(&ProjectLink{}).Where("project_id = ?", p.ID).Count(&n).Error; err == nil && n == 1 {
				linked.Store(true)
			}
			return h.svc.refreshProjectsAfterConnect(ctx)
		}
		p, job := h.startImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
		close(ready)
		if done, err := h.finish(job); err != nil || done.Status != jobs.StatusCompleted {
			t.Fatalf("import job %s: %v", done.Status, err)
		}
		if refreshes.Load() != 1 || !linked.Load() {
			t.Fatalf("the list was refreshed %d times, linked %v; want once, after the link exists", refreshes.Load(), linked.Load())
		}
	})

	t.Run("a failed import", func(t *testing.T) {
		t.Parallel()
		h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
		serverID, line := h.demoProject()
		base := line[2].ID
		if r := h.fake.accept(serverID, newFakeVersion(&base, testManifest("demo", "pandas >=2"), "version: 6\n# stale\n", "bob", "", h.clock.Now())); r != nil {
			t.Fatalf("accept: %+v", *r)
		}
		var refreshes atomic.Int32
		h.svc.refreshProjects = func(context.Context) error { refreshes.Add(1); return nil }
		p, err := h.importNow(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
		if !errors.Is(err, local.ErrLockStale) {
			t.Fatalf("import = %v, want ErrLockStale", err)
		}
		if refreshes.Load() != 0 {
			t.Fatalf("a failed import refreshed the list %d times", refreshes.Load())
		}
		h.assertNothingLeft(p)
	})

	t.Run("a refresh that fails", func(t *testing.T) {
		t.Parallel()
		h := newImportHarness(t, apigen.AuthTypeDummy, fakePixi{})
		serverID, _ := h.demoProject()
		h.svc.refreshProjects = func(context.Context) error { return errors.New("the list is down") }
		p, job := h.startImport(ImportServerProjectRequest{ServerProjectID: serverID, Name: "mine"})
		if done, err := h.finish(job); err != nil || done.Status != jobs.StatusCompleted {
			t.Fatalf("import job %s: %v", done.Status, err)
		}
		if ps := h.sync(p.ID); ps.State != StateInSync {
			t.Fatalf("after the import: %+v", ps)
		}
		logs, _ := h.runner.Logs(job.ID)
		if !strings.Contains(string(logs), "the server project list was not refreshed: the list is down") {
			t.Fatalf("the job log lacks the failed refresh:\n%s", logs)
		}
	})
}

// counted writes 1 in the singular and any other number in the plural.
func TestCounted(t *testing.T) {
	for n, want := range map[int]string{0: "0 versions", 1: "1 version", 2: "2 versions"} {
		if got := counted(n, "version"); got != want {
			t.Errorf("counted(%d) = %q, want %q", n, got, want)
		}
	}
}
