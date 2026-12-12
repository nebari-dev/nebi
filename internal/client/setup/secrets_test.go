package setup

import (
	"errors"
	"os"
	"testing"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"

	"github.com/nebari-dev/nebi/internal/client/secrets"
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
		if err != nil || store.Kind() != secrets.KindKeyring {
			t.Fatalf("OpenSecretStore with a keyring and no key = %v, %v, want the keyring", store, err)
		}
	})

	t.Run("none", func(t *testing.T) {
		t.Setenv(EnvSecretsKey, "")
		keyring.MockInitWithError(errors.New("no keyring here"))
		t.Cleanup(keyring.MockInit)
		store, err := OpenSecretStore(t.TempDir())
		if err != nil || store.Kind() != secrets.KindNone {
			t.Fatalf("OpenSecretStore with no keyring and no key = %v, %v, want none", store, err)
		}
		if err := store.Set(secrets.RegistryKey(uuid.New()), "s3cret"); !errors.Is(err, secrets.ErrNoSecretStore) {
			t.Errorf("Set = %v, want ErrNoSecretStore", err)
		}
	})

	t.Run("encrypted file", func(t *testing.T) {
		t.Setenv(EnvSecretsKey, testSecretsKey)
		store, err := OpenSecretStore(t.TempDir())
		if err != nil || store.Kind() != secrets.KindEncryptedFile {
			t.Fatalf("OpenSecretStore with a key = %v, %v, want the encrypted file", store, err)
		}
		id := secrets.RegistryKey(uuid.New())
		if err := store.Set(id, "s3cret"); err != nil {
			t.Fatal(err)
		}
		if got, err := store.Get(id); err != nil || got != "s3cret" {
			t.Fatalf("Get = %q, %v", got, err)
		}
	})
}

// A key that cannot be used is the returned error, and the store still
// works as far as saying which store is in use.
func TestOpenSecretStoreUnusableKey(t *testing.T) {
	t.Setenv(EnvSecretsKey, "short-key")
	store, err := OpenSecretStore(t.TempDir())
	if !errors.Is(err, secrets.ErrSecretKey) || store == nil || store.Kind() != secrets.KindEncryptedFile {
		t.Fatalf("OpenSecretStore with a short key = %v, %v, want an encrypted-file store and ErrSecretKey", store, err)
	}
}
