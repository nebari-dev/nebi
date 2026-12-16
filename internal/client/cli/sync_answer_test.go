package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// The tests in this file change things while a sync command waits for the
// user's answer, with its handle released: what the command then does must
// be what the user agreed to, on both paths.

// duringQuestion is stdin that runs hook before its first read, which is
// the command's first question, and then answers with answers.
type duringQuestion struct {
	r    *strings.Reader
	hook func()
	done bool
}

func (d *duringQuestion) Read(p []byte) (int, error) {
	if !d.done {
		d.done = true
		d.hook()
	}

	return d.r.Read(p)
}

// eachPath runs fn on a new kit in this process and through each
// machine's app, on each database driver of coretest.
func eachPath(t *testing.T, fn func(t *testing.T, k *syncKit)) {
	t.Helper()

	for _, routed := range []bool{false, true} {
		name := "in_process"
		if routed {
			name = "routed"
		}

		t.Run(name, func(t *testing.T) {
			coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
				fn(t, newSyncKit(t, d, routed))
			})
		})
	}
}

// withHandleOf runs fn with a handle of m's: the app's on the routed path,
// this process's otherwise.
func (k *syncKit) withHandleOf(m *kitMachine, fn func(ctx context.Context, s handle) error) {
	k.t.Helper()
	k.use(m)

	s, err := openHandle(k.t.Context(), io.Discard)
	if err != nil {
		k.t.Fatalf("opening a handle: %v", err)
	}

	defer func() { _ = s.close() }()

	if err := fn(k.t.Context(), s); err != nil {
		k.t.Fatal(err)
	}
}

// recordVersion records an unchanged copy of the latest version of demo
// on m, as another process would.
func (k *syncKit) recordVersion(m *kitMachine, description string) {
	k.t.Helper()
	k.withHandleOf(m, func(ctx context.Context, s handle) error {
		p, id, err := projectArg(ctx, s, []string{"demo"})
		if err != nil {
			return err
		}

		_, err = s.CreateVersion(ctx, local.CreateVersionRequest{ProjectID: id, FromVersionID: *p.LatestVersionID, Description: description})

		return err
	})
}

// mustRunOn runs the commands on m and fails the test unless each exits 0.
func (k *syncKit) mustRunOn(m *kitMachine, cmds ...[]string) {
	k.t.Helper()

	for _, args := range cmds {
		if r := k.run(m, false, "", args...); r.exit != 0 {
			k.t.Fatalf("%v: %+v", args, r)
		}
	}
}

// versionDescriptions returns the descriptions of demo's versions on m.
func (k *syncKit) versionDescriptions(m *kitMachine) []string {
	k.t.Helper()

	var out []string

	k.withHandleOf(m, func(ctx context.Context, s handle) error {
		_, id, err := projectArg(ctx, s, []string{"demo"})
		if err != nil {
			return err
		}

		list, err := s.ListVersions(ctx, id)
		for _, v := range list {
			if v.SyncState != api.SyncServerOnly {
				out = append(out, v.Description)
			}
		}

		return err
	})

	return out
}

// TestDiscardDeletesOnlyWhatItShowed: a version recorded while 'nebi pull
// --discard-unpushed' asks is not deleted unseen: the reset fails and
// deletes nothing.
func TestDiscardDeletesOnlyWhatItShowed(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "shown"},
		)

		r := k.runReader(a, true, &duringQuestion{r: strings.NewReader("y\n"), hook: func() { k.recordVersion(a, "never shown") }},
			"pull", "demo", "--discard-unpushed")
		if r.exit != 1 || !strings.Contains(r.err, "the unpushed versions changed after the reset was asked for; nothing was deleted") ||
			strings.Contains(r.stderr, "never shown") {
			t.Fatalf("discard: %+v", r)
		}

		if got := k.versionDescriptions(a); len(got) != 3 || got[0] != "never shown" || got[1] != "shown" {
			t.Fatalf("versions after the refused discard: %q", got)
		}
	})
}

// TestDiscardSaysWhatTheJobDid: the summary of a discard counts what the
// job deleted and pulled, not what was listed before the question: a
// version pushed to the server while the user was asked is pulled, and
// counted.
func TestDiscardSaysWhatTheJobDid(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo", "--name", "demo"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "mine"},
		)
		coretest.AddUser(t, k.srv.DB, "bob")
		k.share("demo", "bob", core.RoleEdit)
		k.pushAs("demo", "bob", "bob", "theirs")

		r := k.runReader(a, true, &duringQuestion{r: strings.NewReader("y\n"), hook: func() { k.pushAs("demo", "bob", "bob", "theirs again") }},
			"pull", "demo", "--discard-unpushed", "--forget-publications")
		if r.exit != 0 || !strings.Contains(r.stderr, "Discarded 1 version and pulled 2 versions of project demo") {
			t.Fatalf("discard: %+v", r)
		}
	})
}

// publications returns demo's publications on m.
func (k *syncKit) publications(m *kitMachine) []api.Publication {
	k.t.Helper()

	k.use(m)

	stdout, printed, err := runCLI(k.t, "project", "publications", "demo", "--json")
	if err != nil {
		k.t.Fatalf("project publications: %v\n%s", err, printed)
	}

	var list api.PublicationList
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		k.t.Fatalf("project publications --json: %v\n%s", err, stdout)
	}

	return list.Publications
}

// inRegistry reports whether the registry still has what pub published.
func (k *syncKit) inRegistry(pub api.Publication) bool {
	k.t.Helper()

	return manifestExists(k.t, k.registry, pub.Repository, pub.Digest)
}

// publishLatest publishes demo's latest version on m to its registry reg
// and returns the publication.
func (k *syncKit) publishLatest(m *kitMachine) api.Publication {
	k.t.Helper()

	k.mustRunOn(m, []string{"publish", "demo", "--registry", "reg"})

	pubs := k.publications(m)
	for _, pub := range pubs {
		if pub.Status == "published" && k.inRegistry(pub) {
			return pub
		}
	}

	k.t.Fatalf("no publication in the registry: %+v", pubs)

	return api.Publication{}
}

// TestRefusedDeleteUnpublishesNothing: a delete that is refused for
// another reason than its publications unpublishes nothing, whatever the
// answer would have been: the question is never asked.
func TestRefusedDeleteUnpublishesNothing(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"registry", "add", "--name", "reg", "--url", k.registry + "/team"},
		)

		// The project's only version.
		only := k.publishLatest(a)

		r := k.run(a, true, "y\n", "project", "version", "delete", "latest", "demo")
		if r.exit != 1 || !strings.Contains(r.err, "only version") || strings.Contains(r.stderr, "Unpublish") || !k.inRegistry(only) {
			t.Fatalf("delete of the only version: %+v", r)
		}

		// A version on the server of a link that is not to the connected
		// server.
		k.mustRunOn(a,
			[]string{"push", "demo"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "numpy"},
			[]string{"push", "demo"},
		)
		pushed := k.publishLatest(a)
		k.mustRunOn(a, []string{"server", "disconnect", "--force"})

		r = k.run(a, true, "y\n", "project", "version", "delete", "latest", "demo")
		if r.exit != 1 || !strings.Contains(r.err, "is on the server") || strings.Contains(r.stderr, "Unpublish") || !k.inRegistry(pushed) {
			t.Fatalf("delete of a version on the server: %+v", r)
		}
	})
}

// TestDeleteAsksAboutPublications: deleting a published version on a
// terminal asks whether to unpublish it first: a yes deletes it from the
// registry and then deletes the version, a no deletes the version and
// leaves the registry's copy.
func TestDeleteAsksAboutPublications(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		numpy := k.manifest("numpy", "python >=3.12", "numpy >=2")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"registry", "add", "--name", "reg", "--url", k.registry + "/team"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", numpy, "-m", "kept in the registry"},
		)

		kept := k.publishLatest(a)

		r := k.run(a, true, "n\n", "project", "version", "delete", "latest", "demo")
		if r.exit != 0 || !strings.Contains(r.stderr, "Unpublish it from its registries first?") || strings.Contains(r.stderr, "Unpublishing") ||
			!strings.Contains(r.stderr, "Deleted version") || !k.inRegistry(kept) || len(k.publications(a)) != 0 {
			t.Fatalf("delete, answered no: %+v", r)
		}

		k.mustRunOn(a, []string{"project", "version", "create", "demo", "--from", "latest", "--manifest", numpy, "-m", "unpublished"})
		gone := k.publishLatest(a)

		r = k.run(a, true, "y\n", "project", "version", "delete", "latest", "demo")
		if r.exit != 0 || !strings.Contains(r.stderr, "Unpublishing") || !strings.Contains(r.stderr, "Deleted version") ||
			k.inRegistry(gone) || len(k.publications(a)) != 0 {
			t.Fatalf("delete, answered yes: %+v", r)
		}
	})
}

// TestDiscardAsksAboutPublications: 'nebi pull --discard-unpushed' of a
// published version asks whether to unpublish it first, once the reset is
// refused for that alone: a yes deletes it from the registry, a no leaves
// the registry's copy, and both discard the version.
func TestDiscardAsksAboutPublications(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		numpy := k.manifest("numpy", "python >=3.12", "numpy >=2")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo"},
			[]string{"registry", "add", "--name", "reg", "--url", k.registry + "/team"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", numpy, "-m", "kept in the registry"},
		)

		kept := k.publishLatest(a)

		r := k.run(a, true, "y\nn\n", "pull", "demo", "--discard-unpushed")
		if r.exit != 0 || !strings.Contains(r.stderr, "Unpublish it from its registries first?") || strings.Contains(r.stderr, "Unpublishing") ||
			!strings.Contains(r.stderr, "Discarded 1 version") || !k.inRegistry(kept) || len(k.publications(a)) != 0 {
			t.Fatalf("discard, answered no: %+v", r)
		}

		k.mustRunOn(a, []string{"project", "version", "create", "demo", "--from", "latest", "--manifest", numpy, "-m", "unpublished"})
		gone := k.publishLatest(a)

		// --force skips the confirmation, not the question.
		r = k.run(a, true, "y\n", "pull", "demo", "--discard-unpushed", "--force")
		if r.exit != 0 || !strings.Contains(r.stderr, "Unpublishing") || !strings.Contains(r.stderr, "Discarded 1 version") ||
			k.inRegistry(gone) || len(k.publications(a)) != 0 {
			t.Fatalf("discard, answered yes: %+v", r)
		}
	})
}

// versionID returns the ID of demo's version on m whose description is
// description.
func (k *syncKit) versionID(m *kitMachine, description string) string {
	k.t.Helper()

	var id string

	k.withHandleOf(m, func(ctx context.Context, s handle) error {
		_, pid, err := projectArg(ctx, s, []string{"demo"})
		if err != nil {
			return err
		}

		list, err := s.ListVersions(ctx, pid)
		for _, v := range list {
			if v.Description == description {
				id = v.ID
			}
		}

		return err
	})

	if id == "" {
		k.t.Fatalf("no version %q", description)
	}

	return id
}

// tagHere puts demo's tag name on versionID on m, as another process
// would.
func (k *syncKit) tagHere(m *kitMachine, name, versionID string) {
	k.t.Helper()
	k.withHandleOf(m, func(ctx context.Context, s handle) error {
		_, pid, err := projectArg(ctx, s, []string{"demo"})
		if err != nil {
			return err
		}

		_, err = s.SetTag(ctx, local.SetTagRequest{ProjectID: pid, Name: name, VersionID: versionID, Move: true})

		return err
	})
}

// tagOnServer puts the server project demo's tag name on versionID as
// username, as a teammate would.
func (k *syncKit) tagOnServer(username, name, versionID string) {
	k.t.Helper()

	caller, err := k.srv.Core.LoadCaller(k.t.Context(), k.serverUser(username).ID)
	if err != nil {
		k.t.Fatal(err)
	}

	if _, err := k.srv.Core.SetTag(k.t.Context(), caller, k.serverProject("demo").ID, core.SetTagRequest{Name: name, VersionID: versionID, Overwrite: true}); err != nil {
		k.t.Fatal(err)
	}
}

// serverTagOf returns the version the server project demo has the tag on,
// "" for none.
func (k *syncKit) serverTagOf(name string) string {
	k.t.Helper()

	var tags []core.ProjectTag
	if err := k.srv.DB.Where("project_id = ? AND name = ?", k.serverProject("demo").ID, name).Find(&tags).Error; err != nil {
		k.t.Fatal(err)
	}

	if len(tags) == 0 {
		return ""
	}

	return tags[0].VersionID
}

// tagStory makes demo on alice's machine a, pushed with versions v1 to v3
// and tag stable on v3, which bob then moves to v1 on the server.
func tagStory(k *syncKit) (a *kitMachine, v1, v2, v3 string) {
	k.t.Helper()

	a = k.machine("a", "alice")
	k.mustRunOn(a,
		[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
		[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "v2"},
		[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("pandas", "python >=3.12", "pandas >=2"), "-m", "v3"},
		[]string{"project", "version", "tag", "latest", "demo", "--add", "stable"},
		[]string{"push", "demo", "--name", "demo"},
	)
	coretest.AddUser(k.t, k.srv.DB, "bob")
	k.share("demo", "bob", core.RoleEdit)

	v2, v3 = k.versionID(a, "v2"), k.versionID(a, "v3")

	k.withHandleOf(a, func(ctx context.Context, s handle) error {
		_, pid, err := projectArg(ctx, s, []string{"demo"})
		if err != nil {
			return err
		}

		list, err := s.ListVersions(ctx, pid)
		for _, v := range list {
			if v.ID != v2 && v.ID != v3 {
				v1 = v.ID
			}
		}

		return err
	})

	k.tagOnServer("bob", "stable", v1)

	return a, v1, v2, v3
}

// TestPushOverwritesOnlyTheTagsAnswered: the tag conflicts a push asked
// about are overwritten only where the question showed them: a teammate
// moving the tag again while the user answers fails the push, sending
// nothing.
func TestPushOverwritesOnlyTheTagsAnswered(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a, _, v2, _ := tagStory(k)
		k.mustRunOn(a,
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("polars", "python >=3.12", "polars >=1"), "-m", "v4"},
			[]string{"project", "version", "tag", "latest", "demo", "--add", "stable", "--move"},
		)

		r := k.runReader(a, true, &duringQuestion{r: strings.NewReader("y\n"), hook: func() { k.tagOnServer("bob", "stable", v2) }}, "push", "demo")
		if r.exit != 1 || !strings.Contains(r.err, "tags were changed here and on the server: stable") || k.serverTagOf("stable") != v2 ||
			*k.serverProject("demo").LatestVersionID == k.versionID(a, "v4") {
			t.Fatalf("push: %+v; stable on the server is on %s", r, k.serverTagOf("stable"))
		}
	})
}

// TestPushRefusedByTheJob: a push the server's line overtakes between the
// check and the job (here, while the user answers a tag question) is
// refused by the job, and prints the versions this machine is missing
// from the job's error details, on both paths.
func TestPushRefusedByTheJob(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a, _, _, _ := tagStory(k)
		k.mustRunOn(a,
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("polars", "python >=3.12", "polars >=1"), "-m", "v4"},
			[]string{"project", "version", "tag", "latest", "demo", "--add", "stable", "--move"},
		)

		r := k.runReader(a, true, &duringQuestion{r: strings.NewReader("y\n"), hook: func() { k.pushAs("demo", "bob", "bob", "bob's version") }}, "push", "demo", "--json")
		if r.exit != 1 || r.stdout != "" || !strings.Contains(r.stderr, "Pushing the versions of project demo") ||
			!strings.Contains(r.stderr, "The server has versions this machine does not have:") || !strings.Contains(r.stderr, "pushed by bob on <time>: bob's version") ||
			!strings.Contains(r.err, "push failed: the server has 1 version this machine does not have") {
			t.Fatalf("push: %+v", r)
		}
	})
}

// TestPullResetsOnlyTheTagsAnswered: the tags a pull asked about are reset
// only where the question showed them: one moved here while the user
// answered is left as it is, and the command says so.
func TestPullResetsOnlyTheTagsAnswered(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a, v1, v2, v3 := tagStory(k)
		k.tagOnServer("bob", "stable", v3) // back where both agreed
		k.tagHere(a, "stable", v1)
		k.tagOnServer("bob", "other", v2)

		r := k.runReader(a, true, &duringQuestion{r: strings.NewReader("y\n"), hook: func() { k.tagHere(a, "stable", v2) }}, "pull", "demo")
		if r.exit != 0 || !strings.Contains(r.stderr, "Tags were changed here: stable") ||
			!strings.Contains(r.stderr, "Left the tags changed here as they are: stable") {
			t.Fatalf("pull: %+v", r)
		}

		k.withHandleOf(a, func(ctx context.Context, s handle) error {
			_, pid, err := projectArg(ctx, s, []string{"demo"})
			if err != nil {
				return err
			}

			v, err := s.GetVersion(ctx, pid, "stable")
			if err == nil && v.ID != v2 {
				t.Errorf("stable is on %s, want %s, where it was moved during the question", v.ID, v2)
			}

			return err
		})
	})
}

// TestPullRefusedByTheJob: a pull whose project diverges between the
// refresh and the job (here, a version is recorded while the user answers
// a tag question) is refused by the job, and prints the versions this
// machine is missing from the job's error details, on both paths.
func TestPullRefusedByTheJob(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a, v1, _, v3 := tagStory(k)
		k.tagOnServer("bob", "stable", v3)
		k.tagHere(a, "stable", v1)
		k.pushAs("demo", "bob", "bob", "bob's version")

		r := k.runReader(a, true, &duringQuestion{r: strings.NewReader("y\n"), hook: func() { k.recordVersion(a, "mine") }}, "pull", "demo")
		if r.exit != 1 || !strings.Contains(r.stderr, "Pulling the server's versions of project demo") ||
			!strings.Contains(r.stderr, "The server has versions this machine does not have:") || !strings.Contains(r.stderr, "pushed by bob on <time>: bob's version") ||
			!strings.Contains(r.err, "pull failed: nothing was pulled: the server has 1 version this machine does not have, and this machine has 1 version") {
			t.Fatalf("pull: %+v", r)
		}
	})
}

// TestJobLogIsEscaped: a job's log, which names who pushed a version, is
// escaped on its way to the terminal: a teammate whose username holds an
// escape sequence cannot set the window title during 'nebi rebase'.
func TestJobLogIsEscaped(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo", "--name", "demo"},
		)

		evil := "eve\x1b]0;pwned\x07"
		coretest.AddUser(t, k.srv.DB, evil)
		k.share("demo", evil, core.RoleEdit)
		k.pushAs("demo", evil, "eve", "theirs")
		k.mustRunOn(a, []string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "mine"})

		r := k.run(a, false, "", "rebase", "demo")
		if r.exit != 0 || strings.ContainsAny(r.stderr, "\x1b\x07") || !strings.Contains(r.stderr, `pushed by eve\x1b]0;pwned\x07`) {
			t.Fatalf("rebase: %q", r.stderr)
		}
	})
}

// offline runs fn with a service of m's in this process: on the routed
// path m's app stops first and starts again after.
func (k *syncKit) offline(m *kitMachine, fn func(s *service)) {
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

	fn(s)

	if err := s.close(); err != nil {
		k.t.Fatal(err)
	}

	if k.routed {
		m.stop = startOwnerHelper(k.t)
	}
}

// TestBrokenCopyBreaksOnlyItsProject: a project whose copy of the server's
// line is not one chain has the sync state unknown in the project list and
// show, which keep working for it and for the others, and so does finding
// it by name; 'nebi status' of it fails with the error.
func TestBrokenCopyBreaksOnlyItsProject(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo"},
			[]string{"project", "create", "healthy", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "healthy"},
		)

		// A version whose base is in no line: the copy is two chains.
		k.offline(a, func(s *service) {
			ps, err := s.sdk.ListProjects(k.t.Context())
			if err != nil {
				t.Fatal(err)
			}

			for _, p := range ps {
				if p.Name != "demo" {
					continue
				}

				var link sdkserver.ProjectLink
				if err := s.db.Where("project_id = ?", p.ID).First(&link).Error; err != nil {
					t.Fatal(err)
				}

				base := strings.Repeat("ee", 32)
				row := sdkserver.ServerVersion{LinkID: link.ID, ID: strings.Repeat("ff", 32), BaseVersionID: &base, ContentHash: "sha-" + strings.Repeat("0", 12),
					Author: "mallory", CreatedAt: time.Now().UTC().Truncate(time.Microsecond), PushedBy: "mallory", PushedAt: time.Now().UTC().Truncate(time.Microsecond)}
				if err := s.db.Create(&row).Error; err != nil {
					t.Fatal(err)
				}
			}
		})

		k.use(a)

		stdout, printed, err := runCLI(t, "project", "list", "--json")
		if err != nil {
			t.Fatalf("project list: %v\n%s", err, printed)
		}

		var list api.ProjectList
		if err := json.Unmarshal([]byte(stdout), &list); err != nil {
			t.Fatal(err)
		}

		states := map[string]string{}
		for _, p := range list.Projects {
			states[p.Name] = p.SyncState
		}

		if states["demo"] != api.StateUnknown || states["healthy"] != api.StateInSync {
			t.Fatalf("states %v", states)
		}

		for name, want := range map[string]string{"demo": api.StateUnknown, "healthy": api.StateInSync} {
			stdout, printed, err := runCLI(t, "project", "show", name, "--json")
			if err != nil || !strings.Contains(stdout, `"sync_state": "`+want+`"`) {
				t.Fatalf("project show %s: %v\n%s%s", name, err, stdout, printed)
			}
		}

		// Finding the project by name, as every command does.
		if r := k.run(a, false, "", "project", "version", "tags", "demo"); r.exit != 0 {
			t.Fatalf("version tags: %+v", r)
		}

		if r := k.run(a, false, "", "status", "demo"); r.exit != 1 || r.err == "" {
			t.Fatalf("status: %+v", r)
		}
	})
}

// TestSyncJSON: with --json, push, pull and rebase print exactly one JSON
// value on stdout when they succeed, the finished job or that there was
// nothing to do, and nothing when they fail, on both paths.
func TestSyncJSON(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a, []string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"})

		job := func(what string, args ...string) {
			t.Helper()

			r := k.run(a, false, "", append(args, "--json")...)

			var j map[string]any
			dec := json.NewDecoder(strings.NewReader(r.stdout))
			if r.exit != 0 || dec.Decode(&j) != nil || dec.More() || j["status"] != "completed" {
				t.Fatalf("%s: %+v", what, r)
			}
		}
		nothing := func(what string, args ...string) {
			t.Helper()

			r := k.run(a, false, "", append(args, "--json")...)
			if r.exit != 0 || strings.TrimSpace(r.stdout) != `{
  "nothing_to_do": "`+what+`"
}` {
				t.Fatalf("nothing to %s: %+v", what, r)
			}
		}
		failed := func(what string, args ...string) {
			t.Helper()

			r := k.run(a, false, "", append(args, "--json")...)
			if r.exit != 1 || r.stdout != "" {
				t.Fatalf("%s: %+v", what, r)
			}
		}

		job("first push", "push", "demo", "--name", "demo")
		nothing("push", "push", "demo")
		nothing("pull", "pull", "demo")
		nothing("rebase", "rebase", "demo")

		coretest.AddUser(t, k.srv.DB, "bob")
		k.share("demo", "bob", core.RoleEdit)
		k.pushAs("demo", "bob", "bob", "theirs")
		k.mustRunOn(a, []string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "mine"})

		failed("refused push", "push", "demo")
		failed("diverged pull", "pull", "demo")
		job("rebase", "rebase", "demo")
		job("push", "push", "demo")
	})
}

// TestPullVersionNotFound: 'nebi pull --version' of a version that is
// neither here nor on the server is not found, also when there is nothing
// to pull.
func TestPullVersionNotFound(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo"},
		)

		r := k.run(a, false, "", "pull", "demo", "--version", "no-such-tag")
		if r.exit != 1 || !strings.Contains(r.err, "no-such-tag") || strings.Contains(r.stderr, "Nothing to pull") {
			t.Fatalf("pull: %+v", r)
		}

		if r := k.run(a, false, "", "pull", "demo", "--version", "latest"); r.exit != 0 || !strings.Contains(r.stderr, "Nothing to pull") {
			t.Fatalf("pull of the latest: %+v", r)
		}
	})
}

// TestVersionRefOverBothSets: a command that names a version by a prefix
// resolves it among the versions here and on the server, also in process,
// so a prefix of a version here and of one on the server only is
// ambiguous.
func TestVersionRefOverBothSets(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("numpy", "python >=3.12", "numpy >=2"), "-m", "mine"},
		)
		coretest.AddUser(t, k.srv.DB, "bob")
		k.share("demo", "bob", core.RoleEdit)
		k.pushAs("demo", "bob", "bob", "theirs")
		k.mustRunOn(a, []string{"status", "demo"})

		var mine string
		k.offline(a, func(s *service) {
			p, id, err := projectArg(k.t.Context(), s, []string{"demo"})
			if err != nil {
				t.Fatal(err)
			}

			mine = *p.LatestVersionID

			var link sdkserver.ProjectLink
			if err := s.db.Where("project_id = ?", id).First(&link).Error; err != nil {
				t.Fatal(err)
			}

			twin := mine[:8] + strings.Repeat("0", len(mine)-8)
			res := s.db.Model(&sdkserver.ServerVersion{}).Where("link_id = ? AND id <> ? AND id NOT IN (?)", link.ID, mine,
				s.db.Model(&sdkserver.ServerVersion{}).Select("base_version_id").Where("link_id = ? AND base_version_id IS NOT NULL", link.ID)).Update("id", twin)
			if res.Error != nil || res.RowsAffected != 1 {
				t.Fatalf("twin: %v %d", res.Error, res.RowsAffected)
			}
		})

		r := k.run(a, false, "", "unpublish", "demo", "--version", mine[:8], "--registry", "none")
		if r.exit != 1 || !strings.Contains(r.err, "matches more than one version here or on the server") {
			t.Fatalf("unpublish: %+v", r)
		}
	})
}

// TestPushSaysWhatTheJobDid: the summary of a push is the job's result: a
// project whose link was removed and that pushes again links to the
// server project, which has every version and tag, and pushes nothing.
func TestPushSaysWhatTheJobDid(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"project", "version", "create", "demo", "--from", "latest", "--manifest", k.manifest("demo", "python >=3.12", "numpy >=2"), "-m", "numpy", "--tag", "stable"},
		)

		r := k.run(a, false, "", "push", "demo")
		if r.exit != 0 || !strings.Contains(r.stderr, "Created the server project and pushed 2 versions of project demo") || !strings.Contains(r.stderr, "Put tag stable on version") {
			t.Fatalf("first push: %+v", r)
		}

		k.mustRunOn(a, []string{"server", "link", "remove", "demo", "--force"})

		r = k.run(a, false, "", "push", "demo")
		if r.exit != 0 || !strings.Contains(r.stderr, "Linked project demo to <server>, server project demo, which has its first version, and pushed 0 versions") ||
			strings.Contains(r.stderr, "Created") || strings.Contains(r.stderr, "Put tag") {
			t.Fatalf("push after the link was removed: %+v", r)
		}
	})
}

// recordChanges says records are sent to the server and removed from it,
// and says both when both happen.
func TestRecordChanges(t *testing.T) {
	for _, tc := range []struct {
		set, removed int
		want         string
	}{
		{0, 0, ""},
		{1, 0, "sends 1 publication record to the server"},
		{0, 1, "removes 1 publication record from the server"},
		{2, 1, "sends 2 publication records to the server and removes 1 from it"},
	} {
		if got := recordChanges(tc.set, tc.removed, "sends", "removes"); got != tc.want {
			t.Errorf("recordChanges(%d, %d) = %q, want %q", tc.set, tc.removed, got, tc.want)
		}
	}
}

// TestImportCountsOneVersion: importing a server project with one
// version says "1 version".
func TestImportCountsOneVersion(t *testing.T) {
	eachPath(t, func(t *testing.T, k *syncKit) {
		a := k.machine("a", "alice")
		k.mustRunOn(a,
			[]string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"},
			[]string{"push", "demo"},
		)
		b := k.machine("b", "bob")
		k.share("demo", "bob", core.RoleEdit)
		k.mustRunOn(b, []string{"server", "project", "list", "--refresh"})
		r := k.run(b, false, "", "import", "--from-server", "demo")
		if r.exit != 0 || !strings.Contains(r.stderr, "Importing server project demo (1 version, with") {
			t.Fatalf("import: %+v", r)
		}
	})
}
