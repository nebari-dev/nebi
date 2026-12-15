package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// spStep is one command of a script of server project commands. Its stdin
// and args may hold placeholders that spRun fills for the run: {server}
// and {none}, the URLs of the real server and of a stand-in for a dummy
// server; {token}, alice's token; {id:<name>}, a server
// project's ID; {v:<name>:<i>} and {p:<name>:<i>}, the ID and an
// eight-character prefix of the i-th version of a server project's line;
// {random}, a UUID no project has; {path}, a directory of the run. before,
// when set, runs first, as a change on the server; here, when set, runs
// first, as a change in the client database of the run's data directory.
type spStep struct {
	stdin  string
	args   []string
	before func(s *spServer)
	here   func(t *testing.T, dataDir string)
	// differs marks a step whose error is not the same on both paths: an
	// error the SDK does not type is internal_error through the API.
	differs bool
}

// spRun is one run of a script: a server and a data directory of its own.
type spRun struct {
	s       *spServer
	none    string
	path    string
	random  string
	dataDir string
}

// fill replaces the placeholders in v.
func (r spRun) fill(v string) string {
	repl := []string{"{server}", r.s.URL(), "{none}", r.none, "{token}", r.s.aliceToken, "{random}", r.random, "{path}", r.path}
	for name, id := range r.s.ids {
		repl = append(repl, "{id:"+name+"}", id)
	}

	for name, line := range r.s.versions {
		for i, id := range line {
			repl = append(repl, fmt.Sprintf("{v:%s:%d}", name, i), id, fmt.Sprintf("{p:%s:%d}", name, i), id[:8])
		}
	}

	return strings.NewReplacer(repl...).Replace(v)
}

// normalize replaces what differs between two runs.
func (r spRun) normalize() func(string) string {
	return serverNormalizer(r.dataDir, map[string]string{
		r.s.URL(): "<server>", r.s.host(): "<server-host>", r.none: "<none>", strings.TrimPrefix(r.none, "http://"): "<none-host>",
		r.path: "<path>",
	})
}

// run runs the steps and returns what each printed, its error and its exit
// code, normalized.
func (r spRun) run(t *testing.T, steps []spStep) []commandResult {
	t.Helper()

	normalize := r.normalize()
	out := make([]commandResult, len(steps))

	for i, step := range steps {
		if step.before != nil {
			step.before(r.s)
		}

		if step.here != nil {
			step.here(t, r.dataDir)
		}

		args := make([]string, len(step.args))
		for j, a := range step.args {
			args[j] = r.fill(a)
		}

		stdout, stderr, _, err := runCLIFull(t, t.Context(), strings.NewReader(r.fill(step.stdin)), args...)

		res := commandResult{stdout: normalize(stdout), stderr: normalize(stderr), exit: exitCode(err)}
		if err != nil {
			res.err = normalize(err.Error())
		}

		for _, s := range []string{stdout, stderr, res.err} {
			if strings.Contains(s, r.s.aliceToken) {
				t.Errorf("step %d %v printed the token", i, step.args)
			}
		}

		out[i] = res
	}

	return out
}

// spScriptServer is the real server every script run starts with: alice
// owns demo (three versions, the first tagged stable) and other, bob owns
// team-env, which alice can view, and bobs, which she cannot.
func spScriptServer(t *testing.T) *spServer {
	t.Helper()

	s := newSPServer(t, spSQLite(t))
	s.project("demo", s.alice, 3)
	s.tag("demo", "stable", 0)
	s.project("other", s.alice, 1)
	s.project("team-env", s.bob, 2)
	s.share("team-env", s.alice, core.RoleView)
	s.project("bobs", s.bob, 1)

	return s
}

// spCompare runs the steps on both paths and fails on a difference. It
// returns the routed results.
func spCompare(t *testing.T, newServer func(*testing.T) *spServer, steps []spStep) []commandResult {
	t.Helper()

	none := newStandIn(t, apigen.AuthTypeDummy)

	var results [2][]commandResult

	for i, p := range serverPaths {
		run := spRun{s: newServer(t), none: none.URL(), path: filepath.Join(t.TempDir(), "given"), random: "0d6f7b8e-1c2d-4e3f-8a9b-0c1d2e3f4a5b"}
		run.dataDir = setupServerPath(t, p.routed)
		results[i] = run.run(t, steps)
	}

	for i := range steps {
		if results[0][i] != results[1][i] && !steps[i].differs {
			t.Errorf("step %d %v differs:\nin process: %+v\nrouted:     %+v", i, steps[i].args, results[0][i], results[1][i])
		}
	}

	return results[1]
}

// wantSteps checks each step's error (empty for none) and that its output
// holds each of the texts.
func wantSteps(t *testing.T, steps []spStep, got []commandResult, want map[int][]string, wantErr map[int]string) {
	t.Helper()

	for i, r := range got {
		werr, failed := wantErr[i]
		if failed != (r.err != "") || !strings.Contains(r.err, werr) {
			t.Errorf("step %d %v: error %q, want %q", i, steps[i].args, r.err, werr)
		}

		if failed != (r.exit != 0) {
			t.Errorf("step %d %v: exit %d", i, steps[i].args, r.exit)
		}

		for _, w := range want[i] {
			if !strings.Contains(r.stdout+r.stderr+r.err, w) {
				t.Errorf("step %d %v printed %+v, want %q", i, steps[i].args, r, w)
			}
		}
	}
}

func cmd(args ...string) spStep { return spStep{args: args} }

// TestServerProjectCommandsRouted runs the server project, import and
// server link commands in this process and through the client API of an
// app, against the real server, and compares output, errors and exit
// codes.
func TestServerProjectCommandsRouted(t *testing.T) {
	steps := []spStep{
		/* 0 */ cmd("server", "project", "list"),
		/* 1 */ cmd("import", "--from-server", "demo"),
		// A server whose list cannot be read: the list was never read.
		/* 2 */ cmd("server", "connect", "{none}"),
		/* 3 */ cmd("server", "project", "list"),
		/* 4 */ cmd("server", "project", "list", "--refresh"),
		/* 5 */ {stdin: "{token}\n", args: []string{"server", "connect", "{server}", "--token-stdin"}},
		/* 6 */ cmd("server", "project", "list"),
		/* 7 */ cmd("server", "project", "list", "--search", " DEM "),
		/* 8 */ cmd("server", "project", "list", "--search", "zzz"),
		/* 9 */ cmd("server", "project", "list", "--json"),
		/* 10 */ cmd("server", "project", "show", "demo"),
		/* 11 */ cmd("server", "project", "show", "{id:demo}", "--json"),
		/* 12 */ {args: []string{"server", "project", "show", "late"}, before: func(s *spServer) { s.project("late", s.alice, 1) }},
		/* 13 */ cmd("server", "project", "show", "nosuch"),
		/* 14 */ cmd("server", "project", "show", "{random}"),
		/* 15 */ cmd("server", "project", "show", "{id:bobs}"),
		/* 16 */ cmd("import", "--from-server", "demo"),
		/* 17 */ cmd("import", "--from-server", "demo"),
		/* 18 */ cmd("import", "--from-server", "demo", "--name", "demo-tag", "--version", "stable"),
		/* 19 */ cmd("import", "--from-server", "{id:demo}", "--name", "demo-id", "--version", "{v:demo:0}"),
		/* 20 */ cmd("import", "--from-server", "demo", "--name", "demo-prefix", "--version", "{p:demo:1}", "--path", "{path}"),
		/* 21 */ cmd("import", "--from-server", "team-env", "--name", "team", "--install"),
		/* 22 */ cmd("import", "--from-server", "other"),
		/* 23 */ cmd("import", "--from-server", "{random}", "--name", "x"),
		/* 24 */ cmd("import", "--from-server", "{id:bobs}", "--name", "x"),
		/* 25 */ cmd("import", "ghcr.io/acme/env:v1", "--from-server", "demo", "--name", "x"),
		/* 26 */ cmd("import", "--from-server", "demo", "--registry", "ghcr", "--name", "x"),
		/* 27 */ cmd("import", "--from-server", "demo", "--name", "x", "--version", "nosuch"),
		/* 28 */ cmd("import", "--from-server", "demo", "--name", "demo-tag"),
		/* 29 */ cmd("server", "project", "list"),
		/* 30 */ cmd("server", "link", "list", "demo"),
		/* 31 */ cmd("server", "link", "list", "demo", "--json"),
		/* 32 */ cmd("project", "list"),
		/* 33 */ cmd("project", "show", "demo-tag"),
		/* 34 */ cmd("server", "link", "remove", "demo-tag"),
		/* 35 */ cmd("server", "link", "remove", "demo-tag", "--force"),
		/* 36 */ cmd("server", "link", "list", "demo-tag"),
		/* 37 */ cmd("server", "link", "remove", "demo-tag", "--force"),
		/* 38 */ cmd("server", "link", "remove", "nosuch", "--force"),
		/* 39 */ cmd("server", "link", "remove", "demo", "--server", "nebi.example.com", "--force"),
		// The project is deleted on the server, and team-env no longer
		// shared with alice.
		/* 40 */ {args: []string{"server", "project", "list", "--refresh"}, before: func(s *spServer) { s.delete("demo"); s.unshare("team-env", s.alice) }},
		/* 41 */ cmd("server", "link", "list", "demo"),
		/* 42 */ cmd("server", "link", "list", "team"),
		/* 43 */ cmd("server", "status"),
		// Another connection replaces this one: its linked projects stop
		// syncing.
		/* 44 */ cmd("server", "connect", "{none}"),
		/* 45 */ cmd("server", "link", "list", "other"),
		/* 46 */ cmd("server", "link", "remove", "other", "--server", "{server}", "--force"),
		/* 47 */ cmd("server", "link", "list", "other"),
		/* 48 */ cmd("import", "ghcr.io/acme/env:v1", "--name", "x", "--version", "v1"),
		/* 49 */ cmd("import", "--name", "x"),
		/* 50 */ cmd("import", "ghcr.io/acme/env:v1"),
	}

	got := spCompare(t, func(t *testing.T) *spServer { return spScriptServer(t) }, steps)

	wantSteps(t, steps, got, map[int][]string{
		3:  {"has not been read yet", "--refresh"},
		5:  {"Replaced the connection to <none>, signed in as dev. No local project is linked to a project on it."},
		6:  {"NAME", "OWNERS", "demo", "alice", "Owner", "other", "team-env", "bob", "Can view", "Project list read <time>"},
		7:  {"demo"},
		8:  {`No server projects match "zzz".`},
		9:  {`"synced_at": "<time>"`, `"local_projects": []`},
		10: {"Name:", "demo", "Owners:", "alice", "Your role:", "Owner", "Versions:", "3", "Local projects:"},
		11: {`"name": "demo"`, `"version_count": 3`},
		12: {"Name:", "late"},
		13: {"no project on the server has that name", `"nosuch"`},
		14: {"no project on the server has that ID"},
		15: {"no access to the project"},
		16: {`Importing server project demo (3 versions, with its latest version in the directory) as project "demo" at `, `Imported project "demo"`},
		17: {"name is already taken", "--name"},
		18: {`as project "demo-tag"`, `version "stable"`},
		19: {`as project "demo-id"`},
		20: {`as project "demo-prefix" at `, "<path>"},
		21: {`Imported and installed project "team"`},
		22: {`Imported project "other"`},
		23: {"no project on the server has that ID"},
		24: {"no access to the project"},
		25: {"mutually exclusive"},
		26: {"--registry does not go with --from-server"},
		27: {"import job failed", "no tag or version", "no project was created"},
		28: {"name is already taken", "choose another local name with --name"},
		29: {"demo, demo-id, demo-prefix, demo-tag", "team"},
		30: {"SERVER", "<server>", "demo", "Owner", "in_sync"},
		31: {`"server_links": [`, `"active": true`, `"role": "owner"`, `"state": "in_sync"`},
		32: {"SERVER_PROJECT", "<server>"},
		33: {"Server links:", "demo on <server>"},
		34: {"without confirmation", "--force"},
		35: {`Removed the link of project "demo-tag" to project demo on <server>. Nothing was deleted here or on the server.`},
		36: {`Project "demo-tag" is not linked to a project on a server.`},
		37: {"is not linked to a project on a server"},
		38: {"not found"},
		39: {"has no link to https://nebi.example.com"},
		41: {"deleted on the server, since <time>"},
		42: {"no longer shared with you, since <time>"},
		43: {"Linked projects:", "5"},
		44: {"Replaced the connection to <server>, signed in as alice@example.com. 5 local projects are linked to projects on it and stop syncing"},
		45: {"not connected to this server"},
		46: {`Removed the link of project "other" to project other on <server>`},
		47: {`Project "other" is not linked`},
	}, map[int]string{
		0: "not connected", 1: "not connected", 4: "not a nebi server this client can use",
		13: "has that name", 14: "has that ID", 15: "no access", 17: "already taken",
		23: "has that ID", 24: "no access", 25: "mutually exclusive", 26: "--registry", 27: "import job failed",
		28: "already taken", 34: "without confirmation", 37: "not linked", 38: "not found", 39: "has no link",
		48: "--version goes with --from-server", 49: "give a registry reference, or --from-server", 50: `required flag(s) "name" not set`,
	})

	// A server project that does not exist or is not shared is refused
	// before an import starts: nothing is printed, no job runs and so no
	// job log is printed, and no local project is created.
	for _, i := range []int{23, 24} {
		if r := got[i]; r.stderr != "" || r.stdout != "" || strings.Contains(r.err, "job") {
			t.Errorf("step %d %v started an import: %+v", i, steps[i].args, r)
		}
	}

	// The list holds no project alice cannot view.
	if strings.Contains(got[6].stdout, "bobs") {
		t.Errorf("the list holds a project alice cannot view: %s", got[6].stdout)
	}
}

// TestImportFromServerFiles: an import records the whole line, and writes
// the latest version, or the one --version names, to the directory.
func TestImportFromServerFiles(t *testing.T) {
	s := spScriptServer(t)
	setupCLI(t)
	spConnect(t, s)

	mustRun(t, "import", "--from-server", "demo")
	mustRun(t, "import", "--from-server", "demo", "--name", "demo-tag", "--version", "stable")
	mustRun(t, "import", "--from-server", s.ids["demo"], "--name", "demo-prefix", "--version", s.versions["demo"][1][:8])

	for name, want := range map[string]int{"demo": 2, "demo-tag": 0, "demo-prefix": 1} {
		p := showProject(t, name)
		if p.VersionCount != 3 || p.LatestVersionID == nil || *p.LatestVersionID != s.versions["demo"][2] {
			t.Errorf("%s: %+v, want the whole line", name, p)
		}

		data, err := os.ReadFile(filepath.Join(p.Path, "pixi.toml"))
		if err != nil {
			t.Fatal(err)
		}

		if want := fmt.Sprintf("python = \"3.%d.*\"", want); !strings.Contains(string(data), want) {
			t.Errorf("%s: pixi.toml %q, want %q", name, data, want)
		}

		if len(p.ServerLinks) != 1 || p.ServerLinks[0].ServerProjectID != s.ids["demo"] || !p.ServerLinks[0].Active {
			t.Errorf("%s: server links %+v", name, p.ServerLinks)
		}
	}
}

// spConnect connects the CLI to s as alice.
func spConnect(t *testing.T, s *spServer) {
	t.Helper()

	if _, _, _, err := runCLIFull(t, t.Context(), strings.NewReader(s.aliceToken+"\n"), "server", "connect", s.URL(), "--token-stdin"); err != nil {
		t.Fatalf("connect: %v", err)
	}
}

// TestServerProjectsEscapeControls: a username and a description from the
// server with terminal controls are printed escaped by list and show, on
// both paths, and exact in --json.
func TestServerProjectsEscapeControls(t *testing.T) {
	const (
		user = "bob\x1b[2Jx"
		desc = "red \x1b[31malert\nnext\u202eline"
	)

	newServer := func(t *testing.T) *spServer {
		s := spScriptServer(t)
		s.update(&core.User{}, "id = ?", s.bob.ID, "username", user)
		s.update(&core.ProjectVersion{}, "id = ?", s.versions["team-env"][1], "description", desc)

		return s
	}

	steps := []spStep{
		{stdin: "{token}\n", args: []string{"server", "connect", "{server}", "--token-stdin"}},
		cmd("server", "project", "list"),
		cmd("server", "project", "show", "team-env"),
		cmd("server", "project", "list", "--json"),
	}

	got := spCompare(t, newServer, steps)

	for i := 1; i <= 2; i++ {
		out := got[i].stdout + got[i].stderr
		if strings.ContainsAny(out, "\x1b\u202e") {
			t.Errorf("step %d printed a terminal control: %q", i, out)
		}

		for _, want := range []string{`bob\x1b[2Jx`, `red \x1b[31malert`} {
			if !strings.Contains(out, want) {
				t.Errorf("step %d printed %q, want %q", i, out, want)
			}
		}
	}

	if !strings.Contains(got[2].stdout, `red \x1b[31malert\nnext\u202eline`) {
		t.Errorf("show printed %q", got[2].stdout)
	}

	// Only the fields that came from the server: the times are normalized.
	var list struct {
		Projects []struct {
			Name   string `json:"name"`
			Owners []struct {
				Name string `json:"name"`
			} `json:"owners"`
			LatestDescription string `json:"latest_description"`
			LatestPushedBy    string `json:"latest_pushed_by"`
		} `json:"projects"`
	}
	if err := json.Unmarshal([]byte(got[3].stdout), &list); err != nil {
		t.Fatal(err)
	}

	for _, p := range list.Projects {
		if p.Name == "team-env" && (p.Owners[0].Name != user || p.LatestDescription != desc || p.LatestPushedBy != user) {
			t.Errorf("--json changed the server's values: %+v", p)
		}
	}
}

// spClientDB opens the client database of dataDir, which the owner may
// hold open too: SQLite allows it.
func spClientDB(t *testing.T, dataDir string) *gorm.DB {
	t.Helper()

	db, err := setup.OpenDatabase(filepath.Join(dataDir, setup.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}

	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })

	return db
}

// spBreakCopy makes the copy of the server's line of the project's links
// not one chain, so its sync state cannot be computed.
func spBreakCopy(name string) func(t *testing.T, dataDir string) {
	return func(t *testing.T, dataDir string) {
		t.Helper()

		db := spClientDB(t, dataDir)

		var p local.Project
		if err := db.Where("name = ?", name).First(&p).Error; err != nil {
			t.Fatal(err)
		}

		var links []uuid.UUID
		if err := db.Model(&sdkserver.ProjectLink{}).Where("project_id = ?", p.ID).Pluck("id", &links).Error; err != nil || len(links) == 0 {
			t.Fatalf("links of %s: %v, %v", name, links, err)
		}

		if err := db.Model(&sdkserver.ServerVersion{}).Where("link_id IN ?", links).Update("base_version_id", "nosuch").Error; err != nil {
			t.Fatal(err)
		}
	}
}

// TestServerLinkRemoveBrokenCopy: a link whose copy of the server's line
// cannot be read, so that its sync state cannot be computed, can still be
// removed through the handle's RemoveServerLink, in process (the service)
// and routed (DELETE /projects/{id}/server-links/{link_id}).
//
// The command itself cannot remove it: 'nebi server link remove' finds the
// project by its name in the project list, which carries each project's
// sync state, and the list fails for such a copy, as 'nebi project list'
// and 'project show' do.
func TestServerLinkRemoveBrokenCopy(t *testing.T) {
	for _, p := range serverPaths {
		t.Run(p.name, func(t *testing.T) {
			s := spScriptServer(t)
			dataDir := setupServerPath(t, p.routed)
			spConnect(t, s)
			mustRun(t, "import", "--from-server", "demo")
			spBreakCopy("demo")(t, dataDir)

			db := spClientDB(t, dataDir)
			var (
				proj local.Project
				link sdkserver.ProjectLink
			)
			if err := db.Where("name = ?", "demo").First(&proj).Error; err != nil {
				t.Fatal(err)
			}
			if err := db.Where("project_id = ?", proj.ID).First(&link).Error; err != nil {
				t.Fatal(err)
			}

			h, err := openHandle(t.Context(), io.Discard)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = h.close() }()

			if _, err := h.ListServerLinks(t.Context(), link.ProjectID); err == nil {
				t.Fatal("the links of the broken copy were listed")
			}

			if err := h.RemoveServerLink(t.Context(), link.ProjectID, link.ID); err != nil {
				t.Fatalf("remove: %v", err)
			}

			links, err := h.ListServerLinks(t.Context(), link.ProjectID)
			if err != nil || len(links) != 0 {
				t.Fatalf("links after the removal: %+v, %v", links, err)
			}
		})
	}
}

// spAddLink adds a link of the local project called name to a project on
// another server, as a push of the project to that server would have
// made, by writing the client database (the owner holds it open, which
// SQLite allows).
func spAddLink(t *testing.T, dataDir, name, serverURL string) {
	t.Helper()

	db, err := setup.OpenDatabase(filepath.Join(dataDir, setup.DatabaseFile))
	if err != nil {
		t.Fatal(err)
	}

	sqlDB, _ := db.DB()
	defer sqlDB.Close()

	var p local.Project
	if err := db.Where("name = ?", name).First(&p).Error; err != nil {
		t.Fatal(err)
	}

	link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: p.ID, ServerURL: serverURL, ServerProjectID: uuid.NewString(), ServerProjectName: name, Status: "ok"}
	if err := db.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
}

// TestServerLinkRemoveSeveralLinks: a project with links to two servers
// needs --server, which picks the one to remove; and a person confirms a
// removal on a terminal, or aborts it.
func TestServerLinkRemoveSeveralLinks(t *testing.T) {
	steps := []spStep{
		{stdin: "{token}\n", args: []string{"server", "connect", "{server}", "--token-stdin"}},
		cmd("import", "--from-server", "demo"),
		cmd("server", "link", "list", "demo"),
		cmd("server", "link", "remove", "demo", "--force"),
		{stdin: "n\n", args: []string{"server", "link", "remove", "demo", "--server", "https://NEBI.example.com/"}},
		cmd("server", "link", "list", "demo"),
		{stdin: "y\n", args: []string{"server", "link", "remove", "demo", "--server", "https://NEBI.example.com/"}},
		cmd("server", "link", "list", "demo"),
		{stdin: "y\n", args: []string{"server", "link", "remove", "demo"}},
		cmd("server", "link", "list", "demo"),
	}

	none := newStandIn(t, apigen.AuthTypeDummy)

	var results [2][]commandResult

	for i, p := range serverPaths {
		run := spRun{s: spScriptServer(t), none: none.URL(), path: t.TempDir(), random: uuid.NewString()}
		run.dataDir = setupServerPath(t, p.routed)
		results[i] = run.run(t, steps[:2])
		spAddLink(t, run.dataDir, "demo", "https://nebi.example.com")

		// The removals that are not forced are confirmed on a terminal.
		orig := stdinIsTerminal
		stdinIsTerminal = func(io.Reader) bool { return true }
		results[i] = append(results[i], run.run(t, steps[2:])...)
		stdinIsTerminal = orig
	}

	for i := range steps {
		if results[0][i] != results[1][i] {
			t.Errorf("step %d %v differs:\nin process: %+v\nrouted:     %+v", i, steps[i].args, results[0][i], results[1][i])
		}
	}

	wantSteps(t, steps, results[1], map[int][]string{
		2: {"https://nebi.example.com", "not connected to this server", "<server>", "in_sync"},
		3: {"linked to projects on 2 servers", "--server <url>"},
		4: {"Remove the link of project \"demo\" to project demo on https://nebi.example.com?", "Aborted."},
		5: {"https://nebi.example.com"},
		6: {`Removed the link of project "demo" to project demo on https://nebi.example.com.`},
		8: {`Remove the link of project "demo" to project demo on <server>?`, "Removed the link"},
		9: {`Project "demo" is not linked`},
	}, map[int]string{3: "--server"})

	if strings.Contains(results[1][7].stdout, "nebi.example.com") {
		t.Errorf("the removed link is still listed: %s", results[1][7].stdout)
	}
}

// TestServerLinkRemoveBusyRouted: while a job of the project runs in the
// app, its link is not removed.
func TestServerLinkRemoveBusyRouted(t *testing.T) {
	s := spScriptServer(t)
	dataDir := setupCLI(t)
	gateDir, c := startGatedOwnerHelper(t, dataDir)
	t.Cleanup(func() { release(t, gateDir, "demo") })

	spConnect(t, s)
	mustRun(t, "import", "--from-server", "demo")
	p := showProject(t, "demo")
	hold(t, gateDir, "demo")

	job, err := c.InstallProject(t.Context(), uuid.MustParse(p.ID), api.InstallRequest{})
	if err != nil {
		t.Fatal(err)
	}

	waitJobStatus(t, c, job.ID, jobs.StatusRunning)

	_, _, err = runCLI(t, "server", "link", "remove", "demo", "--force")
	if !errors.Is(err, local.ErrProjectBusy) || !strings.Contains(err.Error(), job.ID) {
		t.Fatalf("remove while busy: %v, want ErrProjectBusy naming %s", err, job.ID)
	}

	release(t, gateDir, "demo")
	waitJobStatus(t, c, job.ID, jobs.StatusCompleted)
	mustRun(t, "server", "link", "remove", "demo", "--force")
}

// TestServerProjectErrorsAreTyped: the codes of the server project and
// link errors match the SDK's errors on the routed path.
func TestServerProjectErrorsAreTyped(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeServerProjectNotFound: sdkserver.ErrServerProjectNotFound,
		api.CodeServerDenied:          sdkserver.ErrForbidden,
		api.CodeNotFound:              sdkserver.ErrLinkNotFound,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}
}

// TestImportFromServerJobError: an import whose job fails gives the job's
// error code, which errors.Is matches to the SDK's error on both paths, and
// 'nebi job show' prints the code of the failed import job.
func TestImportFromServerJobError(t *testing.T) {
	for _, p := range serverPaths {
		t.Run(p.name, func(t *testing.T) {
			s := spScriptServer(t)
			dataDir := setupServerPath(t, p.routed)
			spConnect(t, s)

			_, _, err := runCLI(t, "import", "--from-server", "demo", "--name", "x", "--version", "nosuchtag")
			if !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), "the import job failed") ||
				!strings.Contains(err.Error(), "no project was created") {
				t.Fatalf("import = %v, want the job's not_found", err)
			}

			if !p.routed {
				return
			}

			// The job outlives the command in the app.
			c := ownerClient(t, dataDir)
			list, err := c.ListJobs(t.Context(), jobs.ListFilter{Types: []jobs.Type{jobs.TypeServerImport}, Statuses: []jobs.Status{jobs.StatusFailed}})
			if err != nil || len(list) != 1 {
				t.Fatalf("failed import jobs: %+v, %v", list, err)
			}

			if list[0].ErrorCode != api.CodeNotFound {
				t.Errorf("GET /jobs = %+v, want error_code not_found", list[0])
			}

			stdout, _ := mustRun(t, "job", "show", list[0].ID)
			if !strings.Contains(stdout, "Error code:") || !strings.Contains(stdout, api.CodeNotFound) {
				t.Errorf("job show printed %q", stdout)
			}
		})
	}
}

// TestServerProjectNamesAndIDs: an ID wins over a project named like it,
// and a name whose project was deleted and created again on the server
// after the copy of the list was read is looked up again, in process and
// routed.
func TestServerProjectNamesAndIDs(t *testing.T) {
	newServer := func(t *testing.T) *spServer {
		s := spScriptServer(t)
		// bob names a project with the ID of alice's demo, and shares it
		// with her.
		s.project(s.ids["demo"], s.bob, 1)
		s.share(s.ids["demo"], s.alice, core.RoleView)

		return s
	}

	recreate := func(s *spServer) {
		s.delete("other")
		s.project("other", s.alice, 2)
	}

	steps := []spStep{
		{stdin: "{token}\n", args: []string{"server", "connect", "{server}", "--token-stdin"}},
		// The order of the list depends on the IDs, which differ between
		// runs.
		{args: []string{"server", "project", "list", "--refresh"}, differs: true},
		/* 2 */ cmd("server", "project", "show", "{id:demo}", "--json"),
		/* 3 */ cmd("import", "--from-server", "{id:demo}", "--name", "by-id"),
		/* 4 */ {args: []string{"server", "project", "show", "other", "--json"}, before: recreate},
		/* 5 */ {args: []string{"import", "--from-server", "other"}},
		/* 6 */ {args: []string{"server", "project", "show", "other"}, before: func(s *spServer) { s.delete("other") }},
	}

	got := spCompare(t, newServer, steps)

	wantSteps(t, steps, got, map[int][]string{
		2: {`"name": "demo"`, `"version_count": 3`, "is the ID of server project demo, which is used", "is named <uuid> too"},
		3: {"Importing server project demo (3 versions", "is the ID of server project demo"},
		4: {`"name": "other"`, `"version_count": 2`},
		5: {"Importing server project other (2 versions"},
		6: {`no project on the server has that name: "other"`},
	}, map[int]string{6: "has that name"})

	if strings.Contains(got[6].err, "<uuid>") {
		t.Errorf("the error names an ID that was not typed: %s", got[6].err)
	}
}

// spFindHandle is a handle with a copy of the server project list, the list
// a refresh reads, and the projects the server has, by ID.
type spFindHandle struct {
	handle
	copied, fresh api.ServerProjectList
	server        map[string]api.ServerProject
	refreshes     int
	asked         []string
}

func (h *spFindHandle) ListServerProjects(context.Context, string) (api.ServerProjectList, error) {
	return h.copied, nil
}

func (h *spFindHandle) RefreshServerProjects(context.Context) (api.ServerProjectList, error) {
	h.refreshes++
	h.copied = h.fresh

	return h.fresh, nil
}

func (h *spFindHandle) GetServerProject(_ context.Context, id string) (api.ServerProject, error) {
	h.asked = append(h.asked, id)
	if p, ok := h.server[id]; ok {
		return p, nil
	}

	return api.ServerProject{}, fmt.Errorf("%w: project %s", sdkserver.ErrServerProjectNotFound, id)
}

// TestResolveServerProject: which project a name or an ID names, from the
// copy of the list, the server, and one refresh.
func TestResolveServerProject(t *testing.T) {
	const (
		real     = "0d6f7b8e-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
		impostor = "0a0a0a0a-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
		renewed  = "0b0b0b0b-1c2d-4e3f-8a9b-0c1d2e3f4a5b"
	)

	demo := api.ServerProject{ID: real, Name: "demo"}
	fake := api.ServerProject{ID: impostor, Name: real}
	again := api.ServerProject{ID: renewed, Name: "demo"}
	list := func(ps ...api.ServerProject) api.ServerProjectList { return api.ServerProjectList{Projects: ps} }
	server := func(ps ...api.ServerProject) map[string]api.ServerProject {
		m := map[string]api.ServerProject{}
		for _, p := range ps {
			m[p.ID] = p
		}

		return m
	}

	for _, tc := range []struct {
		name      string
		h         *spFindHandle
		arg       string
		want      string
		wantErr   string
		refreshes int
	}{
		{"an ID wins over a name listed first", &spFindHandle{copied: list(fake, demo), server: server(fake, demo)}, real, real, "", 0},
		{"an ID the copy lacks wins over a name in it", &spFindHandle{copied: list(fake), fresh: list(fake, demo), server: server(fake, demo)}, real, real, "", 0},
		{"an ID no project has is a name after a refresh", &spFindHandle{copied: list(), fresh: list(fake), server: server(fake)}, real, impostor, "", 1},
		{"a name in another case", &spFindHandle{copied: list(demo), server: server(demo)}, "DEMO", real, "", 0},
		{"a name the copy lacks", &spFindHandle{copied: list(), fresh: list(demo), server: server(demo)}, "demo", real, "", 1},
		{"a name deleted and created again", &spFindHandle{copied: list(demo), fresh: list(again), server: server(again)}, "demo", renewed, "", 1},
		{"a name deleted", &spFindHandle{copied: list(demo), fresh: list(), server: server()}, "demo", "", `no project on the server has that name: "demo"`, 1},
		{"an ID deleted", &spFindHandle{copied: list(demo), fresh: list(), server: server()}, real, "", "no project on the server has that ID: " + real + ", and no project", 1},
		{"no such name", &spFindHandle{copied: list(demo), fresh: list(demo), server: server(demo)}, "nosuch", "", `has that name: "nosuch"`, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := resolveServerProject(t.Context(), tc.h, tc.arg)
			if tc.wantErr != "" {
				if err == nil || !strings.Contains(err.Error(), tc.wantErr) || (tc.arg != real && strings.Contains(err.Error(), real)) {
					t.Fatalf("error %v, want %q", err, tc.wantErr)
				}
			} else if err != nil || got.ID != tc.want {
				t.Fatalf("got %+v, %v, want %s", got, err, tc.want)
			}

			if tc.h.refreshes != tc.refreshes {
				t.Errorf("%d refreshes, want %d", tc.h.refreshes, tc.refreshes)
			}
		})
	}
}

// spHostileBody is an error body whose code and message hold terminal
// controls: a set title, a bell and a clear screen.
const spHostileBody = `{"error":{"code":"x\u001b]0;PWNED\u0007\u001b[2J","message":"\u001b[2Jhostile message"}}`

// TestServerProjectsHostileErrors: a server, or a proxy, that answers with
// an error whose code and message hold terminal controls does not get them
// printed, by the commands or in an import job's error, in process and
// routed.
func TestServerProjectsHostileErrors(t *testing.T) {
	var proxies []*spProxy

	newServer := func(t *testing.T) *spServer {
		s := spScriptServer(t)
		proxies = append(proxies, newSPProxy(t, s))

		return s
	}

	proxyURL := func(i int) string { return proxies[i].srv.URL }
	hostile := func(path string) func(*spServer) {
		return func(*spServer) { proxies[len(proxies)-1].answer(path, http.StatusTeapot, spHostileBody) }
	}

	steps := []spStep{
		{stdin: "{token}\n", args: []string{"server", "connect", "{proxy}", "--token-stdin"}},
		/* 1 */ {args: []string{"server", "project", "show", "{id:demo}"}, before: hostile("/projects")},
		/* 2 */ cmd("server", "project", "list", "--refresh"),
		/* 3 */ cmd("import", "--from-server", "{id:demo}"),
		// Only the versions: the project is read, and the import job fails.
		/* 4 */ {args: []string{"import", "--from-server", "{id:demo}", "--name", "x"}, before: hostile("/versions")},
		/* 5 */ cmd("project", "show", "x"),
	}

	none := newStandIn(t, apigen.AuthTypeDummy)

	var results [2][]commandResult

	for i, p := range serverPaths {
		r := spRun{s: newServer(t), none: none.URL(), path: t.TempDir(), random: uuid.NewString()}
		r.dataDir = setupServerPath(t, p.routed)

		filled := make([]spStep, len(steps))
		for j, st := range steps {
			filled[j] = st
			filled[j].args = make([]string, len(st.args))
			for k, a := range st.args {
				filled[j].args[k] = strings.ReplaceAll(a, "{proxy}", proxyURL(i))
			}
		}

		normalize := r.normalize()
		host := strings.TrimPrefix(proxyURL(i), "http://")
		for _, res := range r.run(t, filled) {
			res.stdout = strings.ReplaceAll(strings.ReplaceAll(res.stdout, proxyURL(i), "<proxy>"), host, "<proxy-host>")
			res.stderr = strings.ReplaceAll(strings.ReplaceAll(res.stderr, proxyURL(i), "<proxy>"), host, "<proxy-host>")
			res.err = strings.ReplaceAll(strings.ReplaceAll(normalize(res.err), proxyURL(i), "<proxy>"), host, "<proxy-host>")
			results[i] = append(results[i], res)
		}
	}

	for i := range steps {
		if results[0][i] != results[1][i] {
			t.Errorf("step %d %v differs:\nin process: %+v\nrouted:     %+v", i, steps[i].args, results[0][i], results[1][i])
		}

		for _, res := range results {
			out := res[i].stdout + res[i].stderr + res[i].err
			if strings.ContainsAny(out, "\x1b\x07") || strings.Contains(out, "hostile message") || strings.Contains(out, "PWNED") {
				t.Errorf("step %d %v printed the server's error: %q", i, steps[i].args, out)
			}
		}
	}

	wantSteps(t, steps, results[1], map[int][]string{
		1: {"<proxy-host> answered 418"},
		2: {"<proxy-host> answered 418"},
		3: {"<proxy-host> answered 418"},
		4: {"import job failed", "<proxy-host> answered 418", "no project was created"},
		5: {"not found"},
	}, map[int]string{1: "418", 2: "418", 3: "418", 4: "import job failed", 5: "not found"})
}

// TestEscapeError: an escaped error's text holds no terminal control, and
// errors.Is and errors.As see what it wraps.
func TestEscapeError(t *testing.T) {
	exit := &ExitError{Code: 3, Err: errors.New("x\x1b[2J")}
	err := escapeError(fmt.Errorf("job: %w: %w", sdkserver.ErrForbidden, exit))

	if strings.ContainsAny(err.Error(), "\x1b") || !strings.Contains(err.Error(), `x\x1b[2J`) {
		t.Errorf("text %q", err.Error())
	}

	if !errors.Is(err, sdkserver.ErrForbidden) || exitCode(err) != 3 {
		t.Errorf("escapeError hides what it wraps: %v", err)
	}

	if escapeError(nil) != nil {
		t.Error("escapeError(nil) is not nil")
	}
}

// spChangingStdin runs change on the first read, as a change made while
// a person reads the prompt, then reads r.
type spChangingStdin struct {
	once   sync.Once
	change func()
	r      io.Reader
}

func (s *spChangingStdin) Read(p []byte) (int, error) {
	s.once.Do(s.change)

	return s.r.Read(p)
}

// spDeleteLink deletes the link of the local project called name to
// serverURL from the client database.
func spDeleteLink(t *testing.T, dataDir, name, serverURL string) {
	t.Helper()

	db := spClientDB(t, dataDir)

	var p local.Project
	if err := db.Where("name = ?", name).First(&p).Error; err != nil {
		t.Fatal(err)
	}

	res := db.Where("project_id = ? AND server_url = ?", p.ID, serverURL).Delete(&sdkserver.ProjectLink{})
	if res.Error != nil || res.RowsAffected != 1 {
		t.Fatalf("delete link: %v, %d rows", res.Error, res.RowsAffected)
	}
}

// TestServerLinkRemoveChangedWhileConfirming: a link that is removed, or
// removed and made again, while the person reads the prompt is not
// removed; the command says to run it again. In process and routed.
func TestServerLinkRemoveChangedWhileConfirming(t *testing.T) {
	const other = "https://nebi.example.com"

	for _, p := range serverPaths {
		t.Run(p.name, func(t *testing.T) {
			s := spScriptServer(t)
			dataDir := setupServerPath(t, p.routed)
			spConnect(t, s)
			mustRun(t, "import", "--from-server", "demo")

			// The prompt is answered on a terminal.
			orig := stdinIsTerminal
			stdinIsTerminal = func(io.Reader) bool { return true }
			t.Cleanup(func() { stdinIsTerminal = orig })

			for _, tc := range []struct {
				name   string
				change func()
				kept   bool
			}{
				{"removed", func() { spDeleteLink(t, dataDir, "demo", other) }, false},
				{"removed and made again", func() {
					spDeleteLink(t, dataDir, "demo", other)
					spAddLink(t, dataDir, "demo", other)
				}, true},
			} {
				spAddLink(t, dataDir, "demo", other)

				stdin := &spChangingStdin{change: tc.change, r: strings.NewReader("y\n")}
				_, stderr, _, err := runCLIFull(t, t.Context(), stdin, "server", "link", "remove", "demo", "--server", other)
				if err == nil || !strings.Contains(err.Error(), "changed while waiting for confirmation") || strings.Contains(stderr, "Removed the link") {
					t.Fatalf("%s: %v\n%s", tc.name, err, stderr)
				}

				stdout, _ := mustRun(t, "server", "link", "list", "demo")
				if strings.Contains(stdout, other) != tc.kept {
					t.Fatalf("%s: links after the refusal:\n%s", tc.name, stdout)
				}

				if tc.kept {
					spDeleteLink(t, dataDir, "demo", other)
				}
			}
		})
	}
}
