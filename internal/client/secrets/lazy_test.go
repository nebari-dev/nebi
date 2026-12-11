package secrets

import (
	"errors"
	"strings"
	"testing"
)

// A key that cannot be used does not stop the process: OpenLazily returns
// a store that fails every read and write with the key's error, so each
// request that needs a secret reports it. The error never holds the key.
func TestOpenLazilyUnusableKey(t *testing.T) {
	for name, key := range map[string]string{
		"too short":            "short-key",
		"trailing white space": testSecretsKey + "\n",
	} {
		t.Run(name, func(t *testing.T) {
			store, err := OpenLazily(t.TempDir(), key)
			if !errors.Is(err, ErrSecretKey) {
				t.Fatalf("error %v, want ErrSecretKey", err)
			}
			if store == nil || store.Kind() != KindEncryptedFile {
				t.Fatalf("store %v, want one of kind %s", store, KindEncryptedFile)
			}
			id := newKey(false)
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

// Without a key the store is opened on its first use, not by OpenLazily:
// picking it probes the OS keyring. Each method opens it, once. With a key
// it is opened at once, so a bad key is reported at start.
func TestOpenLazilyOpensKeyringOnFirstUse(t *testing.T) {
	opened := 0
	orig := openStore
	openStore = func(dataDir, secretsKey string) (Store, error) {
		opened++
		return orig(dataDir, secretsKey)
	}
	t.Cleanup(func() { openStore = orig })

	id := newKey(false)
	for name, use := range map[string]func(Store){
		"Set":    func(s Store) { _ = s.Set(id, "s3cret") },
		"Get":    func(s Store) { _, _ = s.Get(id) },
		"Delete": func(s Store) { _ = s.Delete(id) },
		"Kind":   func(s Store) { _ = s.Kind() },
	} {
		t.Run(name, func(t *testing.T) {
			opened = 0
			store, err := OpenLazily(t.TempDir(), "")
			if err != nil {
				t.Fatal(err)
			}
			if opened != 0 {
				t.Fatalf("OpenLazily opened the store %d times before its first use", opened)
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
			if kind := store.Kind(); kind != KindKeyring {
				t.Errorf("Kind = %s, want %s", kind, KindKeyring)
			}
			if opened != 1 {
				t.Errorf("the store was opened %d times, want 1", opened)
			}
		})
	}

	t.Run("key set", func(t *testing.T) {
		opened = 0
		if _, err := OpenLazily(t.TempDir(), testSecretsKey); err != nil {
			t.Fatal(err)
		}
		if opened != 1 {
			t.Errorf("OpenLazily with a key opened the store %d times, want 1", opened)
		}
	})
}
