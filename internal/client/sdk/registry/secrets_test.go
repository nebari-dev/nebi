package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/zalando/go-keyring"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// The tests in this file run the service over the stores secrets.Open
// picks, and look at the encrypted file itself. The store is tested in
// internal/client/secrets.

// testSecretsKey and otherSecretsKey are two values of NEBI_SECRETS_KEY.
const (
	testSecretsKey  = "test-key-0123456789-abcdefghijklmnopqrstuvwxyz"
	otherSecretsKey = "other-key-0123456789-abcdefghijklmnopqrstuvwxyz"
)

// secretsFileName is the encrypted file in the data directory.
const secretsFileName = "registry-secrets.json"

// secretsFile is the layout of the encrypted file. A registry's entry is
// named by the registry ID.
type secretsFile struct {
	Version int               `json:"version"`
	Check   string            `json:"check"`
	Secrets map[string]string `json:"secrets"`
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

// keyringDown makes the OS keyring fail, until keyringBack or the end of
// the test.
func keyringDown(t *testing.T) {
	t.Helper()
	keyring.MockInitWithError(errBroken)
	t.Cleanup(keyring.MockInit)
}

// With no key and no keyring, registries without credentials work and a
// secret is refused with secrets.ErrNoSecretStore, leaving no row.
func TestServiceWithNoSecretStore(t *testing.T) {
	keyringDown(t)
	dir := t.TempDir()
	store, err := secrets.Open(dir, "")
	if err != nil || store.Kind() != secrets.KindNone {
		t.Fatalf("secrets.Open = %v, %v; want the store of kind none", store, err)
	}
	svc := newTestEnv(t, func(o *Options) { o.Secrets, o.NewRegistry = store, nil }).svc
	ctx := context.Background()

	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "private", URL: "ghcr.io", Username: "bot", Secret: "s3cret"})
	if !errors.Is(err, secrets.ErrNoSecretStore) || errors.Is(err, secrets.ErrSecretStore) {
		t.Fatalf("AddRegistry with a secret: got %v, want secrets.ErrNoSecretStore", err)
	}
	if list, err := svc.ListRegistries(ctx); err != nil || len(list) != 0 {
		t.Fatalf("a refused add left %d registries (%v)", len(list), err)
	}

	public, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "public", URL: "ghcr.io"})
	if err != nil || public.HasSecret {
		t.Fatalf("AddRegistry without a secret: %+v, %v", public, err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: public.ID, Name: ptr("renamed")}); err != nil {
		t.Fatalf("UpdateRegistry without a secret: %v", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: public.ID, Secret: ptr("s3cret")}); !errors.Is(err, secrets.ErrNoSecretStore) {
		t.Fatalf("UpdateRegistry with a secret: got %v, want secrets.ErrNoSecretStore", err)
	}
	if got, err := svc.GetRegistry(ctx, public.ID); err != nil || got.Name != "renamed" || got.HasSecret {
		t.Fatalf("GetRegistry: %+v, %v", got, err)
	}
	if err := svc.RemoveRegistry(ctx, public.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Fatalf("the service wrote secrets to the data directory: %v", entries)
	}
}

// TestServiceWithTheEncryptedFile runs the service over the encrypted file
// in the data directory that also holds the database, and looks for the
// secret in every file there. It also checks that the store, once chosen by
// the key, does not change with the keyring: a secret stored while the
// keyring was down is still found, and removed, once it is back.
func TestServiceWithTheEncryptedFile(t *testing.T) {
	const secret = "pa55-leak-canary-7f3a"
	dir := t.TempDir()
	ctx := context.Background()

	open := func(key string) (*Service, func()) {
		t.Helper()
		store, err := secrets.Open(dir, key)
		if err != nil {
			t.Fatalf("secrets.Open: %v", err)
		}
		db, err := gorm.Open(sqlite.Open(filepath.Join(dir, "nebi-client.db")), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
		if err != nil {
			t.Fatalf("open db: %v", err)
		}
		if err := local.Migrate(db); err != nil {
			t.Fatalf("local.Migrate: %v", err)
		}
		if err := Migrate(db); err != nil {
			t.Fatalf("Migrate: %v", err)
		}
		svc := newTestEnvOn(t, db, func(o *Options) { o.Secrets, o.NewRegistry = store, nil }).svc
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		return svc, func() { sqlDB.Close() }
	}

	keyringDown(t)
	svc, closeDB := open(testSecretsKey)
	kept, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "kept", URL: "ghcr.io", Username: "bot", Secret: secret})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	removed, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "removed", URL: "quay.io", Secret: secret + "-2"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: kept.ID, Name: ptr("renamed"), Secret: ptr(secret + "-3")}); err != nil {
		t.Fatalf("UpdateRegistry: %v", err)
	}
	closeDB()

	keyring.MockInit() // the keyring is back
	svc, closeDB = open(testSecretsKey)
	got, err := svc.GetRegistry(ctx, kept.ID)
	if err != nil || !got.HasSecret || got.Name != "renamed" {
		t.Fatalf("after a restart with the keyring back: %+v, %v", got, err)
	}
	if err := svc.RemoveRegistry(ctx, removed.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	_, file := readSecretsFile(t, dir)
	if _, ok := file.Secrets[removed.ID.String()]; ok || len(file.Secrets) != 1 {
		t.Fatalf("the removed registry's secret is still in the file: %d entries", len(file.Secrets))
	}
	closeDB()

	// Another key: the secret is not read, nothing is written, and the
	// registries cannot be changed until the key is right again.
	before, _ := readSecretsFile(t, dir)
	svc, closeDB = open(otherSecretsKey)
	if _, err := svc.GetRegistry(ctx, kept.ID); !errors.Is(err, secrets.ErrSecretKey) || errors.Is(err, secrets.ErrSecretStore) {
		t.Fatalf("GetRegistry with another key: got %v, want secrets.ErrSecretKey", err)
	}
	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "new", URL: "ghcr.io", Secret: secret}); !errors.Is(err, secrets.ErrSecretKey) {
		t.Fatalf("AddRegistry with another key: got %v, want secrets.ErrSecretKey", err)
	}
	if err := svc.RemoveRegistry(ctx, kept.ID); !errors.Is(err, secrets.ErrSecretKey) {
		t.Fatalf("RemoveRegistry with another key: got %v, want secrets.ErrSecretKey", err)
	}
	closeDB()
	if after, _ := readSecretsFile(t, dir); !bytes.Equal(before, after) {
		t.Fatal("a service with another key changed the secrets file")
	}
	svc, closeDB = open(testSecretsKey)
	defer closeDB()
	if list, err := svc.ListRegistries(ctx); err != nil || len(list) != 1 || !list[0].HasSecret {
		t.Fatalf("with the right key again: %+v, %v", list, err)
	}

	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range entries {
		data, err := os.ReadFile(filepath.Join(dir, entry.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("%s in the data directory holds the secret", entry.Name())
		}
	}
	if len(entries) < 3 {
		t.Fatalf("expected the database, the secrets file and its lock in the data directory, got %v", entries)
	}
}
