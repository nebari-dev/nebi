package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// decode decodes a 200 response into v, refusing fields the type does not
// have.
func decode(t *testing.T, what string, r result, v any) {
	t.Helper()
	if r.status != http.StatusOK {
		t.Fatalf("%s: status %d: %s", what, r.status, r.body)
	}
	if ct := r.header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s: Content-Type = %q", what, ct)
	}
	if r.header.Get("X-Content-Type-Options") != "nosniff" || r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s: the security headers are missing", what)
	}
	dec := json.NewDecoder(bytes.NewReader(r.body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		t.Fatalf("%s: %v: %s", what, err, r.body)
	}
}

// TestHandlersImplementTheSpec checks that the generated interface the
// handlers implement has exactly the operations of the spec that GET
// /openapi.yaml serves.
func TestHandlersImplementTheSpec(t *testing.T) {
	iface := reflect.TypeFor[apigen.StrictServerInterface]()
	var methods, ops []string
	for i := range iface.NumMethod() {
		methods = append(methods, iface.Method(i).Name)
	}
	for _, op := range specOps(t) {
		ops = append(ops, goName(op.id))
	}
	slices.Sort(methods)
	slices.Sort(ops)
	if !slices.Equal(methods, ops) {
		t.Errorf("the generated interface has %v, the spec %v: run make swagger", methods, ops)
	}
}

func TestHealth(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		var h apigen.Health
		decode(t, "GET /health", call(t, srv, http.MethodGet, "/health", ""), &h)
		if h.Status != apigen.HealthStatusOk {
			t.Errorf("status = %q", h.Status)
		}

		sqlDB, err := srv.DB.DB()
		if err != nil {
			t.Fatal(err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatal(err)
		}
		wantError(t, "GET /health with the database closed", call(t, srv, http.MethodGet, "/health", ""),
			http.StatusServiceUnavailable, apigen.ErrorCodeDatabaseUnavailable)
		if !strings.Contains(srv.Logs(), "database is closed") {
			t.Errorf("the cause is not logged: %s", srv.Logs())
		}
	})
}

func TestVersion(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		var v apigen.VersionInfo
		decode(t, "GET /version", call(t, srv, http.MethodGet, "/version", ""), &v)
		want := apigen.VersionInfo{
			Version: "v0.0.0-test", Commit: "servertest", GoVersion: runtime.Version(),
			Os: runtime.GOOS, Arch: runtime.GOARCH, APIVersion: api.ServerAPIVersion,
		}
		if v != want {
			t.Errorf("version = %+v, want %+v", v, want)
		}

		dev := servertest.Start(t, d, servertest.Options{Dummy: true, Configure: func(o *api.Options) {
			o.Build = api.BuildInfo{}
		}})
		decode(t, "GET /version of a dev build", call(t, dev, http.MethodGet, "/version", ""), &v)
		if v.Version != "dev" || v.Commit != "" {
			t.Errorf("a dev build: %+v", v)
		}
	})
}

func TestOpenAPISpecIsServedAsItIs(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{BasePath: "/nebi"})
		r := call(t, srv, http.MethodGet, "/openapi.yaml", "")
		if r.status != http.StatusOK {
			t.Fatalf("status %d: %s", r.status, r.body)
		}
		if !bytes.Equal(r.body, api.OpenAPISpec) {
			t.Error("the served spec is not openapi.yaml")
		}
		if ct := r.header.Get("Content-Type"); ct != "application/yaml" {
			t.Errorf("Content-Type = %q", ct)
		}
		if r.header.Get("X-Content-Type-Options") != "nosniff" {
			t.Error("no nosniff")
		}
	})
}

func TestAuthConfig(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{})
		var c apigen.AuthConfig
		decode(t, "GET /auth/config", call(t, srv, http.MethodGet, "/auth/config", ""), &c)
		want := apigen.AuthConfig{Type: apigen.AuthTypeOIDC, IssuerURL: srv.IdP.URL, ClientID: servertest.ClientID, Scopes: api.DefaultScopes}
		if fmt.Sprint(c) != fmt.Sprint(want) {
			t.Errorf("config = %+v, want %+v", c, want)
		}

		scoped := servertest.Start(t, d, servertest.Options{Configure: func(o *api.Options) {
			o.Auth.Scopes = []string{"openid", "groups"}
		}})
		decode(t, "GET /auth/config with scopes", call(t, scoped, http.MethodGet, "/auth/config", ""), &c)
		if fmt.Sprint(c.Scopes) != "[openid groups]" {
			t.Errorf("scopes = %v", c.Scopes)
		}

		dummy := servertest.Start(t, d, servertest.Options{Dummy: true})
		r := call(t, dummy, http.MethodGet, "/auth/config", "")
		if r.status != http.StatusOK || strings.TrimSpace(string(r.body)) != `{"type":"dummy"}` {
			t.Errorf("auth.type dummy: %d %s", r.status, r.body)
		}
	})
}

func TestCurrentUser(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
		id := servertest.Identity("judy", "admins")
		token := srv.IdP.TokenWithClaims(id, map[string]any{"picture": "https://example.com/judy.png"})
		var me apigen.CurrentUser
		decode(t, "GET /auth/me", call(t, srv, http.MethodGet, "/auth/me", token), &me)
		var user core.User
		if err := srv.DB.Take(&user, "username = ?", "judy").Error; err != nil {
			t.Fatal(err)
		}
		want := apigen.CurrentUser{ID: user.ID.String(), Username: "judy", Email: "judy@example.com",
			AvatarURL: "https://example.com/judy.png", Admin: true}
		if me != want {
			t.Errorf("me = %+v, want %+v", me, want)
		}

		unverified := servertest.Identity("kim")
		unverified.EmailVerified = false
		decode(t, "GET /auth/me unverified", call(t, srv, http.MethodGet, "/auth/me", srv.TokenFor(unverified)), &me)
		if me.Username != "kim" || me.Email != "" || me.Admin {
			t.Errorf("a user with an unverified email and no admin group: %+v", me)
		}

		dummy := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admins"}})
		decode(t, "GET /auth/me on a dummy server", call(t, dummy, http.MethodGet, "/auth/me", servertest.DummyToken(" Liz ")), &me)
		if me.Username != "liz" || me.Admin || me.Email != "" || me.ID == "" {
			t.Errorf("a dummy user in no group: %+v", me)
		}
		decode(t, "GET /auth/me of a dummy admin", call(t, dummy, http.MethodGet, "/auth/me", servertest.DummyToken("liz", "admins")), &me)
		if me.Username != "liz" || !me.Admin {
			t.Errorf("a dummy user in the admin group: %+v", me)
		}
	})
}

// readAuditLog reads the audit log to the end, limit entries a page, and
// calls between after each page.
func readAuditLog(t *testing.T, srv *servertest.Server, token string, limit int, between func(page int)) []apigen.AuditEntry {
	t.Helper()
	var all []apigen.AuditEntry
	cursor := ""
	for page := 0; ; page++ {
		path := fmt.Sprintf("/admin/audit-log?limit=%d", limit)
		if cursor != "" {
			path += "&cursor=" + cursor
		}
		var log apigen.AuditLog
		decode(t, "GET "+path, call(t, srv, http.MethodGet, path, token), &log)
		if log.Entries == nil {
			t.Fatal("entries is null")
		}
		if len(log.Entries) > limit {
			t.Fatalf("a page of %d entries with limit %d", len(log.Entries), limit)
		}
		all = append(all, log.Entries...)
		if log.NextCursor == "" {
			return all
		}
		if page > 1000 {
			t.Fatal("the audit log does not end")
		}
		if between != nil {
			between(page)
		}
		cursor = log.NextCursor
	}
}

func TestAuditLog(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{AdminGroups: []string{"admins"}})
		admin := srv.Token("root", "admins")
		user := srv.Token("mallory", "data")
		mustAuthenticate(t, srv, admin)
		mustAuthenticate(t, srv, user)
		for i := range 6 {
			srv.Clock.Advance(time.Second)
			mustAuthenticate(t, srv, srv.Token(fmt.Sprintf("user%d", i), "team", fmt.Sprintf("team%d", i%2)))
		}
		var before []core.AuditEntry
		if err := srv.DB.Order("at DESC").Find(&before).Error; err != nil {
			t.Fatal(err)
		}
		if len(before) < 20 {
			t.Fatalf("only %d entries to read", len(before))
		}

		wantError(t, "a user who is not an admin", call(t, srv, http.MethodGet, "/admin/audit-log", user),
			http.StatusForbidden, apigen.ErrorCodeForbidden)

		// One page, newest first, with its fields.
		var first apigen.AuditLog
		r := call(t, srv, http.MethodGet, "/admin/audit-log", admin)
		decode(t, "GET /admin/audit-log", r, &first)
		if len(first.Entries) != len(before) || first.NextCursor != "" {
			t.Fatalf("%d entries and cursor %q in one page, want %d", len(first.Entries), first.NextCursor, len(before))
		}
		for i := 1; i < len(first.Entries); i++ {
			if first.Entries[i].At.After(first.Entries[i-1].At) {
				t.Fatalf("entry %d is newer than the one before", i)
			}
		}
		newest := first.Entries[0]
		if newest.Action != string(core.ActionGroupMemberAdd) && newest.Action != string(core.ActionGroupCreate) && newest.Action != string(core.ActionUserCreate) {
			t.Errorf("newest entry %+v", newest)
		}
		if newest.Actor.Username != "user5" || newest.Actor.ID == "" {
			t.Errorf("actor = %+v", newest.Actor)
		}
		if newest.Details == nil {
			t.Error("details is null")
		}
		var raw struct {
			Entries []struct {
				At string `json:"at"`
			} `json:"entries"`
		}
		if err := json.Unmarshal(r.body, &raw); err != nil {
			t.Fatal(err)
		}
		for _, e := range raw.Entries {
			if _, err := time.Parse(time.RFC3339Nano, e.At); err != nil || !strings.HasSuffix(e.At, "Z") {
				t.Errorf("at %q is not RFC 3339 in UTC", e.At)
			}
		}
		var created *apigen.AuditEntry
		for i, e := range first.Entries {
			if e.Action == string(core.ActionUserCreate) && e.TargetName == "mallory" {
				created = &first.Entries[i]
			}
		}
		if created == nil {
			t.Fatal("no user.create entry for mallory")
		}
		if created.TargetKind != core.TargetUser || created.Details["username"] != "mallory" || created.Details["issuer"] != srv.IdP.URL {
			t.Errorf("user.create = %+v", created)
		}
		for _, e := range first.Entries {
			if strings.Contains(fmt.Sprint(e.Details), "token") {
				t.Errorf("an entry's details hold a token: %v", e.Details)
			}
		}

		// Read in pages while rows are added: every entry that existed is
		// read once, and none is missing.
		added := 0
		all := readAuditLog(t, srv, admin, 3, func(page int) {
			if page < 3 {
				srv.Clock.Advance(time.Second)
				mustAuthenticate(t, srv, srv.Token(fmt.Sprintf("late%d", page), "team"))
				added++
			}
		})
		if added == 0 {
			t.Fatal("no rows were added during the read")
		}
		seen := map[string]bool{}
		for _, e := range all {
			if seen[e.ID] {
				t.Errorf("entry %s read twice", e.ID)
			}
			seen[e.ID] = true
		}
		for _, e := range before {
			if !seen[e.ID.String()] {
				t.Errorf("entry %s %s was not read", e.Action, e.TargetName)
			}
		}

		// Bad paging parameters.
		for q, param := range map[string]string{
			"limit=0": "limit", "limit=501": "limit", "limit=-3": "limit", "limit=ten": "limit",
			"cursor=not-a-cursor": "cursor", "cursor=eyJsIjoicHJvamVjdHMiLCJrIjpbImEiLCJiIl19": "cursor",
		} {
			e := wantError(t, q, call(t, srv, http.MethodGet, "/admin/audit-log?"+q, admin),
				http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter)
			value := strings.SplitN(q, "=", 2)[1]
			if e.Details["parameter"] != param || e.Details["value"] != value {
				t.Errorf("%s: details = %v", q, e.Details)
			}
		}
		// The limit's bounds are taken.
		var total int64
		if err := srv.DB.Model(&core.AuditEntry{}).Count(&total).Error; err != nil {
			t.Fatal(err)
		}
		var page apigen.AuditLog
		decode(t, "limit=1", call(t, srv, http.MethodGet, "/admin/audit-log?limit=1", admin), &page)
		if len(page.Entries) != 1 || page.NextCursor == "" {
			t.Errorf("limit=1: %d entries, cursor %q", len(page.Entries), page.NextCursor)
		}
		decode(t, "limit=500", call(t, srv, http.MethodGet, "/admin/audit-log?limit=500", admin), &page)
		if int64(len(page.Entries)) != total || page.NextCursor != "" {
			t.Errorf("limit=500: %d entries of %d, cursor %q", len(page.Entries), total, page.NextCursor)
		}
	})
}

// TestAuditLogOnADummyServer checks that the audit log of a dummy server
// names the dummy user who signed in, under the issuer dummy.
func TestAuditLogOnADummyServer(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admin"}})
		var log apigen.AuditLog
		decode(t, "GET /admin/audit-log", call(t, srv, http.MethodGet, "/admin/audit-log?limit=500", servertest.DummyToken("root", "admin")), &log)
		var created *apigen.AuditEntry
		for i, e := range log.Entries {
			if e.Action == string(core.ActionUserCreate) {
				created = &log.Entries[i]
			}
		}
		if created == nil || created.Actor.Username != "root" || created.Details["issuer"] != api.DummyIssuer || created.Details["subject"] != "root" {
			t.Errorf("entries = %+v", log.Entries)
		}
	})
}
