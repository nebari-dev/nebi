package registry

import (
	"errors"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
)

// SecretStore keeps registry passwords and tokens outside the database.
type SecretStore interface {
	Set(registryID uuid.UUID, secret string) error
	// Get returns ErrNoSecret when none is stored.
	Get(registryID uuid.UUID) (string, error)
	Delete(registryID uuid.UUID) error
	// Kind is "keyring", "encrypted_file" or "none".
	Kind() string
}

// ErrNoSecret is returned by SecretStore.Get when no secret is stored for
// the registry.
var ErrNoSecret = errors.New("no secret stored for the registry")

// errSecretUnreadable is wrapped, with ErrSecretStore, by a store's Get
// when the store itself works but what it holds for this one registry
// cannot be read: its entry was damaged, or holds another registry's
// sealed value. The service lets such a registry be removed, or given a
// new secret, without reading the old one. It is never returned for a
// wrong key or for a store that cannot be read as a whole.
var errSecretUnreadable = errors.New("the stored secret cannot be read")

// What SecretStore.Kind returns for the stores OpenSecretStore picks.
const (
	// SecretStoreKeyring: secrets are in the OS keyring.
	SecretStoreKeyring = "keyring"
	// SecretStoreEncryptedFile: secrets are in registry-secrets.json in
	// the data directory, encrypted with NEBI_SECRETS_KEY.
	SecretStoreEncryptedFile = "encrypted_file"
	// SecretStoreNone: there is nowhere to keep a secret.
	SecretStoreNone = "none"
)

// secretsFileName is the encrypted file in the data directory.
const secretsFileName = "registry-secrets.json"

const (
	keyringService = "nebi"
	// keyringProbeUser is the entry keyringWorks writes and deletes.
	keyringProbeUser = "client-registry/probe"
)

// OpenSecretStore picks the store. key is the value of NEBI_SECRETS_KEY.
//
//	key      OS keyring     store
//	set      either         encrypted file in dataDir
//	not set  available      OS keyring
//	not set  not available  none
//
// The key always wins: a set key gives the same store on every start, and
// the keyring is not looked at. A key that cannot be used is an error that
// wraps ErrSecretKey; no other store is tried in its place. No secret is
// ever stored in plaintext: with no key and no keyring, registries without
// credentials work and storing a secret returns ErrNoSecretStore.
//
// Setting or unsetting NEBI_SECRETS_KEY changes which store is used, and
// nothing is moved between them. Secrets saved before the change stay in
// the store that is no longer used: their registries show no secret until
// the key is set back or the secret is entered again, and removing a
// registry deletes its secret from the store in use only, not from the
// other one.
//
// A store's Kind tells the API and the CLI which one is in use.
func OpenSecretStore(dataDir, key string) (SecretStore, error) {
	if key != "" {
		store, err := newEncryptedFileStore(dataDir, key)
		if err != nil {
			// Not store: a nil *encryptedFileStore is a non-nil SecretStore.
			return nil, err
		}
		return store, nil
	}
	if keyringWorks() {
		return keyringStore{}, nil
	}
	return noStore{}, nil
}

// keyringWorks reports whether the OS keyring takes and gives up an entry.
// Tests replace it to see when it is called.
var keyringWorks = func() bool {
	if err := keyring.Set(keyringService, keyringProbeUser, "probe"); err != nil {
		return false
	}
	_ = keyring.Delete(keyringService, keyringProbeUser)
	return true
}

// noStore is the store of a machine with no OS keyring and no
// NEBI_SECRETS_KEY. It holds nothing and refuses to store.
type noStore struct{}

func (noStore) Set(uuid.UUID, string) error { return ErrNoSecretStore }

func (noStore) Get(uuid.UUID) (string, error) { return "", ErrNoSecret }

func (noStore) Delete(uuid.UUID) error { return nil }

func (noStore) Kind() string { return SecretStoreNone }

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

func (keyringStore) Kind() string { return SecretStoreKeyring }
