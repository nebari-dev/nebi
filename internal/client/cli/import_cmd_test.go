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
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// bundleRegistry is an OCI registry process for the import and browse
// commands: go-containerregistry's registry, served over plain HTTP on
// loopback, so the commands reach it from this process and from the owner
// helper alike. In front of it, an adapter pages the catalog and the tag
// listings with a Link header, as registry:2 does and the SDK needs to
// read more than one page, and adds what the tests switch on.
type bundleRegistry struct {
	srv   *httptest.Server
	inner http.Handler
	host  string

	mu sync.Mutex
	// user and pass, when set, are the credentials every request for a
	// repository under private/ needs.
	user, pass string
	// noCatalog answers the catalog with 404, as a registry that does not
	// list its repositories does.
	noCatalog bool
	// extraRepos are listed in the catalog besides the repositories that
	// exist.
	extraRepos []string
	// missingBlobs answers 404 to these blobs, by digest, as a registry
	// that lost a blob its manifest lists does.
	missingBlobs map[string]bool
	requests     int
}

func newBundleRegistry(t *testing.T) *bundleRegistry {
	t.Helper()

	r := &bundleRegistry{
		inner:        ggcrregistry.New(ggcrregistry.Logger(log.New(io.Discard, "", 0))),
		missingBlobs: map[string]bool{},
	}
	r.srv = httptest.NewServer(r)
	t.Cleanup(r.srv.Close)
	r.host = strings.TrimPrefix(r.srv.URL, "http://")

	return r
}

// requestCount returns how many requests the registry has received.
func (r *bundleRegistry) requestCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()

	return r.requests
}

func (r *bundleRegistry) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.requests++
	user, pass, noCatalog := r.user, r.pass, r.noCatalog
	extra := append([]string(nil), r.extraRepos...)
	missing := r.missingBlobs[req.URL.Path[strings.LastIndex(req.URL.Path, "/")+1:]]
	r.mu.Unlock()

	path := req.URL.Path
	if user != "" && strings.HasPrefix(path, "/v2/private/") {
		if u, p, ok := req.BasicAuth(); !ok || u != user || p != pass {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			registryError(w, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")

			return
		}
	}

	switch {
	case path == "/v2/_catalog" && noCatalog:
		registryError(w, http.StatusNotFound, "UNSUPPORTED", "no catalog")
	case path == "/v2/_catalog":
		var body struct {
			Repositories []string `json:"repositories"`
		}
		r.innerJSON(http.MethodGet, "/v2/_catalog?n=100000", &body)
		page(w, req, "repositories", append(body.Repositories, extra...), nil)
	case strings.HasSuffix(path, "/tags/list"):
		var body struct {
			Name string   `json:"name"`
			Tags []string `json:"tags"`
		}
		if status := r.innerJSON(http.MethodGet, path, &body); status != http.StatusOK {
			registryError(w, status, "NAME_UNKNOWN", "repository name not known to registry")

			return
		}
		page(w, req, "tags", body.Tags, map[string]any{"name": body.Name})
	case strings.Contains(path, "/blobs/") && missing:
		registryError(w, http.StatusNotFound, "BLOB_UNKNOWN", "blob unknown to registry")
	default:
		r.inner.ServeHTTP(w, req)
	}
}

// innerJSON sends a request to the registry behind the adapter and decodes
// its JSON answer into out. It returns the answer's status.
func (r *bundleRegistry) innerJSON(method, target string, out any) int {
	rec := httptest.NewRecorder()
	r.inner.ServeHTTP(rec, httptest.NewRequest(method, target, nil))

	if rec.Code == http.StatusOK {
		_ = json.Unmarshal(rec.Body.Bytes(), out)
	}

	return rec.Code
}

// page answers a listing request with the names after its last parameter,
// at most n of them, and a Link to the next page when there are more.
func page(w http.ResponseWriter, req *http.Request, key string, names []string, fields map[string]any) {
	sort.Strings(names)

	q := req.URL.Query()
	if last := q.Get("last"); last != "" {
		i := sort.SearchStrings(names, last)
		for i < len(names) && names[i] <= last {
			i++
		}
		names = names[i:]
	}

	if n, err := strconv.Atoi(q.Get("n")); err == nil && n < len(names) {
		names = names[:n]
		next := url.Values{"last": {names[n-1]}, "n": {strconv.Itoa(n)}}
		w.Header().Set("Link", fmt.Sprintf(`<%s?%s>; rel="next"`, req.URL.Path, next.Encode()))
	}

	body := map[string]any{key: names}
	for k, v := range fields {
		body[k] = v
	}

	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(body)
}

func registryError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"errors": []map[string]string{{"code": code, "message": message}}})
}

// importBundle is a bundle whose pixi.toml describes a workspace called
// name. Its lock is unique to name, so a blob made missing for one bundle
// is not one another bundle shares.
func importBundle(name string) registry.Bundle {
	manifest := fmt.Sprintf("[workspace]\nname = %q\ndescription = \"the %s environment\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\", \"osx-arm64\"]\n", name, name)

	return registry.Bundle{Manifest: []byte(manifest), Lock: []byte("version: 6\n# " + name + "\n")}
}

// push publishes b to repository:tag, with the registry's credentials for
// a private repository.
func (r *bundleRegistry) push(t *testing.T, repository, tag string, b registry.Bundle) *registry.Object {
	t.Helper()

	cfg := registry.RegistryConfig{Kind: registry.KindOCI, Host: r.host, PlainHTTP: true}
	if strings.HasPrefix(repository, "private/") {
		cfg.Username, cfg.Secret = r.user, r.pass
	}

	reg, err := registry.NewRegistry(cfg)
	if err != nil {
		t.Fatal(err)
	}

	obj, err := reg.Put(context.Background(), repository, tag, b, io.Discard)
	if err != nil {
		t.Fatalf("Put %s:%s: %v", repository, tag, err)
	}

	return obj
}

// tagMany gives the object repository:tag n more tags, t0000 and on.
func (r *bundleRegistry) tagMany(t *testing.T, repository, tag string, n int) {
	t.Helper()

	get := httptest.NewRequest(http.MethodGet, "/v2/"+repository+"/manifests/"+tag, nil)
	get.Header.Set("Accept", "application/vnd.oci.image.manifest.v1+json")
	rec := httptest.NewRecorder()
	r.inner.ServeHTTP(rec, get)

	if rec.Code != http.StatusOK {
		t.Fatalf("GET manifest %s:%s: %d", repository, tag, rec.Code)
	}

	manifest, mediaType := rec.Body.Bytes(), rec.Header().Get("Content-Type")
	for i := range n {
		put := httptest.NewRequest(http.MethodPut, fmt.Sprintf("/v2/%s/manifests/t%04d", repository, i), strings.NewReader(string(manifest)))
		put.Header.Set("Content-Type", mediaType)
		rec := httptest.NewRecorder()
		r.inner.ServeHTTP(rec, put)

		if rec.Code != http.StatusCreated {
			t.Fatalf("PUT tag %d: %d %s", i, rec.Code, rec.Body)
		}
	}
}

// importRegistries are the registries the import tests read from.
type importRegistries struct {
	// main holds team/env:v1, team/corrupt:v1 (its pixi.lock blob is
	// missing), team/not-bundle:v1 (its pixi.toml does not parse) and
	// private/env:v1, which needs the credentials user:pass.
	main *bundleRegistry
	// bulk lists 1,001 repositories under bulk/, and bulk/many has 1,001
	// tags.
	bulk *bundleRegistry
	// noCatalog does not list its repositories; it holds team/env:v1.
	noCatalog *bundleRegistry

	digest string
	bundle registry.Bundle
}

const (
	privateUser   = "octocat"
	privateSecret = "s3cret-token-5d1e"
)

func newImportRegistries(t *testing.T) *importRegistries {
	t.Helper()

	r := &importRegistries{main: newBundleRegistry(t), bulk: newBundleRegistry(t), noCatalog: newBundleRegistry(t)}
	r.main.user, r.main.pass = privateUser, privateSecret
	r.bundle = importBundle("upstream")

	r.digest = r.main.push(t, "team/env", "v1", r.bundle).ID
	r.main.push(t, "private/env", "v1", importBundle("private"))
	corrupt := r.main.push(t, "team/corrupt", "v1", importBundle("corrupt"))
	r.main.missingBlobs["sha256:"+corrupt.LockSHA256] = true
	r.main.push(t, "team/not-bundle", "v1", registry.Bundle{Manifest: []byte("this is [[[ not toml"), Lock: []byte("version: 6\n# not a bundle\n")})

	r.bulk.push(t, "bulk/many", "v1", importBundle("many"))
	r.bulk.tagMany(t, "bulk/many", "v1", 1000)
	for i := range 1000 {
		r.bulk.extraRepos = append(r.bulk.extraRepos, fmt.Sprintf("bulk/r%04d", i))
	}

	r.noCatalog.noCatalog = true
	r.noCatalog.push(t, "team/env", "v1", importBundle("uncatalogued"))

	return r
}

// importScript is the script the import tests run, in this process and
// routed. given is the directory --path names; it is under the projects
// directory, so the normalizer replaces it.
func (r *importRegistries) importScript(given string) []scriptCommand {
	main, bulk, noCat := r.main.host, r.bulk.host, r.noCatalog.host

	return []scriptCommand{
		{"", []string{"registry", "add", "--name", "team", "--url", "http://" + main + "/team"}},
		{privateSecret + "\n", []string{"registry", "add", "--name", "private", "--url", "http://" + main + "/private", "--username", privateUser, "--password-stdin"}},
		{"", []string{"registry", "add", "--name", "bulk", "--url", "http://" + bulk + "/bulk"}},
		{"", []string{"registry", "add", "--name", "nocat", "--url", "http://" + noCat}},
		// 4: a full reference.
		{"", []string{"import", main + "/team/env:v1", "--name", "alpha"}},
		// 5: a short reference with --registry, and --path.
		{"", []string{"import", "env:v1", "--registry", "team", "--name", "beta", "--path", given}},
		// 6: a digest.
		{"", []string{"import", main + "/team/env@" + r.digest, "--name", "gamma"}},
		// 7: a private repository, with the stored credentials, and --install.
		{"", []string{"import", main + "/private/env:v1", "--name", "delta", "--install"}},
		// 8 to 14: errors.
		{"", []string{"import", main + "/team/env:v1", "--name", "alpha"}},
		{"", []string{"import", main + "/team/corrupt:v1", "--name", "broken"}},
		{"", []string{"import", main + "/other/env:v1", "--name", "x"}},
		{"", []string{"import", main + "/team/nosuch:v1", "--name", "x"}},
		{"", []string{"import", main + "/team/not-bundle:v1", "--name", "x"}},
		{"", []string{"import", "env:v1", "--name", "x"}},
		{"", []string{"import", "env:v1", "--registry", "nosuch", "--name", "x"}},
		// 15
		{"", []string{"project", "list"}},
		// 16 to 21: browse.
		{"", []string{"registry", "browse", "team"}},
		{"", []string{"registry", "browse", "team", "--json"}},
		{"", []string{"registry", "browse", "team", "team/env"}},
		{"", []string{"registry", "browse", "team", "team/env", "--json"}},
		{"", []string{"registry", "browse", "private", "private/env"}},
		{"", []string{"registry", "browse", "team", "team/nosuch"}},
		// 22 to 26: truncated listings, a registry with no catalog, and an
		// unknown registry.
		{"", []string{"registry", "browse", "bulk"}},
		{"", []string{"registry", "browse", "bulk", "bulk/many"}},
		{"", []string{"registry", "browse", "nocat"}},
		{"", []string{"registry", "browse", "nocat", "team/env"}},
		{"", []string{"registry", "browse", "nosuch"}},
	}
}

// TestImportCommandsRouted runs import and registry browse with no other
// owner, where each command takes the owner lock and calls the SDK in this
// process, and while an app owns the database, where each goes through its
// client API in a second process. Both print the same output and return
// the same errors.
func TestImportCommandsRouted(t *testing.T) {
	regs := newImportRegistries(t)

	// In this process.
	dataDir := setupCLI(t)
	projectsDir := os.Getenv(setup.EnvProjectsDir)
	script := regs.importScript(filepath.Join(projectsDir, "given", "beta"))
	inProcess := runCommands(t, importNormalizer(t, dataDir, projectsDir), script)
	checkImported(t, regs, projectsDir)

	// Each command released the lock when it ended.
	owner, err := jobs.TryAcquireOwner(dataDir)
	if err != nil {
		t.Fatalf("the owner lock after the commands: %v", err)
	}
	_ = owner.Release()

	// Through a second process that owns another data directory.
	dataDir = setupCLI(t)
	projectsDir = os.Getenv(setup.EnvProjectsDir)
	startOwnerHelper(t)

	routed := runCommands(t, importNormalizer(t, dataDir, projectsDir), regs.importScript(filepath.Join(projectsDir, "given", "beta")))
	checkImported(t, regs, projectsDir)

	for i := range inProcess {
		if inProcess[i] != routed[i] {
			t.Errorf("command %d %v differs:\nin process: %+v\nrouted:     %+v", i, script[i].args, inProcess[i], routed[i])
		}
	}

	wantErr := map[int]string{
		8:  "name is already taken",
		9:  "the import job failed",
		10: "several registries match the reference",
		11: "reference not found",
		12: "not a nebi bundle",
		13: "the reference has no host",
		14: "not found",
		21: "reference not found",
		24: "does not list repositories",
		26: "not found",
	}
	for i, r := range routed {
		if want, ok := wantErr[i]; ok != (r.err != "") || !strings.Contains(r.err, want) {
			t.Errorf("command %d %v: error %q, want %q", i, script[i].args, r.err, want)
		}

		for _, out := range []string{r.stdout, r.stderr, r.err} {
			if strings.Contains(out, privateSecret) {
				t.Errorf("command %d %v printed the secret: %q", i, script[i].args, out)
			}
		}
	}

	for i, want := range map[int]string{
		4: `Imported project "alpha" at <projects>/alpha`,
		5: `Imported project "beta" at <projects>/given/beta`,
		6: `Imported project "gamma" at <projects>/gamma`,
		7: `Imported and installed project "delta" at <projects>/delta`,
	} {
		if !strings.Contains(routed[i].stderr, want) {
			t.Errorf("command %d %v printed %q, want %q", i, script[i].args, routed[i].stderr, want)
		}
	}

	for i, want := range map[int]string{
		9:  "no project was created",
		10: `registries "private", "team"; name one with --registry <name>`,
		24: "nebi registry browse nocat <repository>",
	} {
		if !strings.Contains(routed[i].err, want) {
			t.Errorf("command %d %v: error %q, want %q", i, script[i].args, routed[i].err, want)
		}
	}

	// The project list has the four imports and not the failed one.
	for _, name := range []string{"alpha", "beta", "gamma", "delta"} {
		if !strings.Contains(routed[15].stdout, name+" ") {
			t.Errorf("project list %q lacks %s", routed[15].stdout, name)
		}
	}
	if strings.Contains(routed[15].stdout, "broken") {
		t.Errorf("project list %q has the failed import", routed[15].stdout)
	}

	// Browse lists what is there, whole repository names with slashes
	// included, and only says a listing is cut when it is.
	if got := routed[16].stdout; got != "REPOSITORY\nteam/corrupt\nteam/env\nteam/not-bundle\n" {
		t.Errorf("browse team printed %q", got)
	}
	if lines := strings.Split(routed[18].stdout, "\n"); len(lines) != 3 || strings.Join(strings.Fields(lines[0]), " ") != "TAG DIGEST" ||
		strings.Join(strings.Fields(lines[1]), " ") != "v1 "+regs.normalizedDigest() {
		t.Errorf("browse team team/env printed %q", routed[18].stdout)
	}
	for _, i := range []int{16, 17, 18, 19, 20, 25} {
		if strings.Contains(routed[i].stderr, "Only the first") {
			t.Errorf("command %d %v printed a truncation notice: %q", i, script[i].args, routed[i].stderr)
		}
	}
	for i, what := range map[int]string{22: "repositories", 23: "tags"} {
		lines := strings.Count(routed[i].stdout, "\n")
		want := fmt.Sprintf("Only the first 1000 %s are shown. Import any other with 'nebi import <reference> --name <name>'.\n", what)
		if lines != 1001 || routed[i].stderr != want {
			t.Errorf("command %d %v printed %d lines and %q, want 1000 entries with the header and %q", i, script[i].args, lines, routed[i].stderr, want)
		}
	}

	var repos api.RepositoryList
	if err := json.Unmarshal([]byte(routed[17].stdout), &repos); err != nil || len(repos.Repositories) != 3 || repos.Truncated {
		t.Errorf("browse --json printed %q (%v), want 3 repositories, not truncated", routed[17].stdout, err)
	}
	var tags api.TagList
	if err := json.Unmarshal([]byte(routed[19].stdout), &tags); err != nil || len(tags.Tags) != 1 || tags.Tags[0].Name != "v1" {
		t.Errorf("browse --json of tags printed %q (%v), want v1", routed[19].stdout, err)
	}

	// The routed commands never opened this process's database: the helper
	// owns it.
	if _, err := jobs.TryAcquireOwner(dataDir); !errors.Is(err, jobs.ErrOwnerLockHeld) {
		t.Fatalf("the helper must still own %s: %v", dataDir, err)
	}
}

// importNormalizer is normalizer, which also replaces the projects
// directory with its symlinks resolved, as the SDK records a project's
// path (/private/var for /var on macOS).
func importNormalizer(t *testing.T, dataDir, projectsDir string) func(string) string {
	t.Helper()

	resolved, err := filepath.EvalSymlinks(projectsDir)
	if err != nil {
		t.Fatal(err)
	}

	normalize := normalizer(dataDir, projectsDir)

	return func(s string) string {
		return normalize(strings.ReplaceAll(s, resolved, projectsDir))
	}
}

// normalizedDigest is the digest of team/env:v1 as the normalizer prints
// it.
func (r *importRegistries) normalizedDigest() string {
	return shortVersionPattern.ReplaceAllString(r.digest, "<version>")
}

// checkImported checks the files of the projects the script imported: the
// bundle's pixi.toml byte for byte, under the name the user gave, and
// nothing left of the import that failed.
func checkImported(t *testing.T, regs *importRegistries, projectsDir string) {
	t.Helper()

	for _, dir := range []string{"alpha", filepath.Join("given", "beta"), "gamma"} {
		data, err := os.ReadFile(filepath.Join(projectsDir, dir, artifact.ManifestFile))
		if err != nil || string(data) != string(regs.bundle.Manifest) {
			t.Errorf("%s/pixi.toml is %q (%v), want the bundle's", dir, data, err)
		}
	}

	if _, err := os.Stat(filepath.Join(projectsDir, "broken")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the directory of the failed import: %v, want none", err)
	}
}

// TestImportRequiresName: without --name, or with an invalid one, import
// fails before it contacts the registry or opens the database.
func TestImportRequiresName(t *testing.T) {
	regs := &importRegistries{main: newBundleRegistry(t)}
	ref := regs.main.host + "/team/env:v1"

	for _, tt := range []struct {
		name string
		args []string
		want string
	}{
		{"no name", []string{"import", ref}, `required flag(s) "name" not set`},
		{"empty name", []string{"import", ref, "--name", ""}, "invalid project name"},
		{"invalid name", []string{"import", ref, "--name", "Not Valid"}, "invalid project name"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			dataDir := setupCLI(t)
			before := regs.main.requestCount()

			_, _, err := runCLI(t, tt.args...)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("error %v, want %q", err, tt.want)
			}

			if n := regs.main.requestCount() - before; n != 0 {
				t.Errorf("the registry got %d requests", n)
			}

			if _, err := os.Stat(filepath.Join(dataDir, setup.DatabaseFile)); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the command opened the database: %v", err)
			}
		})
	}
}

// TestImportInstallFails: an install that fails after the version is
// recorded keeps the project, in install_failed, and the error says so.
func TestImportInstallFails(t *testing.T) {
	regs := &importRegistries{main: newBundleRegistry(t)}
	regs.main.push(t, "team/env", "v1", importBundle("upstream"))

	setupCLI(t)
	newPixiRunner = func(context.Context, string) (local.PixiRunner, error) {
		return failingPixi{installErr: errors.New("disk is full")}, nil
	}

	if _, _, err := runCLI(t, "registry", "add", "--name", "team", "--url", "http://"+regs.main.host+"/team"); err != nil {
		t.Fatal(err)
	}

	_, _, err := runCLI(t, "import", regs.main.host+"/team/env:v1", "--name", "demo", "--install")
	if err == nil {
		t.Fatal("want an error")
	}

	for _, want := range []string{"import failed: ", "disk is full", `project "demo" is imported with version `, "not installed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q, want it to contain %q", err, want)
		}
	}

	stdout, _, err := runCLI(t, "project", "show", "demo", "--json")
	if err != nil {
		t.Fatal(err)
	}

	var shown api.ProjectDetail
	if err := json.Unmarshal([]byte(stdout), &shown); err != nil {
		t.Fatal(err)
	}

	if shown.State != string(local.StateInstallFailed) || shown.VersionCount != 1 {
		t.Errorf("project is %s with %d versions, want install_failed with 1", shown.State, shown.VersionCount)
	}
}

// TestImportCommandsRoutedErrorsAreTyped: the errors of import and browse
// from the client API match the SDK's errors, as on the in-process path.
func TestImportCommandsRoutedErrorsAreTyped(t *testing.T) {
	regs := newImportRegistries(t)
	main := regs.main.host

	setupCLI(t)
	startOwnerHelper(t)

	for _, args := range [][]string{
		{"registry", "add", "--name", "team", "--url", "http://" + main + "/team"},
		{"registry", "add", "--name", "private", "--url", "http://" + main + "/private"},
		{"registry", "add", "--name", "nocat", "--url", "http://" + regs.noCatalog.host},
		{"import", main + "/team/env:v1", "--name", "taken"},
	} {
		if _, printed, err := runCLI(t, args...); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, printed)
		}
	}

	for _, tt := range []struct {
		args []string
		want error
	}{
		{[]string{"import", main + "/team/env:v1", "--name", "taken"}, local.ErrNameTaken},
		{[]string{"import", main + "/other/env:v1", "--name", "x"}, registry.ErrAmbiguousRegistry},
		{[]string{"import", main + "/team/nosuch:v1", "--name", "x"}, registry.ErrReferenceNotFound},
		{[]string{"import", main + "/team/not-bundle:v1", "--name", "x"}, registry.ErrNotNebiBundle},
		{[]string{"import", main + "/private/env:v1", "--name", "x"}, registry.ErrAuthFailed},
		{[]string{"import", "env:v1", "--name", "x"}, registry.ErrInvalidReference},
		{[]string{"import", main + "/team/env:v1", "--name", "x", "--path", "/"}, local.ErrProtectedPath},
		{[]string{"registry", "browse", "nocat"}, registry.ErrBrowseUnsupported},
		{[]string{"registry", "browse", "team", "team/nosuch"}, registry.ErrReferenceNotFound},
		{[]string{"registry", "browse", "nosuch"}, registry.ErrNotFound},
	} {
		if _, _, err := runCLI(t, tt.args...); !errors.Is(err, tt.want) {
			t.Errorf("%v: error %v, want %v", tt.args, err, tt.want)
		}
	}
}

// TestCodeErrorsCoverImportCodes: every error code of inspect, import and
// browse matches its SDK error on the routed path.
func TestCodeErrorsCoverImportCodes(t *testing.T) {
	for code, target := range map[string]error{
		api.CodeAmbiguousRegistry: registry.ErrAmbiguousRegistry,
		api.CodeReferenceNotFound: registry.ErrReferenceNotFound,
		api.CodeRegistryDenied:    registry.ErrDenied,
		api.CodeNotNebiBundle:     registry.ErrNotNebiBundle,
		api.CodeBundleTooLarge:    registry.ErrBundleTooLarge,
		api.CodeBundleCorrupt:     registry.ErrBundleCorrupt,
		api.CodeBrowseUnsupported: registry.ErrBrowseUnsupported,
	} {
		if err := error(&APIError{Code: code}); !errors.Is(err, target) {
			t.Errorf("code %s does not match %v", code, target)
		}
	}
}
