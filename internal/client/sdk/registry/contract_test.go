package registry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/limits"
)

// contractEnv is one implementation under the contract suite, with the
// hooks the suite needs to reach past the interface.
type contractEnv struct {
	registry Registry
	// failPutPartway makes the next Put of b stop after its first file is
	// stored.
	failPutPartway func(b Bundle)
	// failDeletePartway makes the next Delete stop before it finishes.
	failDeletePartway func()
	// corrupt changes the stored copy of every file whose content is data,
	// keeping the hash recorded for it.
	corrupt func(data []byte)
	// tag points another tag at an existing object, as another tool might.
	tag func(repository, id, tag string)
	// requests counts what the implementation has asked of its store so
	// far: requests to the registry, or calls the in-memory one recorded.
	requests func() int
	// store keeps a bundle under repository and tag without Put's checks,
	// as another publisher might.
	store func(repository, tag string, b Bundle)
	// refuseDeletes and refuseBrowse make the store one that does not
	// delete objects, or does not list repositories.
	refuseDeletes, refuseBrowse func()
}

func bundle(name string) Bundle {
	return Bundle{
		Manifest: []byte(fmt.Sprintf("[workspace]\nname = %q\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n", name)),
		Lock:     []byte(fmt.Sprintf("version: 6\nenvironments:\n  default: {}\n# %s\n", name)),
	}
}

func mustPut(t *testing.T, b Registry, repository, tag string, bun Bundle) *Object {
	t.Helper()
	obj, err := b.Put(context.Background(), repository, tag, bun, io.Discard)
	if err != nil {
		t.Fatalf("Put %s:%s: %v", repository, tag, err)
	}
	return obj
}

func mustGet(t *testing.T, b Registry, ref Ref) (*Bundle, *Object) {
	t.Helper()
	got, obj, err := b.Get(context.Background(), ref)
	if err != nil {
		t.Fatalf("Get %+v: %v", ref, err)
	}
	return got, obj
}

func wantErr(t *testing.T, what string, err, want error) {
	t.Helper()
	if !errors.Is(err, want) {
		t.Errorf("%s: error = %v, want %v", what, err, want)
	}
}

func assertGone(t *testing.T, b Registry, refs ...Ref) {
	t.Helper()
	ctx := context.Background()
	for _, ref := range refs {
		_, err := b.Stat(ctx, ref)
		wantErr(t, fmt.Sprintf("Stat %+v", ref), err, ErrReferenceNotFound)
		_, _, err = b.Get(ctx, ref)
		wantErr(t, fmt.Sprintf("Get %+v", ref), err, ErrReferenceNotFound)
	}
}

// listAll reads a listing page by page and checks each page against the
// contract: at most limit entries, and a cursor until the last page.
func listAll(t *testing.T, limit int, list func(p Page) ([]string, string, error)) []string {
	t.Helper()
	var all []string
	after := ""
	for pages := 0; ; pages++ {
		if pages > 100 {
			t.Fatal("listing did not end")
		}
		names, next, err := list(Page{After: after, Limit: limit})
		if err != nil {
			t.Fatalf("listing after %q: %v", after, err)
		}
		if limit > 0 && len(names) > limit {
			t.Fatalf("page after %q has %d entries, limit %d", after, len(names), limit)
		}
		all = append(all, names...)
		if next == "" {
			return all
		}
		if len(names) == 0 {
			t.Fatalf("empty page after %q with cursor %q", after, next)
		}
		after = next
	}
}

// sorted returns a sorted copy of names.
func sorted(names []string) []string {
	out := slices.Clone(names)
	slices.Sort(out)
	return out
}

// runContract runs the rules in "The contract" of issue #724 against the
// implementation newEnv returns. Every subtest gets a fresh, empty store.
//
// Three rules are not here, because the in-memory registry has nothing to
// test them on. They have OCI tests of their own:
//   - one session for every request: it does not authenticate
//     (TestOCIPutAuthenticatesOnce, TestOCISessionSpansCalls);
//   - no secret in an error or a progress line, and empty credentials
//     meaning anonymous access: it takes no credentials
//     (TestOCINoSecretLeaks, TestOCICheck);
//   - Stat and GetManifest not fetching pixi.lock: it makes no requests to
//     count (TestOCICheapInspect).
func runContract(t *testing.T, newEnv func(t *testing.T) contractEnv) {
	ctx := context.Background()

	t.Run("RoundTrip", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		a := bundle("a")
		obj := mustPut(t, b, "team/env", "v1", a)
		if obj.ID == "" || obj.ManifestSHA256 != sha256Hex(a.Manifest) || obj.LockSHA256 != sha256Hex(a.Lock) || obj.HasAssets {
			t.Fatalf("Put returned %+v, want an ID and the hashes of the files", obj)
		}
		for _, ref := range []Ref{{Repository: "team/env", Tag: "v1"}, {Repository: "team/env", ID: obj.ID}} {
			got, gotObj := mustGet(t, b, ref)
			if !bytes.Equal(got.Manifest, a.Manifest) || !bytes.Equal(got.Lock, a.Lock) {
				t.Errorf("Get %+v returned other bytes", ref)
			}
			if *gotObj != *obj {
				t.Errorf("Get %+v object = %+v, want %+v", ref, gotObj, obj)
			}
			// What Put returned can be read at once.
			statObj, err := b.Stat(ctx, ref)
			if err != nil || *statObj != *obj {
				t.Errorf("Stat %+v = %+v, %v; want %+v", ref, statObj, err, obj)
			}
			manifest, manObj, err := b.GetManifest(ctx, ref)
			if err != nil || !bytes.Equal(manifest, a.Manifest) || *manObj != *obj {
				t.Errorf("GetManifest %+v = %q, %+v, %v", ref, manifest, manObj, err)
			}
		}
	})

	t.Run("PutReplacesTag", func(t *testing.T) {
		b := newEnv(t).registry
		mustPut(t, b, "env", "v1", bundle("a"))
		second := mustPut(t, b, "env", "v1", bundle("b"))
		got, obj := mustGet(t, b, Ref{Repository: "env", Tag: "v1"})
		if !bytes.Equal(got.Manifest, bundle("b").Manifest) || obj.ID != second.ID {
			t.Errorf("tag v1 still names the first bundle")
		}
	})

	t.Run("SameContentSameHashes", func(t *testing.T) {
		b := newEnv(t).registry
		first := mustPut(t, b, "env", "v1", bundle("a"))
		second := mustPut(t, b, "env", "v2", bundle("a"))
		if first.ManifestSHA256 != second.ManifestSHA256 || first.LockSHA256 != second.LockSHA256 {
			t.Errorf("same files gave different hashes: %+v and %+v", first, second)
		}
	})

	t.Run("NoPartialBundle", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		mustPut(t, b, "env", "v1", bundle("a"))

		env.failPutPartway(bundle("b"))
		if _, err := b.Put(ctx, "env", "v1", bundle("b"), io.Discard); err == nil {
			t.Fatal("Put that failed part way returned no error")
		}
		got, _ := mustGet(t, b, Ref{Repository: "env", Tag: "v1"})
		if !bytes.Equal(got.Manifest, bundle("a").Manifest) {
			t.Fatal("a failed Put changed what the tag names")
		}
		mustPut(t, b, "env", "v1", bundle("b"))
		got, _ = mustGet(t, b, Ref{Repository: "env", Tag: "v1"})
		if !bytes.Equal(got.Manifest, bundle("b").Manifest) || !bytes.Equal(got.Lock, bundle("b").Lock) {
			t.Fatal("the repeated Put did not store the bundle")
		}

		// A failed Put to a new tag leaves no tag.
		env.failPutPartway(bundle("c"))
		if _, err := b.Put(ctx, "env", "v2", bundle("c"), io.Discard); err == nil {
			t.Fatal("Put that failed part way returned no error")
		}
		assertGone(t, b, Ref{Repository: "env", Tag: "v2"})
		mustPut(t, b, "env", "v2", bundle("c"))
	})

	t.Run("CancelledPutLeavesTag", func(t *testing.T) {
		b := newEnv(t).registry
		mustPut(t, b, "env", "v1", bundle("a"))
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		_, err := b.Put(cancelled, "env", "v1", bundle("b"), io.Discard)
		wantErr(t, "cancelled Put", err, context.Canceled)
		got, _ := mustGet(t, b, Ref{Repository: "env", Tag: "v1"})
		if !bytes.Equal(got.Manifest, bundle("a").Manifest) {
			t.Fatal("a cancelled Put changed what the tag names")
		}
	})

	t.Run("Corruption", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		a := bundle("a")
		mustPut(t, b, "env", "v1", a)
		ref := Ref{Repository: "env", Tag: "v1"}

		env.corrupt(a.Lock)
		got, _, err := b.Get(ctx, ref)
		wantErr(t, "Get with a corrupt lock", err, ErrBundleCorrupt)
		if got != nil {
			t.Error("Get returned bytes with ErrBundleCorrupt")
		}
		if _, _, err := b.GetManifest(ctx, ref); err != nil {
			t.Errorf("GetManifest read the lock: %v", err)
		}

		env.corrupt(a.Manifest)
		manifest, _, err := b.GetManifest(ctx, ref)
		wantErr(t, "GetManifest with a corrupt manifest", err, ErrBundleCorrupt)
		if manifest != nil {
			t.Error("GetManifest returned bytes with ErrBundleCorrupt")
		}
	})

	t.Run("SizeLimits", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		lim := limits.Defaults()
		bigManifest := Bundle{Manifest: bytes.Repeat([]byte("#"), lim.ManifestBytes+1), Lock: bundle("a").Lock}
		bigLock := Bundle{Manifest: bundle("a").Manifest, Lock: bytes.Repeat([]byte("#"), lim.LockBytes+1)}

		// Put refuses what every Get would refuse, and stores nothing.
		for name, bun := range map[string]Bundle{"manifest": bigManifest, "lock": bigLock} {
			_, err := b.Put(ctx, "env", "v1", bun, io.Discard)
			wantErr(t, "Put of a "+name+" over the limit", err, ErrBundleTooLarge)
		}
		_, err := b.Stat(ctx, Ref{Repository: "env", Tag: "v1"})
		wantErr(t, "Stat after refused Puts", err, ErrReferenceNotFound)

		// Stored by another publisher, they are refused while reading.
		env.store("env", "big-manifest", bigManifest)
		_, _, err = b.Get(ctx, Ref{Repository: "env", Tag: "big-manifest"})
		wantErr(t, "Get of a manifest over the limit", err, ErrBundleTooLarge)
		_, _, err = b.GetManifest(ctx, Ref{Repository: "env", Tag: "big-manifest"})
		wantErr(t, "GetManifest of a manifest over the limit", err, ErrBundleTooLarge)

		env.store("env", "big-lock", bigLock)
		_, _, err = b.Get(ctx, Ref{Repository: "env", Tag: "big-lock"})
		wantErr(t, "Get of a lock over the limit", err, ErrBundleTooLarge)
		if _, _, err := b.GetManifest(ctx, Ref{Repository: "env", Tag: "big-lock"}); err != nil {
			t.Errorf("GetManifest read the lock: %v", err)
		}

		// Files exactly at the limits are read.
		atLimit := Bundle{Manifest: bytes.Repeat([]byte("#"), lim.ManifestBytes), Lock: bytes.Repeat([]byte("#"), lim.LockBytes)}
		mustPut(t, b, "env", "at-limit", atLimit)
		mustGet(t, b, Ref{Repository: "env", Tag: "at-limit"})
	})

	t.Run("NotFound", func(t *testing.T) {
		b := newEnv(t).registry
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		assertGone(t, b,
			Ref{Repository: "env", Tag: "missing"},
			Ref{Repository: "missing", Tag: "v1"},
			Ref{Repository: "other", ID: obj.ID},
			Ref{Repository: "env", ID: "sha256:" + sha256Hex(nil)},
			Ref{Repository: "env", ID: "not-an-id"},
			// An ID is never a tag.
			Ref{Repository: "env", ID: "v1"},
		)
		_, _, err := b.GetManifest(ctx, Ref{Repository: "env", Tag: "missing"})
		wantErr(t, "GetManifest of a missing tag", err, ErrReferenceNotFound)
		_, _, err = b.ListTags(ctx, "missing", Page{})
		wantErr(t, "ListTags of a missing repository", err, ErrReferenceNotFound)
	})

	t.Run("RefNeedsTagOrID", func(t *testing.T) {
		b := newEnv(t).registry
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		for _, ref := range []Ref{{Repository: "env"}, {Repository: "env", Tag: "v1", ID: obj.ID}} {
			_, err := b.Stat(ctx, ref)
			wantErr(t, fmt.Sprintf("Stat %+v", ref), err, ErrInvalidReference)
			_, _, err = b.Get(ctx, ref)
			wantErr(t, fmt.Sprintf("Get %+v", ref), err, ErrInvalidReference)
		}
	})

	// A name the distribution spec does not allow is refused the same way
	// by every implementation, so a service tested against the in-memory
	// registry can't use one a real registry refuses.
	t.Run("InvalidNames", func(t *testing.T) {
		b := newEnv(t).registry
		mustPut(t, b, "env", "v1", bundle("a"))
		for _, repo := range []string{"", "Env", "env name", "/env", "env/", "env//sub"} {
			_, err := b.Put(ctx, repo, "v1", bundle("a"), io.Discard)
			wantErr(t, fmt.Sprintf("Put to repository %q", repo), err, ErrInvalidReference)
			_, err = b.Stat(ctx, Ref{Repository: repo, Tag: "v1"})
			wantErr(t, fmt.Sprintf("Stat in repository %q", repo), err, ErrInvalidReference)
			_, _, err = b.GetManifest(ctx, Ref{Repository: repo, Tag: "v1"})
			wantErr(t, fmt.Sprintf("GetManifest in repository %q", repo), err, ErrInvalidReference)
			wantErr(t, fmt.Sprintf("Delete in repository %q", repo), b.Delete(ctx, repo, "id"), ErrInvalidReference)
			_, _, err = b.ListTags(ctx, repo, Page{})
			wantErr(t, fmt.Sprintf("ListTags of repository %q", repo), err, ErrInvalidReference)
			if repo != "" {
				_, _, err = b.ListRepositories(ctx, repo, Page{})
				wantErr(t, fmt.Sprintf("ListRepositories under %q", repo), err, ErrInvalidReference)
			}
		}
		for _, tag := range []string{"", "bad/tag", "bad tag", ".v1", "-v1", strings.Repeat("v", 129)} {
			_, err := b.Put(ctx, "env", tag, bundle("a"), io.Discard)
			wantErr(t, fmt.Sprintf("Put with tag %q", tag), err, ErrInvalidReference)
			if tag != "" {
				_, _, err = b.Get(ctx, Ref{Repository: "env", Tag: tag})
				wantErr(t, fmt.Sprintf("Get of tag %q", tag), err, ErrInvalidReference)
			}
		}
		if tags, _, err := b.ListTags(ctx, "env", Page{}); err != nil || len(tags) != 1 {
			t.Errorf("tags after refused Puts = %+v, %v; want only v1", tags, err)
		}
	})

	t.Run("Delete", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		env.tag("env", obj.ID, "alias")
		other := mustPut(t, b, "env", "other", bundle("b"))
		if err := b.Delete(ctx, "env", obj.ID); err != nil {
			t.Fatalf("Delete: %v", err)
		}
		assertGone(t, b,
			Ref{Repository: "env", Tag: "v1"},
			Ref{Repository: "env", Tag: "alias"},
			Ref{Repository: "env", ID: obj.ID},
		)
		if got, _ := mustGet(t, b, Ref{Repository: "env", Tag: "other"}); !bytes.Equal(got.Manifest, bundle("b").Manifest) {
			t.Error("Delete touched another object")
		}
		if _, err := b.Stat(ctx, Ref{Repository: "env", ID: other.ID}); err != nil {
			t.Errorf("Delete removed another object: %v", err)
		}
		if tags, _, err := b.ListTags(ctx, "env", Page{}); err != nil || len(tags) != 1 || tags[0].Name != "other" {
			t.Errorf("tags after Delete = %+v, %v; want only other", tags, err)
		}
		wantErr(t, "Delete of a deleted object", b.Delete(ctx, "env", obj.ID), ErrReferenceNotFound)
		wantErr(t, "Delete of an unknown ID", b.Delete(ctx, "env", "sha256:"+sha256Hex(nil)), ErrReferenceNotFound)
		wantErr(t, "Delete of an ID that is not one", b.Delete(ctx, "env", "not-an-id"), ErrReferenceNotFound)
		wantErr(t, "Delete of an empty ID", b.Delete(ctx, "env", ""), ErrReferenceNotFound)
	})

	t.Run("DeleteIsRepeatable", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		env.tag("env", obj.ID, "alias")
		env.failDeletePartway()
		if err := b.Delete(ctx, "env", obj.ID); err == nil {
			t.Fatal("Delete that failed part way returned no error")
		}
		// Tags are removed before content: a tag left by the failed Delete
		// still names the whole bundle, never content that is gone.
		for _, tag := range []string{"v1", "alias"} {
			got, _, err := b.Get(ctx, Ref{Repository: "env", Tag: tag})
			switch {
			case errors.Is(err, ErrReferenceNotFound):
			case err != nil:
				t.Errorf("after a failed Delete, Get of tag %s: %v; want the bundle or ErrReferenceNotFound", tag, err)
			case !bytes.Equal(got.Manifest, bundle("a").Manifest) || !bytes.Equal(got.Lock, bundle("a").Lock):
				t.Errorf("after a failed Delete, tag %s names other content", tag)
			}
		}
		if err := b.Delete(ctx, "env", obj.ID); err != nil {
			t.Fatalf("repeated Delete: %v", err)
		}
		assertGone(t, b,
			Ref{Repository: "env", Tag: "v1"},
			Ref{Repository: "env", Tag: "alias"},
			Ref{Repository: "env", ID: obj.ID},
		)
	})

	t.Run("ListRepositories", func(t *testing.T) {
		b := newEnv(t).registry
		inside := []string{"ns/a", "ns/b", "ns/c", "ns/d", "ns/e", "ns/sub/f"}
		outside := []string{"ns-x/a", "nsx/a", "other/a"}
		for _, repo := range append(append([]string{}, outside...), inside...) {
			mustPut(t, b, repo, "v1", bundle(repo))
		}
		// 1000 and more: registry:2 refuses a catalog request for more
		// than 1000 names, so a large limit is read over several requests.
		for _, limit := range []int{1, 2, 4, 0, 1000, 5000} {
			got := listAll(t, limit, func(p Page) ([]string, string, error) {
				return b.ListRepositories(ctx, "ns", p)
			})
			if !reflect.DeepEqual(got, inside) {
				t.Errorf("namespace ns, limit %d: listed %q, want %q", limit, got, inside)
			}
		}
		// Across namespaces the order is the store's: byte order puts
		// "ns-x/a" before "ns/a", and registry:2's path order, where "/"
		// comes first, after it. Every repository is listed once.
		everything := append(append([]string{}, inside...), outside...)
		for _, limit := range []int{1, 3, 0, 1000, 5000} {
			got := listAll(t, limit, func(p Page) ([]string, string, error) {
				return b.ListRepositories(ctx, "", p)
			})
			if !reflect.DeepEqual(sorted(got), sorted(everything)) {
				t.Errorf("no namespace, limit %d: listed %q, want %q in any order", limit, got, everything)
			}
		}
		names, next, err := b.ListRepositories(ctx, "ns", Page{After: "ns/sub/f"})
		if err != nil || len(names) != 0 || next != "" {
			t.Errorf("after the last entry: %q, %q, %v", names, next, err)
		}
	})

	t.Run("ListTags", func(t *testing.T) {
		b := newEnv(t).registry
		ids := map[string]string{}
		var tags []string
		for i := 1; i <= 5; i++ {
			tag := fmt.Sprintf("t%d", i)
			tags = append(tags, tag)
			ids[tag] = mustPut(t, b, "env", tag, bundle(tag)).ID
		}
		for _, limit := range []int{1, 2, 0, 1000, 5000} {
			var infos []TagInfo
			got := listAll(t, limit, func(p Page) ([]string, string, error) {
				page, next, err := b.ListTags(ctx, "env", p)
				var names []string
				for _, info := range page {
					names = append(names, info.Name)
					infos = append(infos, info)
				}
				return names, next, err
			})
			if !reflect.DeepEqual(got, tags) {
				t.Errorf("limit %d: listed %q, want %q", limit, got, tags)
			}
			for _, info := range infos {
				if info.ID != ids[info.Name] {
					t.Errorf("tag %s has ID %q, want %q", info.Name, info.ID, ids[info.Name])
				}
			}
		}
		page, next, err := b.ListTags(ctx, "env", Page{After: "t5"})
		if err != nil || len(page) != 0 || next != "" {
			t.Errorf("after the last tag: %+v, %q, %v", page, next, err)
		}
	})

	// An optional operation the store can't do returns its typed error, not
	// an empty result, and changes nothing.
	t.Run("UnsupportedOperations", func(t *testing.T) {
		env := newEnv(t)
		b := env.registry
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		env.refuseDeletes()
		wantErr(t, "Delete", b.Delete(ctx, "env", obj.ID), ErrDeleteUnsupported)
		if _, err := b.Stat(ctx, Ref{Repository: "env", ID: obj.ID}); err != nil {
			t.Errorf("the refused Delete removed the object: %v", err)
		}
		env.refuseBrowse()
		names, next, err := b.ListRepositories(ctx, "", Page{})
		wantErr(t, "ListRepositories", err, ErrBrowseUnsupported)
		if names != nil || next != "" {
			t.Errorf("ListRepositories returned %q, %q with its error", names, next)
		}
	})

	t.Run("CapabilitiesMakeNoRequest", func(t *testing.T) {
		env := newEnv(t)
		before := env.requests()
		got := env.registry.Capabilities()
		for name, s := range map[string]Support{"Delete": got.Delete, "Browse": got.Browse} {
			if s != Supported && s != Unsupported && s != Unknown {
				t.Errorf("Capabilities().%s = %q", name, s)
			}
		}
		if n := env.requests() - before; n != 0 {
			t.Errorf("Capabilities made %d requests", n)
		}
	})

	t.Run("NilLog", func(t *testing.T) {
		b := newEnv(t).registry
		if _, err := b.Put(ctx, "env", "v1", bundle("a"), nil); err != nil {
			t.Fatalf("Put with a nil log: %v", err)
		}
		mustGet(t, b, Ref{Repository: "env", Tag: "v1"})
	})

	t.Run("CancelledContext", func(t *testing.T) {
		b := newEnv(t).registry
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		ref := Ref{Repository: "env", Tag: "v1"}
		calls := map[string]func() error{
			"Check":       func() error { return b.Check(cancelled) },
			"Stat":        func() error { _, err := b.Stat(cancelled, ref); return err },
			"Get":         func() error { _, _, err := b.Get(cancelled, ref); return err },
			"GetManifest": func() error { _, _, err := b.GetManifest(cancelled, ref); return err },
			"Delete":      func() error { return b.Delete(cancelled, "env", obj.ID) },
			"ListRepositories": func() error {
				_, _, err := b.ListRepositories(cancelled, "", Page{})
				return err
			},
			"ListTags": func() error { _, _, err := b.ListTags(cancelled, "env", Page{}); return err },
		}
		for name, call := range calls {
			err := call()
			wantErr(t, name, err, context.Canceled)
			if errors.Is(err, ErrUnreachable) {
				t.Errorf("%s: a cancelled call reports an unreachable store: %v", name, err)
			}
		}
		if _, err := b.Stat(ctx, Ref{Repository: "env", ID: obj.ID}); err != nil {
			t.Errorf("a cancelled Delete removed the object: %v", err)
		}
	})
}
