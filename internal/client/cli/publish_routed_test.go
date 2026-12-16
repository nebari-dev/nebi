package cli

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// runPublicationScript runs publish, project publications, unpublish and
// registry update --reset-unpublish against registries of its own: one
// that takes everything, one that refuses deletes and one that refuses
// pushes. It returns what each command printed and returned, with the
// registry hosts and what normalize replaces left out.
func runPublicationScript(t *testing.T, normalize func(string) string) []commandResult {
	t.Helper()

	good := ociRegistry(t, ociBehaviour{})
	noDelete := ociRegistry(t, ociBehaviour{noDeletes: true})
	bad := ociRegistry(t, ociBehaviour{denyPush: true})
	goodHost := strings.TrimPrefix(good, "http://")

	script := []scriptCommand{
		{"", []string{"project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge", "--tag", "first"}},
		{"", []string{"publish", "demo"}},
		{"", []string{"registry", "add", "--name", "good", "--url", good + "/team"}},
		{"", []string{"publish", "demo"}},
		{"", []string{"project", "publications", "demo"}},
		{"", []string{"project", "publications", "demo", "--json"}},
		{"", []string{"registry", "add", "--name", "nodelete", "--url", noDelete + "/team"}},
		{"", []string{"publish", "demo"}},
		{"", []string{"publish", "demo", "--registry", "good", "--registry", "nodelete", "--tag", "x"}},
		{"", []string{"publish", "demo", "--version", "first", "--registry", "nodelete", "--registry", "good"}},
		{"", []string{"unpublish", "demo", "--version", "latest", "--registry", "nodelete"}},
		{"", []string{"unpublish", "demo", "--version", "latest", "--registry", "nodelete"}},
		{"", []string{"registry", "list", "--json"}},
		{"", []string{"registry", "update", "nodelete", "--reset-unpublish"}},
		{"", []string{"registry", "list", "--json"}},
		{"", []string{"unpublish", "demo", "--version", "first", "--registry", "nodelete", "--forget"}},
		{"", []string{"unpublish", "demo", "--version", "first", "--registry", "good"}},
		{"", []string{"unpublish", "demo", "--version", "first", "--registry", "good"}},
		{"", []string{"registry", "add", "--name", "bad", "--url", bad + "/team"}},
		{"", []string{"publish", "demo", "--registry", "good", "--registry", "bad"}},
		{"", []string{"publish", "demo", "--registry", "good", "--repo", "Not Valid"}},
		{"", []string{"publish", "nosuch"}},
		{"", []string{"publish", "demo", "--version", "nosuch", "--registry", "good"}},
		{"", []string{"project", "publications", "demo"}},
		{"", []string{"registry", "remove", "good", "--force"}},
		{"", []string{"unpublish", "demo", "--version", "latest", "--registry", goodHost}},
		{"", []string{"unpublish", "demo", "--version", "latest", "--registry", goodHost, "--forget"}},
		{"", []string{"project", "publications", "demo"}},
		// A version the API path can't carry is refused alike both ways.
		{"", []string{"publish", "demo", "--version", "", "--registry", "nodelete"}},
		{"", []string{"publish", "demo", "--version", ".", "--registry", "nodelete"}},
		{"", []string{"unpublish", "demo", "--version", "..", "--registry", "nodelete"}},
	}

	hosts := strings.NewReplacer(goodHost, "<good>", strings.TrimPrefix(noDelete, "http://"), "<nodelete>", strings.TrimPrefix(bad, "http://"), "<bad>")

	return runCommands(t, func(s string) string { return normalize(hosts.Replace(s)) }, script)
}

// TestPublicationCommandsRouted: while an app owns the database, publish,
// project publications and unpublish go through its client API, in a
// second process, and print the same output and return the same errors as
// in this process, with the job's log and the exit code.
func TestPublicationCommandsRouted(t *testing.T) {
	// In this process.
	dataDir := setupCLI(t)
	inProcess := runPublicationScript(t, normalizer(dataDir, os.Getenv(setup.EnvProjectsDir)))

	// Through a second process that owns another data directory.
	dataDir = setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	startOwnerHelper(t)

	routed := runPublicationScript(t, normalizer(dataDir, projectsDir))

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d differs:\nin process: %+v\nrouted:     %+v", i, inProcess[i], routed[i])
		}
	}

	// The commands did their work, and the expected errors happened.
	wantErr := map[int]string{
		1: "no registries", 7: "choose one or more with --registry: good, nodelete", 8: "--repo and --tag cannot be used",
		10: "the registry cannot delete published content", 11: "the registry cannot unpublish", 17: "not found",
		19: "the publish to bad failed", 20: `registry "good": publish target 0: invalid reference`, 21: "not found", 22: "not found",
		25: "the publication has no saved registry",
		28: "invalid request: name a version by tag or ID", 29: `not found: no tag or version "." in project demo`,
		30: `not found: no tag or version ".." in project demo`,
	}
	for i, r := range routed {
		if want, ok := wantErr[i]; ok != (r.err != "") || !strings.Contains(r.err, want) {
			t.Errorf("command %d: error %q, want %q", i, r.err, want)
		}
	}

	for _, i := range []int{10, 11, 25} {
		if !strings.Contains(routed[i].err, "--forget'") {
			t.Errorf("command %d: error %q does not name --forget", i, routed[i].err)
		}
	}

	wantContains(t, "publish", routed[3].stdout, "good  published  <good>/team/demo:<version>  sha256:<version>")
	wantContains(t, "publish to two registries", routed[9].stdout, "nodelete  published", "good      published")
	wantContains(t, "publish with a failing registry", routed[19].stdout, "good  published", "bad   failed     <bad>/team/demo:<version>  auth_failed: ")
	wantContains(t, "publish log", routed[3].stderr, "publishing to <good>/team/demo:<version> (good)")
	wantContains(t, "registry list", routed[12].stdout, `"unpublish": "unsupported"`)
	wantContains(t, "registry list after --reset-unpublish", routed[14].stdout, `"unpublish": "unknown"`)
	wantContains(t, "unpublish", routed[16].stderr, "Unpublished version <version>")

	if last := routed[27]; !strings.Contains(last.stdout, "<bad>/team/demo:<version>  failed (auth_failed)") || strings.Contains(last.stdout, "<good>") {
		t.Errorf("the last publications printed %+v, want only the failed one in bad", last)
	}

	// The routed commands never opened this process's database: the helper
	// owns it.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// TestPublicationCommandsRoutedErrorsAreTyped: the publish and unpublish
// errors from the client API match the SDK's errors, as on the in-process
// path.
func TestPublicationCommandsRoutedErrorsAreTyped(t *testing.T) {
	setupCLI(t)
	startOwnerHelper(t)

	url := ociRegistry(t, ociBehaviour{noDeletes: true})
	mustRun(t, "registry", "add", "--name", "nodelete", "--url", url+"/team")
	createDemo(t, "demo")
	mustRun(t, "publish", "demo")

	if _, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "nodelete"); err == nil {
		t.Fatal("unpublish from a registry that refuses deletes succeeded")
	}

	for _, tt := range []struct {
		args []string
		want error
	}{
		{[]string{"unpublish", "demo", "--version", "latest", "--registry", "nodelete"}, registry.ErrUnpublishUnsupported},
		{[]string{"publish", "demo", "--tag", "other"}, registry.ErrAlreadyPublished},
		{[]string{"publish", "demo", "--repo", "Not Valid"}, registry.ErrInvalidReference},
		{[]string{"publish", "demo", "--version", "abc"}, local.ErrInvalidRequest},
		{[]string{"unpublish", "demo", "--version", "nosuch", "--registry", "nodelete"}, local.ErrNotFound},
	} {
		if _, _, err := runCLI(t, tt.args...); !errors.Is(err, tt.want) {
			t.Errorf("%v: error %v, want %v", tt.args, err, tt.want)
		}
	}
}
