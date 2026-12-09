package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// ociBehaviour is how an ociRegistry differs from a registry that takes
// everything.
type ociBehaviour struct {
	// noDeletes refuses every delete as unsupported, as registry:2 with
	// deletes turned off does.
	noDeletes bool
	// denyPush refuses every write with 403 DENIED. To a client with no
	// credentials, which the tests are, that is auth_failed.
	denyPush bool
	// intercept, when set, sees every request first and reports whether
	// it answered it.
	intercept func(w http.ResponseWriter, r *http.Request) bool
}

// ociRegistry is an OCI registry in this process, go-containerregistry's,
// served over plain HTTP on loopback, so the owner helper process reaches
// it too. It returns its URL, http://127.0.0.1:port.
func ociRegistry(t *testing.T, b ociBehaviour) string {
	t.Helper()

	inner := ggcrregistry.New(ggcrregistry.Logger(log.New(io.Discard, "", 0)))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case b.intercept != nil && b.intercept(w, r):
		case b.noDeletes && r.Method == http.MethodDelete:
			writeOCIError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "The operation is unsupported.")
		case b.denyPush && (r.Method == http.MethodPost || r.Method == http.MethodPut || r.Method == http.MethodPatch):
			writeOCIError(w, http.StatusForbidden, "DENIED", "requested access to the resource is denied")
		default:
			inner.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(srv.Close)

	return srv.URL
}

func writeOCIError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = fmt.Fprintf(w, `{"errors": [{"code": %q, "message": %q}]}`, code, message)
}

// manifestExists reports whether the registry at url has a manifest for
// the repository under ref, a tag or a digest.
func manifestExists(t *testing.T, url, repository, ref string) bool {
	t.Helper()

	req, err := http.NewRequestWithContext(t.Context(), http.MethodHead, url+"/v2/"+repository+"/manifests/"+ref, nil)
	if err != nil {
		t.Fatal(err)
	}

	req.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json")

	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}

	resp.Body.Close()

	return resp.StatusCode == http.StatusOK
}

// mustRun runs a command that must succeed and returns its stdout and
// stderr.
func mustRun(t *testing.T, args ...string) (stdout, stderr string) {
	t.Helper()

	stdout, stderr, printed, err := runCLIFull(t, t.Context(), strings.NewReader(""), args...)
	if err != nil {
		t.Fatalf("%v: %v\n%s%s", args, err, stderr, printed)
	}

	return stdout, stderr
}

// listPublications returns what project publications --json prints.
func listPublications(t *testing.T, project string) []api.Publication {
	t.Helper()

	stdout, _ := mustRun(t, "project", "publications", project, "--json")

	var list api.PublicationList
	if err := json.Unmarshal([]byte(stdout), &list); err != nil {
		t.Fatalf("project publications --json wrote %q: %v", stdout, err)
	}

	return list.Publications
}

func wantContains(t *testing.T, what, got string, wants ...string) {
	t.Helper()

	for _, want := range wants {
		if !strings.Contains(got, want) {
			t.Errorf("%s printed %q, want %q", what, got, want)
		}
	}
}

// TestPublishCommandsInProcess runs publish, project publications and
// unpublish with no other owner: each takes the owner lock, calls the SDK
// in this process, waits for its job and releases the lock.
func TestPublishCommandsInProcess(t *testing.T) {
	dataDir := setupCLI(t)
	url := ociRegistry(t, ociBehaviour{})
	host := strings.TrimPrefix(url, "http://")
	mustRun(t, "registry", "add", "--name", "local", "--url", url+"/team")
	p := createDemo(t, "demo", "--tag", "first")
	versionID := *p.LatestVersionID
	short := local.ShortID(versionID)
	ref := host + "/team/demo:" + short

	run := func(args ...string) (string, string) {
		t.Helper()

		stdout, stderr := mustRun(t, args...)

		owner, err := jobs.TryAcquireOwner(dataDir)
		if err != nil {
			t.Fatalf("after %v: %v", args, err)
		}

		if err := owner.Release(); err != nil {
			t.Fatal(err)
		}

		return stdout, stderr
	}

	// With one registry, publish needs no --registry, and publishes latest
	// under the default reference.
	stdout, stderr := run("publish", "demo")
	wantContains(t, "publish", stdout, "local  published  "+ref+"  sha256:")
	wantContains(t, "publish", stderr, fmt.Sprintf("Publishing version %s of project \"demo\" to local", short),
		"publishing to "+ref, fmt.Sprintf("Published version %s of project \"demo\"", short))

	if lines := strings.Split(strings.TrimSpace(stdout), "\n"); len(lines) != 1 {
		t.Errorf("publish to one registry printed %d lines: %q", len(lines), stdout)
	}

	// --version takes a tag, a full ID and a unique prefix. Publishing
	// again under the same reference is allowed.
	for _, v := range []string{"first", versionID, versionID[:8]} {
		stdout, _ := run("publish", "demo", "--version", v)
		wantContains(t, "publish --version "+v, stdout, "local  published  "+ref)
	}

	stdout, _ = run("project", "publications", "demo")
	wantContains(t, "project publications", stdout, "VERSION", "REFERENCE", "STATUS", "DIGEST", short+"  "+ref+"  published  sha256:")

	jsonOut, _ := run("project", "publications", "demo", "--json")

	var raw map[string][]json.RawMessage
	if err := json.Unmarshal([]byte(jsonOut), &raw); err != nil || len(raw["publications"]) != 1 {
		t.Fatalf("project publications --json wrote %q: %v", jsonOut, err)
	}

	wantAPIKeys(t, raw["publications"][0], api.Publication{})

	pubs := listPublications(t, "demo")
	pub := pubs[0]
	if pub.VersionID != versionID || pub.Host != host || pub.Repository != "team/demo" || pub.Tag != short || pub.Status != "published" || pub.JobID == nil {
		t.Fatalf("publication %+v", pub)
	}

	if !manifestExists(t, url, "team/demo", pub.Digest) {
		t.Fatalf("the registry has no manifest %s after publish", pub.Digest)
	}

	_, stderr = run("unpublish", "demo", "--version", "latest", "--registry", "local")
	wantContains(t, "unpublish", stderr, "Unpublishing version "+short+" from "+ref,
		"Unpublished version "+short+": "+host+"/team/demo@"+pub.Digest+" is deleted from the registry")

	if manifestExists(t, url, "team/demo", pub.Digest) {
		t.Fatalf("the manifest %s is still in the registry after unpublish", pub.Digest)
	}

	if pubs := listPublications(t, "demo"); len(pubs) != 0 {
		t.Fatalf("publications after unpublish %+v", pubs)
	}

	if _, stderr := run("project", "publications", "demo"); !strings.Contains(stderr, "No publications") {
		t.Errorf("project publications with none printed %q", stderr)
	}

	// --repo and --tag replace the default; --forget leaves the content in
	// the registry.
	stdout, _ = run("publish", "demo", "--repo", "team/custom", "--tag", "v1")
	wantContains(t, "publish --repo --tag", stdout, "local  published  "+host+"/team/custom:v1")
	custom := listPublications(t, "demo")[0]

	_, stderr = run("unpublish", "demo", "--version", versionID[:8], "--registry", "local", "--forget")
	wantContains(t, "unpublish --forget", stderr, "Forgot the publication of version "+short+" at "+host+"/team/custom:v1",
		"what was published stays in the registry")

	if pubs := listPublications(t, "demo"); len(pubs) != 0 {
		t.Fatalf("publications after --forget %+v", pubs)
	}

	if !manifestExists(t, url, "team/custom", custom.Digest) {
		t.Fatal("--forget deleted the content from the registry")
	}
}

// publish picks the one registry when there is one, and fails with the
// names otherwise; --repo and --tag are refused with several registries.
func TestPublishRegistrySelection(t *testing.T) {
	setupCLI(t)
	url := ociRegistry(t, ociBehaviour{})
	createDemo(t, "demo")

	if _, _, err := runCLI(t, "publish", "demo"); !errors.Is(err, errNoRegistries) {
		t.Fatalf("publish with no registries: %v, want errNoRegistries", err)
	}

	mustRun(t, "registry", "add", "--name", "b", "--url", url+"/other")
	mustRun(t, "registry", "add", "--name", "a", "--url", url+"/team")

	_, _, err := runCLI(t, "publish", "demo")
	if !errors.Is(err, errChooseRegistry) || !strings.Contains(err.Error(), "--registry: a, b") {
		t.Fatalf("publish with two registries: %v, want errChooseRegistry naming a, b", err)
	}

	for _, flag := range []string{"--repo", "--tag"} {
		_, printed, err := runCLI(t, "publish", "demo", "--registry", "a", "--registry", "b", flag, "x")
		if !errors.Is(err, errRefWithSeveralRegistries) || !strings.Contains(printed, "Usage:") {
			t.Errorf("%s with two registries: %v, want errRefWithSeveralRegistries as a usage error", flag, err)
		}
	}

	if _, _, err := runCLI(t, "publish", "demo", "--registry", "nosuch"); !errors.Is(err, registry.ErrNotFound) {
		t.Errorf("publish to a missing registry: %v, want registry.ErrNotFound", err)
	}

	stdout, _ := mustRun(t, "publish", "demo", "--registry", "b", "--registry", "a")
	lines := strings.Split(strings.TrimSpace(stdout), "\n")
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "b  published  ") || !strings.Contains(lines[0], "/other/demo:") ||
		!strings.HasPrefix(lines[1], "a  published  ") || !strings.Contains(lines[1], "/team/demo:") {
		t.Fatalf("publish to two registries printed %q, want one line each, in the order given", stdout)
	}
}

// publish prints every registry's result and fails when any registry
// failed, while the others are published.
func TestPublishExitCodeWhenARegistryFails(t *testing.T) {
	setupCLI(t)
	mustRun(t, "registry", "add", "--name", "good", "--url", ociRegistry(t, ociBehaviour{})+"/team")
	mustRun(t, "registry", "add", "--name", "bad", "--url", ociRegistry(t, ociBehaviour{denyPush: true})+"/team")
	createDemo(t, "demo")

	stdout, _, err := runCLI(t, "publish", "demo", "--registry", "good", "--registry", "bad")
	if err == nil || !strings.Contains(err.Error(), "publish failed: the publish to bad failed") {
		t.Fatalf("publish with a failing registry: %v, want it to fail naming bad", err)
	}

	var exitErr *ExitError
	if errors.As(err, &exitErr) {
		t.Fatalf("publish failed with exit code %d, want 1", exitErr.Code)
	}

	wantContains(t, "publish", stdout, "good  published  ", "bad   failed     ", "auth_failed: ")

	pubs := listPublications(t, "demo")
	if len(pubs) != 2 {
		t.Fatalf("publications %+v", pubs)
	}

	for _, p := range pubs {
		if p.Status == "failed" && p.ErrorCode != registry.CodeAuthFailed || p.Status == "published" && p.Digest == "" {
			t.Errorf("publication %+v", p)
		}
	}

	if _, _, err := runCLI(t, "publish", "demo", "--registry", "good"); err != nil {
		t.Errorf("publish to the good registry alone: %v", err)
	}
}

// An unpublish the registry refuses as unsupported fails with a message
// that names --forget, the next one is refused without asking the
// registry, and registry update --reset-unpublish lets it ask again.
func TestUnpublishUnsupported(t *testing.T) {
	setupCLI(t)
	url := ociRegistry(t, ociBehaviour{noDeletes: true})
	mustRun(t, "registry", "add", "--name", "nodelete", "--url", url+"/team")
	createDemo(t, "demo")
	mustRun(t, "publish", "demo")
	pub := listPublications(t, "demo")[0]
	forget := "to drop the record and leave the published content in the registry, run 'nebi unpublish demo --version latest --registry nodelete --forget'"

	_, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "nodelete")
	if err == nil || !strings.Contains(err.Error(), "the registry cannot delete published content") || !strings.Contains(err.Error(), forget) {
		t.Fatalf("unpublish refused by the registry: %v, want a message naming --forget", err)
	}

	if got := listPublications(t, "demo"); len(got) != 1 || got[0].Status != "published" || got[0].ErrorCode != registry.CodeUnpublishUnsupported {
		t.Fatalf("publications after the refusal %+v", got)
	}

	if got := findListed(t, listRegistries(t), "nodelete"); got.Unpublish != string(registry.Unsupported) {
		t.Fatalf("registry after the refusal %+v, want unpublish unsupported", got)
	}

	_, _, err = runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "nodelete")
	if !errors.Is(err, registry.ErrUnpublishUnsupported) || !strings.Contains(err.Error(), forget) {
		t.Fatalf("unpublish from an unsupported registry: %v, want ErrUnpublishUnsupported naming --forget", err)
	}

	mustRun(t, "registry", "update", "nodelete", "--reset-unpublish")

	if got := findListed(t, listRegistries(t), "nodelete"); got.Unpublish != string(registry.Unknown) {
		t.Fatalf("registry after --reset-unpublish %+v, want unpublish unknown", got)
	}

	if _, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "nodelete"); errors.Is(err, registry.ErrUnpublishUnsupported) {
		t.Fatalf("unpublish after --reset-unpublish was refused without asking the registry: %v", err)
	}

	mustRun(t, "unpublish", "demo", "--version", "latest", "--registry", "nodelete", "--forget")

	if got := listPublications(t, "demo"); len(got) != 0 {
		t.Fatalf("publications after --forget %+v", got)
	}

	if !manifestExists(t, url, "team/demo", pub.Digest) {
		t.Fatal("the content is gone from the registry")
	}
}

// A publication whose registry was removed is named by its host. Unpublish
// is refused with a message that names --forget, and --forget drops it.
func TestUnpublishAfterRegistryRemoved(t *testing.T) {
	setupCLI(t)
	url := ociRegistry(t, ociBehaviour{})
	host := strings.TrimPrefix(url, "http://")
	mustRun(t, "registry", "add", "--name", "local", "--url", url+"/team")
	createDemo(t, "demo")
	mustRun(t, "publish", "demo")
	mustRun(t, "registry", "remove", "local", "--force")

	if _, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", "local"); !errors.Is(err, registry.ErrNotFound) {
		t.Fatalf("unpublish from a removed registry by name: %v, want registry.ErrNotFound", err)
	}

	_, _, err := runCLI(t, "unpublish", "demo", "--version", "latest", "--registry", host)
	if !errors.Is(err, registry.ErrRegistryRemoved) || !strings.Contains(err.Error(), "--forget") {
		t.Fatalf("unpublish from a removed registry by host: %v, want ErrRegistryRemoved naming --forget", err)
	}

	stdout, _ := mustRun(t, "project", "publications", "demo")
	wantContains(t, "project publications", stdout, host+"/team/demo:")

	mustRun(t, "unpublish", "demo", "--version", "latest", "--registry", host, "--forget")

	if got := listPublications(t, "demo"); len(got) != 0 {
		t.Fatalf("publications after --forget %+v", got)
	}
}

func TestPublishCommandErrors(t *testing.T) {
	setupCLI(t)
	mustRun(t, "registry", "add", "--name", "local", "--url", ociRegistry(t, ociBehaviour{})+"/team")
	p := createDemo(t, "demo")
	createDemo(t, "other")
	mustRun(t, "publish", "other", "--repo", "team/taken", "--tag", "t")

	for _, tt := range []struct {
		name string
		args []string
		want error
		text string
	}{
		{"publish a missing project", []string{"publish", "nosuch"}, local.ErrNotFound, ""},
		{"publish a bad project name", []string{"publish", "Not Valid"}, local.ErrInvalidName, ""},
		{"publish a missing version", []string{"publish", "demo", "--version", "nosuch"}, local.ErrNotFound, ""},
		{"publish a short prefix", []string{"publish", "demo", "--version", (*p.LatestVersionID)[:3]}, local.ErrInvalidRequest, ""},
		{"publish a bad repository", []string{"publish", "demo", "--repo", "Not Valid"}, registry.ErrInvalidReference, `registry "local": `},
		{"publish a taken reference", []string{"publish", "demo", "--repo", "team/taken", "--tag", "t"}, registry.ErrReferenceTaken, `registry "local": `},
		{"unpublish a version not published", []string{"unpublish", "demo", "--version", "latest", "--registry", "local"}, registry.ErrNotFound, "publication of version"},
		{"unpublish from a missing registry", []string{"unpublish", "demo", "--version", "latest", "--registry", "nosuch"}, registry.ErrNotFound, `registry "nosuch" not found`},
		{"unpublish a missing version", []string{"unpublish", "demo", "--version", "nosuch", "--registry", "local"}, local.ErrNotFound, ""},
		{"publications of a missing project", []string{"project", "publications", "nosuch"}, local.ErrNotFound, ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := runCLI(t, tt.args...)
			if !errors.Is(err, tt.want) || !strings.Contains(err.Error(), tt.text) {
				t.Fatalf("error %v, want %v with %q", err, tt.want, tt.text)
			}

			// The error names the command once, then the cause.
			want := tt.args[0] + " failed: "
			if tt.args[0] == "project" {
				want = "project publications failed: "
			}

			if !strings.HasPrefix(err.Error(), want) {
				t.Errorf("error %q, want it to start with %q", err, want)
			}
		})
	}

	mustRun(t, "publish", "demo")
	if _, _, err := runCLI(t, "publish", "demo", "--tag", "other"); !errors.Is(err, registry.ErrAlreadyPublished) {
		t.Errorf("publish under another reference: %v, want ErrAlreadyPublished", err)
	}

	// Usage errors, found before the lock is taken.
	for name, args := range map[string][]string{
		"unpublish with no version":  {"unpublish", "demo", "--registry", "local"},
		"unpublish with no registry": {"unpublish", "demo", "--version", "latest"},
		"publish two projects":       {"publish", "demo", "other"},
	} {
		t.Run(name, func(t *testing.T) {
			if _, printed, err := runCLI(t, args...); err == nil || !strings.Contains(printed, "Usage:") {
				t.Fatalf("%v: %v, want a usage error", args, err)
			}
		})
	}
}

// Without a project, the commands act on the project whose directory
// holds the current directory.
func TestPublishProjectFromWorkingDirectory(t *testing.T) {
	setupCLI(t)
	mustRun(t, "registry", "add", "--name", "local", "--url", ociRegistry(t, ociBehaviour{})+"/team")
	p := createDemo(t, "demo")
	createDemo(t, "other")

	sub := filepath.Join(p.Path, "src", "pkg")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}

	t.Chdir(sub)

	stdout, _ := mustRun(t, "publish")
	wantContains(t, "publish", stdout, "/team/demo:")

	stdout, _ = mustRun(t, "project", "publications")
	wantContains(t, "project publications", stdout, "/team/demo:")
	mustRun(t, "unpublish", "--version", "latest", "--registry", "local")

	t.Chdir(t.TempDir())

	if _, _, err := runCLI(t, "publish"); !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), "name the project") {
		t.Fatalf("publish outside a project: %v, want local.ErrNotFound asking for the project", err)
	}
}

// The help of unpublish says what it deletes, and that it does not ask.
func TestUnpublishHelp(t *testing.T) {
	stdout, printed, err := runCLI(t, "unpublish", "--help")
	if err != nil {
		t.Fatal(err)
	}

	wantContains(t, "unpublish --help", stdout+printed, "deletes the published content from the registry by its digest",
		"every tag on that content", "every pull by its digest stop working", "does not ask for\nconfirmation", "--forget")
}

// Every publish and unpublish error code the server can return matches
// its SDK error on the routed path.
func TestCodeErrorsCoverPublicationCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeNotFound: registry.ErrNotFound, api.CodeAmbiguousVersion: local.ErrAmbiguousVersion,
		api.CodeInvalidRequest: local.ErrInvalidRequest, api.CodeInvalidTarget: registry.ErrInvalidTarget,
		api.CodeInvalidReference: registry.ErrInvalidReference, api.CodeReferenceTaken: registry.ErrReferenceTaken,
		api.CodeAlreadyPublished: registry.ErrAlreadyPublished, api.CodeNotPublished: registry.ErrNotPublished,
		api.CodeRegistryRemoved: registry.ErrRegistryRemoved, api.CodeUnpublishUnsupported: registry.ErrUnpublishUnsupported,
		api.CodeProjectBusy: local.ErrProjectBusy,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}
}

// withTargetRegistry names the registry of the refused target from either
// path's error, and leaves an error about no one target as it is.
func TestWithTargetRegistry(t *testing.T) {
	regs := []api.Registry{{Name: "a"}, {Name: "b"}}

	for _, err := range []error{
		&registry.TargetError{Index: 1, Err: registry.ErrInvalidReference},
		&APIError{Code: api.CodeInvalidReference, Message: "publish target 1: invalid", Details: map[string]any{"target": float64(1)}},
	} {
		if got := withTargetRegistry(err, regs); !strings.HasPrefix(got.Error(), `registry "b": `) || !errors.Is(got, registry.ErrInvalidReference) {
			t.Errorf("withTargetRegistry(%v) = %v", err, got)
		}
	}

	for _, err := range []error{registry.ErrInvalidTarget, &APIError{Code: api.CodeInvalidTarget, Details: map[string]any{}}} {
		if got := withTargetRegistry(err, regs); got != err {
			t.Errorf("withTargetRegistry(%v) = %v, want it unchanged", err, got)
		}
	}
}

// Ctrl-C during an in-process publish cancels the job, and the command
// still prints what each registry ended as: the registry that finished
// before it stays published.
func TestPublishInterrupted(t *testing.T) {
	setupCLI(t)
	mustRun(t, "registry", "add", "--name", "good", "--url", ociRegistry(t, ociBehaviour{})+"/team")

	// The slow registry holds every push until the client gives up.
	started := make(chan struct{})
	var once sync.Once
	slow := ociRegistry(t, ociBehaviour{intercept: func(_ http.ResponseWriter, r *http.Request) bool {
		if r.Method == http.MethodPost {
			once.Do(func() { close(started) })
			<-r.Context().Done()

			return true
		}

		return false
	}})
	mustRun(t, "registry", "add", "--name", "slow", "--url", slow+"/team")
	createDemo(t, "demo")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()

	go func() {
		<-started
		cancel()
	}()

	stdout, _, _, err := runCLIFull(t, ctx, strings.NewReader(""), "publish", "demo", "--registry", "good", "--registry", "slow")
	if err == nil || !strings.Contains(err.Error(), "the publish job was cancelled") {
		t.Fatalf("interrupted publish: %v, want it to say the job was cancelled", err)
	}

	wantContains(t, "interrupted publish", stdout, "good  published  ", "slow  failed     ", "cancelled: ")
}

// A publish again that fails leaves the publication published, and the
// command still reports the registry as failed.
func TestPublishAgainFails(t *testing.T) {
	setupCLI(t)

	var refuse atomic.Bool
	url := ociRegistry(t, ociBehaviour{intercept: func(w http.ResponseWriter, _ *http.Request) bool {
		if refuse.Load() {
			writeOCIError(w, http.StatusForbidden, "DENIED", "requested access to the resource is denied")
		}

		return refuse.Load()
	}})
	mustRun(t, "registry", "add", "--name", "good", "--url", url+"/team")
	createDemo(t, "demo")
	mustRun(t, "publish", "demo")
	first := listPublications(t, "demo")

	refuse.Store(true)

	stdout, _, err := runCLI(t, "publish", "demo")
	if err == nil || !strings.Contains(err.Error(), "publish failed: the publish to good failed") {
		t.Fatalf("publish again against a refusing registry: %v, want it to fail naming good", err)
	}

	wantContains(t, "publish again", stdout, "good  failed  ", "auth_failed: ", "still published as "+first[0].Digest)

	pubs := listPublications(t, "demo")
	if len(pubs) != 1 || pubs[0].Status != "published" || pubs[0].Digest != first[0].Digest || pubs[0].ErrorCode != registry.CodeAuthFailed {
		t.Fatalf("publications %+v, want the first one kept with auth_failed", pubs)
	}
}

// TestShellWord: a word that a POSIX shell would split or expand comes back
// single-quoted, so a pasted hint runs with the word as it is, $ and
// backquotes included.
func TestShellWord(t *testing.T) {
	for in, want := range map[string]string{
		"ghcr":      "ghcr",
		"":          "''",
		"no$del":    "'no$del'",
		"a`id`":     "'a`id`'",
		"two words": "'two words'",
		"it's":      `'it'\''s'`,
	} {
		got := shellWord(in)
		if got != want {
			t.Errorf("shellWord(%q) = %s, want %s", in, got, want)
		}
		out, err := exec.Command("sh", "-c", "printf %s "+got).Output()
		if err != nil || string(out) != in {
			t.Errorf("sh read shellWord(%q) as %q (%v)", in, out, err)
		}
	}
}
