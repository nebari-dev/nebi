package secrets

import "sync"

// MemoryStore is a Store in memory, for tests of the packages that take a
// Store. Its writes and reads can be made to fail. A MemoryStore of kind
// KindNone refuses to store, as the store of a machine with no keyring and
// no key does.
type MemoryStore struct {
	kind string

	mu        sync.Mutex
	secrets   map[string]string
	setErr    error
	getErr    error
	deleteErr error
	onWrite   func()
}

// NewMemoryStore returns an empty MemoryStore whose Kind is kind.
func NewMemoryStore(kind string) *MemoryStore {
	return &MemoryStore{kind: kind, secrets: map[string]string{}}
}

func (m *MemoryStore) Set(key, secret string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	m.beforeWrite()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.setErr != nil {
		return m.setErr
	}
	if m.kind == KindNone {
		return ErrNoSecretStore
	}
	m.secrets[key] = secret
	return nil
}

func (m *MemoryStore) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.getErr != nil {
		return "", m.getErr
	}
	secret, ok := m.secrets[key]
	if !ok {
		return "", ErrNoSecret
	}
	return secret, nil
}

func (m *MemoryStore) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	m.beforeWrite()
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.deleteErr != nil {
		return m.deleteErr
	}
	delete(m.secrets, key)
	return nil
}

func (m *MemoryStore) Kind() string { return m.kind }

// beforeWrite runs the function given to OnWrite, without the lock, so it
// may call the store.
func (m *MemoryStore) beforeWrite() {
	m.mu.Lock()
	onWrite := m.onWrite
	m.mu.Unlock()
	if onWrite != nil {
		onWrite()
	}
}

// FailSet makes every Set return err, until it is called with nil.
func (m *MemoryStore) FailSet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setErr = err
}

// FailGet makes every Get return err, until it is called with nil.
func (m *MemoryStore) FailGet(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.getErr = err
}

// FailDelete makes every Delete return err, until it is called with nil.
func (m *MemoryStore) FailDelete(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.deleteErr = err
}

// Fail makes every Set, Get and Delete return err, until it is called with
// nil.
func (m *MemoryStore) Fail(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.setErr, m.getErr, m.deleteErr = err, err, err
}

// OnWrite makes f run at the start of every Set and Delete, before the
// store does anything else. Nil removes it.
func (m *MemoryStore) OnWrite(f func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onWrite = f
}

// Stored returns the secret kept under key, and whether there is one. It
// is not affected by FailGet.
func (m *MemoryStore) Stored(key string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	secret, ok := m.secrets[key]
	return secret, ok
}

// Len is the number of secrets kept.
func (m *MemoryStore) Len() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.secrets)
}
