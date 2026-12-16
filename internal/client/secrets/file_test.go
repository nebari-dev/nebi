package secrets

import (
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
)

// testSecretsKey and otherSecretsKey are two values of NEBI_SECRETS_KEY.
const (
	testSecretsKey  = "test-key-0123456789-abcdefghijklmnopqrstuvwxyz"
	otherSecretsKey = "other-key-0123456789-abcdefghijklmnopqrstuvwxyz"
)

func newTestFileStore(t *testing.T, dir, key string) *encryptedFileStore {
	t.Helper()
	store, err := newEncryptedFileStore(dir, key)
	if err != nil {
		t.Fatalf("newEncryptedFileStore: %v", err)
	}
	return store
}

// readSecretsFile returns the secrets file's bytes and its parsed layout.
func readSecretsFile(t *testing.T, dir string) ([]byte, secretsFile) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(dir, secretsFileName))
	if err != nil {
		t.Fatalf("reading the secrets file: %v", err)
	}
	var file secretsFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatalf("parsing the secrets file: %v", err)
	}
	return data, file
}

func writeSecretsFile(t *testing.T, dir string, file secretsFile) {
	t.Helper()
	data, err := json.Marshal(file)
	if err != nil {
		t.Fatal(err)
	}
	writeRawSecretsFile(t, dir, data)
}

func writeRawSecretsFile(t *testing.T, dir string, data []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, secretsFileName), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// isStoreError reports whether err is one of the typed errors a damaged
// or foreign file may give.
func isStoreError(err error) bool {
	return errors.Is(err, ErrSecretKey) || errors.Is(err, ErrSecretStore)
}

func TestEncryptedFileStore(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	if store.Kind() != KindEncryptedFile || KindEncryptedFile != "encrypted_file" {
		t.Fatalf("Kind: got %q, want encrypted_file", store.Kind())
	}
	testStore(t, store)

	// Secrets survive a new store over the same directory with the same
	// key, including an empty one and one that is not text.
	secrets := map[string]string{
		newKey(false): "persisted",
		newKey(true):  "",
		newKey(false): "tok\x00\xff\n with spaces and é",
		newKey(true):  strings.Repeat("long-token-", 500),
	}
	for id, secret := range secrets {
		if err := store.Set(id, secret); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	reopened := newTestFileStore(t, dir, testSecretsKey)
	for id, secret := range secrets {
		if got, err := reopened.Get(id); err != nil || got != secret {
			t.Fatalf("Get from a new store: got %q, %v; want %q", got, err, secret)
		}
	}
}

func TestEncryptedFileIsPrivate(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Unix file modes do not apply on Windows")
	}
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	if err := store.Set(newKey(false), "x"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	checkMode(t, filepath.Join(dir, secretsFileName))
	checkMode(t, filepath.Join(dir, secretsLockName))

	// A file left with wider permissions is made private on the next write.
	if err := os.Chmod(filepath.Join(dir, secretsFileName), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(newKey(false), "y"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	checkMode(t, filepath.Join(dir, secretsFileName))

	// No temporary file is left behind.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 2 {
		t.Fatalf("the data directory holds %d files, want the secrets file and its lock: %v", len(entries), entries)
	}
}

// TestEncryptedFileHoldsNoPlaintext stores known secrets and looks for
// them, and for the key, in every file of the data directory.
func TestEncryptedFileHoldsNoPlaintext(t *testing.T) {
	const secret = "pa55-leak-canary-7f3a"
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	a, b := newKey(false), newKey(false)
	for id, s := range map[string]string{a: secret, b: secret + "-second"} {
		if err := store.Set(id, s); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	if err := store.Set(a, secret); err != nil { // a rewrite
		t.Fatalf("Set: %v", err)
	}
	if err := store.Delete(b); err != nil {
		t.Fatalf("Delete: %v", err)
	}

	derived, err := deriveSecretsKey(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	needles := map[string][]byte{
		"the secret":             []byte(secret),
		"the secret in base64":   []byte(base64.StdEncoding.EncodeToString([]byte(secret))),
		"the secret in hex":      []byte(hex.EncodeToString([]byte(secret))),
		"NEBI_SECRETS_KEY":       []byte(testSecretsKey),
		"the derived key":        derived,
		"the derived key in hex": []byte(hex.EncodeToString(derived)),
		"the derived key in b64": []byte(base64.StdEncoding.EncodeToString(derived)),
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("nothing was written")
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		for what, needle := range needles {
			if bytes.Contains(data, needle) {
				t.Errorf("%s holds %s", entry.Name(), what)
			}
		}
	}

	_, file := readSecretsFile(t, dir)
	if file.Version != 1 || !strings.HasPrefix(file.Check, "enc:v1:") || len(file.Secrets) != 1 {
		t.Fatalf("unexpected layout: %+v", file)
	}
	for id, sealed := range file.Secrets {
		if id != entryName(a) || !strings.HasPrefix(sealed, "enc:v1:") {
			t.Fatalf("entry %q is %q, want the sealed secret of %s", id, sealed, a)
		}
	}
}

func TestSecretsKeyIsChecked(t *testing.T) {
	bad := map[string]string{
		"31 characters":            strings.Repeat("k", 31),
		"31 characters, 62 bytes":  strings.Repeat("é", 31),
		"leading space":            " " + strings.Repeat("k", 40),
		"trailing newline":         strings.Repeat("k", 40) + "\n",
		"trailing no-break space":  strings.Repeat("k", 40) + " ",
		"only spaces":              strings.Repeat(" ", 40),
		"tab inside":               strings.Repeat("k", 20) + "\t" + strings.Repeat("k", 20),
		"byte order mark in front": "\ufeff" + strings.Repeat("k", 40),
		"zero-width space at end":  strings.Repeat("k", 40) + "\u200b",
		"zero-width joiner inside": strings.Repeat("k", 20) + "\u200d" + strings.Repeat("k", 20),
		"direction mark inside":    strings.Repeat("k", 20) + "\u202e" + strings.Repeat("k", 20),
		"line separator inside":    strings.Repeat("k", 20) + "\u2028" + strings.Repeat("k", 20),
		"no-break space inside":    strings.Repeat("k", 20) + "\u00a0" + strings.Repeat("k", 20),
		"31 and a zero-width one":  strings.Repeat("k", 31) + "\u200d",
		"NUL inside":               strings.Repeat("k", 20) + "\x00" + strings.Repeat("k", 20),
		"not UTF-8":                strings.Repeat("k", 40) + "\xff",
		"one character":            "k",
		"a 16-byte key in base64":  "c2l4dGVlbi1ieXRlLWtleSE=",
		"a 256-bit key as 31 runs": strings.Repeat("ab", 15) + "c",
	}
	for name, key := range bad {
		dir := t.TempDir()
		store, err := newEncryptedFileStore(dir, key)
		if !errors.Is(err, ErrSecretKey) || store != nil {
			t.Errorf("%s: got %v, %v; want no store and ErrSecretKey", name, store, err)
			continue
		}
		if trimmed := strings.TrimSpace(key); len(trimmed) >= 16 && strings.Contains(err.Error(), trimmed) {
			t.Errorf("%s: the error contains the key: %v", name, err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("%s: a refused key wrote to the data directory: %v", name, entries)
		}
	}

	good := map[string]string{
		"32 characters":             strings.Repeat("k", 32),
		"32 characters, not ASCII":  strings.Repeat("é", 32),
		"openssl rand -base64 32":   "3q2+7wABAgMEBQYHCAkKCwwNDg8QERITFBUWFxgZGhs=",
		"a passphrase with spaces":  "correct horse battery staple and then some",
		"longer than a hash block":  strings.Repeat("k", 300),
		"openssl rand -hex 32":      strings.Repeat("0123456789abcdef", 4),
		"symbols":                   "!@#$%^&*()_+-=[]{}|;':\",./<>?`~ and more",
		"32 characters with spaces": strings.Repeat("k", 15) + "  " + strings.Repeat("k", 15),
	}
	for name, key := range good {
		if _, err := newEncryptedFileStore(t.TempDir(), key); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}

	if _, err := newEncryptedFileStore("", testSecretsKey); err == nil {
		t.Error("no data directory: want an error")
	}
}

// The secrets file as its format is written down, with nothing of this
// package's code: the tests below decrypt what the store wrote, and seal
// what it must read, with this independent implementation.
//
//   - The key is HKDF-SHA256 (RFC 5869) of NEBI_SECRETS_KEY, with no salt
//     and the info "nebi/v1/client-secrets", 32 bytes long.
//   - The file is JSON: {"version": 1, "check": <sealed>, "secrets":
//     {<entry name>: <sealed>}}. The entry name of registry/<id> is <id>,
//     and of any other key the key itself.
//   - A sealed value is "enc:v1:" and the standard base64, with padding, of
//     a 12-byte nonce, the AES-256-GCM ciphertext and its 16-byte tag.
//   - The additional data of the check value is
//     "nebi/v1/client-secrets/check", and its plaintext "nebi registry
//     secrets". The additional data of the secret of a key is
//     "nebi/v1/client-secrets/<key>".
const (
	formatInfo       = "nebi/v1/client-secrets"
	formatCheckAAD   = "nebi/v1/client-secrets/check"
	formatCheckValue = "nebi registry secrets"
	formatPrefix     = "enc:v1:"
)

// formatKey derives a key from root and info as RFC 5869 does, by hand:
// with no salt, extract is HMAC-SHA256 keyed with 32 zero bytes, and 32
// bytes of output are one block of expand, HMAC-SHA256(PRK, info || 0x01).
func formatKey(root, info string) []byte {
	extract := hmac.New(sha256.New, make([]byte, sha256.Size))
	extract.Write([]byte(root))
	prk := extract.Sum(nil)
	expand := hmac.New(sha256.New, prk)
	expand.Write([]byte(info))
	expand.Write([]byte{1})
	return expand.Sum(nil)
}

func formatAEAD(t *testing.T, key []byte) cipher.AEAD {
	t.Helper()
	block, err := aes.NewCipher(key)
	if err != nil {
		t.Fatal(err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		t.Fatal(err)
	}
	return aead
}

// formatSeal seals plaintext under key and aad, with a random nonce.
func formatSeal(t *testing.T, key []byte, aad, plaintext string) string {
	t.Helper()
	aead := formatAEAD(t, key)
	nonce := make([]byte, aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		t.Fatal(err)
	}
	sealed := aead.Seal(nonce, nonce, []byte(plaintext), []byte(aad))
	return formatPrefix + base64.StdEncoding.EncodeToString(sealed)
}

// formatOpen opens a sealed value under key and aad.
func formatOpen(t *testing.T, key []byte, aad, value string) (string, error) {
	t.Helper()
	encoded, ok := strings.CutPrefix(value, formatPrefix)
	if !ok {
		return "", fmt.Errorf("%q does not start with %s", value, formatPrefix)
	}
	sealed, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		return "", err
	}
	aead := formatAEAD(t, key)
	if len(sealed) < aead.NonceSize()+aead.Overhead() {
		return "", fmt.Errorf("a sealed value of %d bytes", len(sealed))
	}
	plaintext, err := aead.Open(nil, sealed[:aead.NonceSize()], sealed[aead.NonceSize():], []byte(aad))
	return string(plaintext), err
}

// TestSecretsFileFormat decrypts the file the store wrote with the
// independent implementation above, and has the store read a file that
// implementation wrote.
func TestSecretsFileFormat(t *testing.T) {
	key := formatKey(testSecretsKey, formatInfo)
	if derived, err := deriveSecretsKey(testSecretsKey); err != nil || !bytes.Equal(derived, key) {
		t.Fatalf("the store derives another key than HKDF-SHA256 with info %q: %v", formatInfo, err)
	}

	t.Run("the store's file opens", func(t *testing.T) {
		dir := t.TempDir()
		store := newTestFileStore(t, dir, testSecretsKey)
		registryID := uuid.New()
		registry, server := RegistryKey(registryID), newKey(true)
		want := map[string]string{registry: "registry-secret", server: "server-token"}
		for k, secret := range want {
			if err := store.Set(k, secret); err != nil {
				t.Fatalf("Set %s: %v", k, err)
			}
		}

		data, err := os.ReadFile(filepath.Join(dir, "registry-secrets.json"))
		if err != nil {
			t.Fatal(err)
		}
		var file struct {
			Version int               `json:"version"`
			Check   string            `json:"check"`
			Secrets map[string]string `json:"secrets"`
		}
		dec := json.NewDecoder(bytes.NewReader(data))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&file); err != nil {
			t.Fatalf("the file is not the documented JSON: %v\n%s", err, data)
		}
		if file.Version != 1 {
			t.Errorf("version = %d, want 1", file.Version)
		}
		if got, err := formatOpen(t, key, formatCheckAAD, file.Check); err != nil || got != formatCheckValue {
			t.Errorf("the check value opens to %q, %v; want %q", got, err, formatCheckValue)
		}
		names := map[string]string{registry: registryID.String(), server: server}
		if len(file.Secrets) != len(names) {
			t.Errorf("secrets = %v, want the entries %v", file.Secrets, names)
		}
		for k, name := range names {
			sealed, ok := file.Secrets[name]
			if !ok {
				t.Errorf("no entry %q for %s", name, k)
				continue
			}
			if got, err := formatOpen(t, key, formatInfo+"/"+k, sealed); err != nil || got != want[k] {
				t.Errorf("the entry of %s opens to %q, %v; want %q", k, got, err, want[k])
			}
			// The additional data ties the value to its key: without it, or
			// with the check's, it does not open.
			for _, aad := range []string{"", formatCheckAAD} {
				if got, err := formatOpen(t, key, aad, sealed); err == nil {
					t.Errorf("the entry of %s opens with the additional data %q: %q", k, aad, got)
				}
			}
		}
	})

	t.Run("the store reads a file written to the format", func(t *testing.T) {
		dir := t.TempDir()
		registryID := uuid.New()
		registry, server := RegistryKey(registryID), newKey(true)
		writeRawSecretsFile(t, dir, fmt.Appendf(nil, `{"version":1,"check":%q,"secrets":{%q:%q,%q:%q}}`,
			formatSeal(t, key, formatCheckAAD, formatCheckValue),
			registryID.String(), formatSeal(t, key, formatInfo+"/"+registry, "written-elsewhere"),
			server, formatSeal(t, key, formatInfo+"/"+server, "token-elsewhere")))
		store := newTestFileStore(t, dir, testSecretsKey)
		for k, want := range map[string]string{registry: "written-elsewhere", server: "token-elsewhere"} {
			if got, err := store.Get(k); err != nil || got != want {
				t.Errorf("Get %s = %q, %v; want %q", k, got, err, want)
			}
		}
	})
}

// TestDerivedKeyIsThisStoresOwn checks that the key is a function of
// NEBI_SECRETS_KEY alone, and that a key derived from the same root secret
// with another HKDF info string (as the old server's field encryption did,
// with "nebi/v1/field-encryption") neither opens what this store sealed
// nor seals a file this store reads.
func TestDerivedKeyIsThisStoresOwn(t *testing.T) {
	ours, err := deriveSecretsKey(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	foreign := formatKey(testSecretsKey, "nebi/v1/field-encryption")
	if len(ours) != 32 || bytes.Equal(ours, foreign) {
		t.Fatalf("the derived key has %d bytes and equals one derived with another info: %v", len(ours), bytes.Equal(ours, foreign))
	}
	again, _ := deriveSecretsKey(testSecretsKey)
	other, _ := deriveSecretsKey(otherSecretsKey)
	if !bytes.Equal(ours, again) || bytes.Equal(ours, other) {
		t.Fatal("the derived key is not a function of the key alone")
	}

	// A file whose values were sealed under the foreign key.
	dir := t.TempDir()
	id := newKey(false)
	check := formatSeal(t, foreign, formatCheckAAD, formatCheckValue)
	sealed := formatSeal(t, foreign, formatInfo+"/"+id, "foreign-secret")
	writeSecretsFile(t, dir, secretsFile{Version: 1, Check: check, Secrets: map[string]string{entryName(id): sealed}})
	store := newTestFileStore(t, dir, testSecretsKey)
	if got, err := store.Get(id); !errors.Is(err, ErrSecretKey) || got != "" {
		t.Fatalf("Get of a file sealed under another key: got %q, %v; want ErrSecretKey", got, err)
	}

	// And the foreign key does not open what this store sealed, with the
	// value's additional data or without any.
	value := store.seal(secretAAD(id), "client-secret")
	for _, aad := range []string{formatInfo + "/" + id, ""} {
		if got, err := formatOpen(t, foreign, aad, value); err == nil {
			t.Fatalf("a key derived with another info opened a value of this store: %q", got)
		}
	}
}

func TestWrongKeyIsDetectedAndNothingIsOverwritten(t *testing.T) {
	dir := t.TempDir()
	id := newKey(false)
	if err := newTestFileStore(t, dir, testSecretsKey).Set(id, "s3cret"); err != nil {
		t.Fatalf("Set: %v", err)
	}
	before, _ := readSecretsFile(t, dir)

	wrong := newTestFileStore(t, dir, otherSecretsKey)
	if got, err := wrong.Get(id); !errors.Is(err, ErrSecretKey) || got != "" {
		t.Errorf("Get with another key: got %q, %v; want ErrSecretKey", got, err)
	}
	if got, err := wrong.Get(newKey(false)); !errors.Is(err, ErrSecretKey) || got != "" {
		t.Errorf("Get of a missing secret with another key: got %q, %v; want ErrSecretKey", got, err)
	}
	if err := wrong.Set(id, "new"); !errors.Is(err, ErrSecretKey) {
		t.Errorf("Set with another key: got %v, want ErrSecretKey", err)
	}
	if err := wrong.Set(newKey(false), "new"); !errors.Is(err, ErrSecretKey) {
		t.Errorf("Set of a new secret with another key: got %v, want ErrSecretKey", err)
	}
	if err := wrong.Delete(id); !errors.Is(err, ErrSecretKey) {
		t.Errorf("Delete with another key: got %v, want ErrSecretKey", err)
	}
	if err := wrong.Delete(newKey(false)); !errors.Is(err, ErrSecretKey) {
		t.Errorf("Delete of a missing secret with another key: got %v, want ErrSecretKey", err)
	}
	if after, _ := readSecretsFile(t, dir); !bytes.Equal(before, after) {
		t.Fatal("a store with another key changed the file")
	}

	// The key it was written with still reads it.
	if got, err := newTestFileStore(t, dir, testSecretsKey).Get(id); err != nil || got != "s3cret" {
		t.Fatalf("Get with the right key: got %q, %v", got, err)
	}
}

// TestDamagedFileFailsClosed cuts the file short at every length and flips
// every bit of it. A read then gives the secret that was stored or a typed
// error, never another value, and a write never replaces a file whose
// check value is damaged.
func TestDamagedFileFailsClosed(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	a, b := newKey(false), newKey(false)
	want := map[string]string{a: "secret-of-a", b: "secret-of-b"}
	for id, secret := range want {
		if err := store.Set(id, secret); err != nil {
			t.Fatalf("Set: %v", err)
		}
	}
	original, file := readSecretsFile(t, dir)

	// span returns where value sits in the file.
	span := func(value string) (int, int) {
		i := bytes.Index(original, []byte(value))
		if i < 0 {
			t.Fatalf("%q is not in the file", value)
		}
		return i, i + len(value)
	}
	checkFrom, checkTo := span(file.Check)
	aFrom, aTo := span(file.Secrets[entryName(a)])

	check := func(what string, data []byte, inCheck, inA bool) {
		t.Helper()
		writeRawSecretsFile(t, dir, data)
		for id, secret := range want {
			got, err := store.Get(id)
			switch {
			case err == nil && got == secret:
			case err != nil && got == "" && (isStoreError(err) || errors.Is(err, ErrNoSecret)):
				if strings.Contains(err.Error(), "secret-of-") || strings.Contains(err.Error(), testSecretsKey) {
					t.Fatalf("%s: the error holds a secret or the key: %v", what, err)
				}
			default:
				t.Fatalf("%s: Get gave %q, %v; want %q or a typed error and no value", what, got, err, secret)
			}
			if err == nil && (inCheck || (inA && id == a)) {
				t.Fatalf("%s: Get of %s read a value that was changed", what, id)
			}
		}
		if inCheck {
			if err := store.Set(newKey(false), "new"); !isStoreError(err) {
				t.Fatalf("%s: Set gave %v, want a typed error", what, err)
			}
			if err := store.Delete(a); !isStoreError(err) {
				t.Fatalf("%s: Delete gave %v, want a typed error", what, err)
			}
			if now, _ := os.ReadFile(filepath.Join(dir, secretsFileName)); !bytes.Equal(now, data) {
				t.Fatalf("%s: a write replaced the damaged file", what)
			}
		}
	}

	for n := 0; n < len(original); n++ {
		// A file cut short is never read, wherever the cut is. One cut
		// only loses the newline after the closing brace.
		writeRawSecretsFile(t, dir, original[:n])
		whole := json.Valid(original[:n])
		for id := range want {
			if got, err := store.Get(id); whole != (err == nil) || (!whole && (got != "" || !isStoreError(err))) {
				t.Fatalf("cut to %d bytes: Get gave %q, %v", n, got, err)
			}
		}
	}
	for i := range original {
		for bit := 0; bit < 8; bit++ {
			data := bytes.Clone(original)
			data[i] ^= 1 << bit
			check(fmt.Sprintf("bit %d of byte %d flipped", bit, i), data,
				i >= checkFrom && i < checkTo, i >= aFrom && i < aTo)
		}
	}

	// Nothing above was read from a leftover good file.
	writeRawSecretsFile(t, dir, original)
	check("the original", original, false, false)
}

// TestSealedValuesCannotBeMoved moves sealed values between entries of the
// file. Each is tied to its place, so none opens anywhere else.
func TestSealedValuesCannotBeMoved(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	a, b := newKey(false), newKey(true)
	if err := store.Set(a, "secret-of-a"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(b, "secret-of-b"); err != nil {
		t.Fatal(err)
	}
	_, file := readSecretsFile(t, dir)
	sealedA, sealedB := file.Secrets[entryName(a)], file.Secrets[entryName(b)]

	t.Run("one key's secret under another", func(t *testing.T) {
		writeSecretsFile(t, dir, secretsFile{Version: 1, Check: file.Check, Secrets: map[string]string{entryName(a): sealedB, entryName(b): sealedA}})
		for _, id := range []string{a, b} {
			if got, err := store.Get(id); !errors.Is(err, ErrSecretStore) || got != "" {
				t.Fatalf("Get: got %q, %v; want ErrSecretStore", got, err)
			}
		}
	})
	t.Run("a secret under a new key", func(t *testing.T) {
		c := newKey(false)
		writeSecretsFile(t, dir, secretsFile{Version: 1, Check: file.Check, Secrets: map[string]string{entryName(c): sealedA}})
		if got, err := store.Get(c); !errors.Is(err, ErrSecretStore) || got != "" {
			t.Fatalf("Get: got %q, %v; want ErrSecretStore", got, err)
		}
	})
	t.Run("the check value as a secret", func(t *testing.T) {
		writeSecretsFile(t, dir, secretsFile{Version: 1, Check: file.Check, Secrets: map[string]string{entryName(a): file.Check}})
		if got, err := store.Get(a); !errors.Is(err, ErrSecretStore) || got != "" {
			t.Fatalf("Get: got %q, %v; want ErrSecretStore", got, err)
		}
	})
	t.Run("a secret as the check value", func(t *testing.T) {
		writeSecretsFile(t, dir, secretsFile{Version: 1, Check: sealedA, Secrets: map[string]string{entryName(a): sealedA}})
		if got, err := store.Get(a); !errors.Is(err, ErrSecretKey) || got != "" {
			t.Fatalf("Get: got %q, %v; want ErrSecretKey", got, err)
		}
	})
	t.Run("a value sealed without its place", func(t *testing.T) {
		writeSecretsFile(t, dir, secretsFile{Version: 1, Check: file.Check, Secrets: map[string]string{entryName(a): store.seal("", "secret-of-a")}})
		if got, err := store.Get(a); !errors.Is(err, ErrSecretStore) || got != "" {
			t.Fatalf("Get: got %q, %v; want ErrSecretStore", got, err)
		}
	})
}

// TestPlaintextIsNeverRead gives the store files that hold a secret in the
// clear. None is read as a secret, and none is written over.
func TestPlaintextIsNeverRead(t *testing.T) {
	const plain = "plain-secret"
	id := newKey(false)
	name := entryName(id)
	valid := newTestFileStore(t, t.TempDir(), testSecretsKey)
	check := valid.seal(checkAAD, checkValue)
	sealed := valid.seal(secretAAD(id), plain)
	b64 := base64.StdEncoding.EncodeToString([]byte(plain))

	files := map[string]string{
		"a map of plaintext secrets":        fmt.Sprintf(`{%q: %q}`, name, plain),
		"a plaintext value":                 fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, check, name, plain),
		"a base64 value without the prefix": fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, check, name, b64),
		"base64 plaintext with the prefix":  fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, check, name, "enc:v1:"+b64),
		"another format version":            fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, check, name, "enc:v0:"+strings.TrimPrefix(sealed, "enc:v1:")),
		"an empty value":                    fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:""}}`, check, name),
		"a plaintext check value":           fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, checkValue, name, sealed),
		"a check value of another text":     fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, valid.seal(checkAAD, "another text"), name, sealed),
		"no check value":                    fmt.Sprintf(`{"version":1,"secrets":{%q:%q}}`, name, sealed),
		"an empty check value":              fmt.Sprintf(`{"version":1,"check":"","secrets":{%q:%q}}`, name, sealed),
		"version 0":                         fmt.Sprintf(`{"version":0,"check":%q,"secrets":{%q:%q}}`, check, name, sealed),
		"version 2":                         fmt.Sprintf(`{"version":2,"check":%q,"secrets":{%q:%q}}`, check, name, sealed),
		"no version":                        fmt.Sprintf(`{"check":%q,"secrets":{%q:%q}}`, check, name, sealed),
		"an unknown field":                  fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q},"plaintext":true}`, check, name, sealed),
		"a second document":                 fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}} {}`, check, name, sealed),
		"a line break in a value":           fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, check, name, sealed[:20]+"\n"+sealed[20:]),
		"padding bits set":                  fmt.Sprintf(`{"version":1,"check":%q,"secrets":{%q:%q}}`, check, name, loosePadding(t, sealed)),
		"null":                              `null`,
		"an empty file":                     ``,
		"not JSON":                          plain,
	}
	for what, content := range files {
		dir := t.TempDir()
		writeRawSecretsFile(t, dir, []byte(content))
		store := newTestFileStore(t, dir, testSecretsKey)
		got, err := store.Get(id)
		if !isStoreError(err) || got != "" {
			t.Errorf("%s: Get gave %q, %v; want a typed error and no value", what, got, err)
		}
		if err != nil && strings.Contains(err.Error(), plain) {
			t.Errorf("%s: the error contains the secret: %v", what, err)
		}
	}

	// A file that cannot be read as this store's is not written over.
	for _, what := range []string{"a map of plaintext secrets", "a plaintext check value", "version 2", "null", "an empty file"} {
		dir := t.TempDir()
		writeRawSecretsFile(t, dir, []byte(files[what]))
		store := newTestFileStore(t, dir, testSecretsKey)
		if err := store.Set(newKey(false), "new"); !isStoreError(err) {
			t.Errorf("%s: Set gave %v, want a typed error", what, err)
		}
		if err := store.Delete(id); !isStoreError(err) {
			t.Errorf("%s: Delete gave %v, want a typed error", what, err)
		}
		if now, _ := os.ReadFile(filepath.Join(dir, secretsFileName)); string(now) != files[what] {
			t.Errorf("%s: a write replaced the file", what)
		}
	}
}

// loosePadding returns sealed with the unused bits of its last base64
// character set: another spelling of the same bytes, which a strict
// decoder refuses.
func loosePadding(t *testing.T, sealed string) string {
	t.Helper()
	const alphabet = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/"
	body := strings.TrimRight(sealed, "=")
	pad := sealed[len(body):]
	if pad == "" {
		t.Skip("this sealed value has no padding to loosen")
	}
	last := strings.IndexByte(alphabet, body[len(body)-1])
	loose := body[:len(body)-1] + string(alphabet[last|1]) + pad
	if loose == sealed {
		t.Fatal("the padding bits were already set")
	}
	return loose
}

func TestNonceIsFreshForEverySeal(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	id := newKey(false)

	nonce := func(sealed string) string {
		t.Helper()
		raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, "enc:v1:"))
		if err != nil || len(raw) < 12+16 {
			t.Fatalf("sealed value %q: %v", sealed, err)
		}
		return string(raw[:12])
	}

	// Sealing the same secret for the same key many times.
	seen := map[string]bool{}
	values := map[string]bool{}
	for range 20000 {
		sealed := store.seal(secretAAD(id), "same-secret")
		seen[nonce(sealed)] = true
		values[sealed] = true
	}
	if len(seen) != 20000 || len(values) != 20000 {
		t.Fatalf("20000 seals gave %d nonces and %d values", len(seen), len(values))
	}

	// Every write of the file seals with a nonce of its own, across
	// stores, and the check value's nonce differs from all of them.
	for i := range 20 {
		s := store
		if i%2 == 1 {
			s = newTestFileStore(t, dir, testSecretsKey)
		}
		if err := s.Set(id, "same-secret"); err != nil {
			t.Fatalf("Set: %v", err)
		}
		_, file := readSecretsFile(t, dir)
		for _, sealed := range []string{file.Check, file.Secrets[entryName(id)]} {
			seen[nonce(sealed)] = true
		}
	}
	if len(seen) != 20000+20+1 {
		t.Fatalf("20 writes added %d nonces, want 20 and the check value's", len(seen)-20000)
	}
}

// TestTwoStoresOnOneFileLoseNothing writes through two stores at once, as
// the CLI and the app do. Each has its own lock on the file, so this is
// the lock between processes at work, not the mutex inside one store.
func TestTwoStoresOnOneFileLoseNothing(t *testing.T) {
	dir := t.TempDir()
	stores := []*encryptedFileStore{
		newTestFileStore(t, dir, testSecretsKey),
		newTestFileStore(t, dir, testSecretsKey),
	}
	const writers, perWriter = 4, 15
	type entry struct {
		id      string
		secret  string
		deleted bool
	}
	var mu sync.Mutex
	var entries []entry
	var wg sync.WaitGroup
	errs := make(chan error, len(stores)*writers*perWriter*3)
	for s, store := range stores {
		for w := range writers {
			wg.Add(1)
			go func() {
				defer wg.Done()
				for i := range perWriter {
					e := entry{id: newKey(false), secret: fmt.Sprintf("secret-%d-%d-%d", s, w, i), deleted: i%3 == 0}
					if err := store.Set(e.id, e.secret); err != nil {
						errs <- fmt.Errorf("Set: %w", err)
					}
					// A read while others write sees a whole file.
					if got, err := store.Get(e.id); err != nil || got != e.secret {
						errs <- fmt.Errorf("Get right after Set: got %q, %v", got, err)
					}
					if e.deleted {
						if err := stores[1-s].Delete(e.id); err != nil {
							errs <- fmt.Errorf("Delete: %w", err)
						}
					}
					mu.Lock()
					entries = append(entries, e)
					mu.Unlock()
				}
			}()
		}
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	reader := newTestFileStore(t, dir, testSecretsKey)
	lost := 0
	for _, e := range entries {
		got, err := reader.Get(e.id)
		switch {
		case e.deleted && errors.Is(err, ErrNoSecret):
		case !e.deleted && err == nil && got == e.secret:
		default:
			lost++
		}
	}
	if lost != 0 || len(entries) != len(stores)*writers*perWriter {
		t.Fatalf("%d of %d secrets are not as their last write left them", lost, len(entries))
	}
	_, file := readSecretsFile(t, dir)
	if want := len(stores) * writers * perWriter * 2 / 3; len(file.Secrets) != want {
		t.Fatalf("the file holds %d secrets, want %d", len(file.Secrets), want)
	}
}

func TestMissingSecretsWriteNothing(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	if _, err := store.Get(newKey(false)); !errors.Is(err, ErrNoSecret) {
		t.Fatalf("Get: got %v, want ErrNoSecret", err)
	}
	if err := store.Delete(newKey(false)); err != nil {
		t.Fatalf("Delete: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("reading and deleting what is not there wrote %v", entries)
	}

	// Deleting the last secret keeps the file, with its check value.
	id := newKey(false)
	if err := store.Set(id, "x"); err != nil {
		t.Fatal(err)
	}
	if err := store.Delete(id); err != nil {
		t.Fatal(err)
	}
	if _, file := readSecretsFile(t, dir); len(file.Secrets) != 0 || file.Check == "" {
		t.Fatalf("after deleting the last secret: %+v", file)
	}
	if err := newTestFileStore(t, dir, otherSecretsKey).Set(id, "y"); !errors.Is(err, ErrSecretKey) {
		t.Fatalf("Set with another key on an emptied file: got %v, want ErrSecretKey", err)
	}
}

func TestStoreReportsAnUnwritableDirectory(t *testing.T) {
	missing := filepath.Join(t.TempDir(), "missing")
	store := newTestFileStore(t, missing, testSecretsKey)
	if err := store.Set(newKey(false), "x"); !errors.Is(err, ErrSecretStore) {
		t.Fatalf("Set in a missing directory: got %v, want ErrSecretStore", err)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the store made the data directory: %v", err)
	}
}

// TestStoreDoesNotPrintKeyMaterial prints and logs a store. It holds the
// cipher, which must not come out as the key or the key's bytes.
func TestStoreDoesNotPrintKeyMaterial(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	derived, err := deriveSecretsKey(testSecretsKey)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	// reflect's Elem is the store itself, not a pointer to it, without
	// copying its mutex.
	for _, v := range []any{store, reflect.ValueOf(store).Elem(), Store(store), []Store{store}} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s", "%d", "%x", "%q"} {
			out = append(out, fmt.Sprintf(verb, v))
		}
		js, _ := json.Marshal(store)
		out = append(out, string(js))
	}
	needles := []string{
		testSecretsKey,
		hex.EncodeToString(derived),
		strings.ToUpper(hex.EncodeToString(derived)),
		base64.StdEncoding.EncodeToString(derived),
		strings.Trim(fmt.Sprint(derived), "[]"),
		strings.Trim(fmt.Sprintf("%x", derived[:8]), "[]"),
	}
	for _, o := range out {
		for _, needle := range needles {
			if strings.Contains(o, needle) {
				t.Errorf("a printed store holds key material: %s", o)
			}
		}
	}
	if got := fmt.Sprint(store); got != "encrypted secret file "+filepath.Join(dir, secretsFileName) {
		t.Errorf("a store prints as %q", got)
	}
}

// TestLockWaitIsBounded holds the lock the way a stuck process would. A
// writer gives up with ErrSecretStore instead of waiting for ever, and
// writes once the lock is let go.
func TestLockWaitIsBounded(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	id := newKey(false)
	if err := store.Set(id, "old"); err != nil {
		t.Fatal(err)
	}
	before, _ := readSecretsFile(t, dir)

	prev := lockWait
	lockWait = 300 * time.Millisecond
	t.Cleanup(func() { lockWait = prev })

	release, err := store.lock()
	if err != nil {
		t.Fatalf("lock: %v", err)
	}
	other := newTestFileStore(t, dir, testSecretsKey)
	start := time.Now()
	err = other.Set(id, "new")
	if !errors.Is(err, ErrSecretStore) || time.Since(start) < lockWait || time.Since(start) > 10*lockWait {
		t.Fatalf("Set while the lock is held: got %v after %v, want ErrSecretStore after about %v", err, time.Since(start), lockWait)
	}
	if err := other.Delete(id); !errors.Is(err, ErrSecretStore) {
		t.Fatalf("Delete while the lock is held: got %v, want ErrSecretStore", err)
	}
	if after, _ := readSecretsFile(t, dir); !bytes.Equal(before, after) {
		t.Fatal("a writer without the lock changed the file")
	}
	// Readers do not need the lock.
	if got, err := other.Get(id); err != nil || got != "old" {
		t.Fatalf("Get while the lock is held: got %q, %v", got, err)
	}

	// A lock let go within the wait is taken.
	released := make(chan struct{})
	go func(after time.Duration) {
		defer close(released)
		time.Sleep(after)
		release()
	}(lockWait / 3)
	if err := other.Set(id, "new"); err != nil {
		t.Fatalf("Set once the lock is let go: %v", err)
	}
	<-released
	if got, err := store.Get(id); err != nil || got != "new" {
		t.Fatalf("Get: got %q, %v", got, err)
	}
}

// A writer that was killed leaves its temporary file. The next writer
// removes it.
func TestLeftoverTemporaryFilesAreRemoved(t *testing.T) {
	dir := t.TempDir()
	store := newTestFileStore(t, dir, testSecretsKey)
	if err := store.Set(newKey(false), "x"); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"." + secretsFileName + "-123", "." + secretsFileName + "-456"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("half a file"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	unrelated := filepath.Join(dir, "nebi-client.db")
	if err := os.WriteFile(unrelated, []byte("db"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := store.Set(newKey(false), "y"); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if len(names) != 3 {
		t.Fatalf("the data directory holds %v, want the database, the secrets file and its lock", names)
	}
}
