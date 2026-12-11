package secrets

import "sync"

// OpenLazily is Open for a process that must start whatever the key is:
// the client's composition roots and the CLI.
//
// It always returns a usable store. A key that cannot be used, such as one
// that is too short, gives a store whose every read and write fails with
// the key's error, which wraps ErrSecretKey: each request that needs a
// secret then reports it (409 secret_key_invalid on the client API), and
// the user fixes it by setting the variable. The returned error is that
// same error, for the caller to log; it is nil when the store works. It
// never holds the key.
//
// With a key, the store is opened here, so a key that cannot be used is
// reported at once. Without one, the store is opened on its first use:
// picking it then probes the OS keyring, which costs a subprocess on macOS
// and can ask the user to unlock the keyring on Linux, and a process that
// never reads or writes a secret need not do that.
func OpenLazily(dataDir, secretsKey string) (Store, error) {
	if secretsKey == "" {
		return &lazyStore{open: func() Store {
			store, err := openStore(dataDir, "")
			if err != nil {
				// Open returns no error without a key.
				return unusableStore{err: err}
			}
			return store
		}}, nil
	}
	store, err := openStore(dataDir, secretsKey)
	if err != nil {
		return unusableStore{err: err}, err
	}
	return store, nil
}

// openStore is Open. Tests replace it to see when the store is opened.
var openStore = Open

// lazyStore opens the store it stands for on its first use, and then
// passes every call on to it.
type lazyStore struct {
	open  func() Store
	once  sync.Once
	store Store
}

func (s *lazyStore) get() Store {
	s.once.Do(func() { s.store = s.open() })
	return s.store
}

func (s *lazyStore) Set(key, secret string) error { return s.get().Set(key, secret) }

func (s *lazyStore) Get(key string) (string, error) { return s.get().Get(key) }

func (s *lazyStore) Delete(key string) error { return s.get().Delete(key) }

func (s *lazyStore) Kind() string { return s.get().Kind() }

// unusableStore stands in for the encrypted file when the key cannot be
// used. Its Kind is the encrypted file's: the key is set, so that is the
// store in use, and "none" would tell the user to set a key that is
// already set.
type unusableStore struct {
	err error
}

func (s unusableStore) Set(string, string) error { return s.err }

func (s unusableStore) Get(string) (string, error) { return "", s.err }

func (s unusableStore) Delete(string) error { return s.err }

func (unusableStore) Kind() string { return KindEncryptedFile }
