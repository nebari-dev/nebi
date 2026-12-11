package registry

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/secrets"
)

// damagedSetup is a service over the encrypted file with three registries
// that each have a secret.
type damagedSetup struct {
	dir                   string
	svc                   *Service
	store                 secrets.Store
	damaged, moved, sound *RegistrySummary
}

func newDamagedSetup(t *testing.T) *damagedSetup {
	t.Helper()
	s := &damagedSetup{dir: t.TempDir()}
	s.svc, s.store = s.open(t, testSecretsKey)
	ctx := context.Background()
	for name, into := range map[string]**RegistrySummary{"damaged": &s.damaged, "moved": &s.moved, "sound": &s.sound} {
		r, err := s.svc.AddRegistry(ctx, AddRegistryRequest{Name: name, URL: "ghcr.io", Username: "bot", Secret: "secret-of-" + name})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		*into = r
	}
	return s
}

// open returns a service and its store over the same database and the
// encrypted file, opened with key.
func (s *damagedSetup) open(t *testing.T, key string) (*Service, secrets.Store) {
	t.Helper()
	store, err := secrets.Open(s.dir, key)
	if err != nil {
		t.Fatalf("secrets.Open: %v", err)
	}
	withStore := func(o *Options) { o.Secrets, o.NewRegistry = store, nil }
	if s.svc != nil {
		return newTestEnvOn(t, s.svc.db, withStore).svc, store
	}
	return newTestEnv(t, withStore).svc, store
}

// damage makes two entries of the file unreadable while the key is right:
// one has a character of its sealed value changed, the other holds the
// sealed secret of another registry.
func (s *damagedSetup) damage(t *testing.T) {
	t.Helper()
	_, file := readSecretsFile(t, s.dir)
	sealed := []byte(file.Secrets[s.damaged.ID.String()])
	i := len(sealed) / 2
	if sealed[i] == 'A' {
		sealed[i] = 'B'
	} else {
		sealed[i] = 'A'
	}
	file.Secrets[s.damaged.ID.String()] = string(sealed)
	file.Secrets[s.moved.ID.String()] = file.Secrets[s.sound.ID.String()]
	writeSecretsFile(t, s.dir, file)
	for _, r := range []*RegistrySummary{s.damaged, s.moved} {
		if got, err := s.store.Get(secrets.RegistryKey(r.ID)); !errors.Is(err, secrets.ErrSecretStore) || got != "" {
			t.Fatalf("the entry of %q is not damaged: %q, %v", r.Name, got, err)
		}
	}
}

func (s *damagedSetup) fileBytes(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(s.dir, secretsFileName))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestRemoveRegistryWithADamagedSecret(t *testing.T) {
	s := newDamagedSetup(t)
	s.damage(t)
	ctx := context.Background()
	for _, r := range []*RegistrySummary{s.damaged, s.moved} {
		if err := s.svc.RemoveRegistry(ctx, r.ID); err != nil {
			t.Fatalf("RemoveRegistry of %q: %v", r.Name, err)
		}
		if _, err := s.svc.GetRegistry(ctx, r.ID); !errors.Is(err, ErrNotFound) {
			t.Fatalf("%q after remove: got %v, want ErrNotFound", r.Name, err)
		}
	}
	_, file := readSecretsFile(t, s.dir)
	if _, ok := file.Secrets[s.sound.ID.String()]; !ok || len(file.Secrets) != 1 {
		t.Fatalf("the file holds %d entries, want only the sound registry's", len(file.Secrets))
	}
	if got, err := s.store.Get(secrets.RegistryKey(s.sound.ID)); err != nil || got != "secret-of-sound" {
		t.Fatalf("the sound registry's secret: %q, %v", got, err)
	}
}

func TestUpdateRegistryOverADamagedSecret(t *testing.T) {
	ctx := context.Background()

	t.Run("a new secret replaces it", func(t *testing.T) {
		s := newDamagedSetup(t)
		s.damage(t)
		for _, r := range []*RegistrySummary{s.damaged, s.moved} {
			got, err := s.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr(r.Name + "-fixed"), Secret: ptr("new-secret")})
			if err != nil {
				t.Fatalf("UpdateRegistry of %q: %v", r.Name, err)
			}
			if !got.HasSecret || got.Name != r.Name+"-fixed" {
				t.Fatalf("UpdateRegistry of %q returned %+v", r.Name, got)
			}
			if secret, err := s.store.Get(secrets.RegistryKey(r.ID)); err != nil || secret != "new-secret" {
				t.Fatalf("the secret of %q after the update: %q, %v", r.Name, secret, err)
			}
			if read, err := s.svc.GetRegistry(ctx, r.ID); err != nil || !read.HasSecret || read.Name != r.Name+"-fixed" {
				t.Fatalf("GetRegistry of %q after the update: %+v, %v", r.Name, read, err)
			}
		}
		if got, err := s.store.Get(secrets.RegistryKey(s.sound.ID)); err != nil || got != "secret-of-sound" {
			t.Fatalf("the sound registry's secret: %q, %v", got, err)
		}
	})

	t.Run("without a new secret it still fails", func(t *testing.T) {
		s := newDamagedSetup(t)
		s.damage(t)
		before := s.fileBytes(t)
		for name, req := range map[string]UpdateRegistryRequest{
			"a rename":            {ID: s.damaged.ID, Name: ptr("renamed")},
			"a new username":      {ID: s.damaged.ID, Username: ptr("other")},
			"clearing the secret": {ID: s.damaged.ID, Name: ptr("renamed"), Secret: ptr("")},
			"nothing":             {ID: s.moved.ID},
		} {
			if _, err := s.svc.UpdateRegistry(ctx, req); !errors.Is(err, secrets.ErrSecretStore) {
				t.Errorf("%s: UpdateRegistry: got %v, want secrets.ErrSecretStore", name, err)
			}
		}
		if !bytes.Equal(before, s.fileBytes(t)) {
			t.Fatal("a refused update changed the secrets file")
		}
		var rec RegistryRecord
		if err := s.svc.db.First(&rec, "id = ?", s.damaged.ID).Error; err != nil || rec.Name != "damaged" || rec.Username != "bot" {
			t.Fatalf("a refused update changed the row: %+v, %v", rec, err)
		}
	})
}

// A read that needs the secret itself still fails on a damaged entry. A
// listing does not need it, so it shows the registry as having no secret
// and does not fail for the others.
func TestReadsWithADamagedSecret(t *testing.T) {
	s := newDamagedSetup(t)
	s.damage(t)
	ctx := context.Background()

	list, err := s.svc.ListRegistries(ctx)
	if err != nil {
		t.Fatalf("ListRegistries: %v", err)
	}
	if len(list) != 3 {
		t.Fatalf("ListRegistries returned %d registries, want 3", len(list))
	}
	for _, r := range list {
		if want := r.ID == s.sound.ID; r.HasSecret != want {
			t.Errorf("%q: HasSecret is %v, want %v", r.Name, r.HasSecret, want)
		}
	}
	for _, r := range []*RegistrySummary{s.damaged, s.moved} {
		got, err := s.svc.GetRegistry(ctx, r.ID)
		if err != nil || got.HasSecret {
			t.Errorf("GetRegistry of %q: %+v, %v; want it shown without a secret", r.Name, got, err)
		}
		if err := s.svc.CheckRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
			t.Errorf("CheckRegistry of %q: got %v, want secrets.ErrSecretStore", r.Name, err)
		}
	}
}

// A wrong key is not a damaged entry. Nothing can be removed or written
// over with it, whether or not entries are damaged as well.
func TestAWrongKeyStillBlocksRemoveAndUpdate(t *testing.T) {
	for _, alsoDamaged := range []bool{false, true} {
		s := newDamagedSetup(t)
		if alsoDamaged {
			s.damage(t)
		}
		before := s.fileBytes(t)
		wrong, _ := s.open(t, otherSecretsKey)
		ctx := context.Background()

		for _, r := range []*RegistrySummary{s.damaged, s.moved, s.sound} {
			if err := wrong.RemoveRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretKey) {
				t.Errorf("damaged %v: RemoveRegistry of %q: got %v, want secrets.ErrSecretKey", alsoDamaged, r.Name, err)
			}
			if _, err := wrong.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("new-secret")}); !errors.Is(err, secrets.ErrSecretKey) {
				t.Errorf("damaged %v: UpdateRegistry of %q with a new secret: got %v, want secrets.ErrSecretKey", alsoDamaged, r.Name, err)
			}
			if _, err := wrong.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("renamed")}); !errors.Is(err, secrets.ErrSecretKey) {
				t.Errorf("damaged %v: UpdateRegistry of %q: got %v, want secrets.ErrSecretKey", alsoDamaged, r.Name, err)
			}
			if _, err := wrong.GetRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretKey) {
				t.Errorf("damaged %v: GetRegistry of %q: got %v, want secrets.ErrSecretKey", alsoDamaged, r.Name, err)
			}
		}
		if _, err := wrong.ListRegistries(ctx); !errors.Is(err, secrets.ErrSecretKey) {
			t.Errorf("damaged %v: ListRegistries: got %v, want secrets.ErrSecretKey", alsoDamaged, err)
		}
		if !bytes.Equal(before, s.fileBytes(t)) {
			t.Fatalf("damaged %v: a service with another key changed the secrets file", alsoDamaged)
		}
		var rows int64
		if err := s.svc.db.Model(&RegistryRecord{}).Where("name IN ?", []string{"damaged", "moved", "sound"}).Count(&rows).Error; err != nil || rows != 3 {
			t.Fatalf("damaged %v: %d registries are left as they were, want 3 (%v)", alsoDamaged, rows, err)
		}
	}
}

// A file that is damaged as a whole, or a store that fails, is not a
// damaged entry either: it blocks as before.
func TestADamagedFileStillBlocksRemoveAndUpdate(t *testing.T) {
	s := newDamagedSetup(t)
	writeRawSecretsFile(t, s.dir, []byte("not a secrets file"))
	ctx := context.Background()
	if err := s.svc.RemoveRegistry(ctx, s.sound.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("RemoveRegistry: got %v, want secrets.ErrSecretStore", err)
	}
	if _, err := s.svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: s.sound.ID, Secret: ptr("new-secret")}); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("UpdateRegistry with a new secret: got %v, want secrets.ErrSecretStore", err)
	}
	if _, err := s.svc.ListRegistries(ctx); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("ListRegistries: got %v, want secrets.ErrSecretStore", err)
	}
	if got := s.fileBytes(t); string(got) != "not a secrets file" {
		t.Fatal("the damaged file was written over")
	}

	// A store that fails for another reason, here one that is broken.
	svc, secretStore, _ := newTestService(t)
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
	if err != nil {
		t.Fatal(err)
	}
	secretStore.FailGet(fmt.Errorf("%w: detail", secrets.ErrSecretStore))
	if err := svc.RemoveRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("RemoveRegistry with a failing store: got %v, want secrets.ErrSecretStore", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("new")}); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("UpdateRegistry with a failing store: got %v, want secrets.ErrSecretStore", err)
	}
	if got, _ := secretStore.Stored(secrets.RegistryKey(r.ID)); got != "old" {
		t.Fatalf("a failing store's secret was replaced: %q", got)
	}
}

// When the row cannot be written after a new secret replaced a damaged
// one, the new secret is not kept: the damaged one cannot be put back.
func TestFailedUpdateOverADamagedSecretKeepsNoSecret(t *testing.T) {
	svc, secretStore, pool := newCommitFailingService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
	if err != nil {
		t.Fatal(err)
	}
	secretStore.FailGet(fmt.Errorf("%w: damaged (%w)", secrets.ErrSecretStore, secrets.ErrSecretUnreadable))
	pool.fail.Store(true)
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("new")}); !errors.Is(err, errCommit) {
		t.Fatalf("UpdateRegistry: got %v, want the commit error", err)
	}
	if got, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); ok {
		t.Fatalf("a failed update left the secret %q", got)
	}
	if err := svc.RemoveRegistry(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Fatalf("RemoveRegistry of an unknown registry: got %v, want ErrNotFound", err)
	}
}
