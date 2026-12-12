package secrets

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"
)

const (
	// secretsLockName is the file a writer locks while it changes the
	// secrets file. The secrets file itself cannot be the lock, because
	// every write replaces it with a new file.
	secretsLockName = secretsFileName + ".lock"

	// secretsFileVersion is the layout of the secrets file. A file with
	// another version is refused, never guessed at.
	secretsFileVersion = 1

	// maxSecretsFileBytes is the largest secrets file that is read. It is
	// far more than any number of secrets needs, and keeps a file that
	// is not this store's from being read into memory without end.
	maxSecretsFileBytes = 16 << 20

	// minSecretKeyChars is the shortest NEBI_SECRETS_KEY accepted. HKDF is
	// not a password hash, so a short key could be guessed offline from a
	// copy of the file.
	minSecretKeyChars = 32

	// secretKeyInfo is the HKDF info string. It is this store's own, so
	// the same root secret given to a server (internal/crypto) and to a
	// client yields different keys.
	secretKeyInfo = "nebi/v1/client-secrets"

	// sealedPrefix marks a sealed value: enc:v1:<base64(nonce, ciphertext,
	// tag)>, the format internal/crypto uses for the server's registry
	// passwords.
	sealedPrefix = "enc:v1:"

	// checkAAD and checkValue are the additional data and the plaintext of
	// the file's check value, which tells whether the file was written
	// with the current key. They date from when the file held registry
	// secrets only, and cannot change without making every file unreadable.
	checkAAD   = secretKeyInfo + "/check"
	checkValue = "nebi registry secrets"
)

// secretAAD is the additional data the secret of key is sealed with. It
// ties the sealed value to this store and this key, so a value moved to
// another key's entry, or to the check value, does not open. For a
// registry it is nebi/v1/client-secrets/registry/<registry id>, as it has
// been from the start. The key cannot be "check": it has no "/".
func secretAAD(key string) string {
	return secretKeyInfo + "/" + key
}

// entryName is the name of the entry of key in the file's secrets map.
// The file was first written when it held registry secrets only, and named
// each by the registry ID alone, so registry/<id> keeps the name <id> and
// the secrets saved then are still found. Every other key is its own name.
//
// No two keys share a name: a name without "/" comes only from
// registry/<name>, and every other key, being <namespace>/<name>, has a
// "/" in its name.
func entryName(key string) string {
	if name, ok := strings.CutPrefix(key, registryNamespace+"/"); ok && !strings.Contains(name, "/") {
		return name
	}
	return key
}

// secretsFile is the layout of registry-secrets.json.
type secretsFile struct {
	Version int `json:"version"`
	// Check is checkValue, sealed.
	Check string `json:"check"`
	// Secrets holds each sealed secret under the entryName of its key.
	Secrets map[string]string `json:"secrets"`
}

// encryptedFileStore keeps secrets in registry-secrets.json in the data
// directory, each sealed on its own with AES-256-GCM under a key derived
// from NEBI_SECRETS_KEY. It protects the file at rest: a volume snapshot, a
// backup, a shared home directory. It does not protect against a process
// that can read the environment of the nebi process.
//
// It holds the cipher and not the key, and prints as its path, so that
// printing or logging a store shows no key material.
type encryptedFileStore struct {
	path     string
	lockPath string
	aead     cipher.AEAD

	// mu keeps this store's own writers from queuing on the file lock.
	mu sync.Mutex
}

// deriveSecretsKey checks NEBI_SECRETS_KEY and derives the AES-256 key from
// it with HKDF-SHA256. Every error wraps ErrSecretKey, and none contains
// the key.
func deriveSecretsKey(key string) ([]byte, error) {
	var problem string
	switch {
	case !utf8.ValidString(key):
		problem = "is not valid UTF-8"
	case strings.TrimSpace(key) != key:
		problem = "starts or ends with white space, such as a trailing newline"
	case strings.ContainsFunc(key, func(r rune) bool { return !unicode.IsPrint(r) }):
		// Not printable: control characters, and characters that are not
		// seen, such as a zero-width space, a byte order mark, a text
		// direction mark or a space other than the plain one.
		problem = "contains a character that is not printable, such as a control or zero-width character"
	case utf8.RuneCountInString(key) < minSecretKeyChars:
		problem = fmt.Sprintf("is shorter than %d characters", minSecretKeyChars)
	}
	if problem != "" {
		return nil, fmt.Errorf("%w: it %s (a key can be made with: openssl rand -base64 32)", ErrSecretKey, problem)
	}
	derived, err := hkdf.Key(sha256.New, []byte(key), nil, secretKeyInfo, 32)
	if err != nil {
		return nil, fmt.Errorf("%w: deriving the encryption key failed", ErrSecretKey)
	}
	return derived, nil
}

// newEncryptedFileStore returns the store for dataDir and the value of
// NEBI_SECRETS_KEY. It does not read or write the file.
func newEncryptedFileStore(dataDir, key string) (*encryptedFileStore, error) {
	if dataDir == "" {
		return nil, errors.New("secret store: the encrypted file needs the data directory")
	}
	derived, err := deriveSecretsKey(key)
	if err != nil {
		return nil, err
	}
	defer clear(derived)
	block, err := aes.NewCipher(derived)
	if err != nil {
		return nil, fmt.Errorf("%w: preparing the cipher failed", ErrSecretKey)
	}
	// A fresh random 96-bit nonce is made for every Seal and put in front
	// of the ciphertext.
	aead, err := cipher.NewGCMWithRandomNonce(block)
	if err != nil {
		return nil, fmt.Errorf("%w: preparing the cipher failed", ErrSecretKey)
	}
	return &encryptedFileStore{
		path:     filepath.Join(dataDir, secretsFileName),
		lockPath: filepath.Join(dataDir, secretsLockName),
		aead:     aead,
	}, nil
}

// String is the store's path. It keeps %v and %+v from printing the
// store's fields.
func (f *encryptedFileStore) String() string { return "encrypted secret file " + f.path }

// GoString is String, for %#v.
func (f *encryptedFileStore) GoString() string { return f.String() }

func (f *encryptedFileStore) Kind() string { return KindEncryptedFile }

// seal encrypts plaintext with a fresh nonce and ties it to aad.
func (f *encryptedFileStore) seal(aad, plaintext string) string {
	sealed := f.aead.Seal(nil, nil, []byte(plaintext), []byte(aad))
	return sealedPrefix + base64.StdEncoding.EncodeToString(sealed)
}

// errNotSealed: a value is not in the enc:v1:<base64> format. Such a value
// is never read as plaintext.
var errNotSealed = errors.New("not a sealed value")

// errNotOpened: a sealed value does not open with this key and this
// additional data: the key is another one, or the value was changed or
// moved.
var errNotOpened = errors.New("the sealed value does not open")

// open decrypts a sealed value that was tied to aad. It returns no part of
// the plaintext unless the whole value is authentic.
func (f *encryptedFileStore) open(aad, value string) (string, error) {
	encoded, ok := strings.CutPrefix(value, sealedPrefix)
	if !ok || strings.ContainsAny(encoded, "\r\n") {
		return "", errNotSealed
	}
	// Strict, with the check above, leaves one encoding for each value.
	sealed, err := base64.StdEncoding.Strict().DecodeString(encoded)
	if err != nil {
		return "", errNotSealed
	}
	plaintext, err := f.aead.Open(nil, nil, sealed, []byte(aad))
	if err != nil {
		return "", errNotOpened
	}
	return string(plaintext), nil
}

// damaged is the error for a file that is not what this store wrote. The
// file's contents are not quoted.
func (f *encryptedFileStore) damaged(what string) error {
	return fmt.Errorf("%w: %s is damaged: %s", ErrSecretStore, f.path, what)
}

// lockWait is how long a writer waits for the lock before it gives up. A
// writer holds the lock for one read and one write of a small file, so
// this is only reached when a process is stuck while holding it.
var lockWait = 10 * time.Second

// readBytes returns the bytes of the secrets file, and false when there is
// none. Only a regular file of a sane size is read: not a link, a
// directory, a named pipe or a device, which could be waited on or read
// without end.
func (f *encryptedFileStore) readBytes() ([]byte, bool, error) {
	info, err := os.Lstat(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	if !info.Mode().IsRegular() {
		return nil, false, f.damaged("it is not a regular file")
	}
	file, err := openSecretsFile(f.path)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	defer file.Close()
	// Again, on what was opened: the path could have been given to
	// something else since the first look.
	info, err = file.Stat()
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	if !info.Mode().IsRegular() {
		return nil, false, f.damaged("it is not a regular file")
	}
	data, err := io.ReadAll(io.LimitReader(file, maxSecretsFileBytes+1))
	if err != nil {
		return nil, false, fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	if len(data) > maxSecretsFileBytes {
		return nil, false, f.damaged(fmt.Sprintf("it is larger than %d bytes", maxSecretsFileBytes))
	}
	return data, true, nil
}

// read returns the secrets file, or nil when there is none. It checks the
// layout, the version and, with the check value, the key, so nothing is
// read from or written over a file that was written with another key.
func (f *encryptedFileStore) read() (*secretsFile, error) {
	data, ok, err := f.readBytes()
	if err != nil || !ok {
		return nil, err
	}
	var file secretsFile
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&file); err != nil {
		return nil, f.damaged("it is not a secrets file")
	}
	if _, err := dec.Token(); err != io.EOF {
		return nil, f.damaged("it has data after its end")
	}
	if file.Version != secretsFileVersion {
		return nil, fmt.Errorf("%w: %s has version %d, and this nebi reads version %d",
			ErrSecretStore, f.path, file.Version, secretsFileVersion)
	}
	check, err := f.open(checkAAD, file.Check)
	switch {
	case errors.Is(err, errNotSealed):
		return nil, f.damaged("its check value is not sealed")
	case err != nil:
		return nil, fmt.Errorf("%w: it is not the key %s was written with, or the file is damaged. Set the key it was written with, or delete the file and enter the secrets again",
			ErrSecretKey, f.path)
	case check != checkValue:
		return nil, f.damaged("its check value is not the expected one")
	}
	if file.Secrets == nil {
		file.Secrets = map[string]string{}
	}
	return &file, nil
}

// write replaces the secrets file. It writes a new file created with mode
// 0600 and renames it over the old one, so a crash never leaves a partial
// file and a reader sees the old file or the new one. The caller holds the
// lock.
func (f *encryptedFileStore) write(file *secretsFile) error {
	data, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	// A writer that was killed left its temporary file. The lock is held,
	// so no writer that takes it has one in use now.
	tmpPattern := filepath.Join(filepath.Dir(f.path), "."+filepath.Base(f.path)+"-*")
	if leftovers, err := filepath.Glob(tmpPattern); err == nil {
		for _, leftover := range leftovers {
			_ = os.Remove(leftover)
		}
	}
	tmp, err := os.CreateTemp(filepath.Dir(tmpPattern), filepath.Base(tmpPattern))
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	defer os.Remove(tmp.Name()) // fails harmlessly once renamed
	_, err = tmp.Write(append(data, '\n'))
	if err == nil {
		err = tmp.Sync()
	}
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = replaceFile(tmp.Name(), f.path)
	}
	if err != nil {
		return fmt.Errorf("%w: %w", ErrSecretStore, err)
	}
	return nil
}

// lock takes the lock that every writer takes, in this process and in
// others: the CLI and the app share the data directory. It waits up to
// lockWait for another writer to let go, then gives up, so a process that
// is stuck while holding the lock does not make every other writer wait
// for ever. The file is opened again for every try.
func (f *encryptedFileStore) lock() (release func(), err error) {
	deadline := time.Now().Add(lockWait)
	for {
		file, err := openLockFile(f.lockPath)
		if err != nil {
			return nil, fmt.Errorf("%w: opening the lock file: %w", ErrSecretStore, err)
		}
		if err := checkLockFile(file); err != nil {
			file.Close()
			return nil, fmt.Errorf("%w: the lock file %s cannot be used: %w", ErrSecretStore, f.lockPath, err)
		}
		err = tryLockFile(file)
		if err == nil {
			return func() {
				_ = unlockFile(file)
				file.Close()
			}, nil
		}
		file.Close()
		if !errors.Is(err, errLockHeld) {
			return nil, fmt.Errorf("%w: locking %s: %w", ErrSecretStore, f.lockPath, err)
		}
		if !time.Now().Before(deadline) {
			return nil, fmt.Errorf("%w: another process has held the lock %s for more than %s", ErrSecretStore, f.lockPath, lockWait)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// update changes the secrets file under the lock. The file is read again
// once the lock is held, so a change another writer made in the meantime
// is kept. change reports whether it changed anything; when it did not,
// nothing is written.
func (f *encryptedFileStore) update(change func(*secretsFile) bool) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	release, err := f.lock()
	if err != nil {
		return err
	}
	defer release()
	file, err := f.read()
	if err != nil {
		return err
	}
	if file == nil {
		file = &secretsFile{
			Version: secretsFileVersion,
			Check:   f.seal(checkAAD, checkValue),
			Secrets: map[string]string{},
		}
	}
	if !change(file) {
		return nil
	}
	return f.write(file)
}

func (f *encryptedFileStore) Set(key, secret string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	return f.update(func(file *secretsFile) bool {
		file.Secrets[entryName(key)] = f.seal(secretAAD(key), secret)
		return true
	})
}

// Get reads without the lock: a write replaces the file in one step, so a
// reader sees a whole file.
func (f *encryptedFileStore) Get(key string) (string, error) {
	if err := checkKey(key); err != nil {
		return "", err
	}
	file, err := f.read()
	if err != nil {
		return "", err
	}
	if file == nil {
		return "", ErrNoSecret
	}
	sealed, ok := file.Secrets[entryName(key)]
	if !ok {
		return "", ErrNoSecret
	}
	secret, err := f.open(secretAAD(key), sealed)
	if err != nil {
		// The key is right, or read would have failed: it is this entry
		// that is damaged, or was moved here from another key's.
		return "", fmt.Errorf("%w (%w)", f.damaged(fmt.Sprintf("the secret %s does not open", key)), ErrSecretUnreadable)
	}
	return secret, nil
}

func (f *encryptedFileStore) Delete(key string) error {
	if err := checkKey(key); err != nil {
		return err
	}
	// Look first, so that deleting a secret that is not there creates
	// neither file. The key is still checked when there is a file.
	file, err := f.read()
	if err != nil {
		return err
	}
	if file == nil {
		return nil
	}
	name := entryName(key)
	if _, ok := file.Secrets[name]; !ok {
		return nil
	}
	return f.update(func(file *secretsFile) bool {
		if _, ok := file.Secrets[name]; !ok {
			return false
		}
		delete(file.Secrets, name)
		return true
	})
}
