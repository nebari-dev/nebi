package api_test

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests of auth.type dummy, by the acceptance criteria of
// https://github.com/nebari-dev/nebi/issues/744.

// jwt joins a header and a payload, each base64url-encoded, and a third
// part as it is.
func jwt(header, payload, signature string) string {
	enc := base64.RawURLEncoding.EncodeToString
	return enc([]byte(header)) + "." + enc([]byte(payload)) + "." + signature
}

// me reads GET /auth/me with the token.
func me(t *testing.T, srv *servertest.Server, token string) apigen.CurrentUser {
	t.Helper()
	var u apigen.CurrentUser
	decode(t, "GET /auth/me", call(t, srv, http.MethodGet, "/auth/me", token), &u)
	return u
}

// TestDummyAccepts checks acceptance criterion Accepts: an unsigned token
// whose payload is {"user": "alice"} runs as alice, and one that is
// expired, has another issuer or audience, or has a signature that does
// not verify is accepted the same.
func TestDummyAccepts(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true})
		alice := me(t, srv, "eyJhbGciOiJub25lIn0.eyJ1c2VyIjoiYWxpY2UifQ.")
		if alice.Username != "alice" || alice.Admin || alice.Email != "" || alice.ID == "" {
			t.Fatalf("an unsigned token for alice: %+v", alice)
		}
		idp, err := authtest.NewServer(servertest.ClientID)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(idp.Close)
		for name, token := range map[string]string{
			"expired, another issuer and audience, a signature that does not verify": jwt(`{"alg":"RS256","kid":"x"}`,
				`{"user":"alice","exp":1,"iss":"https://idp.example.com","aud":"another-client","sub":"root"}`, "c2lnbmF0dXJl"),
			"a header that is not JSON": jwt("not json", `{"user":"alice"}`, ""),
			"signed by a real provider": idp.TokenWithClaims(servertest.Identity("someone-else"), map[string]any{"user": "alice"}),
			"from DummyToken":           servertest.DummyToken("alice"),
		} {
			if got := me(t, srv, token); got.ID != alice.ID || got.Username != "alice" {
				t.Errorf("%s: %+v, want alice", name, got)
			}
		}
		// The user is made with core.SignIn under the issuer dummy, and
		// the email of the token is the user's.
		var id core.Identity
		if err := srv.DB.Take(&id, "user_id = ?", alice.ID).Error; err != nil || id.Issuer != api.DummyIssuer || id.Subject != "alice" {
			t.Errorf("alice's identity: %+v, %v", id, err)
		}
		withEmail := me(t, srv, jwt(`{}`, `{"user":"erin","email":"Erin@Example.com"}`, ""))
		if withEmail.Username != "erin" || withEmail.Email != "erin@example.com" {
			t.Errorf("a token with an email: %+v", withEmail)
		}
		long := strings.Repeat("a", core.MaxSubjectBytes)
		if got := me(t, srv, servertest.DummyToken("  "+strings.ToUpper(long)+" ")); got.Username != long {
			t.Errorf("a user of %d bytes: %+v", core.MaxSubjectBytes, got)
		}
		if !strings.Contains(srv.Logs(), "auth.type is dummy") {
			t.Error("no warning at start")
		}
		if got := srv.API.TokenEndpoint(); got != "" {
			t.Errorf("a dummy server names a token endpoint: %q", got)
		}
	})
}

// TestDummyRefuses checks acceptance criterion Refuses: each request is a
// 401 unauthorized with WWW-Authenticate: Bearer, and makes no user.
func TestDummyRefuses(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true})
		h := `{"alg":"none"}`
		headers := map[string]string{
			"no header":                  "",
			"another scheme":             "Basic " + servertest.DummyToken("alice"),
			"bearer with nothing":        "Bearer ",
			"two parts":                  "Bearer eyJhbGciOiJub25lIn0.eyJ1c2VyIjoiYWxpY2UifQ",
			"four parts":                 "Bearer " + servertest.DummyToken("alice") + ".x",
			"one part":                   "Bearer alice",
			"a payload that is not b64":  "Bearer eyJhbGciOiJub25lIn0.!!!.",
			"a payload that is an array": "Bearer " + jwt(h, `["alice"]`, ""),
			"a payload that is null":     "Bearer " + jwt(h, `null`, ""),
			"a payload that is a string": "Bearer " + jwt(h, `"alice"`, ""),
			"a payload that is not JSON": "Bearer " + jwt(h, `{user: alice}`, ""),
			"no user":                    "Bearer " + jwt(h, `{"sub":"alice","preferred_username":"alice"}`, ""),
			"a user that is a number":    "Bearer " + jwt(h, `{"user":5}`, ""),
			"a user that is null":        "Bearer " + jwt(h, `{"user":null}`, ""),
			"a user that is a list":      "Bearer " + jwt(h, `{"user":["alice"]}`, ""),
			"a blank user":               "Bearer " + jwt(h, `{"user":"  "}`, ""),
			"an empty user":              "Bearer " + jwt(h, `{"user":""}`, ""),
			"a user that is too long":    "Bearer " + servertest.DummyToken(strings.Repeat("a", core.MaxSubjectBytes+1)),
			"a user with a NUL byte":     "Bearer " + jwt(h, `{"user":"al\u0000ice"}`, ""),
			"groups that are not a list": "Bearer " + jwt(h, `{"user":"alice","groups":"admins"}`, ""),
		}
		for name, header := range headers {
			req := newRequest(t, http.MethodGet, srv.BaseURL+"/auth/me", "", nil)
			if header != "" {
				req.Header.Set("Authorization", header)
			}
			wantError(t, name, send(t, srv, req), http.StatusUnauthorized, apigen.ErrorCodeUnauthorized)
		}
		if n := countRows(t, srv, &core.User{}, "1 = 1"); n != 0 {
			t.Errorf("refused tokens made %d users", n)
		}
		// The routes that need no token need none.
		for _, path := range []string{"/auth/config", "/health", "/version"} {
			if r := call(t, srv, http.MethodGet, path, ""); r.status != http.StatusOK {
				t.Errorf("GET %s without a token: %d %s", path, r.status, r.body)
			}
		}
	})
}

// TestDummyOneUserPerName checks acceptance criterion One user per name:
// Alice, alice and " alice " are one user, two names are two users, and
// the audit log names the right one for each change.
func TestDummyOneUserPerName(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true})
		alice := me(t, srv, servertest.DummyToken("alice"))
		for _, name := range []string{"Alice", " alice ", "ALICE"} {
			if got := me(t, srv, servertest.DummyToken(name)); got.ID != alice.ID || got.Username != "alice" {
				t.Errorf("%q: %+v, want alice", name, got)
			}
		}
		bob := me(t, srv, servertest.DummyToken("bob"))
		if bob.ID == alice.ID || bob.Username != "bob" {
			t.Fatalf("bob: %+v", bob)
		}
		if n := countRows(t, srv, &core.User{}, "1 = 1"); n != 2 {
			t.Errorf("%d users, want 2", n)
		}

		for _, c := range []struct {
			token, project string
			i              int
		}{{servertest.DummyToken(" Alice"), "alpha", 0}, {servertest.DummyToken("bob"), "beta", 1}} {
			r := postJSON(t, srv, c.token, http.MethodPost, "/projects", apigen.CreateProjectRequest{
				Name: c.project, Version: pushRequest(coretest.VersionOn(nil, c.i)),
			})
			if r.status != http.StatusCreated {
				t.Fatalf("create %s: %d %s", c.project, r.status, r.body)
			}
		}
		for project, user := range map[string]apigen.CurrentUser{"alpha": alice, "beta": bob} {
			var es []core.AuditEntry
			if err := srv.DB.Find(&es, "target_name = ? AND action IN ?", project, []string{"project.create", "version.push"}).Error; err != nil {
				t.Fatal(err)
			}
			if len(es) != 2 {
				t.Fatalf("%s: %d entries", project, len(es))
			}
			for _, e := range es {
				if e.ActorID.String() != user.ID {
					t.Errorf("%s %s by %s, want %s", e.Action, project, e.ActorID, user.Username)
				}
			}
		}
	})
}

// TestDummyRoles checks acceptance criterion Roles: a dummy user in no
// admin group and with no share cannot read a project, one with Can view
// cannot push to it, a token whose groups name an admin group is an
// admin, and one whose groups name a group the project is shared with has
// that group's role.
func TestDummyRoles(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admins"}})
		owner := servertest.DummyToken("ada")
		first := coretest.VersionOn(nil, 0)
		var project apigen.Project
		decodeStatus(t, "create", postJSON(t, srv, owner, http.MethodPost, "/projects",
			apigen.CreateProjectRequest{Name: "demo", Version: pushRequest(first)}), http.StatusCreated, &project)
		path := "/projects/" + project.ID

		stranger := servertest.DummyToken("st")
		viewer := servertest.DummyToken("vi")
		member := servertest.DummyToken("gus", "data")
		admin := servertest.DummyToken("root", "admins")
		vi, gus := me(t, srv, viewer), me(t, srv, member)
		if me(t, srv, stranger).Admin || vi.Admin || gus.Admin || !me(t, srv, admin).Admin {
			t.Error("admin is not worked out from auth.oidc_admin_groups")
		}
		var p core.Project
		if err := srv.DB.Take(&p, "id = ?", project.ID).Error; err != nil {
			t.Fatal(err)
		}
		var viUser core.User
		if err := srv.DB.Take(&viUser, "id = ?", vi.ID).Error; err != nil {
			t.Fatal(err)
		}
		coretest.AddUserShare(t, srv.DB, p, viUser, core.RoleView)
		var data core.Group
		if err := srv.DB.Take(&data, "name = ?", "data").Error; err != nil {
			t.Fatal(err)
		}
		coretest.AddGroupShare(t, srv.DB, p, data, core.RoleEdit)

		wantError(t, "a stranger reads", call(t, srv, http.MethodGet, path, stranger), http.StatusForbidden, apigen.ErrorCodeForbidden)
		for name, token := range map[string]string{"a viewer": viewer, "an admin": admin, "a member of the group": member} {
			if r := call(t, srv, http.MethodGet, path, token); r.status != http.StatusOK {
				t.Errorf("%s reads: %d %s", name, r.status, r.body)
			}
		}
		next := coretest.VersionOn(&first.ID, 1)
		wantError(t, "a viewer pushes", postJSON(t, srv, viewer, http.MethodPost, path+"/versions", pushRequest(next)),
			http.StatusForbidden, apigen.ErrorCodeForbidden)
		var pushed apigen.Version
		decodeStatus(t, "a member of the group pushes", postJSON(t, srv, member, http.MethodPost, path+"/versions", pushRequest(next)),
			http.StatusCreated, &pushed)
		if pushed.PushedBy.Username != "gus" {
			t.Errorf("pushed by %+v", pushed.PushedBy)
		}
		if r := call(t, srv, http.MethodGet, "/admin/audit-log", admin); r.status != http.StatusOK {
			t.Errorf("the admin reads the audit log: %d %s", r.status, r.body)
		}
		wantError(t, "a stranger reads the audit log", call(t, srv, http.MethodGet, "/admin/audit-log", stranger), http.StatusForbidden, apigen.ErrorCodeForbidden)
	})
}

// TestDummyTokenCache checks assumption 11: a dummy token seen in the
// last five minutes is not applied again.
func TestDummyTokenCache(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admins"}})
		token := servertest.DummyToken("alice")
		for range 3 {
			mustAuthenticate(t, srv, token)
		}
		if got := srv.API.AppliedClaims(); got != 1 {
			t.Errorf("claims applied %d times, want once", got)
		}
		srv.Clock.Advance(5 * time.Minute)
		mustAuthenticate(t, srv, token)
		if got := srv.API.AppliedClaims(); got != 2 {
			t.Errorf("claims applied %d times after five minutes, want twice", got)
		}
		if strings.Contains(srv.API.TokenCacheDump(), token) {
			t.Error("the raw token is in the cache")
		}
		// A new token with other groups is applied at once.
		admin := servertest.DummyToken("alice", "admins")
		if c := mustAuthenticate(t, srv, admin); !c.Admin {
			t.Error("alice with the admin group is not an admin")
		}
		// Both tokens are cached now. Each is answered with its own
		// groups, whichever was applied last (assumption 14), and is
		// applied again only when the user's groups are not its own.
		applied := srv.API.AppliedClaims()
		for i, step := range []struct {
			token   string
			admin   bool
			applied int64
		}{
			{token, false, 1},
			{token, false, 0},
			{admin, true, 1},
			{admin, true, 0},
			{token, false, 1},
		} {
			c := mustAuthenticate(t, srv, step.token)
			if c.Admin != step.admin {
				t.Errorf("step %d: admin = %v, want %v", i, c.Admin, step.admin)
			}
			// Over HTTP too, which also runs the role checks on the
			// group rows.
			if got := me(t, srv, step.token); got.Admin != step.admin {
				t.Errorf("step %d: GET /auth/me admin = %v, want %v", i, got.Admin, step.admin)
			}
			now := srv.API.AppliedClaims()
			if now-applied != step.applied {
				t.Errorf("step %d: claims applied %d times, want %d", i, now-applied, step.applied)
			}
			applied = now
		}
		// The group rows are the last request's.
		var n int64
		if err := srv.DB.Model(&core.GroupMember{}).Count(&n).Error; err != nil || n != 0 {
			t.Errorf("%d group rows after a token with no groups, %v", n, err)
		}
		// Groups are compared as core.SignIn applies them: a cached token
		// whose groups name the user's rows in another order, with a
		// leading "/" or a repeat, is not applied again.
		staff := servertest.DummyToken("alice", "Staff", "/data")
		mustAuthenticate(t, srv, staff)
		applied = srv.API.AppliedClaims()
		if c := mustAuthenticate(t, srv, servertest.DummyToken("alice", "/data", "Staff", "data")); c.Admin {
			t.Error("alice in staff and data is an admin")
		}
		if got := srv.API.AppliedClaims() - applied; got != 1 {
			t.Errorf("a new token with the same groups: applied %d times, want 1 (it is new to the cache)", got)
		}
		applied = srv.API.AppliedClaims()
		mustAuthenticate(t, srv, staff)
		if got := srv.API.AppliedClaims() - applied; got != 0 {
			t.Errorf("a cached token whose groups are the user's: applied %d times, want 0", got)
		}
	})
}
