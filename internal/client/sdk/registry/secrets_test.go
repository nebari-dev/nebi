package registry

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// testSecretStore runs the SecretStore contract against store.
func testSecretStore(t *testing.T, store SecretStore) {
	t.Helper()
	a, b := uuid.New(), uuid.New()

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
	if store.Kind() != SecretStoreKeyring || SecretStoreKeyring != "keyring" {
		t.Fatalf("Kind: got %q, want keyring", store.Kind())
	}
	testSecretStore(t, store)
}

func TestKeyringStoreReportsKeyringErrors(t *testing.T) {
	keyring.MockInitWithError(errBroken)
	t.Cleanup(keyring.MockInit)
	store := keyringStore{}
	id := uuid.New()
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
// how often OpenSecretStore looked at it.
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

// TestOpenSecretStoreChoosesByTheKey covers the table in OpenSecretStore's
// comment: a set key wins over the keyring, whether the keyring works or
// not, and without looking at it.
func TestOpenSecretStoreChoosesByTheKey(t *testing.T) {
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
			store, err := OpenSecretStore(dir, tc.key)
			if err != nil {
				t.Fatalf("OpenSecretStore: %v", err)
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
			id := uuid.New()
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
func TestOpenSecretStoreRefusesABadKey(t *testing.T) {
	for _, key := range []string{strings.Repeat("k", 31), " ", strings.Repeat("k", 40) + "\n"} {
		probes := countKeyringProbes(t, true)
		dir := t.TempDir()
		store, err := OpenSecretStore(dir, key)
		if !errors.Is(err, ErrSecretKey) || store != nil {
			t.Fatalf("OpenSecretStore(%q): got %v, %v; want no store and ErrSecretKey", key, store, err)
		}
		if *probes != 0 {
			t.Fatalf("OpenSecretStore(%q) looked at the keyring", key)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Fatalf("a refused key wrote to the data directory: %v", entries)
		}
	}
}

func TestNoStoreRefusesToStore(t *testing.T) {
	countKeyringProbes(t, false)
	dir := t.TempDir()
	store, err := OpenSecretStore(dir, "")
	if err != nil {
		t.Fatalf("OpenSecretStore: %v", err)
	}
	id := uuid.New()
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

// With no key and no keyring, registries without credentials work and a
// secret is refused with ErrNoSecretStore, leaving no row.
func TestServiceWithNoSecretStore(t *testing.T) {
	countKeyringProbes(t, false)
	dir := t.TempDir()
	store, err := OpenSecretStore(dir, "")
	if err != nil {
		t.Fatalf("OpenSecretStore: %v", err)
	}
	svc := newTestEnv(t, func(o *Options) { o.Secrets, o.NewRegistry = store, nil }).svc
	ctx := context.Background()

	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "private", URL: "ghcr.io", Username: "bot", Secret: "s3cret"})
	if !errors.Is(err, ErrNoSecretStore) || errors.Is(err, ErrSecretStore) {
		t.Fatalf("AddRegistry with a secret: got %v, want ErrNoSecretStore", err)
	}
	if list, err := svc.ListRegistries(ctx); err != nil || len(list) != 0 {
		t.Fatalf("a refused add left %d registries (%v)", len(list), err)
	}

	public, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "public", URL: "ghcr.io"})
	if err != nil || public.HasSecret {
		t.Fatalf("AddRegistry without a secret: %+v, %v", public, err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: public.ID, Name: ptr("renamed")}); err != nil {
		t.Fatalf("UpdateRegistry without a secret: %v", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: public.ID, Secret: ptr("s3cret")}); !errors.Is(err, ErrNoSecretStore) {
		t.Fatalf("UpdateRegistry with a secret: got %v, want ErrNoSecretStore", err)
	}
	if got, err := svc.GetRegistry(ctx, public.ID); err != nil || got.Name != "renamed" || got.HasSecret {
		t.Fatalf("GetRegistry: %+v, %v", got, err)
	}
	if err := svc.RemoveRegistry(ctx, public.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the service wrote secrets to the data directory: %v", entries)
	}
}

// TestServiceWithTheEncryptedFile runs the service over the encrypted file
// in the data directory that also holds the database, and looks for the
// secret in every file there. It also checks that the store, once chosen by
// the key, does not change with the keyring: a secret stored while the
// keyring was down is still found, and removed, once it is back.
func TestServiceWithTheEncryptedFile(t *testing.T) {
	const secret = "pa55-leak-canary-7f3a"
	dir := t.TempDir()
	ctx := context.Background()

	open := func(key string) (*Service, func()) {
		t.Helper()
		store, err := OpenSecretStore(dir, key)
		if err != nil {
			t.Fatalf("OpenSecretStore: %v", err)
		}
		db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "nebi-client.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		if err := local.Migrate(db); err != nil {
			t.Fatalf("local.Migrate: %v", err)
		}
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		svc := newTestEnvOn(t, db, func(o *Options) { o.Secrets, o.NewRegistry = store, nil }).svc
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		return svc, func() { sqlDB.Close() }
	}

	countKeyringProbes(t, false) // the keyring is down
	svc, closeDB := open(testSecretsKey)
	kept, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "kept", URL: "ghcr.io", Username: "bot", Secret: secret})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	removed, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "removed", URL: "quay.io", Secret: secret + "-2"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: kept.ID, Name: ptr("renamed"), Secret: ptr(secret + "-3")}); err != nil {
		t.Fatalf("UpdateRegistry: %v", err)
	}
	closeDB()

	keyring.MockInit() // the keyring is back
	svc, closeDB = open(testSecretsKey)
	got, err := svc.GetRegistry(ctx, kept.ID)
	if err != nil || !got.HasSecret || got.Name != "renamed" {
		t.Fatalf("after a restart with the keyring back: %+v, %v", got, err)
	}
	if err := svc.RemoveRegistry(ctx, removed.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	_, file := readSecretsFile(t, dir)
	if _, ok := file.Secrets[removed.ID.String()]; ok || len(file.Secrets) != 1 {
		t.Fatalf("the removed registry's secret is still in the file: %d entries", len(file.Secrets))
	}
	closeDB()

	// Another key: the secret is not read, nothing is written, and the
	// registries cannot be changed until the key is right again.
	before, _ := readSecretsFile(t, dir)
	svc, closeDB = open(otherSecretsKey)
	if _, err := svc.GetRegistry(ctx, kept.ID); !errors.Is(err, ErrSecretKey) || errors.Is(err, ErrSecretStore) {
		t.Fatalf("GetRegistry with another key: got %v, want ErrSecretKey", err)
	}
	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "new", URL: "ghcr.io", Secret: secret}); !errors.Is(err, ErrSecretKey) {
		t.Fatalf("AddRegistry with another key: got %v, want ErrSecretKey", err)
	}
	if err := svc.RemoveRegistry(ctx, kept.ID); !errors.Is(err, ErrSecretKey) {
		t.Fatalf("RemoveRegistry with another key: got %v, want ErrSecretKey", err)
	}
	closeDB()
	if after, _ := readSecretsFile(t, dir); !bytes.Equal(before, after) {
		t.Fatal("a service with another key changed the secrets file")
	}
	svc, closeDB = open(testSecretsKey)
	defer closeDB()
	if list, err := svc.ListRegistries(ctx); err != nil || len(list) != 1 || !list[0].HasSecret {
		t.Fatalf("with the right key again: %+v, %v", list, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("%s in the data directory holds the secret", entry.Name())
		}
	}
	if len(entries) < 3 {
		t.Fatalf("expected the database, the secrets file and its lock in the data directory, got %v", entries)
	}
}
