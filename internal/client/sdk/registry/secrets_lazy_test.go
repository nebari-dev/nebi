package registry

import (
	"errors"
	"strings"
	"testing"

	"github.com/google/uuid"
)

// A key that cannot be used does not stop the process:
// OpenSecretStoreLazily returns a store that fails every read and write
// with the key's error, so each registry request that needs a secret
// reports it. The error never holds the key.
func TestOpenSecretStoreLazilyUnusableKey(t *testing.T) {
	for name, key := range map[string]string{
		"too short":            "short-key",
		"trailing white space": testSecretsKey + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			store, err := OpenSecretStoreLazily(t.TempDir(), key)
			if !errors.Is(err, ErrSecretKey) {
				t.Fatalf("error %v, want ErrSecretKey", err)
			}
			if store == nil || store.Kind() != SecretStoreEncryptedFile {
				t.Fatalf("store %v, want one of kind %s", store, SecretStoreEncryptedFile)
			}
			id := uuid.New()
			_, getErr := store.Get(id)
			for op, err := range map[string]error{"Set": store.Set(id, "s3cret"), "Get": getErr, "Delete": store.Delete(id)} {
				if !errors.Is(err, ErrSecretKey) {
					t.Errorf("%s = %v, want ErrSecretKey", op, err)
				}
				if err != nil && strings.Contains(err.Error(), strings.TrimSpace(key)) {
					t.Errorf("%s error %q holds the key", op, err)
				}
			}
		})
	}
}

// Without a key the store is opened on its first use, not by
// OpenSecretStoreLazily: picking it probes the OS keyring. Each method
// opens it, once. With a key it is opened at once, so a bad key is
// reported at start.
func TestOpenSecretStoreLazilyOpensKeyringOnFirstUse(t *testing.T) {
	opened := 0
	orig := openSecretStore
	openSecretStore = func(dataDir, key string) (SecretStore, error) {
		opened++
		return orig(dataDir, key)
	}
	t.Cleanup(func() { openSecretStore = orig })

	id := uuid.New()
	for name, use := range map[string]func(SecretStore){
		"Set":    func(s SecretStore) { _ = s.Set(id, "s3cret") },
		"Get":    func(s SecretStore) { _, _ = s.Get(id) },
		"Delete": func(s SecretStore) { _ = s.Delete(id) },
		"Kind":   func(s SecretStore) { _ = s.Kind() },
	} {
		t.Run(name, func(t *testing.T) {
			opened = 0
			store, err := OpenSecretStoreLazily(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			if opened != 0 {
				t.Fatalf("OpenSecretStoreLazily opened the store %d times before its first use", opened)
			}
			use(store)
			if opened != 1 {
				t.Fatalf("%s opened the store %d times, want 1", name, opened)
			}
			if err := store.Set(id, "s3cret"); err != nil {
				t.Fatal(err)
			}
			if got, err := store.Get(id); err != nil || got != "s3cret" {
				t.Fatalf("Get = %q, %v", got, err)
			}
			if kind := store.Kind(); kind != SecretStoreKeyring {
				t.Errorf("Kind = %s, want %s", kind, SecretStoreKeyring)
			}
			if opened != 1 {
				t.Errorf("the store was opened %d times, want 1", opened)
			}
		})
	}

	t.Run("key set", func(t *testing.T) {
		opened = 0
		if _, err := OpenSecretStoreLazily(t.TempDir(), testSecretsKey); err != nil {
			t.Fatal(err)
		}
		if opened != 1 {
			t.Errorf("OpenSecretStoreLazily with a key opened the store %d times, want 1", opened)
		}
	})
}
