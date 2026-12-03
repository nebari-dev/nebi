package registry

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"net/http/httptest"
	"net/url"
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
type testRegistry struct {
	t     *testing.T
	srv   *httptest.Server
	inner http.Handler
	host  string

	mu sync.Mutex
	// user and pass, when set, are the only accepted credentials.
	user, pass string
	// bearer makes the registry ask for a token from /token instead of
	// basic auth.
	bearer bool
	// readOnly refuses writes with 403 DENIED to authenticated clients.
	readOnly bool
	// tokenStatus, when set, is the status /token answers every request
	// with.
	tokenStatus     int
	deletesDisabled bool
	noCatalog       bool
	// refuseEmptyBlob answers 404 to a GET of the empty blob, as Quay does.
	refuseEmptyBlob bool
	// ignoreTagPaging answers every tag listing with all tags, ignoring n
	// and last, as registry:2 (distribution 2.8) does, and in no
	// particular order (here reversed).
	ignoreTagPaging bool
	// ignoreTagLast honours n and sends a Link header but ignores last, so
	// every page is the first one.
	ignoreTagLast bool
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
	r := &testRegistry{
		t:          t,
		inner:      ggcrregistry.New(ggcrregistry.Logger(log.New(io.Discard, "", 0))),
		tokens:     map[string]bool{},
		failUpload: map[string]bool{},
		corrupt:    map[string]bool{},
		manifests:  map[string]fakeManifest{},
		truncate:   map[string]bool{},
	}
	r.srv = httptest.NewServer(http.HandlerFunc(r.serve))
	t.Cleanup(r.srv.Close)
	u, err := url.Parse(r.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	r.host = u.Host
	return r
}

// config returns a RegistryConfig for this registry with the given
// credentials.
func (r *testRegistry) config(username, secret string) RegistryConfig {
	return RegistryConfig{Kind: KindOCI, Host: r.host, PlainHTTP: true, Username: username, Secret: secret}
}

func (r *testRegistry) open(username, secret string) Registry {
	r.t.Helper()
	b, err := NewRegistry(r.config(username, secret))
	if err != nil {
		r.t.Fatalf("NewRegistry: %v", err)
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
	if r.catalogTokenStatus != 0 && strings.Contains(req.URL.Query().Get("scope"), "registry:catalog") {
		writeRegError(w, r.catalogTokenStatus, "DENIED", "catalog refused")
		return
	}
	user, pass, hasBasic := req.BasicAuth()
	grants := hasBasic && user == r.user && pass == r.pass
	if hasBasic && !grants {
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
	if r.user == "" {
		return true
	}
	ok := false
	header := req.Header.Get("Authorization")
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
	case strings.HasSuffix(path, "/tags/list") && req.Method == http.MethodGet:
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
		refuse := r.refuseEmptyBlob && blob == emptyDigest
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
	unordered := r.unorderedCatalog && field == "repositories"
	r.mu.Unlock()
	if ignorePaging || unordered {
		slices.Reverse(all)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string][]string{field: all})
		return
	}
	q := req.URL.Query()
	if last := q.Get("last"); last != "" && !ignoreLast {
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
