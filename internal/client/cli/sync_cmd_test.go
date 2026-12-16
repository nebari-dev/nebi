package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/apiconv"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// The tests in this file run the sync commands against the real reworked
// server, in this process (internal/server/servertest, with its identity
// provider internal/auth/authtest), on each database driver of coretest.
// A syncKit is the server and the machines of its users: each machine has
// its own data directory, so its own client database, connection and
// projects, and on the routed path its own app (an owner helper process).

// kitSecretsKey makes every machine keep its server tokens in a file of
// its data directory, so the owner helper and this process read the same
// connection.
const kitSecretsKey = "3q2+7wABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhs="

// kitMachine is one machine of a syncKit.
type kitMachine struct {
	name, user           string
	dataDir, projectsDir string
	// stop stops the machine's owner helper on the routed path.
	stop func(kill bool)
}

// syncKit is a server, its users' machines, and an OCI registry they
// publish to.
type syncKit struct {
	t        *testing.T
	srv      *servertest.Server
	routed   bool
	registry string
	files    string
	machines map[string]*kitMachine
}

func newSyncKit(t *testing.T, d coretest.Database, routed bool) *syncKit {
	t.Helper()

	setupCLI(t)
	t.Setenv(setup.EnvSecretsKey, kitSecretsKey)

	return &syncKit{
		t:        t,
		srv:      servertest.Start(t, d, servertest.Options{Clock: coretest.NewClock(time.Now().UTC().Truncate(time.Microsecond))}),
		routed:   routed,
		registry: ociRegistry(t, ociBehaviour{}),
		files:    t.TempDir(),
		machines: map[string]*kitMachine{},
	}
}

// use points the commands at m's data and projects directories.
func (k *syncKit) use(m *kitMachine) {
	k.t.Setenv("NEBI_DATA_DIR", m.dataDir)
	k.t.Setenv(setup.EnvProjectsDir, m.projectsDir)
}

// machine adds the machine called name of user, connected to the server
// with the user's token, through its app on the routed path.
func (k *syncKit) machine(name, user string) *kitMachine {
	k.t.Helper()

	m := &kitMachine{name: name, user: user, dataDir: k.t.TempDir(), projectsDir: k.t.TempDir()}
	k.machines[name] = m
	k.use(m)

	if k.routed {
		m.stop = startOwnerHelper(k.t)
	}

	if r := k.run(m, false, k.srv.Token(user)+"\n", "server", "connect", k.srv.URL, "--token-stdin"); r.exit != 0 {
		k.t.Fatalf("connecting %s: %+v", name, r)
	}

	return m
}

// syncClock moves the server's clock to now: the server refuses a version
// created more than five minutes after its clock, and the test's commands
// run longer than that.
func (k *syncKit) syncClock() {
	if d := time.Now().UTC().Truncate(time.Microsecond).Sub(k.srv.Clock.Now()); d > 0 {
		k.srv.Clock.Advance(d)
	}
}

// run runs a command on m, with stdin a terminal or not, and returns what
// it printed, normalized.
func (k *syncKit) run(m *kitMachine, terminal bool, stdin string, args ...string) commandResult {
	k.t.Helper()

	return k.runReader(m, terminal, strings.NewReader(stdin), args...)
}

// runReader is run with stdin read from r.
func (k *syncKit) runReader(m *kitMachine, terminal bool, r io.Reader, args ...string) commandResult {
	k.t.Helper()

	k.use(m)
	k.syncClock()

	orig := stdinIsTerminal
	stdinIsTerminal = func(io.Reader) bool { return terminal }

	defer func() { stdinIsTerminal = orig }()

	stdout, stderr, _, err := runCLIFull(k.t, k.t.Context(), r, args...)

	res := commandResult{stdout: k.normalize(stdout), stderr: k.normalize(stderr), exit: exitCode(err)}
	if err != nil {
		res.err = k.normalize(err.Error())
	}

	return res
}

// normalize replaces what differs between two runs of the same story: the
// server's and the registry's addresses, the machines' directories, IDs,
// version IDs and times.
func (k *syncKit) normalize(s string) string {
	replace := map[string]string{
		k.srv.URL: "<server>", strings.TrimPrefix(k.srv.URL, "http://"): "<server-host>",
		k.registry: "<registry>", strings.TrimPrefix(k.registry, "http://"): "<registry-host>",
		k.files: "<files>",
	}
	for _, m := range k.machines {
		replace[m.dataDir] = "<data-" + m.name + ">"
		replace[m.projectsDir] = "<projects-" + m.name + ">"
	}

	froms := slices.SortedFunc(maps.Keys(replace), func(a, b string) int {
		return cmp.Or(cmp.Compare(len(b), len(a)), strings.Compare(a, b))
	})
	for _, from := range froms {
		s = strings.ReplaceAll(s, from, replace[from])
	}

	s = uuidPattern.ReplaceAllString(s, "<uuid>")
	s = shortVersionPattern.ReplaceAllString(s, "<version>")

	return datePattern.ReplaceAllString(s, "<time>")
}

// manifest writes a pixi.toml for project demo that requests deps, and
// returns its path.
func (k *syncKit) manifest(name string, deps ...string) string {
	k.t.Helper()

	var b strings.Builder
	b.WriteString("[workspace]\nname = \"demo\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n\n[dependencies]\n")

	for _, d := range deps {
		n, spec, _ := strings.Cut(d, " ")
		fmt.Fprintf(&b, "%s = %q\n", n, spec)
	}

	path := filepath.Join(k.files, name+".toml")
	if err := os.WriteFile(path, []byte(b.String()), 0o644); err != nil {
		k.t.Fatal(err)
	}

	return path
}

// serverProject returns the server project called name.
func (k *syncKit) serverProject(name string) core.Project {
	k.t.Helper()

	var p core.Project
	if err := k.srv.DB.Where("name = ?", name).First(&p).Error; err != nil {
		k.t.Fatalf("server project %s: %v", name, err)
	}

	return p
}

// serverUser returns the server's user called username.
func (k *syncKit) serverUser(username string) core.User {
	k.t.Helper()

	var u core.User
	if err := k.srv.DB.Where("username = ?", username).First(&u).Error; err != nil {
		k.t.Fatalf("user %s: %v", username, err)
	}

	return u
}

// share shares the server project called name with username.
func (k *syncKit) share(name, username string, role core.Role) {
	k.t.Helper()
	coretest.AddUserShare(k.t, k.srv.DB, k.serverProject(name), k.serverUser(username), role)
}

// importServer imports the server project called serverName on m as the
// project called name, with the server SDK in this process (nebi has no
// command for it yet): on the routed path m's app stops first and starts
// again after.
func (k *syncKit) importServer(m *kitMachine, serverName, name string) {
	k.t.Helper()

	k.use(m)

	if m.stop != nil {
		m.stop(false)
	}

	owner, err := jobs.TryAcquireOwner(m.dataDir)
	if err != nil {
		k.t.Fatal(err)
	}

	s, err := newService(k.t.Context(), owner)
	if err != nil {
		k.t.Fatal(err)
	}

	conn, err := s.serverSDK()
	if err != nil {
		k.t.Fatal(err)
	}

	_, j, err := conn.ImportServerProject(k.t.Context(), sdkserver.ImportServerProjectRequest{ServerProjectID: k.serverProject(serverName).ID.String(), Name: name})
	if err != nil {
		k.t.Fatal(err)
	}

	if done, err := s.runner.Wait(k.t.Context(), j.ID); err != nil || done.Status != jobs.StatusCompleted {
		k.t.Fatalf("import: %+v %v\n%s", done, err, k.srv.Logs())
	}

	if err := s.close(); err != nil {
		k.t.Fatal(err)
	}

	if k.routed {
		m.stop = startOwnerHelper(k.t)
	}
}

// pushAs pushes a version onto the server project called name's latest
// as username, with the author and description given, as another client
// would.
func (k *syncKit) pushAs(name, username, author, description string) {
	k.t.Helper()

	k.syncClock()

	p := k.serverProject(name)
	caller, err := k.srv.Core.LoadCaller(k.t.Context(), k.serverUser(username).ID)
	if err != nil {
		k.t.Fatal(err)
	}

	latest := p.LatestVersionID
	v := coretest.NewVersion(latest, coretest.Manifest("demo", 7), coretest.Lock(7), author, k.srv.Clock.Now())
	v.Description = description

	if _, err := k.srv.Core.PushVersion(k.t.Context(), caller, p.ID, v); err != nil {
		k.t.Fatal(err)
	}
}

// deleteServerProject deletes the server project called name as username.
func (k *syncKit) deleteServerProject(name, username string) {
	k.t.Helper()

	req, err := http.NewRequest(http.MethodDelete, k.srv.BaseURL+"/projects/"+k.serverProject(name).ID.String(), bytes.NewReader(nil))
	if err != nil {
		k.t.Fatal(err)
	}

	req.Header.Set("Authorization", "Bearer "+k.srv.Token(username))

	resp, err := k.srv.Client().Do(req)
	if err != nil {
		k.t.Fatal(err)
	}
	defer resp.Body.Close()

	if resp.StatusCode >= 300 {
		body, _ := io.ReadAll(resp.Body)
		k.t.Fatalf("deleting the server project: %d %s", resp.StatusCode, body)
	}
}

// kitStep is one step of a story: a command on a machine, or a change
// the test makes on the server.
type kitStep struct {
	label    string
	machine  string
	terminal bool
	stdin    string
	args     []string
	hook     func(k *syncKit)
}

func cmdStep(label, machine string, args ...string) kitStep {
	return kitStep{label: label, machine: machine, args: args}
}

func askStep(label, machine, answers string, args ...string) kitStep {
	return kitStep{label: label, machine: machine, terminal: true, stdin: answers, args: args}
}

func hookStep(label string, hook func(k *syncKit)) kitStep {
	return kitStep{label: label, hook: hook}
}

// evilAuthor and evilDescription carry terminal escape sequences: one that
// clears the screen, and one that sets the window title.
const (
	evilAuthor      = "mal\x1b[2Jlory"
	evilDescription = "evil\x1b]0;pwned\x07 change"
)

// syncStory is the story the sync commands are tested with: Alice (machine
// a) creates and first-pushes a project, Bob (machine b) gets it, both
// push, Alice is refused and rebases, tags conflict and are settled,
// publication records reach the server and leave it, Bob diverges and
// discards his versions, a viewer is refused, and the server project is
// unshared and deleted.
func syncStory(k *syncKit) []kitStep {
	numpy := k.manifest("numpy", "python >=3.12", "numpy >=2")
	seaborn := k.manifest("seaborn", "python >=3.12", "seaborn >=0.13")
	pandas := k.manifest("pandas", "python >=3.12", "numpy >=2", "pandas >=2")
	polars := k.manifest("polars", "python >=3.12", "numpy >=2", "polars >=1")
	scipy := k.manifest("scipy", "python >=3.12", "numpy >=2", "scipy >=1")

	return []kitStep{
		cmdStep("create", "a", "project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first"),
		cmdStep("status not linked", "a", "status", "demo"),
		cmdStep("status not linked json", "a", "status", "demo", "--json"),
		cmdStep("status not linked refresh", "a", "status", "demo", "--refresh"),
		cmdStep("pull not linked", "a", "pull", "demo"),
		cmdStep("rebase not linked", "a", "rebase", "demo"),
		cmdStep("first push", "a", "push", "demo", "--name", "demo-team"),
		cmdStep("status in sync", "a", "status", "demo"),
		cmdStep("nothing to push", "a", "push", "demo"),
		cmdStep("add registry", "a", "registry", "add", "--name", "reg", "--url", k.registry+"/team"),
		cmdStep("publish v1", "a", "publish", "demo", "--registry", "reg"),
		cmdStep("status publication", "a", "status", "demo"),
		cmdStep("publication push", "a", "push", "demo"),

		hookStep("share", func(k *syncKit) {
			k.share("demo-team", "bob", core.RoleEdit)
			k.importServer(k.machines["b"], "demo-team", "demo")
		}),
		cmdStep("bob creates", "b", "project", "version", "create", "demo", "--from", "latest", "--manifest", seaborn, "-m", "Added seaborn"),
		cmdStep("bob tags", "b", "project", "version", "tag", "latest", "demo", "--add", "seaborn"),
		cmdStep("bob pushes", "b", "push", "demo"),
		cmdStep("alice creates", "a", "project", "version", "create", "demo", "--from", "latest", "--manifest", numpy, "-m", "Added numpy"),
		cmdStep("status ahead", "a", "status", "demo"),
		cmdStep("status diverged", "a", "status", "demo", "--refresh"),
		cmdStep("list diverged", "a", "project", "version", "list", "demo"),
		cmdStep("show server only", "a", "project", "version", "show", "seaborn", "demo"),
		cmdStep("show server only json", "a", "project", "version", "show", "seaborn", "demo", "--json"),
		cmdStep("manifest server only", "a", "project", "version", "show", "seaborn", "demo", "--manifest"),
		cmdStep("lock server only", "a", "project", "version", "show", "seaborn", "demo", "--lock"),
		cmdStep("spec server only", "a", "project", "version", "show", "seaborn", "demo", "--spec"),
		cmdStep("packages server only", "a", "project", "version", "show", "seaborn", "demo", "--packages"),
		cmdStep("download server only", "a", "project", "version", "download", "seaborn", "demo", "-o", filepath.Join(k.files, "seaborn.tar.gz")),
		cmdStep("install server only", "a", "project", "install", "demo", "--version", "seaborn"),
		cmdStep("tag server only", "a", "project", "version", "tag", "seaborn", "demo", "--add", "mine"),
		cmdStep("delete server only", "a", "project", "version", "delete", "seaborn", "demo"),
		cmdStep("create from server only", "a", "project", "version", "create", "demo", "-m", "New version", "--from", "seaborn"),
		cmdStep("push version server only", "a", "push", "demo", "--version", "seaborn"),
		cmdStep("refused push", "a", "push", "demo"),
		cmdStep("diverged pull", "a", "pull", "demo"),
		cmdStep("rebase", "a", "rebase", "demo"),
		cmdStep("nothing to rebase", "a", "rebase", "demo"),
		cmdStep("push after rebase", "a", "push", "demo"),
		cmdStep("status behind", "b", "status", "demo", "--refresh"),
		cmdStep("bob pulls", "b", "pull", "demo"),
		cmdStep("bob nothing to pull", "b", "pull", "demo"),

		// Tags: Alice puts stable on the latest and pushes it, Bob pulls it
		// and moves it to his version, Alice moves it to the first one.
		cmdStep("alice tags stable", "a", "project", "version", "tag", "latest", "demo", "--add", "stable"),
		cmdStep("alice pushes stable", "a", "push", "demo"),
		cmdStep("bob pulls stable", "b", "pull", "demo", "--json"),
		cmdStep("bob moves stable", "b", "project", "version", "tag", "seaborn", "demo", "--add", "stable", "--move"),
		cmdStep("bob pushes stable", "b", "push", "demo"),
		cmdStep("alice moves stable", "a", "project", "version", "tag", "first", "demo", "--add", "stable", "--move"),
		cmdStep("show tag changed here", "a", "project", "show", "demo"),
		cmdStep("status tags", "a", "status", "demo", "--refresh"),
		cmdStep("show tag conflict", "a", "project", "show", "demo"),
		cmdStep("tag conflict", "a", "push", "demo"),
		askStep("tag conflict no", "a", "n\n", "push", "demo"),
		askStep("tag conflict yes", "a", "y\n", "push", "demo"),
		cmdStep("show tag conflict settled", "a", "project", "show", "demo"),
		cmdStep("bob moves stable again", "b", "project", "version", "tag", "latest", "demo", "--add", "stable", "--move"),
		cmdStep("bob pull leaves tags", "b", "pull", "demo"),
		askStep("bob pull asked no", "b", "n\n", "pull", "demo"),
		askStep("bob pull asked yes", "b", "y\n", "pull", "demo"),
		cmdStep("bob moves stable once more", "b", "project", "version", "tag", "latest", "demo", "--add", "stable", "--move"),
		cmdStep("bob pull reset tags", "b", "pull", "demo", "--reset-tags"),

		// Publication records: one reaches the server and Bob sees it; its
		// removal follows.
		cmdStep("alice publishes", "a", "publish", "demo", "--registry", "reg"),
		cmdStep("publication record push", "a", "push", "demo"),
		cmdStep("bob refreshes", "b", "status", "demo", "--refresh"),
		cmdStep("bob sees the record", "b", "project", "version", "show", "latest", "demo"),
		cmdStep("alice unpublishes", "a", "unpublish", "demo", "--version", "latest", "--registry", "reg"),
		cmdStep("status removal", "a", "status", "demo"),
		cmdStep("removal push", "a", "push", "demo"),
		cmdStep("bob sees no record", "b", "status", "demo", "--refresh"),

		// Deleting versions.
		cmdStep("delete on server", "a", "project", "version", "delete", "latest", "demo"),
		cmdStep("alice creates pandas", "a", "project", "version", "create", "demo", "--from", "latest", "--manifest", pandas, "-m", "Added pandas"),
		cmdStep("alice publishes pandas", "a", "publish", "demo", "--registry", "reg"),
		cmdStep("delete published", "a", "project", "version", "delete", "latest", "demo"),
		askStep("delete published asked", "a", "n\n", "project", "version", "delete", "latest", "demo"),
		cmdStep("alice creates pandas again", "a", "project", "version", "create", "demo", "--from", "latest", "--manifest", pandas, "-m", "Added pandas again"),
		cmdStep("alice publishes pandas again", "a", "publish", "demo", "--registry", "reg"),
		cmdStep("delete published forget", "a", "project", "version", "delete", "latest", "demo", "--forget-publications"),

		// Bob diverges and discards his unpushed version.
		cmdStep("alice creates polars", "a", "project", "version", "create", "demo", "--from", "latest", "--manifest", polars, "-m", "Added polars"),
		cmdStep("alice pushes polars", "a", "push", "demo"),
		cmdStep("bob creates scipy", "b", "project", "version", "create", "demo", "--from", "latest", "--manifest", scipy, "-m", "Added scipy", "--install"),
		cmdStep("bob adds registry", "b", "registry", "add", "--name", "reg", "--url", k.registry+"/bob"),
		cmdStep("bob publishes scipy", "b", "publish", "demo", "--registry", "reg"),
		cmdStep("discard installed", "b", "pull", "demo", "--discard-unpushed", "--force"),
		cmdStep("bob uninstalls", "b", "project", "uninstall", "demo"),
		cmdStep("discard no terminal", "b", "pull", "demo", "--discard-unpushed"),
		cmdStep("discard published", "b", "pull", "demo", "--discard-unpushed", "--force"),
		askStep("discard asked no", "b", "n\n", "pull", "demo", "--discard-unpushed"),
		cmdStep("discard forced", "b", "pull", "demo", "--discard-unpushed", "--force", "--forget-publications"),
		cmdStep("bob in sync", "b", "status", "demo"),

		// A teammate's version whose author and description carry escape
		// sequences.
		hookStep("mallory pushes", func(k *syncKit) {
			coretest.AddUser(k.t, k.srv.DB, "mallory")
			k.share("demo-team", "mallory", core.RoleEdit)
			k.pushAs("demo-team", "mallory", evilAuthor, evilDescription)
		}),
		cmdStep("status escapes", "a", "status", "demo", "--refresh"),
		cmdStep("list escapes", "a", "project", "version", "list", "demo"),
		cmdStep("alice creates scipy", "a", "project", "version", "create", "demo", "--from", "latest", "--manifest", scipy, "-m", "Added scipy"),
		cmdStep("refused push escapes", "a", "push", "demo"),
		cmdStep("diverged pull escapes", "a", "pull", "demo"),

		// A viewer cannot push; a project no longer shared is denied, and
		// a deleted one gone.
		hookStep("carol", func(k *syncKit) {
			k.machine("c", "carol")
			k.share("demo-team", "carol", core.RoleView)
			k.importServer(k.machines["c"], "demo-team", "demo")
		}),
		cmdStep("carol creates", "c", "project", "version", "create", "demo", "--from", "latest", "--manifest", numpy, "-m", "Carol's numpy"),
		cmdStep("viewer push", "c", "push", "demo"),
		hookStep("unshare carol", func(k *syncKit) {
			if err := k.srv.DB.Where("subject_id = ?", k.serverUser("carol").ID).Delete(&core.ProjectShare{}).Error; err != nil {
				k.t.Fatal(err)
			}
		}),
		cmdStep("status denied", "c", "status", "demo", "--refresh"),
		hookStep("delete server project", func(k *syncKit) { k.deleteServerProject("demo-team", "alice") }),
		cmdStep("status gone", "a", "status", "demo", "--refresh"),
		cmdStep("push gone", "a", "push", "demo"),
	}
}

// runStory runs the story on a new kit and returns what each command
// printed, by label.
func runStory(t *testing.T, d coretest.Database, routed bool) (map[string]commandResult, []string, *syncKit) {
	t.Helper()

	k := newSyncKit(t, d, routed)
	k.machine("a", "alice")
	k.machine("b", "bob")

	out := map[string]commandResult{}

	var order []string

	for _, step := range syncStory(k) {
		if step.hook != nil {
			step.hook(k)

			continue
		}

		if _, dup := out[step.label]; dup {
			t.Fatalf("label %q twice", step.label)
		}

		out[step.label] = k.run(k.machines[step.machine], step.terminal, step.stdin, step.args...)
		order = append(order, step.label)
	}

	return out, order, k
}

// TestSyncCommands: the sync commands against the real server, in this
// process and through the client API of each machine's app, print the
// same output and return the same errors and exit codes, and say what the
// story needs them to.
func TestSyncCommands(t *testing.T) {
	// Each driver's Database is one database: each run of the story gets
	// its own, so the two paths run as their own subtests.
	inProcess := map[string]map[string]commandResult{}
	orders := map[string][]string{}

	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		r, order, _ := runStory(t, d, false)
		checkStory(t, r)
		inProcess[string(d.Options.Driver)], orders[string(d.Options.Driver)] = r, order
	})

	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		want, ok := inProcess[string(d.Options.Driver)]
		if !ok {
			t.Skip("the story did not run in this process")
		}

		// The jobs of a command in this process end with it; the app
		// keeps them.
		routed, _, k := runStory(t, d, true)
		checkFailedJob(t, k)

		for _, label := range orders[string(d.Options.Driver)] {
			if want[label] != routed[label] {
				t.Errorf("%s differs:\nin process: %+v\nrouted:     %+v", label, want[label], routed[label])
			}
		}
	})
}

// checkStory checks what the story's commands said.
func checkStory(t *testing.T, r map[string]commandResult) {
	t.Helper()

	want := func(label string, exit int, parts ...string) {
		t.Helper()

		got, ok := r[label]
		if !ok {
			t.Fatalf("no step %q", label)
		}

		if got.exit != exit {
			t.Errorf("%s: exit %d, want %d: %+v", label, got.exit, exit, got)
		}

		all := got.stdout + got.stderr + got.err
		for _, p := range parts {
			if !strings.Contains(all, p) {
				t.Errorf("%s: output does not hold %q:\nstdout: %s\nstderr: %s\nerr: %s", label, p, got.stdout, got.stderr, got.err)
			}
		}

		if strings.ContainsAny(all, "\x1b\x07") {
			t.Errorf("%s printed a terminal control: %q", label, all)
		}
	}

	want("status not linked", 0, "State:    not linked", "'nebi push demo' creates one")
	want("status not linked json", 0, `"state": "not_linked"`, `"publications_to_send": 0`)
	want("status not linked refresh", 0, "not linked")
	want("pull not linked", 1, "pull failed: project demo is not linked to a project on the connected server; 'nebi push demo' creates one")
	want("rebase not linked", 1, "not linked")
	want("first push", 0, "Created the server project and pushed 1 version of project demo to <server>, server project demo-team")
	want("status in sync", 0, "Server:       <server>, project demo-team", "State:        in sync", "Every version is on the server")
	want("nothing to push", 0, "Nothing to push")
	want("status publication", 0, "A push sends 1 publication record to the server.")
	want("publication push", 0, "No version to push", "Sent 1 publication record to the server")
	want("bob pushes", 0, "Pushed 1 version of project demo", "Put tag seaborn on version <version> on the server")
	want("status ahead", 0, "State:        ahead of the server", "1 version on this machine is not on the server.", "Run 'nebi push demo'")
	want("status diverged", 0, "State:        diverged from the server", "The server has versions this machine does not have:",
		"pushed by bob on <time>: Added seaborn", "seaborn >=0.13", "'nebi rebase demo'", "'nebi pull demo --discard-unpushed'")
	want("list diverged", 0, "SYNC", "SERVER TAGS", "needs rebase", "server only, newest", "Added seaborn", "seaborn", "on server")
	want("show server only", 0, "Sync:", "server only, newest", "Server tags:", "Pushed by:", "bob", "Installed:", "no")
	want("show server only json", 0, `"sync_state": "server_only"`, `"pushed_by": "bob"`, `"newest_on_server": true`)
	want("manifest server only", 0, "seaborn")
	want("lock server only", 0, "version: 6")
	want("spec server only", 0, "seaborn")
	// The fake pixi's lock has no packages: the error says the server
	// version's pixi.lock was found and read.
	want("packages server only", 1, "pixi.lock of version <version>: invalid pixi.lock")
	want("download server only", 0)

	serverOnly := "version <version> is on the server only, not on this machine; run 'nebi pull demo --version <version>' to bring it here first"
	for _, label := range []string{"install server only", "tag server only", "delete server only", "create from server only", "push version server only"} {
		want(label, 1, serverOnly)
	}

	want("refused push", 1, "The server has versions this machine does not have:", "pushed by bob on <time>: Added seaborn",
		"push failed: the server has 1 version this machine does not have", "'nebi rebase demo'", "'nebi pull demo --discard-unpushed'")
	want("diverged pull", 1, "pull failed: nothing was pulled: the server has 1 version this machine does not have, and this machine has 1 version that is not on the server",
		"pushed by bob", "'nebi rebase demo'", "'nebi pull demo --discard-unpushed'")
	want("rebase", 0, "Recorded version <version> again as <version>", "Rebased 1 version of project demo; run 'nebi push demo' to push them")
	want("nothing to rebase", 0, "Nothing to rebase")
	want("push after rebase", 0, "Pushed 1 version")
	want("status behind", 0, "State:        behind the server", "Run 'nebi pull demo'")
	want("bob pulls", 0, "Pulled 1 version of project demo")
	want("bob pulls stable", 0, `"result": {`, `"pull": {`, `"pulled": []`, `"name": "stable"`, "Pulled the server's tag changes of project demo")
	want("bob nothing to pull", 0, "Nothing to pull")
	want("status tags", 0, "Tags not in sync:", "stable", "changed here and on the server", "Tags were changed here since")
	want("tag conflict", 1, "tags were changed here and on the server: stable (here <version>, on the server <version>)",
		"'nebi pull demo --reset-tags', which puts every tag changed here where the server has it")
	want("tag conflict no", 1, "Tag stable was changed here and on the server",
		"nothing was pushed: tag stable stays as it is here and on the server; 'nebi project version tag <version> demo --add stable --move' puts it here where the server has it",
		"'nebi pull demo --reset-tags' does that for every tag changed here")
	want("tag conflict yes", 0, "Put tag stable on version <version> on the server")
	// A tag changed here only is no tag conflict; changed on both sides,
	// as of the refresh, it is, until the push settles it.
	want("show tag changed here", 0, "Tag conflict:            no")
	want("show tag conflict", 0, "Tag conflict:            yes")
	want("show tag conflict settled", 0, "Tag conflict:            no")
	if n := strings.Count(r["tag conflict yes"].stderr, "Put tag stable"); n != 1 {
		t.Errorf("tag conflict yes: %d lines say the tag was put, want 1", n)
	}
	want("bob pull leaves tags", 0, "Left the tags changed here as they are: stable")
	want("bob pull asked no", 0, "Tags were changed here: stable", "Left the tags changed here as they are: stable")
	want("bob pull asked yes", 0, "Tags were changed here: stable", "Pulled the server's tag changes of project demo")
	want("bob pull reset tags", 0, "Pulled the server's tag changes of project demo")
	want("publication record push", 0, "Sent 1 publication record to the server")
	want("bob sees the record", 0, "Server publications:", "<registry-host>/team/demo:", "(by alice)")
	want("status removal", 0, "A push removes 1 publication record from the server.")
	want("removal push", 0, "Removed 1 publication record from the server")
	if strings.Contains(r["removal push"].stderr, "Sent") || strings.Contains(r["status removal"].stdout+r["status removal"].stderr, "sends") {
		t.Errorf("a removal is said to be sent: %+v %+v", r["status removal"], r["removal push"])
	}
	want("delete on server", 1, "version <version> is on the server, and only a version that is not can be deleted here: the next pull would bring it back")
	want("delete published", 1, "version <version> is published to <registry-host>/team/demo:", "--forget-publications")
	want("delete published asked", 0, "Unpublish it from its registries first?", "Deleted version <version> of project demo")
	want("delete published forget", 0, "Deleted version <version> of project demo")
	want("discard installed", 1, "pull failed: unpushed version <version> is installed; uninstall it first with 'nebi project uninstall demo'")
	want("discard no terminal", 1, "refusing to discard 1 version of project demo without confirmation")
	want("discard published", 1, "pull failed: version <version> is published to <registry-host>/bob/demo:", "--forget-publications")
	want("discard asked no", 0, "These versions are not on the server", "Added scipy", "Aborted.")
	want("discard forced", 0, "Discarded 1 version and pulled 1 version of project demo; the latest version is <version>")
	want("bob in sync", 0, "in sync")
	for _, label := range []string{"status escapes", "refused push escapes", "diverged pull escapes", "list escapes"} {
		want(label, r[label].exit, `evil\x1b]0;pwned\x07 change`)
	}

	want("status escapes", 0, "pushed by mallory")
	want("list escapes", 0, `mal\x1b[2Jlory`)
	want("refused push escapes", 1, "pushed by mallory")
	want("viewer push", 1, "ask the server project's owner for access")
	want("status denied", 0, "the server project is not shared with you")
	want("status gone", 0, "the server project was deleted", "1 version on this machine is not on the server.")
	if strings.Contains(r["status gone"].stdout, "pushed by") {
		t.Errorf("status gone lists the gone project's versions: %s", r["status gone"].stdout)
	}
	want("push gone", 1, "the server project was deleted")
}

// checkFailedJob: a job that failed with a code shows it in 'nebi job
// show', and its details in --json.
func checkFailedJob(t *testing.T, k *syncKit) {
	t.Helper()

	m := k.machines["a"]
	k.use(m)

	stdout, printed, err := runCLI(t, "job", "list", "--json")
	if err != nil {
		t.Fatalf("job list: %v\n%s", err, printed)
	}

	var list struct {
		Jobs []api.Job `json:"jobs"`
	}
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		t.Fatalf("job list --json: %v\n%s", err, stdout)
	}

	i := slices.IndexFunc(list.Jobs, func(j api.Job) bool { return j.ErrorCode == api.CodeNothingToRebase })
	if i < 0 {
		t.Fatalf("no nothing_to_rebase job in %s", stdout)
	}

	stdout, printed, err = runCLI(t, "job", "show", list.Jobs[i].ID)
	if err != nil || !strings.Contains(stdout, "Error code:  nothing_to_rebase") {
		t.Errorf("job show: %v\n%s%s", err, stdout, printed)
	}
}

// TestCodeErrorsCoverErrorTable: every code of the client API's error
// table matches its SDK error on the routed path, so a command handles a
// refusal the same way on both paths.
func TestCodeErrorsCoverErrorTable(t *testing.T) {
	for _, mp := range apiconv.ErrorMappings() {
		if mp.Match != nil {
			continue
		}

		if err := error(&APIError{Code: mp.Code}); !errors.Is(err, mp.Err) {
			t.Errorf("code %s does not match %v", mp.Code, mp.Err)
		}
	}
}

// TestSyncFlags: the flags of pull that need another are refused before
// anything runs.
func TestSyncFlags(t *testing.T) {
	setupCLI(t)

	for _, args := range [][]string{
		{"pull", "demo", "--force"},
		{"pull", "demo", "--forget-publications"},
		{"pull", "demo", "--discard-unpushed", "--version", "latest"},
		{"pull", "demo", "--discard-unpushed", "--reset-tags"},
	} {
		if _, _, err := runCLI(t, args...); err == nil || exitCode(err) != 1 {
			t.Errorf("%v: %v", args, err)
		}
	}
}

// TestSyncCommandsNotConnected: without a connection a project is not
// linked, and the commands that need a server say so.
func TestSyncCommandsNotConnected(t *testing.T) {
	setupCLI(t)
	createDemo(t, "demo")

	stdout, printed, err := runCLI(t, "status", "demo", "--refresh")
	if err != nil || !strings.Contains(stdout, "not linked") {
		t.Errorf("status: %v %s%s", err, stdout, printed)
	}

	for _, args := range [][]string{{"push", "demo"}, {"pull", "demo"}} {
		_, _, err := runCLI(t, args...)
		if !errors.Is(err, sdkserver.ErrNotConnected) {
			t.Errorf("%v: %v", args, err)
		}
	}

	if _, _, err := runCLI(t, "project", "version", "delete", "latest", "demo"); !errors.Is(err, local.ErrOnlyVersion) {
		t.Errorf("deleting the only version: %v", err)
	}
}
