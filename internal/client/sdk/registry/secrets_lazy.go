package registry

import (
	"sync"

	"github.com/google/uuid"
)

// OpenSecretStoreLazily is OpenSecretStore for a process that must start
// whatever the key is: the client's composition roots and the CLI.
//
// It always returns a usable store. A key that cannot be used, such as one
// that is too short, gives a store whose every read and write fails with
// the key's error, which wraps ErrSecretKey: each registry request that
// needs a secret then reports it (409 secret_key_invalid on the client
// API), and the user fixes it by setting the variable. The returned error
// is that same error, for the caller to log; it is nil when the store
// works. It never holds the key.
//
// With a key, the store is opened here, so a key that cannot be used is
// reported at once. Without one, the store is opened on its first use:
// picking it then probes the OS keyring, which costs a subprocess on macOS
// and can ask the user to unlock the keyring on Linux, and a process that
// never reads or writes a secret need not do that.
func OpenSecretStoreLazily(dataDir, key string) (SecretStore, error) {
	if key == "" {
		return &lazySecretStore{open: func() SecretStore {
			store, err := openSecretStore(dataDir, "")
			if err != nil {
				// OpenSecretStore returns no error without a key.
				return unusableSecretStore{err: err}
			}
			return store
		}}, nil
	}
	store, err := openSecretStore(dataDir, key)
	if err != nil {
		return unusableSecretStore{err: err}, err
	}
	return store, nil
}

// openSecretStore is OpenSecretStore. Tests replace it to see when the
// store is opened.
var openSecretStore = OpenSecretStore

// lazySecretStore opens the store it stands for on its first use, and then
// passes every call on to it.
type lazySecretStore struct {
	open  func() SecretStore
	once  sync.Once
	store SecretStore
}

func (s *lazySecretStore) get() SecretStore {
	s.once.Do(func() { s.store = s.open() })
	return s.store
}

func (s *lazySecretStore) Set(id uuid.UUID, secret string) error { return s.get().Set(id, secret) }

func (s *lazySecretStore) Get(id uuid.UUID) (string, error) { return s.get().Get(id) }

func (s *lazySecretStore) Delete(id uuid.UUID) error { return s.get().Delete(id) }

func (s *lazySecretStore) Kind() string { return s.get().Kind() }

// unusableSecretStore stands in for the encrypted file when the key cannot
// be used. Its Kind is the encrypted file's: the key is set, so that is the
// store in use, and "none" would tell the user to set a key that is
// already set.
type unusableSecretStore struct {
	err error
}

func (s unusableSecretStore) Set(uuid.UUID, string) error { return s.err }

func (s unusableSecretStore) Get(uuid.UUID) (string, error) { return "", s.err }

func (s unusableSecretStore) Delete(uuid.UUID) error { return s.err }

func (unusableSecretStore) Kind() string { return SecretStoreEncryptedFile }
