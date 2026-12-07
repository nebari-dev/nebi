package registry

import (
	"bytes"
	"context"
	"errors"
	"io"
	"reflect"
	"testing"

	"github.com/opencontainers/go-digest"
)

func newMemoryEnv(t *testing.T) contractEnv {
	m := NewMemoryRegistry()
	return contractEnv{
		registry:          m,
		failPutPartway:    func(Bundle) { m.FailPartway("Put", errors.New("injected")) },
		failDeletePartway: func() { m.FailPartway("Delete", errors.New("injected")) },
		corrupt: func(data []byte) {
			m.mu.Lock()
			defer m.mu.Unlock()
			for _, repo := range m.repos {
				for _, o := range repo.objects {
					for _, file := range [][]byte{o.bundle.Manifest, o.bundle.Lock} {
						if bytes.Equal(file, data) {
							file[0] ^= 0xff
						}
					}
				}
			}
		},
		tag: func(repository, id, tag string) {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.repos[repository].tags[tag] = id
		},
		requests: func() int { return len(m.Calls()) },
		// As a test of the service does: say it, and make the call fail.
		refuseDeletes: func() {
			m.SetCapabilities(Capabilities{Delete: Unsupported, Browse: m.Capabilities().Browse})
			m.Fail("Delete", ErrDeleteUnsupported)
		},
		refuseBrowse: func() {
			m.SetCapabilities(Capabilities{Delete: m.Capabilities().Delete, Browse: Unsupported})
			m.Fail("ListRepositories", ErrBrowseUnsupported)
		},
		store: func(repository, tag string, b Bundle) {
			m.mu.Lock()
			defer m.mu.Unlock()
			if _, err := m.store(repository, tag, b, nil); err != nil {
				t.Fatalf("storing %s:%s: %v", repository, tag, err)
			}
		},
	}
}

func TestMemoryContract(t *testing.T) {
	runContract(t, newMemoryEnv)
}

func TestMemoryCapabilities(t *testing.T) {
	got := NewMemoryRegistry().Capabilities()
	if got != (Capabilities{Delete: Supported, Browse: Supported}) {
		t.Errorf("Capabilities = %+v", got)
	}
	if err := NewMemoryRegistry().Check(context.Background()); err != nil {
		t.Errorf("Check = %v", err)
	}
}

// SetCapabilities lets a test give the service a store whose deletes and
// listings are Unknown or Unsupported, and makes no call.
func TestMemorySetCapabilities(t *testing.T) {
	m := NewMemoryRegistry()
	for _, c := range []Capabilities{
		{Delete: Unknown, Browse: Unknown},
		{Delete: Unsupported, Browse: Supported},
		{Delete: Supported, Browse: Unsupported},
	} {
		m.SetCapabilities(c)
		if got := m.Capabilities(); got != c {
			t.Errorf("Capabilities = %+v, want %+v", got, c)
		}
	}
	if calls := m.Calls(); len(calls) != 0 {
		t.Errorf("calls recorded: %+v", calls)
	}
}

// The in-memory registry's IDs are not digests, so a caller that parses an
// ID or treats it as a digest fails its own tests.
func TestMemoryIDsAreNotDigests(t *testing.T) {
	m := NewMemoryRegistry()
	first := mustPut(t, m, "env", "v1", bundle("a"))
	second := mustPut(t, m, "env", "v2", bundle("a"))
	for _, id := range []string{first.ID, second.ID} {
		if _, err := digest.Parse(id); err == nil {
			t.Errorf("ID %q parses as a digest", id)
		}
	}
	if first.ID == second.ID {
		t.Errorf("two Puts returned the same ID %q", first.ID)
	}
}

func TestMemoryFail(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryRegistry()
	obj := mustPut(t, m, "env", "v1", bundle("a"))

	m.Fail("Put", ErrAuthFailed)
	for i := 0; i < 2; i++ {
		_, err := m.Put(ctx, "env", "v2", bundle("b"), io.Discard)
		wantErr(t, "Put while failing", err, ErrAuthFailed)
	}
	assertGone(t, m, Ref{Repository: "env", Tag: "v2"})
	m.Fail("Put", nil)
	mustPut(t, m, "env", "v2", bundle("b"))

	m.Fail("Delete", ErrDeleteUnsupported)
	wantErr(t, "Delete while failing", m.Delete(ctx, "env", obj.ID), ErrDeleteUnsupported)
	if _, err := m.Stat(ctx, Ref{Repository: "env", Tag: "v1"}); err != nil {
		t.Errorf("a refused Delete removed the object: %v", err)
	}

	checks := map[string]func() error{
		"Check":       func() error { return m.Check(ctx) },
		"Stat":        func() error { _, err := m.Stat(ctx, Ref{Repository: "env", Tag: "v1"}); return err },
		"Get":         func() error { _, _, err := m.Get(ctx, Ref{Repository: "env", Tag: "v1"}); return err },
		"GetManifest": func() error { _, _, err := m.GetManifest(ctx, Ref{Repository: "env", Tag: "v1"}); return err },
		"ListRepositories": func() error {
			_, _, err := m.ListRepositories(ctx, "", Page{})
			return err
		},
		"ListTags": func() error { _, _, err := m.ListTags(ctx, "env", Page{}); return err },
	}
	for method, call := range checks {
		m.Fail(method, ErrUnreachable)
		wantErr(t, method, call(), ErrUnreachable)
		m.Fail(method, nil)
		if err := call(); err != nil {
			t.Errorf("%s after clearing: %v", method, err)
		}
	}
	m.Fail("ListRepositories", ErrBrowseUnsupported)
	_, _, err := m.ListRepositories(ctx, "", Page{})
	wantErr(t, "ListRepositories", err, ErrBrowseUnsupported)
}

func TestMemoryFailPartwayIsOneShot(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryRegistry()
	injected := errors.New("injected")
	m.FailPartway("Put", injected)
	_, err := m.Put(ctx, "env", "v1", bundle("a"), io.Discard)
	wantErr(t, "first Put", err, injected)
	mustPut(t, m, "env", "v1", bundle("a"))
}

func TestMemoryFailRejectsUnknownMethods(t *testing.T) {
	for name, call := range map[string]func(){
		"Fail":                func() { NewMemoryRegistry().Fail("Push", ErrAuthFailed) },
		"FailPartway on Stat": func() { NewMemoryRegistry().FailPartway("Stat", ErrAuthFailed) },
	} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("%s did not panic", name)
				}
			}()
			call()
		}()
	}
}

func TestMemoryRecordsCalls(t *testing.T) {
	ctx := context.Background()
	m := NewMemoryRegistry()
	obj := mustPut(t, m, "env", "v1", bundle("a"))
	m.Stat(ctx, Ref{Repository: "env", ID: obj.ID})
	m.Get(ctx, Ref{Repository: "env", Tag: "v1"})
	m.Delete(ctx, "env", obj.ID)
	m.ListTags(ctx, "env", Page{})
	m.ListRepositories(ctx, "ns", Page{})
	want := []Call{
		{Method: "Put", Repository: "env", Tag: "v1"},
		{Method: "Stat", Repository: "env", ID: obj.ID},
		{Method: "Get", Repository: "env", Tag: "v1"},
		{Method: "Delete", Repository: "env", ID: obj.ID},
		{Method: "ListTags", Repository: "env"},
		{Method: "ListRepositories", Namespace: "ns"},
	}
	if got := m.Calls(); !reflect.DeepEqual(got, want) {
		t.Errorf("Calls() = %+v\nwant %+v", got, want)
	}
}

// Put stores copies: changing the caller's slices afterwards, or the bytes
// Get returned, does not change what is stored.
func TestMemoryCopiesBytes(t *testing.T) {
	m := NewMemoryRegistry()
	a := bundle("a")
	in := Bundle{Manifest: append([]byte(nil), a.Manifest...), Lock: append([]byte(nil), a.Lock...)}
	mustPut(t, m, "env", "v1", in)
	in.Manifest[0] = 'X'
	got, _ := mustGet(t, m, Ref{Repository: "env", Tag: "v1"})
	got.Lock[0] = 'X'
	again, _ := mustGet(t, m, Ref{Repository: "env", Tag: "v1"})
	if !bytes.Equal(again.Manifest, a.Manifest) || !bytes.Equal(again.Lock, a.Lock) {
		t.Error("stored bytes changed through a caller's slice")
	}
}
