package setup

import (
	"os"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// EnvSecretsKey is the key registry passwords are encrypted with, in a file
// in the data directory. When it is not set, they go to the OS keyring, and
// with no keyring they cannot be saved (see registry.OpenSecretStore).
const EnvSecretsKey = "NEBI_SECRETS_KEY"

// OpenSecretStore returns the store for registry passwords in dataDir,
// picked by registry.OpenSecretStore from NEBI_SECRETS_KEY and the OS
// keyring.
//
// It always returns a usable store, so the process starts whatever the key
// is. A key that cannot be used, such as one that is too short, gives a
// store whose every read and write fails with the key's error, which wraps
// registry.ErrSecretKey: each registry request that needs a secret then
// reports it (409 secret_key_invalid on the client API), and the user fixes
// it by setting the variable. The returned error is that same error, for
// the caller to log; it is nil when the store works. It never holds the
// key.
func OpenSecretStore(dataDir string) (registry.SecretStore, error) {
	store, err := registry.OpenSecretStore(dataDir, os.Getenv(EnvSecretsKey))
	if err != nil {
		return unusableSecretStore{err: err}, err
	}
	return store, nil
}

// unusableSecretStore stands in for the encrypted file when
// NEBI_SECRETS_KEY cannot be used. Its Kind is the encrypted file's: the
// key is set, so that is the store in use, and "none" would tell the user
// to set a key that is already set.
type unusableSecretStore struct {
	err error
}

func (s unusableSecretStore) Set(uuid.UUID, string) error { return s.err }

func (s unusableSecretStore) Get(uuid.UUID) (string, error) { return "", s.err }

func (s unusableSecretStore) Delete(uuid.UUID) error { return s.err }

func (unusableSecretStore) Kind() string { return registry.SecretStoreEncryptedFile }
