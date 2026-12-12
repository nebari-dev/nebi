package secrets

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"
	"github.com/zalando/go-keyring"
)

// Registry secrets were first kept by a store in sdk/registry, keyed by the
// registry ID (https://github.com/nebari-dev/nebi/issues/717). The store
// moved here with string keys (https://github.com/nebari-dev/nebi/issues/734),
// and what that store saved must still be read.

// fixtureRegistryID, fixtureSecretsKey and fixtureSecret are what
// fixtureSecretsFile was written with.
var fixtureRegistryID = uuid.MustParse("6f1c2a9e-4b7d-4e3a-9c5f-2d8e1a7b3c40")

const (
	fixtureSecretsKey = "fixture-key-0123456789-abcdefghijklmnopqrstuvwxyz"
	fixtureSecret     = "registry-password-saved-before-the-move"

	// fixtureSecretsFile is registry-secrets.json as the store in
	// sdk/registry wrote it, byte for byte, after
	// registry.OpenSecretStore(dir, fixtureSecretsKey).Set(
	// fixtureRegistryID, fixtureSecret), captured from the code at
	// https://github.com/nebari-dev/nebi/commit/a1b7034a710bf61366dfb79f3030ceac7386d558.
	fixtureSecretsFile = `{
  "version": 1,
  "check": "enc:v1:Rb8xIuq7/Yjq9aR7OuSqotE+wjtROxewZ3ZRnrcbG54klna4IuxjI7NNidkMBU/j8g==",
  "secrets": {
    "6f1c2a9e-4b7d-4e3a-9c5f-2d8e1a7b3c40": "enc:v1:OsKcDRtBHUpihNv7MseLQp9TDlANJ7IxD549t30H3QeNxmpH4SEdSBhDjf/oidcRJgQG5nsOsocHWlrle+ozWvnUYQ=="
  }
}
`
)

// TestRegistrySecretInTheFileSavedBeforeTheMove reads, through the shared
// store, a registry secret in the encrypted file the old store wrote, and
// checks that a write keeps it under the name and the additional data it
// had.
func TestRegistrySecretInTheFileSavedBeforeTheMove(t *testing.T) {
	dir := t.TempDir()
	writeRawSecretsFile(t, dir, []byte(fixtureSecretsFile))
	store, err := Open(dir, fixtureSecretsKey)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	key := RegistryKey(fixtureRegistryID)
	if key != "registry/6f1c2a9e-4b7d-4e3a-9c5f-2d8e1a7b3c40" {
		t.Fatalf("RegistryKey = %q", key)
	}
	if got, err := store.Get(key); err != nil || got != fixtureSecret {
		t.Fatalf("Get of the secret saved before the move = %q, %v; want %q", got, err, fixtureSecret)
	}

	// The old derivation, spelled out: the entry is named by the registry
	// ID alone, and its additional data is
	// nebi/v1/client-secrets/registry/<id>.
	if got := entryName(key); got != fixtureRegistryID.String() {
		t.Fatalf("entryName(%q) = %q, want the registry ID", key, got)
	}
	if got := secretAAD(key); got != "nebi/v1/client-secrets/registry/"+fixtureRegistryID.String() {
		t.Fatalf("secretAAD(%q) = %q", key, got)
	}

	// A secret written now goes where the old store would read it: a store
	// that opens it with the old derivation finds it.
	other := uuid.MustParse("0b7e5d3c-1a2f-4c6e-8d9b-7f3e2a1c5b60")
	if err := store.Set(RegistryKey(other), "written-after-the-move"); err != nil {
		t.Fatal(err)
	}
	if err := store.Set("server/"+other.String()+"/access", "a-server-token"); err != nil {
		t.Fatal(err)
	}
	_, file := readSecretsFile(t, dir)
	fileStore := newTestFileStore(t, dir, fixtureSecretsKey)
	for id, want := range map[uuid.UUID]string{fixtureRegistryID: fixtureSecret, other: "written-after-the-move"} {
		sealed, ok := file.Secrets[id.String()]
		if !ok {
			t.Fatalf("the file has no entry %s: %v", id, file.Secrets)
		}
		if got, err := fileStore.open("nebi/v1/client-secrets/registry/"+id.String(), sealed); err != nil || got != want {
			t.Fatalf("entry %s opened with the old additional data = %q, %v; want %q", id, got, err, want)
		}
	}
	if _, ok := file.Secrets["server/"+other.String()+"/access"]; !ok || len(file.Secrets) != 3 {
		t.Fatalf("the server token is not under its own key: %v", file.Secrets)
	}

	// The file keeps its name.
	if _, err := os.Stat(filepath.Join(dir, "registry-secrets.json")); err != nil {
		t.Fatal(err)
	}
}

// TestRegistrySecretInTheKeyringSavedBeforeTheMove reads, through the
// shared store, a registry secret in the keyring entry the old store used:
// service nebi, user client-registry/<registry id>.
func TestRegistrySecretInTheKeyringSavedBeforeTheMove(t *testing.T) {
	keyring.MockInit()
	t.Cleanup(keyring.MockInit)
	id := uuid.New()
	oldUser := "client-registry/" + id.String()
	if err := keyring.Set("nebi", oldUser, "saved-before-the-move"); err != nil {
		t.Fatal(err)
	}

	store := keyringStore{}
	if got, err := store.Get(RegistryKey(id)); err != nil || got != "saved-before-the-move" {
		t.Fatalf("Get of the secret saved before the move = %q, %v", got, err)
	}
	if err := store.Set(RegistryKey(id), "written-after-the-move"); err != nil {
		t.Fatal(err)
	}
	if got, err := keyring.Get("nebi", oldUser); err != nil || got != "written-after-the-move" {
		t.Fatalf("the old keyring entry holds %q, %v after a write", got, err)
	}
	if err := store.Delete(RegistryKey(id)); err != nil {
		t.Fatal(err)
	}
	if _, err := keyring.Get("nebi", oldUser); !errors.Is(err, keyring.ErrNotFound) {
		t.Fatalf("the old keyring entry is still there after Delete: %v", err)
	}
}

// TestEntryNamesDoNotCollide: no two keys share an entry of the file.
func TestEntryNamesDoNotCollide(t *testing.T) {
	id := uuid.NewString()
	keys := []string{
		"registry/" + id,
		"registry/" + id + "/x",
		"server/" + id + "/access",
		"server/" + id + "/refresh",
		"server/" + id,
		"other/" + id,
		"registry/a/b",
		"a/b",
	}
	names := map[string]string{}
	for _, key := range keys {
		if err := checkKey(key); err != nil {
			t.Fatalf("checkKey(%q): %v", key, err)
		}
		name := entryName(key)
		if prev, ok := names[name]; ok {
			t.Fatalf("%q and %q share the entry %q", prev, key, name)
		}
		names[name] = key
	}
	if entryName("registry/a/b") != "registry/a/b" || entryName("server/"+id+"/access") != "server/"+id+"/access" {
		t.Fatal("a key other than registry/<name> is not its own entry name")
	}
}
