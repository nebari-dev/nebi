package setup

import (
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"

	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

func TestMain(m *testing.M) {
	// Tests never touch the real OS keyring.
	keyring.MockInit()
	os.Exit(m.Run())
}

// testSecretsKey is a NEBI_SECRETS_KEY the encrypted file accepts.
const testSecretsKey = "0123456789abcdef0123456789abcdef"

func TestOpenSecretStore(t *testing.T) {
	t.Run("keyring", func(t *testing.T) {
		t.Setenv(EnvSecretsKey, "")
		store, err := OpenSecretStore(t.TempDir())
		if err != nil || store.Kind() != registry.SecretStoreKeyring {
			t.Fatalf("OpenSecretStore with a keyring and no key = %v, %v, want the keyring", store, err)
		}
	})

	t.Run("none", func(t *testing.T) {
		t.Setenv(EnvSecretsKey, "")
		keyring.MockInitWithError(errors.New("no keyring here"))
		t.Cleanup(keyring.MockInit)
		store, err := OpenSecretStore(t.TempDir())
		if err != nil || store.Kind() != registry.SecretStoreNone {
			t.Fatalf("OpenSecretStore with no keyring and no key = %v, %v, want none", store, err)
		}
		if err := store.Set(uuid.New(), "s3cret"); !errors.Is(err, registry.ErrNoSecretStore) {
			t.Errorf("Set = %v, want ErrNoSecretStore", err)
		}
	})

	t.Run("encrypted file", func(t *testing.T) {
		t.Setenv(EnvSecretsKey, testSecretsKey)
		store, err := OpenSecretStore(t.TempDir())
		if err != nil || store.Kind() != registry.SecretStoreEncryptedFile {
			t.Fatalf("OpenSecretStore with a key = %v, %v, want the encrypted file", store, err)
		}
		id := uuid.New()
		if err := store.Set(id, "s3cret"); err != nil {
			t.Fatal(err)
		}
		if got, err := store.Get(id); err != nil || got != "s3cret" {
			t.Fatalf("Get = %q, %v", got, err)
		}
	})
}

// A key that cannot be used does not stop the process: OpenSecretStore
// returns a store that fails every read and write with the key's error, so
// each registry request that needs a secret reports it. The error never
// holds the key.
func TestOpenSecretStoreUnusableKey(t *testing.T) {
	for name, key := range map[string]string{
		"too short":            "short-key",
		"trailing white space": testSecretsKey + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvSecretsKey, key)
			store, err := OpenSecretStore(t.TempDir())
			if !errors.Is(err, registry.ErrSecretKey) {
				t.Fatalf("error %v, want ErrSecretKey", err)
			}
			if store == nil || store.Kind() != registry.SecretStoreEncryptedFile {
				t.Fatalf("store %v, want one of kind %s", store, registry.SecretStoreEncryptedFile)
			}
			id := uuid.New()
			_, getErr := store.Get(id)
			for op, err := range map[string]error{"Set": store.Set(id, "s3cret"), "Get": getErr, "Delete": store.Delete(id)} {
				if !errors.Is(err, registry.ErrSecretKey) {
					t.Errorf("%s = %v, want ErrSecretKey", op, err)
				}
				if err != nil && strings.Contains(err.Error(), strings.TrimSpace(key)) {
					t.Errorf("%s error %q holds the key", op, err)
				}
			}
		})
	}
}

// Without NEBI_SECRETS_KEY the store is opened on its first use, not by
// OpenSecretStore: picking it probes the OS keyring. Each method opens it,
// once. With the key set it is opened at once, so a bad key is reported at
// start.
func TestOpenSecretStoreOpensKeyringOnFirstUse(t *testing.T) {
	opened := 0
	orig := openRegistryStore
	openRegistryStore = func(dataDir, key string) (registry.SecretStore, error) {
		opened++
		return orig(dataDir, key)
	}
	t.Cleanup(func() { openRegistryStore = orig })

	id := uuid.New()
	for name, use := range map[string]func(registry.SecretStore){
		"Set":    func(s registry.SecretStore) { _ = s.Set(id, "s3cret") },
		"Get":    func(s registry.SecretStore) { _, _ = s.Get(id) },
		"Delete": func(s registry.SecretStore) { _ = s.Delete(id) },
		"Kind":   func(s registry.SecretStore) { _ = s.Kind() },
	} {
		t.Run(name, func(t *testing.T) {
			t.Setenv(EnvSecretsKey, "")
			opened = 0
			store, err := OpenSecretStore(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			if opened != 0 {
				t.Fatalf("OpenSecretStore opened the store %d times before its first use", opened)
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
			if kind := store.Kind(); kind != registry.SecretStoreKeyring {
				t.Errorf("Kind = %s, want %s", kind, registry.SecretStoreKeyring)
			}
			if opened != 1 {
				t.Errorf("the store was opened %d times, want 1", opened)
			}
		})
	}

	t.Run("key set", func(t *testing.T) {
		t.Setenv(EnvSecretsKey, testSecretsKey)
		opened = 0
		if _, err := OpenSecretStore(t.TempDir()); err != nil {
			t.Fatal(err)
		}
		if opened != 1 {
			t.Errorf("OpenSecretStore with a key opened the store %d times, want 1", opened)
		}
	})
}
