// Package secrets is the client's secret store: the one place registry
// passwords and tokens, and the server's tokens, are kept outside the
// database. It is shared by the client SDKs (sdk/registry, and later
// sdk/server), which take a Store from the composition roots and read no
// environment variable themselves.
//
// A secret is kept under a string key of the form <namespace>/<name>:
//
//	registry/<registry id>          a registry's password or token
//	server/<connection id>/access   a server connection's access token
//	server/<connection id>/refresh  a server connection's refresh token
//
// Nothing is ever stored in plaintext. The store is the OS keyring, an
// encrypted file in the data directory when NEBI_SECRETS_KEY is set, or none.
// See Open.
package secrets

import (
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
)

// Store keeps secrets outside the database, each under a key. A key has
// the form <namespace>/<name>, with neither part empty; any other key is
// refused with an error.
type Store interface {
	Set(key, secret string) error
	// Get returns ErrNoSecret when none is stored.
	Get(key string) (string, error)
	Delete(key string) error
	// Kind is KindKeyring, KindEncryptedFile or KindNone.
	Kind() string
}

// Errors of the store. Callers match them with errors.Is; the returned
// error usually wraps one of them with detail. No error message contains a
// secret or the key it is encrypted with.
var (
	// ErrSecretStore: the secret store could not be read or written.
	ErrSecretStore = errors.New("secret store failed")
	// ErrNoSecretStore: a secret was given, and there is no OS keyring and
	// no NEBI_SECRETS_KEY.
	ErrNoSecretStore = errors.New("no secret store: this machine has no OS keyring and NEBI_SECRETS_KEY is not set")
	// ErrSecretKey: NEBI_SECRETS_KEY is shorter than 32 characters or
	// otherwise unusable, or is not the key the secrets file was written
	// with.
	ErrSecretKey = errors.New("NEBI_SECRETS_KEY cannot be used")
	// ErrNoSecret is returned by Store.Get when no secret is stored under
	// the key.
	ErrNoSecret = errors.New("no secret stored")
	// ErrSecretUnreadable is wrapped, with ErrSecretStore, by a store's Get
	// when the store itself works but what it holds under this one key
	// cannot be read: its entry was damaged, or holds the sealed value of
	// another key. A caller can then let the entry be removed, or given a
	// new secret, without reading the old one. It is never returned for a
	// wrong key or for a store that cannot be read as a whole.
	ErrSecretUnreadable = errors.New("the stored secret cannot be read")
)

// What Store.Kind returns for the stores Open picks.
const (
	// KindKeyring: secrets are in the OS keyring.
	KindKeyring = "keyring"
	// KindEncryptedFile: secrets are in registry-secrets.json in the data
	// directory, encrypted with NEBI_SECRETS_KEY.
	KindEncryptedFile = "encrypted_file"
	// KindNone: there is nowhere to keep a secret.
	KindNone = "none"
)

// registryNamespace is the namespace of a registry's secret.
const registryNamespace = "registry"

// RegistryKey is the key of a registry's password or token.
func RegistryKey(registryID uuid.UUID) string {
	return registryNamespace + "/" + registryID.String()
}

// serverNamespace is the namespace of a server connection's tokens.
const serverNamespace = "server"

// ServerAccessKey is the key of a server connection's access token.
func ServerAccessKey(connectionID uuid.UUID) string {
	return serverNamespace + "/" + connectionID.String() + "/access"
}

// ServerRefreshKey is the key of a server connection's refresh token. Only
// a connection that signed in has one.
func ServerRefreshKey(connectionID uuid.UUID) string {
	return serverNamespace + "/" + connectionID.String() + "/refresh"
}

// checkKey refuses a key that is not <namespace>/<name>. The error names
// the key, which is never a secret.
func checkKey(key string) error {
	if namespace, name, ok := strings.Cut(key, "/"); !ok || namespace == "" || name == "" {
		return fmt.Errorf("secret store: invalid key %q: want <namespace>/<name>", key)
	}
	return nil
}

// secretsFileName is the encrypted file in the data directory. It held
// registry secrets only when it was named, and keeps the name so that the
// secrets saved then are still found.
const secretsFileName = "registry-secrets.json"

const (
	keyringService = "nebi"
	// keyringProbeUser is the entry keyringWorks writes and deletes.
	keyringProbeUser = "client-registry/probe"
)

// Open picks the store. secretsKey is the value of NEBI_SECRETS_KEY.
//
//	key      OS keyring     store
//	set      either         encrypted file in dataDir
//	not set  available      OS keyring
//	not set  not available  none
//
// The key always wins: a set key gives the same store on every start, and
// the keyring is not looked at. A key that cannot be used is an error that
// wraps ErrSecretKey; no other store is tried in its place. No secret is
// ever stored in plaintext: with no key and no keyring, storing a secret
// returns ErrNoSecretStore, and whatever needs no secret still works.
//
// Setting or unsetting NEBI_SECRETS_KEY changes which store is used, and
// nothing is moved between them. Secrets saved before the change stay in
// the store that is no longer used: they are not found until the key is set
// back or the secret is entered again, and deleting a secret deletes it
// from the store in use only, not from the other one.
//
// A store's Kind tells the API and the CLI which one is in use.
func Open(dataDir, secretsKey string) (Store, error) {
	if secretsKey != "" {
		store, err := newEncryptedFileStore(dataDir, secretsKey)
		if err != nil {
			// Not store: a nil *encryptedFileStore is a non-nil Store.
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

func (noStore) Set(key, _ string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	return ErrNoSecretStore
}

func (noStore) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	return "", ErrNoSecret
}

func (noStore) Delete(key string) error { return checkKey(key) }

func (noStore) Kind() string { return KindNone }

// keyringStore keeps secrets in the OS keyring, one entry per key. A value
// larger than one keyring entry takes is refused with the keyring's error:
// a value is never split across entries.
type keyringStore struct{}

// keyringUser is the keyring entry of key. For a registry it is
// client-registry/<registry id>, the name its secret has had from the
// start.
func keyringUser(key string) string {
	return "client-" + key
}

func (keyringStore) Set(key, secret string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	return keyring.Set(keyringService, keyringUser(key), secret)
}

func (keyringStore) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	secret, err := keyring.Get(keyringService, keyringUser(key))
	if errors.Is(err, keyring.ErrNotFound) {
		return "", ErrNoSecret
	}
	return secret, err
}

func (keyringStore) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	if err := keyring.Delete(keyringService, keyringUser(key)); err != nil && !errors.Is(err, keyring.ErrNotFound) {
		return err
	}
	return nil
}

func (keyringStore) Kind() string { return KindKeyring }
