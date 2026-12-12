package cli

import (
	"context"
	"encoding/json"
	"io"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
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
// machine's app, on SQLite: the real-server story covers Postgres.
func eachPath(t *testing.T, fn func(t *testing.T, k *syncKit)) {
	t.Helper()

	for _, routed := range []bool{false, true} {
		name := "in_process"
		if routed {
			name = "routed"
		}

		t.Run(name, func(t *testing.T) {
			coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
				if d.Options.Driver != "sqlite" {
					t.Skip("the story test runs on Postgres")
				}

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
			[]string{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"},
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
			[]string{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"},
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
			[]string{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"},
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
			[]string{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"},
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
			[]string{"project", "create", "demo", "--platform", "linux-64", "--channel", "conda-forge"},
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
