package registry

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
)

// SecretStore keeps registry passwords and tokens outside the database.
type SecretStore interface {
	Set(registryID uuid.UUID, secret string) error
	// Get returns ErrNoSecret when none is stored.
	Get(registryID uuid.UUID) (string, error)
	Delete(registryID uuid.UUID) error
	// Kind is "keyring" or "file".
	Kind() string
}

// ErrNoSecret is returned by SecretStore.Get when no secret is stored for
// the registry.
var ErrNoSecret = errors.New("no secret stored for the registry")

// The kinds of SecretStore that NewSecretStore returns.
const (
	KindKeyring = "keyring"
	KindFile    = "file"
)

// SecretStoreEncryptedFile is the Kind of the store that keeps secrets in a
// file encrypted with NEBI_SECRETS_KEY.
const SecretStoreEncryptedFile = "encrypted_file"

// secretsFileName is the file in the data directory that holds the secrets
// when the OS keyring is not available.
const secretsFileName = "registry-secrets.json"

const (
	keyringService = "nebi"
	// keyringProbeUser is the entry NewSecretStore writes and deletes to
	// check that the keyring works.
	keyringProbeUser = "client-registry/probe"
)

// NewSecretStore returns a store in the OS keyring when the keyring works,
// and otherwise a store in a file under dataDir (registry-secrets.json),
// which containers and JupyterLab pods without a keyring need. Kind reports
// which one it is; the SDK prints no warning about the file.
func NewSecretStore(dataDir string) SecretStore {
	if err := keyring.Set(keyringService, keyringProbeUser, "probe"); err == nil {
		_ = keyring.Delete(keyringService, keyringProbeUser)
		return keyringStore{}
	}
	return &fileStore{path: filepath.Join(dataDir, secretsFileName)}
}

// keyringStore keeps secrets in the OS keyring, one entry per registry ID.
type keyringStore struct{}

func keyringUser(registryID uuid.UUID) string {
	return "client-registry/" + registryID.String()
}

func (keyringStore) Set(registryID uuid.UUID, secret string) error {
	return keyring.Set(keyringService, keyringUser(registryID), secret)
}

func (keyringStore) Get(registryID uuid.UUID) (string, error) {
	secret, err := keyring.Get(keyringService, keyringUser(registryID))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoSecret
	}
	return secret, err
}

func (keyringStore) Delete(registryID uuid.UUID) error {
	if err := keyring.Delete(keyringService, keyringUser(registryID)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}

func (keyringStore) Kind() string { return KindKeyring }

// fileStore keeps secrets in a JSON file, keyed by registry ID, readable
// only by its owner (mode 0600).
type fileStore struct {
	path string
	mu   sync.Mutex
}

func (f *fileStore) load() (map[string]string, error) {
	data, err := os.ReadFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	secrets := map[string]string{}
	if err := json.Unmarshal(data, &secrets); err != nil {
		return nil, fmt.Errorf("parsing %s: %w", f.path, err)
	}
	if secrets == nil {
		// The file held JSON null, which sets the map to nil.
		secrets = map[string]string{}
	}
	return secrets, nil
}

// save replaces the file with secrets. It writes a new file created with
// mode 0600 and renames it over the old one, so a crash never leaves a
// partial file and a file left with wider permissions becomes private.
func (f *fileStore) save(secrets map[string]string) error {
	data, err := json.MarshalIndent(secrets, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(f.path), "."+filepath.Base(f.path)+"-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), f.path)
}

func (f *fileStore) Set(registryID uuid.UUID, secret string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	secrets, err := f.load()
	if err != nil {
		return err
	}
	secrets[registryID.String()] = secret
	return f.save(secrets)
}

func (f *fileStore) Get(registryID uuid.UUID) (string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	secrets, err := f.load()
	if err != nil {
		return "", err
	}
	secret, ok := secrets[registryID.String()]
	if !ok {
		return "", ErrNoSecret
	}
	return secret, nil
}

func (f *fileStore) Delete(registryID uuid.UUID) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	secrets, err := f.load()
	if err != nil {
		return err
	}
	if _, ok := secrets[registryID.String()]; !ok {
		return nil
	}
	delete(secrets, registryID.String())
	return f.save(secrets)
}

func (f *fileStore) Kind() string { return KindFile }
