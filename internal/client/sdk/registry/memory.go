package registry

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"

	"github.com/nebari-dev/nebi/internal/limits"
)

// MemoryRegistry is a Registry that keeps bundles in memory, for tests in
// this package and in the API and CLI packages. Nothing but a test passes
// it to the service.
//
// Its IDs are plain counters, not digests, so a caller that parses an ID
// fails its own tests. It can be told to fail (Fail, FailPartway), to hold
// a call until the test lets it go on (Hold) and what to report as its
// capabilities (SetCapabilities), and it records the calls it receives
// (Calls).
type MemoryRegistry struct {
	mu      sync.Mutex
	repos   map[string]*memRepo
	lastID  int
	fail    map[string]error
	partway map[string]error
	calls   []Call
	caps    Capabilities
	holds   map[string]*hold
}

// hold is a call Hold makes wait.
type hold struct {
	started chan struct{}
	release chan struct{}
	once    sync.Once
}

type memRepo struct {
	tags    map[string]string     // tag -> object ID
	objects map[string]*memObject // ID -> object
}

type memObject struct {
	bundle Bundle
	obj    Object
}

// Call is one Registry call a MemoryRegistry received. Method is the name
// of the Registry method; the other fields are the arguments it was given,
// where it has them.
type Call struct {
	Method     string
	Repository string
	Tag        string
	ID         string
	// Namespace is ListRepositories' namespace.
	Namespace string
}

var _ Registry = (*MemoryRegistry)(nil)

var registryMethods = []string{"Check", "Stat", "Put", "Get", "GetManifest", "Delete", "ListRepositories", "ListTags"}

// NewMemoryRegistry returns an empty in-memory registry. Its capabilities
// are Supported until SetCapabilities says otherwise.
func NewMemoryRegistry() *MemoryRegistry {
	return &MemoryRegistry{
		repos:   map[string]*memRepo{},
		fail:    map[string]error{},
		partway: map[string]error{},
		holds:   map[string]*hold{},
		caps:    Capabilities{Delete: Supported, Browse: Supported},
	}
}

// SetCapabilities sets what Capabilities reports, so a test can give the
// service a store whose deletes or listings are Unknown or Unsupported. It
// changes nothing else: pair it with Fail to make the calls fail as well.
func (m *MemoryRegistry) SetCapabilities(c Capabilities) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.caps = c
}

// Fail makes every later call of method, the name of a Registry method such
// as "Put", return err without doing anything. A nil err clears it.
func (m *MemoryRegistry) Fail(method string, err error) {
	if !slices.Contains(registryMethods, method) {
		panic("registry: MemoryRegistry.Fail: unknown method " + method)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail[method] = err
}

// FailPartway makes the next call of method, which is "Put" or "Delete",
// return err after doing part of its work. Put stops after storing the
// files and before moving the tag; Delete stops after removing the tags and
// before removing the object.
func (m *MemoryRegistry) FailPartway(method string, err error) {
	if method != "Put" && method != "Delete" {
		panic("registry: MemoryRegistry.FailPartway: method must be Put or Delete, not " + method)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.partway[method] = err
}

// Hold makes the next call of method, the name of a Registry method, wait
// before it does anything until release is called or the call's context
// ends; a call whose context ended returns its error. started is closed
// when the call begins to wait. Tests use it to act while a job is in a
// call, for example to cancel the job. release may be called more than
// once.
func (m *MemoryRegistry) Hold(method string) (started <-chan struct{}, release func()) {
	if !slices.Contains(registryMethods, method) {
		panic("registry: MemoryRegistry.Hold: unknown method " + method)
	}
	h := &hold{started: make(chan struct{}), release: make(chan struct{})}
	m.mu.Lock()
	m.holds[method] = h
	m.mu.Unlock()
	return h.started, func() { h.once.Do(func() { close(h.release) }) }
}

// wait holds a call of method that Hold asked to hold. It is called before
// the call takes m.mu.
func (m *MemoryRegistry) wait(ctx context.Context, method string) {
	m.mu.Lock()
	h := m.holds[method]
	delete(m.holds, method)
	m.mu.Unlock()
	if h == nil {
		return
	}
	close(h.started)
	select {
	case <-h.release:
	case <-ctx.Done():
	}
}

// Calls returns the calls received so far, oldest first.
func (m *MemoryRegistry) Calls() []Call {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.calls)
}

// begin records a call and returns the error the call must return before
// doing anything: the context's, or one set with Fail. The caller holds
// m.mu.
func (m *MemoryRegistry) begin(ctx context.Context, c Call) error {
	m.calls = append(m.calls, c)
	if err := ctx.Err(); err != nil {
		return err
	}
	return m.fail[c.Method]
}

// takePartway returns and clears the FailPartway error for method. The
// caller holds m.mu.
func (m *MemoryRegistry) takePartway(method string) error {
	err := m.partway[method]
	delete(m.partway, method)
	return err
}

func (m *MemoryRegistry) Capabilities() Capabilities {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.caps
}

func (m *MemoryRegistry) Check(ctx context.Context) error {
	m.wait(ctx, "Check")
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.begin(ctx, Call{Method: "Check"})
}

// find returns the object ref names. The caller holds m.mu.
func (m *MemoryRegistry) find(ref Ref) (*memObject, error) {
	if err := checkRef(ref); err != nil {
		return nil, err
	}
	repo := m.repos[ref.Repository]
	if repo == nil {
		return nil, fmt.Errorf("%w: repository %s", ErrReferenceNotFound, ref.Repository)
	}
	id := ref.ID
	if ref.Tag != "" {
		id = repo.tags[ref.Tag]
	}
	o := repo.objects[id]
	if o == nil {
		return nil, fmt.Errorf("%w: %s", ErrReferenceNotFound, refString(ref))
	}
	return o, nil
}

func (m *MemoryRegistry) Stat(ctx context.Context, ref Ref) (*Object, error) {
	m.wait(ctx, "Stat")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "Stat", Repository: ref.Repository, Tag: ref.Tag, ID: ref.ID}); err != nil {
		return nil, err
	}
	o, err := m.find(ref)
	if err != nil {
		return nil, err
	}
	obj := o.obj
	return &obj, nil
}

func (m *MemoryRegistry) Put(ctx context.Context, repository, tag string, b Bundle, log io.Writer) (*Object, error) {
	m.wait(ctx, "Put")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "Put", Repository: repository, Tag: tag}); err != nil {
		return nil, err
	}
	if err := checkRepository(repository); err != nil {
		return nil, err
	}
	if err := checkTag(tag); err != nil {
		return nil, err
	}
	if err := checkBundleSize(b); err != nil {
		return nil, err
	}
	return m.store(repository, tag, b, log)
}

// store keeps b under repository and tag, as Put does once its checks
// pass. The caller holds m.mu.
func (m *MemoryRegistry) store(repository, tag string, b Bundle, log io.Writer) (*Object, error) {
	if log == nil {
		log = io.Discard
	}
	repo := m.repos[repository]
	if repo == nil {
		repo = &memRepo{tags: map[string]string{}, objects: map[string]*memObject{}}
		m.repos[repository] = repo
	}
	m.lastID++
	id := "mem-" + strconv.Itoa(m.lastID)
	o := &memObject{
		bundle: Bundle{Manifest: bytes.Clone(b.Manifest), Lock: bytes.Clone(b.Lock)},
		obj:    Object{ID: id, ManifestSHA256: sha256Hex(b.Manifest), LockSHA256: sha256Hex(b.Lock)},
	}
	repo.objects[id] = o
	if err := m.takePartway("Put"); err != nil {
		return nil, err
	}
	repo.tags[tag] = id
	fmt.Fprintf(log, "stored %s:%s\n", repository, tag)
	obj := o.obj
	return &obj, nil
}

// read returns ref's object and a copy of its pixi.toml, and of its
// pixi.lock when withLock is set, checked against the size limits and the
// recorded hashes. The caller holds m.mu.
func (m *MemoryRegistry) read(ref Ref, withLock bool) (*Bundle, *Object, error) {
	o, err := m.find(ref)
	if err != nil {
		return nil, nil, err
	}
	lim := limits.Defaults()
	if err := checkMemFile("pixi.toml", o.bundle.Manifest, o.obj.ManifestSHA256, lim.ManifestBytes); err != nil {
		return nil, nil, err
	}
	out := &Bundle{Manifest: bytes.Clone(o.bundle.Manifest)}
	if withLock {
		if err := checkMemFile("pixi.lock", o.bundle.Lock, o.obj.LockSHA256, lim.LockBytes); err != nil {
			return nil, nil, err
		}
		out.Lock = bytes.Clone(o.bundle.Lock)
	}
	obj := o.obj
	return out, &obj, nil
}

func checkMemFile(name string, data []byte, hash string, limit int) error {
	if len(data) > limit {
		return fmt.Errorf("%w: %s is %d bytes, over %d", ErrBundleTooLarge, name, len(data), limit)
	}
	if sha256Hex(data) != hash {
		return fmt.Errorf("%w: %s", ErrBundleCorrupt, name)
	}
	return nil
}

func (m *MemoryRegistry) Get(ctx context.Context, ref Ref) (*Bundle, *Object, error) {
	m.wait(ctx, "Get")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "Get", Repository: ref.Repository, Tag: ref.Tag, ID: ref.ID}); err != nil {
		return nil, nil, err
	}
	return m.read(ref, true)
}

func (m *MemoryRegistry) GetManifest(ctx context.Context, ref Ref) ([]byte, *Object, error) {
	m.wait(ctx, "GetManifest")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "GetManifest", Repository: ref.Repository, Tag: ref.Tag, ID: ref.ID}); err != nil {
		return nil, nil, err
	}
	b, obj, err := m.read(ref, false)
	if err != nil {
		return nil, nil, err
	}
	return b.Manifest, obj, nil
}

// Delete removes the tags that name the object first and the object last,
// so a tag never names an object that is gone.
func (m *MemoryRegistry) Delete(ctx context.Context, repository, id string) error {
	m.wait(ctx, "Delete")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "Delete", Repository: repository, ID: id}); err != nil {
		return err
	}
	if err := checkRepository(repository); err != nil {
		return err
	}
	repo := m.repos[repository]
	if repo == nil || repo.objects[id] == nil {
		return fmt.Errorf("%w: %s@%s", ErrReferenceNotFound, repository, id)
	}
	for tag, tagged := range repo.tags {
		if tagged == id {
			delete(repo.tags, tag)
		}
	}
	if err := m.takePartway("Delete"); err != nil {
		return err
	}
	delete(repo.objects, id)
	return nil
}

func (m *MemoryRegistry) ListRepositories(ctx context.Context, namespace string, p Page) ([]string, string, error) {
	m.wait(ctx, "ListRepositories")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "ListRepositories", Namespace: namespace}); err != nil {
		return nil, "", err
	}
	if namespace != "" {
		if err := checkRepository(namespace); err != nil {
			return nil, "", err
		}
	}
	var names []string
	for name := range m.repos {
		if namespace == "" || strings.HasPrefix(name, namespace+"/") {
			names = append(names, name)
		}
	}
	names, next := page(names, p)
	return names, next, nil
}

func (m *MemoryRegistry) ListTags(ctx context.Context, repository string, p Page) ([]TagInfo, string, error) {
	m.wait(ctx, "ListTags")
	m.mu.Lock()
	defer m.mu.Unlock()
	if err := m.begin(ctx, Call{Method: "ListTags", Repository: repository}); err != nil {
		return nil, "", err
	}
	if err := checkRepository(repository); err != nil {
		return nil, "", err
	}
	repo := m.repos[repository]
	if repo == nil {
		return nil, "", fmt.Errorf("%w: repository %s", ErrReferenceNotFound, repository)
	}
	var names []string
	for tag := range repo.tags {
		names = append(names, tag)
	}
	names, next := page(names, p)
	tags := make([]TagInfo, 0, len(names))
	for _, name := range names {
		tags = append(tags, TagInfo{Name: name, ID: repo.tags[name]})
	}
	return tags, next, nil
}

// page sorts names and returns the entries after p.After, at most the
// page limit of them, with the cursor for the next page.
func page(names []string, p Page) ([]string, string) {
	sort.Strings(names)
	i := sort.Search(len(names), func(i int) bool { return names[i] > p.After })
	return cut(names[i:], pageLimit(p))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
