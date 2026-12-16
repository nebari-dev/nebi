package cli

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// spAccessServer is spScriptServer with the group team, which carl is in,
// and carol, who has made a request.
func spAccessServer(t *testing.T) *spServer {
	t.Helper()

	s := spScriptServer(t)
	s.call("GET", "/auth/me", s.srv.Token("carl", "team"), 200)
	s.meet(s.srv.Token("carol"), "carol")

	return s
}

// TestServerAccessCommandsRouted runs the access commands in this process
// and through the client API of an app, against the real server, and
// compares output, errors and exit codes.
func TestServerAccessCommandsRouted(t *testing.T) {
	// The token is read from stdin that is not a terminal, and the
	// removals from step 18 on are confirmed on a terminal.
	orig := stdinIsTerminal
	t.Cleanup(func() { stdinIsTerminal = orig })
	terminal := func(on bool) func(*spServer) {
		return func(*spServer) { stdinIsTerminal = func(io.Reader) bool { return on } }
	}

	access := func(args ...string) []string { return append([]string{"server", "project", "access"}, args...) }
	steps := []spStep{
		/* 0 */ {args: access("list", "demo")},
		/* 1 */ {stdin: "{token}\n", args: []string{"server", "connect", "{server}", "--token-stdin"}, before: terminal(false)},
		/* 2 */ {args: access("list", "demo")},
		/* 3 */ {args: access("list", "{id:demo}", "--json")},
		/* 4 */ {args: access("set", "demo", "bob", "edit")},
		/* 5 */ {args: access("set", "demo", "bob", "edit")},
		/* 6 */ {args: access("set", "demo", "bob", "View")},
		/* 7 */ {args: access("set", "demo", "team", "view", "--group")},
		/* 8 */ {args: access("set", "demo", "team", "owner", "--group", "--json")},
		/* 9 */ {args: []string{"server", "project", "list", "--refresh"}},
		/* 10 */ {args: access("list", "demo")},
		/* 11 */ {args: access("set", "demo", "nosuch", "edit")},
		/* 12 */ {args: access("set", "demo", "BOB", "edit")},
		/* 13 */ {args: access("set", "demo", "bob", "admin")},
		/* 14 */ {args: access("set", "demo", "{random}", "edit")},
		/* 15 */ {args: access("set", "demo", "team", "edit")},
		/* 16 */ {args: access("set", "team-env", "carol", "edit")},
		/* 17 */ {args: access("list", "team-env")},
		/* 18 */ {stdin: "n\n", args: access("remove", "demo", "bob"), before: terminal(true)},
		/* 19 */ {stdin: "y\n", args: access("remove", "demo", "bob")},
		/* 20 */ {args: access("remove", "demo", "bob", "--force")},
		/* 21 */ {args: access("remove", "demo", "team", "--group", "--force")},
		/* 22 */ {args: access("remove", "demo", "alice", "--force")},
		/* 23 */ {args: access("set", "demo", "alice", "view")},
		/* 24 */ {stdin: "y\n", args: access("remove", "team-env", "alice")},
		/* 25 */ {args: access("list", "team-env")},
		/* 26 */ {args: access("list", "nosuch")},
	}

	got := spCompare(t, spAccessServer, steps)

	wantSteps(t, steps, got, map[int][]string{
		2:  {"NAME", "KIND", "ROLE", "GIVEN BY", "alice", "user", "Owner", "Your role on server project demo: Owner. You can change who has access."},
		3:  {`"can_manage": true`, `"role": "owner"`, `"kind": "user"`, `"name": "alice"`},
		4:  {"Gave the user bob Can edit on server project demo."},
		5:  {"The user bob already has Can edit on server project demo; nothing changed."},
		6:  {"Changed the role of the user bob on server project demo from Can edit to Can view."},
		7:  {"Gave the group team Can view on server project demo."},
		8:  {`"role": "owner"`, `"previous_role": "view"`, `"changed": true`, `"kind": "group"`},
		9:  {"alice, team (group)"},
		10: {"bob", "Can view", "team", "group", "Owner"},
		11: {`no user is named "nosuch"`, "signed in to the server once"},
		12: {`no user is named "BOB"`, "did you mean bob?"},
		13: {"the role is owner (Owner), edit (Can edit) or view (Can view)"},
		14: {"has no user with the ID <uuid>; only a user who has signed in to the server once can be given access"},
		15: {`no user is named "team"`},
		16: {"the server refused"},
		17: {"Your role on server project team-env: Can view. Only an owner of the project or a server admin can change who has access."},
		18: {"Remove the role Can view of the user bob on server project demo? [y/N]", "Aborted."},
		19: {"Removed the role Can view of the user bob on server project demo."},
		20: {"The user bob has no role on server project demo; nothing to remove."},
		21: {"Removed the role Owner of the group team on server project demo."},
		22: {"last owner"},
		23: {"last owner"},
		24: {"This is your own role", "Removed the role Can view of the user alice on server project team-env."},
		25: {"no access to the project"},
		26: {`no project on the server has that name: "nosuch"`},
	}, map[int]string{
		0: "not connected", 11: "no user", 12: "no user", 13: "role", 14: "not found on the server", 15: "no user",
		16: "the server refused", 22: "last owner", 23: "last owner", 25: "no access", 26: "has that name",
	})

	// The list prints users first, each name once.
	if out := got[10].stdout; strings.Index(out, "bob") > strings.Index(out, "team") {
		t.Errorf("groups before users: %s", out)
	}
}

// TestServerAccessRemoveNeedsATerminal: a remove that is not forced is
// refused when the input is not a terminal.
func TestServerAccessRemoveNeedsATerminal(t *testing.T) {
	steps := []spStep{
		{stdin: "{token}\n", args: []string{"server", "connect", "{server}", "--token-stdin"}},
		cmd("server", "project", "access", "set", "demo", "bob", "view"),
		cmd("server", "project", "access", "remove", "demo", "bob"),
		cmd("server", "project", "access", "list", "demo"),
	}

	got := spCompare(t, spAccessServer, steps)

	wantSteps(t, steps, got, map[int][]string{
		2: {"refusing to remove the access of the user bob without confirmation", "--force"},
		3: {"bob"},
	}, map[int]string{2: "without confirmation"})
}

// TestServerAccessErrorsAreTyped: the refusals the commands return match
// the SDK's errors with errors.Is on both paths.
func TestServerAccessErrorsAreTyped(t *testing.T) {
	s := spAccessServer(t)

	for _, p := range serverPaths {
		t.Run(p.name, func(t *testing.T) {
			setupServerPath(t, p.routed)
			spConnect(t, s)

			for _, tc := range []struct {
				args []string
				want error
			}{
				{[]string{"server", "project", "access", "remove", "demo", "alice", "--force"}, sdkserver.ErrLastOwner},
				{[]string{"server", "project", "access", "set", "team-env", "carol", "view"}, sdkserver.ErrAccessForbidden},
				{[]string{"server", "project", "access", "set", "demo", "0d6f7b8e-1c2d-4e3f-8a9b-0c1d2e3f4a5b", "view", "--group"}, sdkserver.ErrAccessNotFound},
				{[]string{"server", "project", "access", "set", "demo", "nosuch", "view"}, errNoSubjectNamed},
			} {
				_, _, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), tc.args...)
				if !errors.Is(err, tc.want) {
					t.Errorf("%v: %v, want %v", tc.args, err, tc.want)
				}
			}
		})
	}

	// The project's owners stay alice alone.
	if n := s.owners("demo"); n != 1 {
		t.Fatalf("demo has %d owner shares", n)
	}
}

// owners counts the Owner shares of the project.
func (s *spServer) owners(name string) int64 {
	s.t.Helper()

	var n int64
	if err := s.srv.DB.Model(&core.ProjectShare{}).Where("project_id = ? AND role = ?", s.ids[name], core.RoleOwner).Count(&n).Error; err != nil {
		s.t.Fatal(err)
	}

	return n
}

// spSearchHandle is a handle whose user and group searches answer from
// pages of names.
type spSearchHandle struct {
	handle
	pages    [][]api.ServerSubject
	searches int
}

func (h *spSearchHandle) page(req sdkserver.SearchRequest) ([]api.ServerSubject, string) {
	h.searches++
	i := 0
	if req.Cursor != "" {
		fmt.Sscan(req.Cursor, &i)
	}

	next := ""
	if i+1 < len(h.pages) {
		next = fmt.Sprint(i + 1)
	}

	return h.pages[i], next
}

func (h *spSearchHandle) SearchServerUsers(_ context.Context, req sdkserver.SearchRequest) (api.ServerUserList, error) {
	page, next := h.page(req)
	out := api.ServerUserList{NextCursor: next}

	for _, s := range page {
		out.Users = append(out.Users, api.ServerUser{ID: s.ID, Username: s.Name})
	}

	return out, nil
}

func (h *spSearchHandle) SearchServerGroups(_ context.Context, req sdkserver.SearchRequest) (api.ServerGroupList, error) {
	page, next := h.page(req)
	out := api.ServerGroupList{NextCursor: next}

	for _, s := range page {
		out.Groups = append(out.Groups, api.ServerGroup{ID: s.ID, Name: s.Name})
	}

	return out, nil
}

// TestResolveSubject: which user or group a name names, over every page of
// the search.
func TestResolveSubject(t *testing.T) {
	const (
		one = "11111111-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
		two = "22222222-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
	)

	sub := func(id, name string) api.ServerSubject { return api.ServerSubject{ID: id, Name: name} }

	for _, tc := range []struct {
		name    string
		kind    string
		pages   [][]api.ServerSubject
		arg     string
		want    string
		wantErr error
		errText string
	}{
		{"exact", api.ServerSubjectUser, [][]api.ServerSubject{{sub(one, "bobby"), sub(two, "bob")}}, "bob", two, nil, ""},
		{"on a later page", api.ServerSubjectGroup, [][]api.ServerSubject{{sub(one, "Data")}, {sub(two, "data")}}, "data", two, nil, ""},
		{"two with the name", api.ServerSubjectGroup, [][]api.ServerSubject{{sub(one, "data")}, {sub(two, "data")}}, "data", "", errAmbiguousSubject, "2 groups are named \"data\" (IDs " + one + ", " + two + "); name one by its ID"},
		{"an ID", api.ServerSubjectUser, [][]api.ServerSubject{{}}, strings.ToUpper(one), one, nil, ""},
		{"a name that looks like an ID", api.ServerSubjectUser, [][]api.ServerSubject{{sub(two, one)}}, one, two, nil, ""},
		{"another case", api.ServerSubjectUser, [][]api.ServerSubject{{sub(one, "Bob")}}, "bob", "", errNoSubjectNamed, "did you mean Bob?"},
		{"no one", api.ServerSubjectGroup, [][]api.ServerSubject{{}}, "ops", "", errNoSubjectNamed, "only a group that a sign-in to the server listed can be found"},
		{"empty", api.ServerSubjectUser, [][]api.ServerSubject{{}}, "", "", errNoSubjectNamed, "give a user name"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &spSearchHandle{pages: tc.pages}

			got, err := resolveSubject(t.Context(), h, tc.kind, tc.arg)
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) || !strings.Contains(err.Error(), tc.errText) {
					t.Fatalf("error %v, want %v with %q", err, tc.wantErr, tc.errText)
				}

				return
			}

			if err != nil || got.ID != tc.want || got.Kind != tc.kind {
				t.Fatalf("got %+v, %v, want %s", got, err, tc.want)
			}
		})
	}
}
