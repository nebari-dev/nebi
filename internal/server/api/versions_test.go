package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// lineServer is a server with a project named demo, pushed through the
// API by its owner, and a user of each other role.
type lineServer struct {
	srv *servertest.Server
	// Tokens: owner pushed the project; editor and viewer have Can edit
	// and Can view; groupEditor can edit through the group data; admin is
	// in the admin group and has no share; stranger has no role.
	owner, editor, viewer, groupEditor, admin, stranger string
	users                                               map[string]core.User
	project                                             apigen.Project
	// line is the project's line, first version first.
	line []apigen.Version
}

// newLineServer starts a server and pushes a line of n versions through
// the API.
func newLineServer(t *testing.T, d coretest.Database, n int) *lineServer {
	t.Helper()
	f := &lineServer{
		srv:   servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}}),
		users: map[string]core.User{},
	}
	f.owner = f.signIn(t, "ada")
	f.editor = f.signIn(t, "ed")
	f.viewer = f.signIn(t, "vi")
	f.groupEditor = f.signIn(t, "gus", "data")
	f.admin = f.signIn(t, "root", "admins")
	f.stranger = f.signIn(t, "st")

	first := coretest.VersionOn(nil, 0)
	r := postJSON(t, f.srv, f.owner, http.MethodPost, "/projects", apigen.CreateProjectRequest{Name: "demo", Version: pushRequest(first)})
	decodeStatus(t, "first push", r, http.StatusCreated, &f.project)
	f.line = []apigen.Version{f.version(t, first.ID)}
	for i := 1; i < n; i++ {
		f.push(t, f.owner, coretest.VersionOn(&f.line[len(f.line)-1].ID, i))
	}
	p := f.coreProject(t)
	coretest.AddUserShare(t, f.srv.DB, p, f.users["ed"], core.RoleEdit)
	coretest.AddUserShare(t, f.srv.DB, p, f.users["vi"], core.RoleView)
	var g core.Group
	if err := f.srv.DB.Take(&g, "name = ?", "data").Error; err != nil {
		t.Fatal(err)
	}
	coretest.AddGroupShare(t, f.srv.DB, p, g, core.RoleEdit)
	return f
}

// signIn returns a token for the user and creates the user with a first
// request.
func (f *lineServer) signIn(t *testing.T, username string, groups ...string) string {
	t.Helper()
	token := f.srv.Token(username, groups...)
	var me apigen.CurrentUser
	decode(t, "GET /auth/me as "+username, call(t, f.srv, http.MethodGet, "/auth/me", token), &me)
	f.users[username] = core.User{ID: uuid.MustParse(me.ID), Username: me.Username}
	return token
}

func (f *lineServer) ref(username string) apigen.UserRef {
	u := f.users[username]
	return apigen.UserRef{ID: u.ID.String(), Username: u.Username}
}

func (f *lineServer) coreProject(t *testing.T) core.Project {
	t.Helper()
	var p core.Project
	if err := f.srv.DB.Take(&p, "id = ?", f.project.ID).Error; err != nil {
		t.Fatal(err)
	}
	return p
}

func (f *lineServer) latest() string { return f.line[len(f.line)-1].ID }

// path is a path below the project.
func (f *lineServer) path(rest string) string { return "/projects/" + f.project.ID + rest }

// push pushes v as the caller, expects a 201 and adds it to the line.
func (f *lineServer) push(t *testing.T, token string, v core.PushedVersion) apigen.Version {
	t.Helper()
	var got apigen.Version
	decodeStatus(t, "push", postJSON(t, f.srv, token, http.MethodPost, f.path("/versions"), pushRequest(v)), http.StatusCreated, &got)
	f.line = append(f.line, got)
	return got
}

// version reads one version of the line, without its files.
func (f *lineServer) version(t *testing.T, id string) apigen.Version {
	t.Helper()
	var v apigen.VersionWithFiles
	decode(t, "GET version", call(t, f.srv, http.MethodGet, f.path("/versions/"+id), f.owner), &v)
	return apigen.Version{ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
		Description: v.Description, CreatedAt: v.CreatedAt, PushedBy: v.PushedBy, PushedAt: v.PushedAt}
}

// next is a valid version on the latest version.
func (f *lineServer) next(i int) core.PushedVersion {
	return coretest.VersionOn(coretest.Ptr(f.latest()), 1000+i)
}

// entries returns the audit entries in the order they were written, when
// the test moved the clock between writes (tick).
func (f *lineServer) entries(t *testing.T) []core.AuditEntry {
	t.Helper()
	var es []core.AuditEntry
	if err := f.srv.DB.Order("at, action").Find(&es).Error; err != nil {
		t.Fatal(err)
	}
	return es
}

// tick moves the clock, so the next write's entry sorts after the last.
func (f *lineServer) tick() { f.srv.Clock.Advance(time.Second) }

// pushRequest is the body that pushes v.
func pushRequest(v core.PushedVersion) apigen.PushVersionRequest {
	r := apigen.PushVersionRequest{
		ID: v.ID, BaseVersionID: v.BaseVersionID, ContentHash: v.ContentHash, Author: v.Author,
		Description: v.Description, CreatedAt: v.CreatedAt, Manifest: v.Manifest, Lock: v.Lock,
	}
	for _, p := range v.Publications {
		r.Publications = append(r.Publications, apigen.PublicationReference{Host: p.Host, Repository: p.Repository, Tag: p.Tag, Digest: p.Digest})
	}
	return r
}

// postJSON sends body as JSON with the method to path.
func postJSON(t *testing.T, srv *servertest.Server, token, method, path string, body any) result {
	t.Helper()
	b, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return sendJSON(t, srv, token, method, path, bytes.NewReader(b))
}

func sendJSON(t *testing.T, srv *servertest.Server, token, method, path string, body io.Reader) result {
	t.Helper()
	req := newRequest(t, method, srv.BaseURL+path, token, body)
	req.Header.Set("Content-Type", "application/json")
	return send(t, srv, req)
}

// decodeStatus decodes a response of the status into v, refusing fields
// the type does not have.
func decodeStatus(t *testing.T, what string, r result, status int, v any) {
	t.Helper()
	if r.status != status {
		t.Fatalf("%s: status %d, want %d: %s", what, r.status, status, r.body)
	}
	r.status = http.StatusOK
	decode(t, what, r, v)
}

// detailsAs decodes an error's details into v, refusing fields the type
// does not have.
func detailsAs(t *testing.T, what string, e apigen.ErrorBody, v any) {
	t.Helper()
	b, err := json.Marshal(e.Details)
	if err != nil {
		t.Fatal(err)
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: details %s: %v", what, b, err)
	}
}

// detailsOfEntry decodes an audit entry's details.
func detailsOfEntry(t *testing.T, e core.AuditEntry) map[string]any {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(e.Details), &m); err != nil {
		t.Fatalf("details of %s: %v", e.Action, err)
	}
	return m
}

// change returns the old and the new value of a Change in details.
func change(t *testing.T, d map[string]any, key string) (any, any) {
	t.Helper()
	c, ok := d[key].(map[string]any)
	if !ok {
		t.Fatalf("%s is not a change: %v", key, d)
	}
	return c["old"], c["new"]
}

func countRowsOf(t *testing.T, srv *servertest.Server, model any) int64 {
	t.Helper()
	var n int64
	if err := srv.DB.Model(model).Count(&n).Error; err != nil {
		t.Fatal(err)
	}
	return n
}

func TestCreateProjectEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		first := coretest.VersionOn(nil, 0)

		// The project as the first push answered it.
		want := apigen.Project{
			ID: f.project.ID, Name: "demo", Owners: []apigen.Subject{{Kind: apigen.SubjectKindUser, ID: f.ref("ada").ID, Name: "ada"}}, Role: apigen.RoleOwner,
			LatestVersion: apigen.VersionRef{ID: first.ID, Description: first.Description, PushedBy: f.ref("ada"), PushedAt: f.line[0].PushedAt},
			VersionCount:  1, CreatedAt: f.project.CreatedAt,
		}
		if !sameProject(f.project, want) {
			t.Errorf("project\n got %+v\nwant %+v", f.project, want)
		}
		if !f.project.CreatedAt.Equal(f.srv.Clock.Now()) || f.project.CreatedAt.Location() != time.UTC {
			t.Errorf("created at %v, the clock is %v", f.project.CreatedAt, f.srv.Clock.Now())
		}
		v := f.line[0]
		if v.ID != first.ID || v.BaseVersionID != nil || v.ContentHash != first.ContentHash || v.Author != "ada" ||
			!v.CreatedAt.Equal(first.CreatedAt) || v.PushedBy != f.ref("ada") || v.Description != first.Description {
			t.Errorf("first version %+v", v)
		}
		es := f.entries(t)
		var got []string
		for _, e := range es {
			if e.TargetKind == core.TargetProject {
				got = append(got, e.Action)
			}
		}
		if !slices.Equal(got, []string{"project.create", "version.push"}) {
			t.Fatalf("entries %v", got)
		}
		for _, e := range es {
			if e.TargetKind != core.TargetProject {
				continue
			}
			dt := detailsOfEntry(t, e)
			switch e.Action {
			case "project.create":
				if dt["name"] != "demo" || e.TargetID != f.project.ID || e.TargetName != "demo" {
					t.Errorf("project.create %+v %v", e, dt)
				}
			case "version.push":
				o, n := change(t, dt, "latest_version_id")
				if dt["version_id"] != first.ID || dt["base_version_id"] != nil || o != nil || n != first.ID {
					t.Errorf("version.push %v", dt)
				}
			}
		}
	})
}

// sameProject compares two projects, their times by instant.
func sameProject(a, b apigen.Project) bool {
	return a.ID == b.ID && a.Name == b.Name && slices.Equal(a.Owners, b.Owners) && a.Role == b.Role &&
		a.LatestVersion.ID == b.LatestVersion.ID && a.LatestVersion.Description == b.LatestVersion.Description &&
		a.LatestVersion.PushedBy == b.LatestVersion.PushedBy && a.LatestVersion.PushedAt.Equal(b.LatestVersion.PushedAt) &&
		a.VersionCount == b.VersionCount && a.CreatedAt.Equal(b.CreatedAt)
}

// TestCreateProjectSentAgainEndpoint checks a first push sent again: 200
// with the project as it is now and nothing written for a caller who can
// edit it, and 409 name_taken, naming nothing, for anyone else and for
// another first version.
func TestCreateProjectSentAgainEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		body := apigen.CreateProjectRequest{Name: "demo", Version: pushRequest(coretest.VersionOn(nil, 0))}
		before := len(f.entries(t))
		for _, c := range []struct {
			who   string
			token string
			role  apigen.Role
		}{
			{"the owner", f.owner, apigen.RoleOwner},
			{"an editor", f.editor, apigen.RoleEdit},
			{"an editor through a group", f.groupEditor, apigen.RoleEdit},
			{"an admin", f.admin, apigen.RoleOwner},
		} {
			var p apigen.Project
			decodeStatus(t, c.who, postJSON(t, f.srv, c.token, http.MethodPost, "/projects", body), http.StatusOK, &p)
			want := f.project
			want.Role = c.role
			want.VersionCount = 2
			want.LatestVersion = apigen.VersionRef{ID: f.latest(), Description: f.line[1].Description, PushedBy: f.ref("ada"), PushedAt: f.line[1].PushedAt}
			if !sameProject(p, want) {
				t.Errorf("%s:\n got %+v\nwant %+v", c.who, p, want)
			}
		}
		other := apigen.CreateProjectRequest{Name: "demo", Version: pushRequest(coretest.VersionOn(nil, 7))}
		for _, c := range []struct {
			who   string
			token string
			body  apigen.CreateProjectRequest
		}{
			{"a viewer", f.viewer, body},
			{"a stranger", f.stranger, body},
			{"the owner with another first version", f.owner, other},
			{"an admin with another first version", f.admin, other},
		} {
			r := postJSON(t, f.srv, c.token, http.MethodPost, "/projects", c.body)
			e := wantError(t, c.who, r, http.StatusConflict, apigen.ErrorCodeNameTaken)
			if len(e.Details) != 0 || strings.Contains(string(r.body), f.project.ID) || strings.Contains(e.Message, "ada") {
				t.Errorf("%s: name_taken names the project or its owner: %s", c.who, r.body)
			}
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("first pushes sent again wrote %d entries", n-before)
		}
		if p, v := countRowsOf(t, f.srv, &core.Project{}), countRowsOf(t, f.srv, &core.ProjectVersion{}); p != 1 || v != 2 {
			t.Errorf("%d projects, %d versions", p, v)
		}
	})
}

func TestCreateProjectRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		now := f.srv.Clock.Now()
		good := coretest.VersionOn(nil, 3)
		withBase := coretest.VersionOn(coretest.Ptr(f.latest()), 3)
		badManifest := coretest.NewVersion(nil, "not toml [", coretest.Lock(1), "ada", coretest.VersionTime(1))
		emptyLock := coretest.NewVersion(nil, coretest.Manifest("x", 1), "", "ada", coretest.VersionTime(1))
		wrongID := good
		wrongID.ID = strings.Repeat("0", 64)
		ahead := coretest.NewVersion(nil, coretest.Manifest("x", 1), coretest.Lock(1), "ada", now.Add(core.MaxCreationTimeAhead+time.Second))
		badPub := good
		badPub.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "o/r"}, Digest: "sha256:1"}}
		before := len(f.entries(t))

		for _, c := range []struct {
			name   string
			token  string
			body   any
			status int
			code   apigen.ErrorCode
		}{
			{"an invalid name", f.editor, apigen.CreateProjectRequest{Name: "Demo", Version: pushRequest(good)}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidName},
			{"no name", f.editor, apigen.CreateProjectRequest{Version: pushRequest(good)}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidName},
			{"a base", f.editor, apigen.CreateProjectRequest{Name: "x", Version: pushRequest(withBase)}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion},
			{"a bad pixi.toml", f.editor, apigen.CreateProjectRequest{Name: "x", Version: pushRequest(badManifest)}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion},
			{"an empty pixi.lock", f.editor, apigen.CreateProjectRequest{Name: "x", Version: pushRequest(emptyLock)}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion},
			{"a wrong ID", f.editor, apigen.CreateProjectRequest{Name: "x", Version: pushRequest(wrongID)}, http.StatusUnprocessableEntity, apigen.ErrorCodeVersionIDMismatch},
			{"ahead", f.editor, apigen.CreateProjectRequest{Name: "x", Version: pushRequest(ahead)}, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidCreationTime},
			{"a record with no tag", f.editor, apigen.CreateProjectRequest{Name: "x", Version: pushRequest(badPub)}, http.StatusBadRequest, apigen.ErrorCodeInvalidBody},
			{"not JSON", f.editor, "{", http.StatusBadRequest, apigen.ErrorCodeInvalidBody},
			{"no token", "", apigen.CreateProjectRequest{Name: "x", Version: pushRequest(good)}, http.StatusUnauthorized, apigen.ErrorCodeUnauthorized},
		} {
			var r result
			if s, ok := c.body.(string); ok {
				r = sendJSON(t, f.srv, c.token, http.MethodPost, "/projects", strings.NewReader(s))
			} else {
				r = postJSON(t, f.srv, c.token, http.MethodPost, "/projects", c.body)
			}
			e := wantError(t, c.name, r, c.status, c.code)
			switch c.code {
			case apigen.ErrorCodeInvalidCreationTime:
				var dt apigen.InvalidCreationTimeDetails
				detailsAs(t, c.name, e, &dt)
				if !dt.ServerTime.Equal(now) {
					t.Errorf("%s: server time %v, want %v", c.name, dt.ServerTime, now)
				}
			case apigen.ErrorCodeInvalidBody:
				if c.name == "a record with no tag" && e.Details["field"] != "version.publications[0].tag" {
					t.Errorf("%s: details %v", c.name, e.Details)
				}
			case apigen.ErrorCodeInvalidName:
				if !strings.Contains(e.Message, "lowercase") {
					t.Errorf("%s: the message does not say the rule: %s", c.name, e.Message)
				}
			}
		}
		if p, v := countRowsOf(t, f.srv, &core.Project{}), countRowsOf(t, f.srv, &core.ProjectVersion{}); p != 1 || v != 1 {
			t.Errorf("refusals stored %d projects, %d versions", p, v)
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("refusals wrote %d entries", n-before)
		}
	})
}

func TestPushVersionEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		f.srv.Clock.Advance(time.Hour)
		f.tick()
		base := f.latest()
		// Exactly five minutes ahead is accepted, with its microseconds.
		created := f.srv.Clock.Now().Add(core.MaxCreationTimeAhead).Add(-time.Second + 123456*time.Nanosecond)
		v := coretest.NewVersion(&base, coretest.Manifest("demo", 9), coretest.Lock(9), "Ed <ed@example.com>", created)
		got := f.push(t, f.editor, v)
		if got.ID != v.ID || got.BaseVersionID == nil || *got.BaseVersionID != base || got.Author != v.Author ||
			!got.CreatedAt.Equal(v.CreatedAt) || got.CreatedAt.Nanosecond()%1000 != 0 || got.PushedBy != f.ref("ed") ||
			!got.PushedAt.Equal(f.srv.Clock.Now()) {
			t.Errorf("pushed version %+v", got)
		}
		es := f.entries(t)
		last := es[len(es)-1]
		dt := detailsOfEntry(t, last)
		if o, n := change(t, dt, "latest_version_id"); last.Action != "version.push" || last.ActorID != f.users["ed"].ID ||
			dt["version_id"] != v.ID || dt["base_version_id"] != base || o != base || n != v.ID {
			t.Errorf("entry %s %v", last.Action, dt)
		}

		// The group editor and an admin with no share push too.
		f.tick()
		f.push(t, f.groupEditor, f.next(1))
		f.tick()
		f.push(t, f.admin, f.next(2))

		// A push sent again, anywhere in the line, answers 200 with the
		// version as it was stored and writes nothing.
		before := len(f.entries(t))
		f.srv.Clock.Advance(time.Minute)
		for i, again := range []core.PushedVersion{v, coretest.VersionOn(nil, 0)} {
			var stored apigen.Version
			decodeStatus(t, "sent again", postJSON(t, f.srv, f.editor, http.MethodPost, f.path("/versions"), pushRequest(again)), http.StatusOK, &stored)
			want := f.line[2]
			if i == 1 {
				want = f.line[0]
			}
			if stored.ID != want.ID || stored.PushedBy != want.PushedBy || !stored.PushedAt.Equal(want.PushedAt) {
				t.Errorf("sent again: %+v, want %+v", stored, want)
			}
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("pushes sent again wrote %d entries", n-before)
		}
		if p := f.coreProject(t); *p.LatestVersionID != f.latest() {
			t.Errorf("the latest version is %s, want %s", *p.LatestVersionID, f.latest())
		}
	})
}

func TestPushVersionRefusals(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 3)
		now := f.srv.Clock.Now()
		good := f.next(1)
		wrongID := good
		wrongID.ID = strings.Repeat("0", 64)
		wrongHash := good
		wrongHash.ContentHash = "sha-000000000000"
		badManifest := coretest.NewVersion(coretest.Ptr(f.latest()), "[workspace", coretest.Lock(1), "ada", coretest.VersionTime(1))
		emptyLock := coretest.NewVersion(coretest.Ptr(f.latest()), coretest.Manifest("demo", 1), "", "ada", coretest.VersionTime(1))
		ahead := coretest.NewVersion(coretest.Ptr(f.latest()), coretest.Manifest("demo", 1), coretest.Lock(1), "ada", now.Add(core.MaxCreationTimeAhead+time.Microsecond))
		onOlder := coretest.VersionOn(&f.line[0].ID, 50)
		noBase := coretest.VersionOn(nil, 50)
		unknownBase := coretest.VersionOn(coretest.Ptr(strings.Repeat("a", 64)), 50)
		badPub := good
		badPub.Publications = []core.ReportedPublication{{PublicationRef: core.PublicationRef{Host: "h", Repository: "r", Tag: "t"}}}
		before := len(f.entries(t))

		for _, c := range []struct {
			name    string
			token   string
			project string
			body    any
			status  int
			code    apigen.ErrorCode
		}{
			{"no token", "", f.project.ID, pushRequest(good), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized},
			{"a viewer", f.viewer, f.project.ID, pushRequest(good), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"a stranger", f.stranger, f.project.ID, pushRequest(good), http.StatusForbidden, apigen.ErrorCodeForbidden},
			// The role is checked before the version.
			{"a viewer with a bad version", f.viewer, f.project.ID, pushRequest(wrongID), http.StatusForbidden, apigen.ErrorCodeForbidden},
			{"no project", f.admin, uuid.NewString(), pushRequest(good), http.StatusNotFound, apigen.ErrorCodeNotFound},
			{"a project ID that is not a UUID", f.admin, "nope", pushRequest(good), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter},
			{"not JSON", f.editor, f.project.ID, "[", http.StatusBadRequest, apigen.ErrorCodeInvalidBody},
			{"a wrong ID", f.editor, f.project.ID, pushRequest(wrongID), http.StatusUnprocessableEntity, apigen.ErrorCodeVersionIDMismatch},
			{"a wrong content hash", f.editor, f.project.ID, pushRequest(wrongHash), http.StatusUnprocessableEntity, apigen.ErrorCodeVersionIDMismatch},
			{"a bad pixi.toml", f.editor, f.project.ID, pushRequest(badManifest), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion},
			{"an empty pixi.lock", f.editor, f.project.ID, pushRequest(emptyLock), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion},
			{"ahead", f.editor, f.project.ID, pushRequest(ahead), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidCreationTime},
			{"on an older version", f.editor, f.project.ID, pushRequest(onOlder), http.StatusConflict, apigen.ErrorCodeNotLatest},
			{"no base", f.editor, f.project.ID, pushRequest(noBase), http.StatusConflict, apigen.ErrorCodeNotLatest},
			{"an unknown base", f.editor, f.project.ID, pushRequest(unknownBase), http.StatusConflict, apigen.ErrorCodeNotLatest},
			{"a record with no digest", f.editor, f.project.ID, pushRequest(badPub), http.StatusBadRequest, apigen.ErrorCodeInvalidBody},
		} {
			path := "/projects/" + c.project + "/versions"
			var r result
			if s, ok := c.body.(string); ok {
				r = sendJSON(t, f.srv, c.token, http.MethodPost, path, strings.NewReader(s))
			} else {
				r = postJSON(t, f.srv, c.token, http.MethodPost, path, c.body)
			}
			e := wantError(t, c.name, r, c.status, c.code)
			switch {
			case c.code == apigen.ErrorCodeNotFound || c.code == apigen.ErrorCodeForbidden:
				if len(e.Details) != 0 {
					t.Errorf("%s: details %v", c.name, e.Details)
				}
			case c.code == apigen.ErrorCodeInvalidCreationTime:
				var dt apigen.InvalidCreationTimeDetails
				detailsAs(t, c.name, e, &dt)
				if !dt.ServerTime.Equal(now) {
					t.Errorf("%s: server time %v", c.name, dt.ServerTime)
				}
			case c.code == apigen.ErrorCodeInvalidBody && c.name == "a record with no digest":
				if e.Details["field"] != "publications[0].digest" {
					t.Errorf("%s: details %v", c.name, e.Details)
				}
			case c.code == apigen.ErrorCodeNotLatest:
				var dt apigen.NotLatestDetails
				detailsAs(t, c.name, e, &dt)
				wantMissing, inLine := f.line[1:], true
				if c.name != "on an older version" {
					wantMissing, inLine = f.line, false
				}
				if dt.LatestVersionID != f.latest() || dt.BaseInLine != inLine || dt.MissingCount != len(wantMissing) || !sameVersions(dt.Missing, wantMissing) {
					t.Errorf("%s: details %+v", c.name, dt)
				}
			}
		}
		if n := countRowsOf(t, f.srv, &core.ProjectVersion{}); n != 3 {
			t.Errorf("refusals stored %d versions", n-3)
		}
		if n := len(f.entries(t)); n != before {
			t.Errorf("refusals wrote %d entries", n-before)
		}
		if p := f.coreProject(t); *p.LatestVersionID != f.latest() {
			t.Error("a refusal moved the latest version")
		}
	})
}

// sameVersions compares versions, their times by instant.
func sameVersions(a, b []apigen.Version) bool {
	return slices.EqualFunc(a, b, func(x, y apigen.Version) bool {
		return x.ID == y.ID && sameIDPtr(x.BaseVersionID, y.BaseVersionID) && x.ContentHash == y.ContentHash && x.Author == y.Author &&
			x.Description == y.Description && x.CreatedAt.Equal(y.CreatedAt) && x.PushedBy == y.PushedBy && x.PushedAt.Equal(y.PushedAt)
	})
}

func sameIDPtr(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// TestNotLatestCapsMissing checks a refusal on a long line: at most 100
// missing versions, the ones right after the base, and the count of all
// of them.
func TestNotLatestCapsMissing(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		rows := coretest.AddVersions(t, f.srv.DB, f.coreProject(t), f.users["ada"], 120, nil)
		r := postJSON(t, f.srv, f.editor, http.MethodPost, f.path("/versions"), pushRequest(coretest.VersionOn(&f.line[0].ID, 500)))
		e := wantError(t, "a push on the first version", r, http.StatusConflict, apigen.ErrorCodeNotLatest)
		var dt apigen.NotLatestDetails
		detailsAs(t, "not_latest", e, &dt)
		if dt.MissingCount != 120 || len(dt.Missing) != core.MaxMissing || dt.Missing[0].ID != rows[0].ID ||
			dt.Missing[core.MaxMissing-1].ID != rows[core.MaxMissing-1].ID || !dt.BaseInLine || dt.LatestVersionID != rows[119].ID {
			t.Errorf("details: count %d, %d missing, latest %s", dt.MissingCount, len(dt.Missing), dt.LatestVersionID)
		}
	})
}

// TestPushRace checks the line rule with concurrent requests: of pushes
// on one base, exactly one is accepted and every other is refused with
// not_latest naming the winner.
func TestPushRace(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		const n = 8
		results := make([]result, n)
		var wg sync.WaitGroup
		for i := range n {
			body, err := json.Marshal(pushRequest(f.next(i)))
			if err != nil {
				t.Fatal(err)
			}
			wg.Go(func() {
				req, err := http.NewRequest(http.MethodPost, f.srv.BaseURL+f.path("/versions"), bytes.NewReader(body))
				if err != nil {
					t.Error(err)
					return
				}
				req.Header.Set("Authorization", "Bearer "+f.editor)
				req.Header.Set("Content-Type", "application/json")
				resp, err := f.srv.Client().Do(req)
				if err != nil {
					t.Error(err)
					return
				}
				defer func() { _ = resp.Body.Close() }()
				b, _ := io.ReadAll(resp.Body)
				results[i] = result{status: resp.StatusCode, header: resp.Header, body: b}
			})
		}
		wg.Wait()
		latest := *f.coreProject(t).LatestVersionID
		won := 0
		for i, r := range results {
			if r.status == http.StatusCreated {
				won++
				if f.next(i).ID != latest {
					t.Errorf("push %d won, and the latest version is %s", i, latest)
				}
				continue
			}
			e := wantError(t, fmt.Sprintf("push %d", i), r, http.StatusConflict, apigen.ErrorCodeNotLatest)
			var dt apigen.NotLatestDetails
			detailsAs(t, "not_latest", e, &dt)
			if dt.LatestVersionID != latest || dt.MissingCount != 1 || len(dt.Missing) != 1 || dt.Missing[0].ID != latest {
				t.Errorf("push %d: details %+v", i, dt)
			}
		}
		if won != 1 {
			t.Errorf("%d pushes on one base were accepted", won)
		}
		if v := countRowsOf(t, f.srv, &core.ProjectVersion{}); v != 3 {
			t.Errorf("%d versions", v)
		}
		var pushes int64
		if err := f.srv.DB.Model(&core.AuditEntry{}).Where("action = ?", "version.push").Count(&pushes).Error; err != nil || pushes != 3 {
			t.Errorf("%d version.push entries, %v", pushes, err)
		}
	})
}

// TestPushBodyLimit checks that a push over the body limit is a 413
// body_too_large and stores nothing, with a Content-Length and without,
// and that the default limit takes a push with a pixi.lock of several MB.
func TestPushBodyLimit(t *testing.T) {
	if api.DefaultBodyLimit < 16<<20 {
		t.Fatalf("the default body limit is %d bytes, too small for a pixi.lock of several MB", api.DefaultBodyLimit)
	}
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 1)
		big := coretest.NewVersion(coretest.Ptr(f.latest()), coretest.Manifest("demo", 1), strings.Repeat("# a long pixi.lock line\n", 6<<20/24), "ada", coretest.VersionTime(1))
		got := f.push(t, f.editor, big)
		var full apigen.VersionWithFiles
		decode(t, "GET the big version", call(t, f.srv, http.MethodGet, f.path("/versions/"+got.ID), f.viewer), &full)
		if full.Lock != big.Lock {
			t.Errorf("the pixi.lock came back with %d bytes, want %d", len(full.Lock), len(big.Lock))
		}

		// A second server on the same database, with a small limit.
		limited := servertest.Start(t, d, servertest.Options{BodyLimit: 4096})
		token := limited.Token("ada")
		over := coretest.NewVersion(nil, coretest.Manifest("demo", 1), strings.Repeat("x", 5000), "ada", coretest.VersionTime(1))
		body, err := json.Marshal(apigen.CreateProjectRequest{Name: "other", Version: pushRequest(over)})
		if err != nil {
			t.Fatal(err)
		}
		wantError(t, "a first push over the limit", sendJSON(t, limited, token, http.MethodPost, "/projects", bytes.NewReader(body)),
			http.StatusRequestEntityTooLarge, apigen.ErrorCodeBodyTooLarge)
		// Without a Content-Length the body is cut while it is read.
		req := newRequest(t, http.MethodPost, limited.BaseURL+"/projects", token, io.MultiReader(bytes.NewReader(body)))
		req.Header.Set("Content-Type", "application/json")
		req.ContentLength = -1
		wantError(t, "a chunked first push over the limit", send(t, limited, req), http.StatusRequestEntityTooLarge, apigen.ErrorCodeBodyTooLarge)
		pushBody, err := json.Marshal(pushRequest(coretest.NewVersion(coretest.Ptr(f.latest()), coretest.Manifest("demo", 2), strings.Repeat("x", 5000), "ada", coretest.VersionTime(2))))
		if err != nil {
			t.Fatal(err)
		}
		wantError(t, "a push over the limit", sendJSON(t, limited, token, http.MethodPost, f.path("/versions"), bytes.NewReader(pushBody)),
			http.StatusRequestEntityTooLarge, apigen.ErrorCodeBodyTooLarge)
		if n := countRowsOf(t, limited, &core.ProjectVersion{}); n != 2 {
			t.Errorf("a refused push stored %d versions", n-2)
		}
		if n := countRowsOf(t, limited, &core.Project{}); n != 1 {
			t.Errorf("a refused body stored %d projects", n-1)
		}
	})
}

func TestListVersionsEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 7)
		readAll := func(token, after string, limit int) []apigen.Version {
			t.Helper()
			var out []apigen.Version
			cursor := ""
			for range 20 {
				q := url.Values{"limit": {fmt.Sprint(limit)}}
				if after != "" {
					q.Set("after", after)
				}
				if cursor != "" {
					q.Set("cursor", cursor)
				}
				var page apigen.VersionList
				decode(t, "list", call(t, f.srv, http.MethodGet, f.path("/versions?"+q.Encode()), token), &page)
				if len(page.Versions) > limit || page.Versions == nil {
					t.Fatalf("a page of %v with a limit of %d", page.Versions, limit)
				}
				out = append(out, page.Versions...)
				if page.NextCursor == "" {
					return out
				}
				cursor = page.NextCursor
			}
			t.Fatal("the list does not end")
			return nil
		}
		for _, token := range []string{f.viewer, f.editor, f.owner, f.admin} {
			if got := readAll(token, "", 2); !sameVersions(got, f.line) {
				t.Errorf("the line in pages of 2: %d versions", len(got))
			}
		}
		var all apigen.VersionList
		decode(t, "list", call(t, f.srv, http.MethodGet, f.path("/versions"), f.viewer), &all)
		if !sameVersions(all.Versions, f.line) || all.NextCursor != "" {
			t.Errorf("the whole line: %d versions, cursor %q", len(all.Versions), all.NextCursor)
		}
		if got := readAll(f.viewer, f.line[2].ID, 3); !sameVersions(got, f.line[3:]) {
			t.Errorf("after the third: %d versions", len(got))
		}
		var empty apigen.VersionList
		decode(t, "after the latest", call(t, f.srv, http.MethodGet, f.path("/versions?after="+f.latest()), f.viewer), &empty)
		if empty.Versions == nil || len(empty.Versions) != 0 || empty.NextCursor != "" || !strings.Contains(string(call(t, f.srv, http.MethodGet, f.path("/versions?after="+f.latest()), f.viewer).body), `"versions":[]`) {
			t.Errorf("after the latest: %+v", empty)
		}

		// A version pushed during a read is on a later page.
		var first apigen.VersionList
		decode(t, "first page", call(t, f.srv, http.MethodGet, f.path("/versions?limit=4"), f.viewer), &first)
		f.push(t, f.editor, f.next(1))
		var rest apigen.VersionList
		decode(t, "next page", call(t, f.srv, http.MethodGet, f.path("/versions?limit=4&cursor="+url.QueryEscape(first.NextCursor)), f.viewer), &rest)
		if got := append(first.Versions, rest.Versions...); !sameVersions(got, f.line) || rest.NextCursor != "" {
			t.Errorf("a read with a push between its pages: %d versions", len(got))
		}

		var afterPage apigen.VersionList
		decode(t, "a page after", call(t, f.srv, http.MethodGet, f.path("/versions?limit=1&after="+f.line[1].ID), f.viewer), &afterPage)

		notInLine := strings.Repeat("e", 64)
		for _, c := range []struct {
			name, query string
			status      int
			code        apigen.ErrorCode
			details     map[string]any
		}{
			{"after not in the line", "?after=" + notInLine, http.StatusNotFound, apigen.ErrorCodeNotFound, map[string]any{"version_id": notInLine}},
			{"after not a version ID", "?after=abc", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "after", "value": "abc"}},
			{"a bad cursor", "?cursor=nope", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "cursor", "value": "nope"}},
			{"a cursor of another after", "?cursor=" + url.QueryEscape(afterPage.NextCursor), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "cursor", "value": afterPage.NextCursor}},
			{"limit 0", "?limit=0", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "limit", "value": "0"}},
			{"limit 501", "?limit=501", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "limit", "value": "501"}},
			{"limit abc", "?limit=abc", http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "limit", "value": "abc"}},
		} {
			e := wantError(t, c.name, call(t, f.srv, http.MethodGet, f.path("/versions"+c.query), f.viewer), c.status, c.code)
			if fmt.Sprint(e.Details) != fmt.Sprint(c.details) {
				t.Errorf("%s: details %v, want %v", c.name, e.Details, c.details)
			}
		}
		checkReadRefusals(t, f, "/versions")
	})
}

// checkReadRefusals checks the refusals every read below a project has:
// 401 without a token, 403 for a stranger, 404 with empty details for a
// project that does not exist, and 422 for an ID that is not a UUID.
func checkReadRefusals(t *testing.T, f *lineServer, rest string) {
	t.Helper()
	wantError(t, rest+" without a token", call(t, f.srv, http.MethodGet, f.path(rest), ""), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
	wantError(t, rest+" by a stranger", call(t, f.srv, http.MethodGet, f.path(rest), f.stranger), http.StatusForbidden, apigen.ErrorCodeForbidden)
	e := wantError(t, rest+" of no project", call(t, f.srv, http.MethodGet, "/projects/"+uuid.NewString()+rest, f.admin), http.StatusNotFound, apigen.ErrorCodeNotFound)
	if len(e.Details) != 0 {
		t.Errorf("%s of no project: details %v", rest, e.Details)
	}
	wantError(t, rest+" of a bad ID", call(t, f.srv, http.MethodGet, "/projects/nope"+rest, f.admin), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
}

func TestGetVersionEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		want := coretest.VersionOn(&f.line[0].ID, 1)
		for _, token := range []string{f.viewer, f.groupEditor, f.admin} {
			var v apigen.VersionWithFiles
			decode(t, "GET version", call(t, f.srv, http.MethodGet, f.path("/versions/"+want.ID), token), &v)
			if v.ID != want.ID || v.Manifest != want.Manifest || v.Lock != want.Lock || *v.BaseVersionID != f.line[0].ID || v.PushedBy != f.ref("ada") {
				t.Errorf("version %+v", v)
			}
		}
		notInLine := coretest.VersionOn(nil, 99).ID
		e := wantError(t, "a version not in the line", call(t, f.srv, http.MethodGet, f.path("/versions/"+notInLine), f.viewer), http.StatusNotFound, apigen.ErrorCodeNotFound)
		var dt apigen.VersionNotFoundDetails
		detailsAs(t, "version not found", e, &dt)
		if dt.VersionID != notInLine {
			t.Errorf("details %+v", dt)
		}
		e = wantError(t, "a version ID that is not one", call(t, f.srv, http.MethodGet, f.path("/versions/ABC"), f.viewer), http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
		if e.Details["parameter"] != "version" || e.Details["value"] != "ABC" {
			t.Errorf("details %v", e.Details)
		}
		checkReadRefusals(t, f, "/versions/"+want.ID)
	})
}
