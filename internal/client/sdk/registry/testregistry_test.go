package registry

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"

	ggcrregistry "github.com/google/go-containerregistry/pkg/registry"
	"github.com/opencontainers/go-digest"
)

// testRegistry is a registry process for the OCI implementation tests: the
// go-containerregistry registry served over HTTP, behind an adapter that
// adds what the tests need from it.
//
// The adapter makes the registry behave like registry:2 (the reference
// implementation of the distribution spec) where go-containerregistry's
// does not: tag and catalog listings are paged with a Link header and
// honour n and last, and a manifest deleted by digest takes every tag that
// names it along. It also adds authentication, turned-off deletes and
// catalog, and switches that make single requests fail.
//
// newRealTestRegistry puts the same adapter in front of a real registry
// process instead. Then only the switches are the adapter's: listings,
// deletes and everything else come from the registry.
type testRegistry struct {
	t     *testing.T
	srv   *httptest.Server
	inner http.Handler
	host  string
	// upstream is the base URL of the real registry, and prefix the
	// namespace this value's repositories live under in it, so every test
	// sees an empty registry. Both are empty for go-containerregistry's.
	upstream, prefix string

	mu sync.Mutex
	// user and pass, when set, are the only accepted credentials.
	user, pass string
	// bearer makes the registry ask for a token from /token instead of
	// basic auth.
	bearer bool
	// readOnly refuses writes with 403 DENIED to authenticated clients.
	readOnly bool
	// denyAnonymous answers every /v2/ request without credentials with
	// 403 DENIED and no challenge, as some registries do.
	denyAnonymous bool
	// tokenStatus, when set, is the status /token answers every request
	// with.
	tokenStatus int
	// refuseDeleteScope makes /token answer 400 to a scope that asks for
	// the delete action, as quay.io's does: its scopes are pull, push and
	// *, and a manifest delete there needs pull,push.
	refuseDeleteScope bool
	// lenientToken hands wrong credentials an anonymous token when a scope
	// is asked for, and refuses them only without one, as Harbor's token
	// server does.
	lenientToken    bool
	deletesDisabled bool
	noCatalog       bool
	// refuseEmptyBlob answers 404 to a GET of the empty blob, as Quay does.
	refuseEmptyBlob bool
	// missingBlobs answers 404 to a GET of these blobs, by digest, as a
	// registry that lost a blob its manifest lists does.
	missingBlobs map[string]bool
	// ignoreTagPaging answers every tag listing with all tags, ignoring n
	// and last, as registry:2 (distribution 2.8) does, and in no
	// particular order (here reversed).
	ignoreTagPaging bool
	// ignoreTagLast honours n and sends a Link header but ignores last, so
	// every page is the first one.
	ignoreTagLast bool
	// reverseTags pages tag listings with n, last and a Link header, but
	// in reverse lexical order.
	reverseTags bool
	// maxCatalogEntries is the largest n a catalog request may ask for, as
	// registry:2's catalog.maxentries (1000 by default) is: a larger n is
	// answered with 400 PAGINATION_NUMBER_INVALID, as registry:2 does since
	// 2.8.2.
	maxCatalogEntries int
	// pathOrderCatalog sorts the catalog as registry:2 does, with "/"
	// before every other character, and pages it in that order.
	pathOrderCatalog bool
	// transient is the number of next /v2/ requests answered with 503.
	transient int
	// unorderedCatalog answers the catalog in reverse order and ignores
	// last, as Quay's catalog, which pages by its own token, does.
	unorderedCatalog bool
	// catalogTokenStatus, when set, is the status /token answers a request
	// for the catalog scope with, as ghcr.io (403) and Docker Hub (400) do.
	catalogTokenStatus int
	// manifests replaces what GET of a manifest returns, by reference.
	manifests map[string]fakeManifest
	// truncate serves blobs with their full Content-Length and half their
	// bytes, as a dropped connection does.
	truncate map[string]bool
	// status, when set, is the status every /v2/ request is answered with.
	status int

	tokens        map[string]bool // issued token -> grants access
	tokenRequests int
	requests      []string // "METHOD /path"
	failUpload    map[string]bool
	failDeletes   int
	corrupt       map[string]bool
	onRequest     func(r *http.Request)
}

// fakeManifest is a manifest response the registry serves as is.
type fakeManifest struct {
	contentType string
	body        []byte
	// digest is the Docker-Content-Digest header.
	digest string
}

// emptyDigest is the digest of zero bytes.
var emptyDigest = digest.FromBytes(nil).String()

func newTestRegistry(t *testing.T) *testRegistry {
	t.Helper()
	r := &testRegistry{inner: ggcrregistry.New(ggcrregistry.Logger(log.New(io.Discard, "", 0)))}
	r.start(t)
	return r
}

// realRegistryEnv names the real registry the RealRegistry tests run
// against, as host:port, served over plain HTTP with deletes turned on. CI
// sets it (the backend-test-registry job); the tests skip without it.
const realRegistryEnv = "NEBI_TEST_REGISTRY"

// realRegistryNoDeleteEnv names a second real registry like the first, but
// with deletes turned off, for the unpublish test that needs a registry to
// refuse a delete. CI sets it in the same job.
const realRegistryNoDeleteEnv = "NEBI_TEST_REGISTRY_NO_DELETE"

// newRealTestRegistry returns the adapter in front of the registry
// NEBI_TEST_REGISTRY names, and skips the test when it is not set. Each
// value keeps its repositories under a namespace of its own, which the
// adapter adds to every request and takes off every answer.
func newRealTestRegistry(t *testing.T) *testRegistry {
	t.Helper()
	return newRealTestRegistryFrom(t, realRegistryEnv)
}

// newRealTestRegistryFrom is newRealTestRegistry for the registry the
// environment variable env names.
func newRealTestRegistryFrom(t *testing.T, env string) *testRegistry {
	t.Helper()
	host := os.Getenv(env)
	if host == "" {
		t.Skipf("%s is not set", env)
	}
	upstream, err := url.Parse("http://" + host)
	if err != nil {
		t.Fatalf("%s: %v", env, err)
	}
	var id [6]byte
	if _, err := rand.Read(id[:]); err != nil {
		t.Fatal(err)
	}
	r := &testRegistry{upstream: upstream.String(), prefix: "nebitest" + hex.EncodeToString(id[:])}
	r.inner = &httputil.ReverseProxy{Rewrite: func(pr *httputil.ProxyRequest) {
		pr.SetURL(upstream)
		// The registry writes upload locations for the host it was asked
		// for, so they lead back through the adapter.
		pr.Out.Host = pr.In.Host
		// A location the registry wrote already has the namespace.
		path := pr.Out.URL.Path
		if strings.HasPrefix(path, "/v2/") && path != "/v2/" && !strings.HasPrefix(path, "/v2/"+r.prefix+"/") {
			pr.Out.URL.Path = "/v2/" + r.prefix + "/" + strings.TrimPrefix(path, "/v2/")
			pr.Out.URL.RawPath = ""
		}
	}}
	r.start(t)
	return r
}

func (r *testRegistry) start(t *testing.T) {
	t.Helper()
	r.t = t
	r.tokens = map[string]bool{}
	r.failUpload = map[string]bool{}
	r.corrupt = map[string]bool{}
	r.missingBlobs = map[string]bool{}
	r.manifests = map[string]fakeManifest{}
	r.truncate = map[string]bool{}
	r.maxCatalogEntries = 1000
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	u, err := url.Parse(r.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.host = u.Host
}

// config returns a RegistryConfig for this registry with the given
// credentials.
func (r *testRegistry) config(username, secret string) RegistryConfig {
	return RegistryConfig{Kind: KindOCI, Host: r.host, PlainHTTP: true, Username: username, Secret: secret}
}

// open returns an OCI registry for this registry that does not retry, so a
// failure the test sets up is the answer the call gets. NewRegistry's
// retries are tested on their own (TestNewRegistryRetries).
func (r *testRegistry) open(username, secret string) Registry {
	r.t.Helper()
	b, err := newOCIRegistry(r.config(username, secret), &http.Client{})
	if err != nil {
		r.t.Fatalf("newOCIRegistry: %v", err)
	}
	return b
}

func (r *testRegistry) set(fn func(r *testRegistry)) {
	r.mu.Lock()
	defer r.mu.Unlock()
	fn(r)
}

func (r *testRegistry) requestLog() []string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]string(nil), r.requests...)
}

func (r *testRegistry) resetLog() {
	r.set(func(r *testRegistry) { r.requests = nil })
}

func (r *testRegistry) tokenCount() int {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.tokenRequests
}

func writeRegError(w http.ResponseWriter, status int, code, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	fmt.Fprintf(w, `{"errors":[{"code":%q,"message":%q}]}`, code, msg)
}

func (r *testRegistry) serve(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	r.requests = append(r.requests, req.Method+" "+req.URL.Path)
	hook := r.onRequest
	r.mu.Unlock()
	if hook != nil {
		hook(req)
	}

	if req.URL.Path == "/token" {
		r.serveToken(w, req)
		return
	}
	if !strings.HasPrefix(req.URL.Path, "/v2/") {
		http.NotFound(w, req)
		return
	}

	r.mu.Lock()
	status := r.status
	if r.transient > 0 {
		r.transient--
		status = http.StatusServiceUnavailable
	}
	r.mu.Unlock()
	if status != 0 {
		writeRegError(w, status, "UNKNOWN", "forced status")
		return
	}
	if !r.authorize(w, req) {
		return
	}
	r.serveV2(w, req)
}

// serveToken is the token server of a bearer registry.
func (r *testRegistry) serveToken(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.tokenRequests++
	if r.tokenStatus != 0 {
		writeRegError(w, r.tokenStatus, "DENIED", "token refused")
		return
	}
	if r.refuseDeleteScope && strings.Contains(req.URL.Query().Get("scope"), "delete") {
		writeRegError(w, http.StatusBadRequest, "INVALID_REQUEST", "Unable to decode repository and actions")
		return
	}
	if r.catalogTokenStatus != 0 && strings.Contains(req.URL.Query().Get("scope"), "registry:catalog") {
		writeRegError(w, r.catalogTokenStatus, "DENIED", "catalog refused")
		return
	}
	user, pass, hasBasic := req.BasicAuth()
	grants := hasBasic && user == r.user && pass == r.pass
	if hasBasic && !grants && !(r.lenientToken && req.URL.Query().Get("scope") != "") {
		writeRegError(w, http.StatusUnauthorized, "UNAUTHORIZED", "bad credentials")
		return
	}
	// Without credentials the token is anonymous and grants nothing.
	token := "token-" + strconv.Itoa(r.tokenRequests)
	r.tokens[token] = grants
	w.Header().Set("Content-Type", "application/json")
	fmt.Fprintf(w, `{"token":%q}`, token)
}

// authorize checks the request's credentials when the registry has any,
// and answers it with the challenge or refusal when they don't pass.
func (r *testRegistry) authorize(w http.ResponseWriter, req *http.Request) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	header := req.Header.Get("Authorization")
	if r.denyAnonymous && header == "" {
		writeRegError(w, http.StatusForbidden, "DENIED", "requested access to the resource is denied")
		return false
	}
	if r.user == "" {
		return true
	}
	ok := false
	if r.bearer {
		ok = r.tokens[strings.TrimPrefix(header, "Bearer ")]
		w.Header().Set("Www-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="test"`, r.srv.URL))
	} else {
		ok = header == "Basic "+base64.StdEncoding.EncodeToString([]byte(r.user+":"+r.pass))
		w.Header().Set("Www-Authenticate", `Basic realm="test"`)
	}
	if !ok {
		writeRegError(w, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
		return false
	}
	if r.readOnly && req.Method != http.MethodGet && req.Method != http.MethodHead {
		if r.bearer {
			// A token without the scope is refused with 401, as
			// distribution's token auth does.
			w.Header().Set("Www-Authenticate", fmt.Sprintf(`Bearer realm="%s/token",service="test",error="insufficient_scope"`, r.srv.URL))
			writeRegError(w, http.StatusUnauthorized, "UNAUTHORIZED", "authentication required")
			return false
		}
		w.Header().Del("Www-Authenticate")
		writeRegError(w, http.StatusForbidden, "DENIED", "requested access to the resource is denied")
		return false
	}
	w.Header().Del("Www-Authenticate")
	return true
}

func (r *testRegistry) serveV2(w http.ResponseWriter, req *http.Request) {
	path := req.URL.Path
	switch {
	case path == "/v2/_catalog":
		r.mu.Lock()
		noCatalog := r.noCatalog
		r.mu.Unlock()
		if noCatalog {
			writeRegError(w, http.StatusNotFound, "NOT_FOUND", "page not found")
			return
		}
		if r.upstream != "" {
			r.serveRealCatalog(w, req)
			return
		}
		r.servePaged(w, req, "/v2/_catalog", "repositories", func(body []byte) ([]string, error) {
			var c struct {
				Repositories []string `json:"repositories"`
			}
			err := json.Unmarshal(body, &c)
			return c.Repositories, err
		})
	case strings.Contains(path, "/manifests/") && req.Method == http.MethodGet && r.fakeManifest(path) != nil:
		m := r.fakeManifest(path)
		w.Header().Set("Content-Type", m.contentType)
		w.Header().Set("Docker-Content-Digest", m.digest)
		w.Header().Set("Content-Length", strconv.Itoa(len(m.body)))
		w.Write(m.body)
	case strings.HasSuffix(path, "/tags/list") && req.Method == http.MethodGet && r.upstream == "":
		r.servePaged(w, req, path, "tags", func(body []byte) ([]string, error) {
			var l struct {
				Tags []string `json:"tags"`
			}
			err := json.Unmarshal(body, &l)
			return l.Tags, err
		})
	case strings.Contains(path, "/manifests/") && req.Method == http.MethodDelete:
		r.serveDelete(w, req)
	case strings.Contains(path, "/blobs/uploads/") && req.Method == http.MethodPut:
		r.mu.Lock()
		fail := r.failUpload[req.URL.Query().Get("digest")]
		delete(r.failUpload, req.URL.Query().Get("digest"))
		r.mu.Unlock()
		if fail {
			writeRegError(w, http.StatusInternalServerError, "UNKNOWN", "upload failed")
			return
		}
		r.inner.ServeHTTP(w, req)
	case strings.Contains(path, "/blobs/sha256:") && req.Method == http.MethodGet:
		blob := path[strings.LastIndex(path, "/")+1:]
		r.mu.Lock()
		corrupt := r.corrupt[blob]
		refuse := r.refuseEmptyBlob && blob == emptyDigest || r.missingBlobs[blob]
		truncate := r.truncate[blob]
		r.mu.Unlock()
		if refuse {
			writeRegError(w, http.StatusNotFound, "BLOB_UNKNOWN", "blob unknown")
			return
		}
		if truncate {
			rec := httptest.NewRecorder()
			r.inner.ServeHTTP(rec, req)
			body := rec.Body.Bytes()
			w.Header().Set("Content-Length", strconv.Itoa(len(body)))
			w.WriteHeader(rec.Code)
			w.Write(body[:len(body)/2])
			return
		}
		if !corrupt {
			r.inner.ServeHTTP(w, req)
			return
		}
		rec := httptest.NewRecorder()
		r.inner.ServeHTTP(rec, req)
		body := rec.Body.Bytes()
		if len(body) > 0 {
			body[0] ^= 0xff
		}
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(body)
	default:
		r.inner.ServeHTTP(w, req)
	}
}

// servePaged answers a tag or catalog listing from the inner registry's
// full listing, paged as the distribution spec describes.
func (r *testRegistry) servePaged(w http.ResponseWriter, req *http.Request, path, field string, parse func([]byte) ([]string, error)) {
	innerReq := httptest.NewRequest(http.MethodGet, path, nil)
	rec := httptest.NewRecorder()
	r.inner.ServeHTTP(rec, innerReq)
	if rec.Code != http.StatusOK {
		for k, v := range rec.Header() {
			w.Header()[k] = v
		}
		w.WriteHeader(rec.Code)
		w.Write(rec.Body.Bytes())
		return
	}
	all, err := parse(rec.Body.Bytes())
	if err != nil {
		r.t.Errorf("parsing inner listing: %v", err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	sort.Strings(all)
	r.mu.Lock()
	ignorePaging := r.ignoreTagPaging && field == "tags"
	ignoreLast := r.ignoreTagLast && field == "tags"
	reverse := r.reverseTags && field == "tags"
	pathOrder := r.pathOrderCatalog && field == "repositories"
	unordered := r.unorderedCatalog && field == "repositories"
	maxEntries := r.maxCatalogEntries
	r.mu.Unlock()
	if n, err := strconv.Atoi(req.URL.Query().Get("n")); err == nil && field == "repositories" && n > maxEntries {
		writeRegError(w, http.StatusBadRequest, "PAGINATION_NUMBER_INVALID", "invalid number of results requested")
		return
	}
	if ignorePaging || unordered {
		slices.Reverse(all)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string][]string{field: all})
		return
	}
	q := req.URL.Query()
	last := q.Get("last")
	switch {
	case pathOrder:
		slices.SortFunc(all, func(a, b string) int {
			if pathLess(a, b) {
				return -1
			}
			return 1
		})
		if last != "" {
			all = slices.DeleteFunc(all, func(name string) bool { return !pathLess(last, name) })
		}
	case reverse:
		// The entries after last, in reverse order, are the smaller ones.
		slices.Reverse(all)
		if last != "" {
			all = slices.DeleteFunc(all, func(name string) bool { return name >= last })
		}
	case last != "" && !ignoreLast:
		i := sort.SearchStrings(all, last)
		for i < len(all) && all[i] <= last {
			i++
		}
		all = all[i:]
	}
	if n, err := strconv.Atoi(q.Get("n")); err == nil && n < len(all) {
		all = all[:n]
		next := url.Values{"n": {strconv.Itoa(n)}, "last": {all[len(all)-1]}}
		w.Header().Set("Link", fmt.Sprintf(`<%s?%s>; rel="next"`, path, next.Encode()))
	}
	if all == nil {
		all = []string{}
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string][]string{field: all})
}

func (r *testRegistry) fakeManifest(path string) *fakeManifest {
	r.mu.Lock()
	defer r.mu.Unlock()
	m, ok := r.manifests[path[strings.LastIndex(path, "/")+1:]]
	if !ok {
		return nil
	}
	return &m
}

// serveDelete deletes a manifest as registry:2 does: by digest, with every
// tag that names it.
func (r *testRegistry) serveDelete(w http.ResponseWriter, req *http.Request) {
	r.mu.Lock()
	disabled := r.deletesDisabled
	fail := r.failDeletes > 0
	if fail {
		r.failDeletes--
	}
	r.mu.Unlock()
	if disabled {
		writeRegError(w, http.StatusMethodNotAllowed, "UNSUPPORTED", "The operation is unsupported.")
		return
	}
	if fail {
		writeRegError(w, http.StatusInternalServerError, "UNKNOWN", "delete failed")
		return
	}
	if r.upstream != "" {
		r.inner.ServeHTTP(w, req)
		return
	}
	path := req.URL.Path
	target := path[strings.LastIndex(path, "/")+1:]
	if !strings.HasPrefix(target, "sha256:") {
		writeRegError(w, http.StatusBadRequest, "UNSUPPORTED", "delete by tag is not allowed")
		return
	}
	repoPath := strings.TrimSuffix(path, "/manifests/"+target)

	rec := httptest.NewRecorder()
	r.inner.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, repoPath+"/tags/list", nil))
	var list struct {
		Tags []string `json:"tags"`
	}
	if rec.Code == http.StatusOK {
		json.Unmarshal(rec.Body.Bytes(), &list)
	}
	for _, tag := range list.Tags {
		head := httptest.NewRecorder()
		r.inner.ServeHTTP(head, httptest.NewRequest(http.MethodHead, repoPath+"/manifests/"+tag, nil))
		if head.Header().Get("Docker-Content-Digest") == target {
			r.inner.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodDelete, repoPath+"/manifests/"+tag, nil))
		}
	}
	r.inner.ServeHTTP(w, req)
}

// serveRealCatalog answers a catalog listing from the real registry's
// catalog, with only the repositories under this value's namespace, the
// namespace taken off. The page stops at the first repository outside it.
func (r *testRegistry) serveRealCatalog(w http.ResponseWriter, req *http.Request) {
	q := req.URL.Query()
	// prefix+"/" sorts before every repository under the namespace.
	upstream := url.Values{"last": {r.prefix + "/" + q.Get("last")}}
	if n := q.Get("n"); n != "" {
		upstream.Set("n", n)
	}
	resp, err := http.Get(r.upstream + "/v2/_catalog?" + upstream.Encode())
	if err != nil {
		r.t.Errorf("real registry catalog: %v", err)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil || resp.StatusCode != http.StatusOK {
		r.t.Errorf("real registry catalog: %d %s %v", resp.StatusCode, body, err)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	var c struct {
		Repositories []string `json:"repositories"`
	}
	if err := json.Unmarshal(body, &c); err != nil {
		r.t.Errorf("real registry catalog: %v", err)
		w.WriteHeader(http.StatusBadGateway)
		return
	}
	names := []string{}
	ended := false
	for _, name := range c.Repositories {
		rest, ok := strings.CutPrefix(name, r.prefix+"/")
		if !ok {
			ended = true
			break
		}
		names = append(names, rest)
	}
	if resp.Header.Get("Link") != "" && !ended && len(names) > 0 {
		next := url.Values{"last": {names[len(names)-1]}}
		if n := q.Get("n"); n != "" {
			next.Set("n", n)
		}
		w.Header().Set("Link", fmt.Sprintf(`</v2/_catalog?%s>; rel="next"`, next.Encode()))
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string][]string{"repositories": names})
}
