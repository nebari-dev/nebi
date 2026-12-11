package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
)

func TestMain(m *testing.M) {
	// Tests never touch the real OS keyring.
	keyring.MockInit()
	os.Exit(m.Run())
}

var errBroken = errors.New("secret store is broken")

// newKey returns a key no test has used: a registry's, or a server
// connection's token, so that the stores are run with keys of both shapes.
func newKey(server bool) string {
	if server {
		return ServerAccessKey(uuid.New())
	}
	return RegistryKey(uuid.New())
}

// testStore runs the Store contract against store.
func testStore(t *testing.T, store Store) {
	t.Helper()
	testStoreWithKeys(t, store, newKey(false), newKey(true))
	testStoreWithKeys(t, store, newKey(true), newKey(false))

	// A key that is not <namespace>/<name> is refused by every method, and
	// nothing is stored under it.
	for _, bad := range []string{"", "registry", "/x", "registry/", "/"} {
		if err := store.Set(bad, "x"); err == nil || errors.Is(err, ErrNoSecretStore) {
			t.Errorf("Set(%q) = %v, want the key refused", bad, err)
		}
		if _, err := store.Get(bad); err == nil || errors.Is(err, ErrNoSecret) {
			t.Errorf("Get(%q) = %v, want the key refused", bad, err)
		}
		if err := store.Delete(bad); err == nil {
			t.Errorf("Delete(%q) = nil, want the key refused", bad)
		}
	}
}

func testStoreWithKeys(t *testing.T, store Store, a, b string) {
	t.Helper()

	if _, err := store.Get(a); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Get of a missing secret: got %v, want ErrNoSecret", err)
	}
	if err := store.Delete(a); err != nil {
		t.Fatalf("Delete of a missing secret: %v", err)
	}
	if err := store.Set(a, "secret-a"); err != nil {
		t.Fatalf("Set a: %v", err)
	}
	if err := store.Set(b, "secret-b"); err != nil {
		t.Fatalf("Set b: %v", err)
	}
	if got, err := store.Get(a); err != nil || got != "secret-a" {
		t.Fatalf("Get a: got %q, %v", got, err)
	}
	if err := store.Set(a, "secret-a2"); err != nil {
		t.Fatalf("Set a again: %v", err)
	}
	if got, err := store.Get(a); err != nil || got != "secret-a2" {
		t.Fatalf("Get a after overwrite: got %q, %v", got, err)
	}
	if err := store.Delete(a); err != nil {
		t.Fatalf("Delete a: %v", err)
	}
	if _, err := store.Get(a); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Get after Delete: got %v, want ErrNoSecret", err)
	}
	if got, err := store.Get(b); err != nil || got != "secret-b" {
		t.Fatalf("deleting a touched b: got %q, %v", got, err)
	}
}

func TestKeyringStore(t *testing.T) {
	store := keyringStore{}
	if store.Kind() != KindKeyring || KindKeyring != "keyring" {
		t.Fatalf("Kind: got %q, want keyring", store.Kind())
	}
	testStore(t, store)
}

func TestMemoryStore(t *testing.T) {
	store := NewMemoryStore(KindKeyring)
	testStore(t, store)

	none := NewMemoryStore(KindNone)
	if err := none.Set(newKey(false), "x"); !errors.Is(err, ErrNoSecretStore) || none.Len() != 0 {
		t.Fatalf("Set on a memory store of kind none = %v, %d secrets; want ErrNoSecretStore and none", err, none.Len())
	}

	key := newKey(true)
	if err := store.Set(key, "x"); err != nil {
		t.Fatal(err)
	}
	writes := 0
	store.OnWrite(func() {
		writes++
		_, _ = store.Get(key) // the store may be called from here
	})
	store.Fail(errBroken)
	_, getErr := store.Get(key)
	for op, err := range map[string]error{"Set": store.Set(key, "y"), "Get": getErr, "Delete": store.Delete(key)} {
		if !errors.Is(err, errBroken) {
			t.Errorf("%s after Fail = %v, want the error given", op, err)
		}
	}
	if got, ok := store.Stored(key); !ok || got != "x" || writes != 2 {
		t.Fatalf("after failed writes: Stored = %q, %v; %d writes seen, want x and 2", got, ok, writes)
	}
	store.Fail(nil)
	store.OnWrite(nil)
	if got, err := store.Get(key); err != nil || got != "x" {
		t.Fatalf("Get after Fail(nil) = %q, %v", got, err)
	}
}

func TestKeyringStoreReportsKeyringErrors(t *testing.T) {
	keyring.MockInitWithError(errBroken)
	t.Cleanup(keyring.MockInit)
	store := keyringStore{}
	id := newKey(false)
	if _, err := store.Get(id); err == nil || errors.Is(err, ErrNoSecret) {
		t.Errorf("Get with a broken keyring: got %v, want an error other than ErrNoSecret", err)
	}
	if err := store.Set(id, "x"); err == nil {
		t.Error("Set with a broken keyring: want an error")
	}
	if err := store.Delete(id); err == nil {
		t.Error("Delete with a broken keyring: want an error")
	}
}

func checkMode(t *testing.T, path string) {
	t.Helper()
	info, err := os.Stat(path)
	if err != nil {
		t.Fatalf("stat: %v", err)
	}
	if mode := info.Mode().Perm(); mode != 0o600 {
		t.Fatalf("%s has mode %o, want 600", path, mode)
	}
}

// countKeyringProbes makes the keyring work or not, and returns a count of
// how often Open looked at it.
func countKeyringProbes(t *testing.T, works bool) *int {
	t.Helper()
	if works {
		keyring.MockInit()
	} else {
		keyring.MockInitWithError(errBroken)
	}
	t.Cleanup(keyring.MockInit)
	probes := 0
	probe := keyringWorks
	keyringWorks = func() bool {
		probes++
		return probe()
	}
	t.Cleanup(func() { keyringWorks = probe })
	return &probes
}

// TestOpenChoosesByTheKey covers the table in Open's comment: a set key wins over the keyring, whether the keyring works or
// not, and without looking at it.
func TestOpenChoosesByTheKey(t *testing.T) {
	cases := []struct {
		name         string
		key          string
		keyringWorks bool
		wantKind     string
		wantProbes   int
	}{
		{name: "key set, keyring available", key: testSecretsKey, keyringWorks: true, wantKind: "encrypted_file"},
		{name: "key set, no keyring", key: testSecretsKey, keyringWorks: false, wantKind: "encrypted_file"},
		{name: "no key, keyring available", keyringWorks: true, wantKind: "keyring", wantProbes: 1},
		{name: "no key, no keyring", keyringWorks: false, wantKind: "none", wantProbes: 1},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			probes := countKeyringProbes(t, tc.keyringWorks)
			dir := t.TempDir()
			store, err := Open(dir, tc.key)
			if err != nil {
				t.Fatalf("Open: %v", err)
			}
			if store.Kind() != tc.wantKind {
				t.Fatalf("Kind: got %q, want %q", store.Kind(), tc.wantKind)
			}
			if *probes != tc.wantProbes {
				t.Fatalf("the keyring was looked at %d times, want %d", *probes, tc.wantProbes)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Fatalf("opening the store wrote to the data directory: %v", entries)
			}
			if tc.wantKind == "none" {
				return
			}
			// The secret goes where the kind says, and nowhere else.
			id := newKey(false)
			if err := store.Set(id, "s3cret"); err != nil {
				t.Fatalf("Set: %v", err)
			}
			if got, err := store.Get(id); err != nil || got != "s3cret" {
				t.Fatalf("Get: got %q, %v", got, err)
			}
			_, inKeyring := keyring.Get(keyringService, keyringUser(id))
			_, inFile := os.Stat(filepath.Join(dir, secretsFileName))
			if wantFile := tc.wantKind == "encrypted_file"; (inFile == nil) != wantFile || (inKeyring == nil) == wantFile {
				t.Fatalf("stored in the keyring: %v, in the file: %v", inKeyring == nil, inFile == nil)
			}
			if _, err := keyring.Get(keyringService, keyringProbeUser); tc.keyringWorks && !errors.Is(err, keyring.ErrNotFound) {
				t.Fatalf("the keyring probe was left behind: %v", err)
			}
		})
	}
}

// A key that cannot be used is an error. The keyring is not used in its
// place, even when it works.
func TestOpenRefusesABadKey(t *testing.T) {
	for _, key := range []string{strings.Repeat("k", 31), " ", strings.Repeat("k", 40) + "\n"} {
		probes := countKeyringProbes(t, true)
		dir := t.TempDir()
		store, err := Open(dir, key)
		if !errors.Is(err, ErrSecretKey) || store != nil {
			t.Fatalf("Open(%q): got %v, %v; want no store and ErrSecretKey", key, store, err)
		}
		if *probes != 0 {
			t.Fatalf("Open(%q) looked at the keyring", key)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Fatalf("a refused key wrote to the data directory: %v", entries)
		}
	}
}

func TestNoStoreRefusesToStore(t *testing.T) {
	countKeyringProbes(t, false)
	dir := t.TempDir()
	store, err := Open(dir, "")
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	id := newKey(true)
	err = store.Set(id, "s3cret")
	if !errors.Is(err, ErrNoSecretStore) {
		t.Fatalf("Set: got %v, want ErrNoSecretStore", err)
	}
	if !strings.Contains(err.Error(), "NEBI_SECRETS_KEY") || strings.Contains(err.Error(), "s3cret") {
		t.Fatalf("the error must name NEBI_SECRETS_KEY and not the secret: %v", err)
	}
	if _, err := store.Get(id); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Get: got %v, want ErrNoSecret", err)
	}
	if err := store.Delete(id); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("a machine with no store wrote to the data directory: %v", entries)
	}
}

// TestServerKeys pins the keys of a server connection's tokens, which name
// the entries in the keyring and the additional data of the encrypted file.
func TestServerKeys(t *testing.T) {
	id := uuid.MustParse("3f2b8c1e-5d4a-4e6f-9a7b-1c2d3e4f5a6b")
	if got, want := ServerAccessKey(id), "server/3f2b8c1e-5d4a-4e6f-9a7b-1c2d3e4f5a6b/access"; got != want {
		t.Errorf("ServerAccessKey = %q, want %q", got, want)
	}
	if got, want := ServerRefreshKey(id), "server/3f2b8c1e-5d4a-4e6f-9a7b-1c2d3e4f5a6b/refresh"; got != want {
		t.Errorf("ServerRefreshKey = %q, want %q", got, want)
	}
	for _, key := range []string{ServerAccessKey(id), ServerRefreshKey(id)} {
		if err := checkKey(key); err != nil {
			t.Errorf("checkKey(%q) = %v", key, err)
		}
	}
}
