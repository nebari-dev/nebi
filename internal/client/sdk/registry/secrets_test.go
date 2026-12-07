package registry

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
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
	if store.Kind() != KindKeyring {
		t.Fatalf("Kind: got %q, want %q", store.Kind(), KindKeyring)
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

func TestFileStore(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.json")
	store := &fileStore{path: path}
	if store.Kind() != KindFile {
		t.Fatalf("Kind: got %q, want %q", store.Kind(), KindFile)
	}
	testSecretStore(t, store)

	// Secrets survive a new store over the same file.
	id := uuid.New()
	if err := store.Set(id, "persisted"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if got, err := (&fileStore{path: path}).Get(id); err != nil || got != "persisted" {
		t.Fatalf("Get from a new store: got %q, %v", got, err)
	}
}

func TestFileStoreFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes do not apply on Windows")
	}
	dir := t.TempDir()
	fresh := filepath.Join(dir, "fresh.json")
	if err := (&fileStore{path: fresh}).Set(uuid.New(), "x"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	checkMode(t, fresh)

	// A file left with wider permissions is made private on the next write.
	wide := filepath.Join(dir, "wide.json")
	if err := os.WriteFile(wide, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := (&fileStore{path: wide}).Set(uuid.New(), "x"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	checkMode(t, wide)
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

func TestFileStoreReportsAnUnreadableFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.json")
	if err := os.WriteFile(path, []byte("not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	store := &fileStore{path: path}
	if _, err := store.Get(uuid.New()); err == nil || errors.Is(err, ErrNoSecret) {
		t.Errorf("Get from a corrupt file: got %v, want an error other than ErrNoSecret", err)
	}
	if err := store.Set(uuid.New(), "x"); err == nil {
		t.Error("Set over a corrupt file: want an error")
	}
}

func TestNewSecretStoreUsesTheKeyringWhenItWorks(t *testing.T) {
	keyring.MockInit()
	dir := t.TempDir()
	store := NewSecretStore(dir)
	if store.Kind() != KindKeyring {
		t.Fatalf("Kind: got %q, want %q", store.Kind(), KindKeyring)
	}
	if _, err := keyring.Get(keyringService, keyringProbeUser); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("the keyring probe was left behind: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the keyring store wrote to the data directory: %v", entries)
	}
}

func TestNewSecretStoreFallsBackToAFile(t *testing.T) {
	keyring.MockInitWithError(errBroken)
	t.Cleanup(keyring.MockInit)
	dir := t.TempDir()
	store := NewSecretStore(dir)
	if store.Kind() != KindFile {
		t.Fatalf("Kind: got %q, want %q", store.Kind(), KindFile)
	}
	id := uuid.New()
	if err := store.Set(id, "x"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	if _, err := os.Stat(filepath.Join(dir, secretsFileName)); err != nil {
		t.Fatalf("the secrets file is not in the data directory: %v", err)
	}
}

// A file that holds JSON null, for example after a hand edit, has no
// secrets and can be written to.
func TestFileStoreAcceptsANullFile(t *testing.T) {
	path := filepath.Join(t.TempDir(), "secrets.json")
	if err := os.WriteFile(path, []byte("null"), 0o600); err != nil {
		t.Fatal(err)
	}
	testSecretStore(t, &fileStore{path: path})
}
