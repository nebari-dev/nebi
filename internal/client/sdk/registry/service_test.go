package registry

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/client/secrets"
)

func TestNewRequiresItsDependencies(t *testing.T) {
	e := newTestEnv(t)
	full := Options{DB: e.db, Secrets: e.secrets, Local: e.local}
	if _, err := New(full); err != nil {
		t.Fatalf("New with every dependency: %v", err)
	}
	for name, drop := range map[string]func(*Options){
		"DB":      func(o *Options) { o.DB = nil },
		"Secrets": func(o *Options) { o.Secrets = nil },
		"Local":   func(o *Options) { o.Local = nil },
	} {
		opts := full
		drop(&opts)
		if _, err := New(opts); err == nil {
			t.Errorf("New without %s: want an error", name)
		}
	}
}

func TestMigrateCreatesTheTableAndIsIdempotent(t *testing.T) {
	db := openTestDB(t) // migrates once
	if err := Migrate(db); err != nil {
		t.Fatalf("second Migrate: %v", err)
	}
	if !db.Migrator().HasTable("client_registries") {
		t.Fatal("client_registries table is missing")
	}
}

func TestAddRegistryParsesTheURL(t *testing.T) {
	cases := []struct {
		name      string
		url       string
		namespace string
		wantHost  string
		wantNS    string
		wantPlain bool
	}{
		{name: "bare host", url: "ghcr.io", wantHost: "ghcr.io"},
		{name: "https with path", url: "https://quay.io/nebari", wantHost: "quay.io", wantNS: "nebari"},
		{name: "http with port", url: "http://localhost:5000", wantHost: "localhost:5000", wantPlain: true},
		{name: "nested path and trailing slash", url: "http://localhost:5000/team/sub/", wantHost: "localhost:5000", wantNS: "team/sub", wantPlain: true},
		{name: "namespace overrides the path", url: "https://quay.io/nebari", namespace: "other", wantHost: "quay.io", wantNS: "other"},
		{name: "namespace without a path", url: "ghcr.io", namespace: "nebari-dev", wantHost: "ghcr.io", wantNS: "nebari-dev"},
		{name: "IPv6 address with a port", url: "http://[::1]:5000/team", wantHost: "[::1]:5000", wantNS: "team", wantPlain: true},
		{name: "IPv6 address without a port", url: "[::1]", wantHost: "[::1]"},
		{name: "uppercase host", url: "GHCR.IO", wantHost: "GHCR.IO"},
		{name: "hyphens, digits and an underscore", url: "http://my-registry_1.internal:5000", wantHost: "my-registry_1.internal:5000", wantPlain: true},
		{name: "punycode host", url: "xn--bcher-kva.example", wantHost: "xn--bcher-kva.example"},
		{name: "IPv4 address", url: "http://127.0.0.1:65535", wantHost: "127.0.0.1:65535", wantPlain: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, _, _ := newTestService(t)
			ctx := context.Background()
			got, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: tc.url, Namespace: tc.namespace})
			if err != nil {
				t.Fatalf("AddRegistry: %v", err)
			}
			if got.Host != tc.wantHost || got.Namespace != tc.wantNS || got.PlainHTTP != tc.wantPlain {
				t.Fatalf("got host %q namespace %q plain %v, want %q %q %v",
					got.Host, got.Namespace, got.PlainHTTP, tc.wantHost, tc.wantNS, tc.wantPlain)
			}
			read, err := svc.GetRegistry(ctx, got.ID)
			if err != nil {
				t.Fatalf("GetRegistry: %v", err)
			}
			if read.Host != tc.wantHost || read.Namespace != tc.wantNS || read.PlainHTTP != tc.wantPlain {
				t.Fatalf("stored host %q namespace %q plain %v, want %q %q %v",
					read.Host, read.Namespace, read.PlainHTTP, tc.wantHost, tc.wantNS, tc.wantPlain)
			}
		})
	}
}

func TestAddRegistryRejectsInvalidInput(t *testing.T) {
	cases := []struct {
		name string
		req  AddRegistryRequest
	}{
		{name: "empty name", req: AddRegistryRequest{URL: "ghcr.io"}},
		{name: "blank name", req: AddRegistryRequest{Name: "  ", URL: "ghcr.io"}},
		{name: "empty URL", req: AddRegistryRequest{Name: "r"}},
		{name: "scheme only", req: AddRegistryRequest{Name: "r", URL: "https://"}},
		{name: "path without host", req: AddRegistryRequest{Name: "r", URL: "http:///nebari"}},
		{name: "host with a space", req: AddRegistryRequest{Name: "r", URL: "my registry"}},
		{name: "uppercase namespace in URL", req: AddRegistryRequest{Name: "r", URL: "quay.io/Nebari"}},
		{name: "uppercase namespace", req: AddRegistryRequest{Name: "r", URL: "quay.io", Namespace: "Nebari"}},
		{name: "empty path component", req: AddRegistryRequest{Name: "r", URL: "quay.io", Namespace: "a//b"}},
		{name: "leading slash", req: AddRegistryRequest{Name: "r", URL: "quay.io", Namespace: "/a"}},
		{name: "leading separator", req: AddRegistryRequest{Name: "r", URL: "quay.io", Namespace: "-a"}},
		{name: "uppercase scheme", req: AddRegistryRequest{Name: "r", URL: "HTTPS://ghcr.io", Namespace: "x"}},
		{name: "other scheme", req: AddRegistryRequest{Name: "r", URL: "oci://ghcr.io", Namespace: "x"}},
		{name: "scheme without slashes", req: AddRegistryRequest{Name: "r", URL: "http:", Namespace: "x"}},
		{name: "empty port", req: AddRegistryRequest{Name: "r", URL: "ghcr.io:"}},
		{name: "two ports", req: AddRegistryRequest{Name: "r", URL: "ghcr.io:443:443"}},
		{name: "IPv6 address without brackets", req: AddRegistryRequest{Name: "r", URL: "http://::1"}},
		{name: "IPv6 address and port without brackets", req: AddRegistryRequest{Name: "r", URL: "::1:5000"}},
		{name: "credentials in the URL", req: AddRegistryRequest{Name: "r", URL: "https://bot:tok@ghcr.io"}},
		{name: "port without a host", req: AddRegistryRequest{Name: "r", URL: "http://:5000/team"}},
		{name: "port out of range", req: AddRegistryRequest{Name: "r", URL: "ghcr.io:99999"}},
		{name: "lookalike letter in the host", req: AddRegistryRequest{Name: "r", URL: "qu\u0430y.io/nebari"}},
		{name: "no-break space after the host", req: AddRegistryRequest{Name: "r", URL: "ghcr.io\u00a0"}},
		{name: "zero-width space in the host", req: AddRegistryRequest{Name: "r", URL: "gh\u200bcr.io"}},
		{name: "text direction override in the host", req: AddRegistryRequest{Name: "r", URL: "ghcr.io\u202e"}},
		{name: "fullwidth slash in the host", req: AddRegistryRequest{Name: "r", URL: "ghcr.io\uff0fevil.com"}},
		{name: "host of dots", req: AddRegistryRequest{Name: "r", URL: ".."}},
		{name: "host ending in a dot and a hyphen", req: AddRegistryRequest{Name: "r", URL: "ghcr.io.-"}},
		{name: "stray bracket", req: AddRegistryRequest{Name: "r", URL: "ghcr.io]"}},
		{name: "name in brackets", req: AddRegistryRequest{Name: "r", URL: "[ghcr.io]:443"}},
		{name: "query in the host", req: AddRegistryRequest{Name: "r", URL: "ghcr.io?token=tok"}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			svc, secretStore, _ := newTestService(t)
			ctx := context.Background()
			tc.req.Secret = "s3cret"
			if _, err := svc.AddRegistry(ctx, tc.req); !errors.Is(err, ErrInvalidRegistry) {
				t.Fatalf("AddRegistry: got %v, want ErrInvalidRegistry", err)
			}
			list, err := svc.ListRegistries(ctx)
			if err != nil {
				t.Fatalf("ListRegistries: %v", err)
			}
			if len(list) != 0 || secretStore.Len() != 0 {
				t.Fatalf("a refused add left %d registries and %d secrets", len(list), secretStore.Len())
			}
		})
	}
}

func TestRegistryNamesAreUniqueButHostsAreNot(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	a, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "ghcr-a", URL: "ghcr.io/team-a"})
	if err != nil {
		t.Fatalf("add a: %v", err)
	}
	b, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "ghcr-b", URL: "ghcr.io/team-b"})
	if err != nil {
		t.Fatalf("a second registry on the same host: %v", err)
	}
	secretWrites := 0
	secretStore.OnWrite(func() { secretWrites++ })
	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "ghcr-a", URL: "quay.io", Secret: "s3cret"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("duplicate name on add: got %v, want ErrNameTaken", err)
	}
	if secretWrites != 0 {
		t.Fatal("a duplicate name reached the secret store")
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: b.ID, Name: ptr("ghcr-a")}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("rename to a taken name: got %v, want ErrNameTaken", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: a.ID, Name: ptr("ghcr-a")}); err != nil {
		t.Fatalf("renaming a registry to its own name: %v", err)
	}
	got, err := svc.GetRegistry(ctx, b.ID)
	if err != nil {
		t.Fatalf("GetRegistry: %v", err)
	}
	if got.Name != "ghcr-b" {
		t.Fatalf("a refused rename changed the name to %q", got.Name)
	}
}

func TestRegistryCRUD(t *testing.T) {
	svc, _, db := newTestService(t)
	ctx := context.Background()
	// A clock that moves on every read, so the updated_at check below does
	// not depend on how fine the system clock is.
	clock := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	db.NowFunc = func() time.Time {
		clock = clock.Add(time.Second)
		return clock
	}

	quay, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "Quay", URL: "quay.io/nebari", Username: "bot"})
	if err != nil {
		t.Fatalf("add quay: %v", err)
	}
	ghcr, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "GitHub Container Registry", URL: "ghcr.io"})
	if err != nil {
		t.Fatalf("add ghcr: %v", err)
	}
	zot, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "Zot", URL: "http://localhost:5000"})
	if err != nil {
		t.Fatalf("add zot: %v", err)
	}
	if quay.ID == uuid.Nil || quay.CreatedAt.IsZero() || quay.UpdatedAt.IsZero() {
		t.Fatalf("add did not fill ID and timestamps: %+v", quay.RegistryRecord)
	}
	if quay.Name != "Quay" || quay.Username != "bot" {
		t.Fatalf("add returned %+v", quay.RegistryRecord)
	}

	list, err := svc.ListRegistries(ctx)
	if err != nil {
		t.Fatalf("ListRegistries: %v", err)
	}
	if len(list) != 3 || list[0].ID != ghcr.ID || list[1].ID != quay.ID || list[2].ID != zot.ID {
		t.Fatalf("list: want ghcr, quay, zot (by name), got %+v", list)
	}

	updated, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{
		ID:        quay.ID,
		Name:      ptr("Quay.io"),
		Namespace: ptr("nebari/envs"),
		Username:  ptr("robot"),
	})
	if err != nil {
		t.Fatalf("UpdateRegistry: %v", err)
	}
	if updated.Name != "Quay.io" || updated.Namespace != "nebari/envs" || updated.Username != "robot" {
		t.Fatalf("update returned %+v", updated.RegistryRecord)
	}
	if updated.Host != "quay.io" || updated.PlainHTTP || !updated.CreatedAt.Equal(quay.CreatedAt) {
		t.Fatalf("update changed host, plain HTTP or creation time: %+v", updated.RegistryRecord)
	}
	got, err := svc.GetRegistry(ctx, quay.ID)
	if err != nil {
		t.Fatalf("GetRegistry: %v", err)
	}
	if got.Name != "Quay.io" || got.Namespace != "nebari/envs" || got.Username != "robot" {
		t.Fatalf("update was not stored: %+v", got.RegistryRecord)
	}
	if !updated.UpdatedAt.After(quay.UpdatedAt) || !got.UpdatedAt.Equal(updated.UpdatedAt) {
		t.Fatalf("updated_at: added %v, update returned %v, stored %v", quay.UpdatedAt, updated.UpdatedAt, got.UpdatedAt)
	}

	// Fields left nil are kept; an empty namespace or username clears it.
	cleared, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: quay.ID, Namespace: ptr(""), Username: ptr("")})
	if err != nil {
		t.Fatalf("UpdateRegistry clearing: %v", err)
	}
	if cleared.Name != "Quay.io" || cleared.Namespace != "" || cleared.Username != "" {
		t.Fatalf("clearing update returned %+v", cleared.RegistryRecord)
	}

	if err := svc.RemoveRegistry(ctx, quay.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	if _, err := svc.GetRegistry(ctx, quay.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("get after remove: got %v, want ErrNotFound", err)
	}
	list, err = svc.ListRegistries(ctx)
	if err != nil {
		t.Fatalf("ListRegistries: %v", err)
	}
	if len(list) != 2 || list[0].ID != ghcr.ID || list[1].ID != zot.ID {
		t.Fatalf("list after remove: %+v", list)
	}
	// The name of a removed registry can be used again.
	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "Quay", URL: "quay.io"}); err != nil {
		t.Fatalf("re-adding a removed registry's name: %v", err)
	}
}

func TestUnknownRegistryIsNotFound(t *testing.T) {
	svc, _, _ := newTestService(t)
	ctx := context.Background()
	id := uuid.New()
	if _, err := svc.GetRegistry(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetRegistry: got %v, want ErrNotFound", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: id, Name: ptr("x")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateRegistry: got %v, want ErrNotFound", err)
	}
	if err := svc.RemoveRegistry(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveRegistry: got %v, want ErrNotFound", err)
	}
	if err := svc.CheckRegistry(ctx, id); !errors.Is(err, ErrNotFound) {
		t.Errorf("CheckRegistry: got %v, want ErrNotFound", err)
	}
}

func TestUpdateRegistryValidates(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "quay.io/nebari"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	for _, req := range []UpdateRegistryRequest{
		{ID: r.ID, Name: ptr(" ")},
		{ID: r.ID, Namespace: ptr("Nebari")},
		{ID: r.ID, Name: ptr("ok"), Namespace: ptr("a//b"), Secret: ptr("s3cret")},
	} {
		if _, err := svc.UpdateRegistry(ctx, req); !errors.Is(err, ErrInvalidRegistry) {
			t.Errorf("UpdateRegistry(%+v): got %v, want ErrInvalidRegistry", req, err)
		}
	}
	got, err := svc.GetRegistry(ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRegistry: %v", err)
	}
	if got.Name != "r" || got.Namespace != "nebari" || got.HasSecret || secretStore.Len() != 0 {
		t.Fatalf("a refused update changed the registry: %+v, %d secrets", got, secretStore.Len())
	}
}

func TestSecretIsKeptUnderTheRegistryID(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()

	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "ghcr", URL: "ghcr.io", Username: "me", Secret: "tok-1"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	if !r.HasSecret {
		t.Fatal("add with a secret: HasSecret is false")
	}
	if s, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); !ok || s != "tok-1" {
		t.Fatalf("secret under the registry ID: got %q, %v", s, ok)
	}

	renamed, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("GitHub")})
	if err != nil {
		t.Fatalf("rename: %v", err)
	}
	if !renamed.HasSecret {
		t.Fatal("rename lost the secret")
	}
	if s, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); !ok || s != "tok-1" {
		t.Fatalf("secret after rename: got %q, %v", s, ok)
	}

	if err := svc.RemoveRegistry(ctx, r.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	if _, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); ok {
		t.Fatal("remove left the secret behind")
	}
}

func TestAddWithoutSecretStoresNone(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "public", URL: "ghcr.io"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	if r.HasSecret || r.Username != "" || secretStore.Len() != 0 {
		t.Fatalf("anonymous add: HasSecret %v, username %q, %d secrets", r.HasSecret, r.Username, secretStore.Len())
	}
	// Removing a registry that has no secret works.
	if err := svc.RemoveRegistry(ctx, r.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
}

func TestUpdateRegistrySecret(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}

	// nil leaves the secret alone.
	got, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Username: ptr("me")})
	if err != nil {
		t.Fatalf("update without secret: %v", err)
	}
	if s, _ := secretStore.Stored(secrets.RegistryKey(r.ID)); !got.HasSecret || s != "old" {
		t.Fatalf("nil secret: HasSecret %v, stored %q", got.HasSecret, s)
	}

	// A new value replaces it.
	got, err = svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("new")})
	if err != nil {
		t.Fatalf("update with secret: %v", err)
	}
	if s, _ := secretStore.Stored(secrets.RegistryKey(r.ID)); !got.HasSecret || s != "new" {
		t.Fatalf("new secret: HasSecret %v, stored %q", got.HasSecret, s)
	}

	// "" deletes it.
	got, err = svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("")})
	if err != nil {
		t.Fatalf("update deleting secret: %v", err)
	}
	if _, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); got.HasSecret || ok {
		t.Fatalf("empty secret: HasSecret %v, still stored %v", got.HasSecret, ok)
	}

	// Deleting when none is stored is fine.
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("")}); err != nil {
		t.Fatalf("deleting a missing secret: %v", err)
	}
}

func TestAddKeepsNoRowWhenTheSecretCannotBeStored(t *testing.T) {
	svc, secretStore, db := newTestService(t)
	ctx := context.Background()
	secretStore.FailSet(errBroken)

	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "s3cret"}); !errors.Is(err, secrets.ErrSecretStore) {
		t.Fatalf("AddRegistry: got %v, want secrets.ErrSecretStore", err)
	}
	var rows int64
	if err := db.Model(&RegistryRecord{}).Count(&rows).Error; err != nil {
		t.Fatalf("count: %v", err)
	}
	if rows != 0 {
		t.Fatalf("a failed add left %d rows", rows)
	}

	// The name is free again once the store works.
	secretStore.FailSet(nil)
	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "s3cret"}); err != nil {
		t.Fatalf("AddRegistry after the store recovered: %v", err)
	}
}

func TestUpdateKeepsTheRowWhenTheSecretCannotBeWritten(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}

	secretStore.FailSet(errBroken)
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("renamed"), Secret: ptr("new")}); !errors.Is(err, secrets.ErrSecretStore) {
		t.Fatalf("update with a failing Set: got %v, want secrets.ErrSecretStore", err)
	}
	secretStore.FailSet(nil)
	secretStore.FailDelete(errBroken)
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("renamed"), Secret: ptr("")}); !errors.Is(err, secrets.ErrSecretStore) {
		t.Fatalf("update with a failing Delete: got %v, want secrets.ErrSecretStore", err)
	}
	secretStore.FailDelete(nil)

	got, err := svc.GetRegistry(ctx, r.ID)
	if err != nil {
		t.Fatalf("GetRegistry: %v", err)
	}
	if s, _ := secretStore.Stored(secrets.RegistryKey(r.ID)); got.Name != "r" || s != "old" {
		t.Fatalf("a failed update changed the registry: name %q, secret %q", got.Name, s)
	}
}

func TestRemoveKeepsTheRegistryWhenTheSecretCannotBeDeleted(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "s3cret"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	secretStore.FailDelete(errBroken)
	if err := svc.RemoveRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Fatalf("RemoveRegistry: got %v, want secrets.ErrSecretStore", err)
	}
	if _, err := svc.GetRegistry(ctx, r.ID); err != nil {
		t.Fatalf("the registry is gone after a failed remove: %v", err)
	}
}

func TestReadsReportSecretStoreErrors(t *testing.T) {
	svc, secretStore, _ := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "s3cret"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	secretStore.FailGet(errBroken)
	if _, err := svc.GetRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("GetRegistry: got %v, want secrets.ErrSecretStore", err)
	}
	if _, err := svc.ListRegistries(ctx); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("ListRegistries: got %v, want secrets.ErrSecretStore", err)
	}
	if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("CheckRegistry: got %v, want secrets.ErrSecretStore", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("renamed")}); !errors.Is(err, secrets.ErrSecretStore) {
		t.Errorf("UpdateRegistry: got %v, want secrets.ErrSecretStore", err)
	}
	// An unknown registry is reported as such, before the store is read.
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: uuid.New(), Name: ptr("x")}); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateRegistry of an unknown registry: got %v, want ErrNotFound", err)
	}
	if err := svc.RemoveRegistry(ctx, uuid.New()); !errors.Is(err, ErrNotFound) {
		t.Errorf("RemoveRegistry of an unknown registry: got %v, want ErrNotFound", err)
	}
	secretStore.FailGet(nil)
	if got, err := svc.GetRegistry(ctx, r.ID); err != nil || got.Name != "r" {
		t.Fatalf("a failed update changed the registry: %+v, %v", got, err)
	}
}

func TestDatabaseIsNotLockedWhileTheSecretStoreRuns(t *testing.T) {
	svc, secretStore, db := newTestService(t)
	ctx := context.Background()
	var path string
	if err := db.Raw("SELECT file FROM pragma_database_list WHERE name = 'main'").Scan(&path).Error; err != nil {
		t.Fatal(err)
	}
	if err := db.Exec("CREATE TABLE lock_probe (x INTEGER)").Error; err != nil {
		t.Fatal(err)
	}
	// Another connection that gives up at once when the database is locked.
	probe, err := gorm.Open(sqlite.Open(path+"?_pragma=busy_timeout(0)"), &gorm.Config{Logger: logger.Default.LogMode(logger.Silent)})
	if err != nil {
		t.Fatal(err)
	}
	probeDB, err := probe.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { probeDB.Close() })
	var probeErrs []error
	secretStore.OnWrite(func() {
		probeErrs = append(probeErrs, probe.Exec("INSERT INTO lock_probe VALUES (1)").Error)
	})

	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "a"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("s"), Secret: ptr("b")}); err != nil {
		t.Fatalf("UpdateRegistry: %v", err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("")}); err != nil {
		t.Fatalf("UpdateRegistry: %v", err)
	}
	if err := svc.RemoveRegistry(ctx, r.ID); err != nil {
		t.Fatalf("RemoveRegistry: %v", err)
	}
	if len(probeErrs) != 4 {
		t.Fatalf("the secret store was written %d times, want 4", len(probeErrs))
	}
	for i, err := range probeErrs {
		if err != nil {
			t.Errorf("secret store write %d ran while the database was locked: %v", i, err)
		}
	}
}

func TestUpdateOfARegistryRemovedByAnotherProcess(t *testing.T) {
	svc, secretStore, db := newTestService(t)
	ctx := context.Background()
	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	// "Another process" removes the registry, and its secret, after the
	// update read it and before it writes the row.
	removed := false
	if err := db.Callback().Update().Before("gorm:update").Register("test:remove", func(tx *gorm.DB) {
		if tx.Statement.Table != "client_registries" || removed {
			return
		}
		removed = true
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec("DELETE FROM client_registries WHERE id = ?", r.ID).Error; err != nil {
			t.Errorf("racing delete: %v", err)
		}
		if err := secretStore.Delete(secrets.RegistryKey(r.ID)); err != nil {
			t.Errorf("racing delete of the secret: %v", err)
		}
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("renamed"), Secret: ptr("new")}); !errors.Is(err, ErrNotFound) {
		t.Fatalf("UpdateRegistry: got %v, want ErrNotFound", err)
	}
	if _, err := svc.GetRegistry(ctx, r.ID); !errors.Is(err, ErrNotFound) {
		t.Fatalf("the update brought the removed registry back: %v", err)
	}
	if s, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); ok {
		t.Fatalf("the update left secret %q for a removed registry", s)
	}
}

func TestNameTakenByAnotherProcessIsErrNameTaken(t *testing.T) {
	svc, secretStore, db := newTestService(t)
	ctx := context.Background()
	// raceName, when set, is added by "another process" after the service
	// checked the name and before it writes its row.
	var raceName string
	race := func(tx *gorm.DB) {
		if tx.Statement.Table != "client_registries" || raceName == "" {
			return
		}
		name := raceName
		raceName = ""
		if err := tx.Session(&gorm.Session{NewDB: true}).Exec(
			"INSERT INTO client_registries (id, name, host, plain_http) VALUES (?, ?, 'ghcr.io', false)", uuid.NewString(), name).Error; err != nil {
			t.Errorf("racing insert: %v", err)
		}
	}
	if err := db.Callback().Create().Before("gorm:create").Register("test:race_create", race); err != nil {
		t.Fatal(err)
	}
	if err := db.Callback().Update().Before("gorm:update").Register("test:race_update", race); err != nil {
		t.Fatal(err)
	}

	raceName = "taken"
	if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "taken", URL: "ghcr.io", Secret: "s3cret"}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("AddRegistry: got %v, want ErrNameTaken", err)
	}
	if secretStore.Len() != 0 {
		t.Fatal("a refused add left its secret behind")
	}

	r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	raceName = "taken"
	if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Name: ptr("taken")}); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("UpdateRegistry: got %v, want ErrNameTaken", err)
	}
}

func TestFailedCommitLeavesTheSecretAsItWas(t *testing.T) {
	ctx := context.Background()

	t.Run("add", func(t *testing.T) {
		svc, secretStore, pool := newCommitFailingService(t)
		pool.fail.Store(true)
		if _, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "s3cret"}); !errors.Is(err, errCommit) {
			t.Fatalf("AddRegistry: got %v, want the commit error", err)
		}
		list, err := svc.ListRegistries(ctx)
		if err != nil {
			t.Fatalf("ListRegistries: %v", err)
		}
		if len(list) != 0 || secretStore.Len() != 0 {
			t.Fatalf("a failed commit left %d registries and %d secrets", len(list), secretStore.Len())
		}
	})

	t.Run("update", func(t *testing.T) {
		svc, secretStore, pool := newCommitFailingService(t)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		pool.fail.Store(true)
		for _, secret := range []string{"new", ""} {
			if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr(secret)}); !errors.Is(err, errCommit) {
				t.Fatalf("UpdateRegistry(secret %q): got %v, want the commit error", secret, err)
			}
			if s, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); !ok || s != "old" {
				t.Fatalf("after a failed commit setting %q the secret is %q, %v; want the old one", secret, s, ok)
			}
		}
	})

	t.Run("update of a registry without a secret", func(t *testing.T) {
		svc, secretStore, pool := newCommitFailingService(t)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		pool.fail.Store(true)
		if _, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("new")}); !errors.Is(err, errCommit) {
			t.Fatalf("UpdateRegistry: got %v, want the commit error", err)
		}
		if _, ok := secretStore.Stored(secrets.RegistryKey(r.ID)); ok {
			t.Fatal("a failed commit left the new secret stored")
		}
	})

	t.Run("a failed restore is reported", func(t *testing.T) {
		svc, secretStore, pool := newCommitFailingService(t)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		pool.fail.Store(true)
		secretStore.FailSet(errBroken) // the delete works, putting "old" back does not
		_, err = svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("")})
		if !errors.Is(err, errCommit) || !errors.Is(err, secrets.ErrSecretStore) {
			t.Fatalf("UpdateRegistry: got %v, want the commit error joined with secrets.ErrSecretStore", err)
		}
	})

	t.Run("remove", func(t *testing.T) {
		svc, secretStore, pool := newCommitFailingService(t)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "old"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		pool.fail.Store(true)
		if err := svc.RemoveRegistry(ctx, r.ID); !errors.Is(err, errCommit) {
			t.Fatalf("RemoveRegistry: got %v, want the commit error", err)
		}
		pool.fail.Store(false)
		got, err := svc.GetRegistry(ctx, r.ID)
		if err != nil {
			t.Fatalf("GetRegistry: %v", err)
		}
		if s, _ := secretStore.Stored(secrets.RegistryKey(r.ID)); !got.HasSecret || s != "old" {
			t.Fatalf("after a failed remove: HasSecret %v, secret %q", got.HasSecret, s)
		}
	})
}

// A store that has no place for a secret, or was opened with the wrong key,
// reports that as its own error, not as secrets.ErrSecretStore, and no row is kept.
func TestStoreErrorsKeepTheirOwnKind(t *testing.T) {
	for _, storeErr := range []error{secrets.ErrNoSecretStore, secrets.ErrSecretKey} {
		svc, secretStore, db := newTestService(t)
		ctx := context.Background()
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "kept", URL: "ghcr.io"})
		if err != nil {
			t.Fatalf("AddRegistry without a secret: %v", err)
		}

		secretStore.FailSet(fmt.Errorf("%w: detail", storeErr))
		_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io", Secret: "s3cret"})
		if !errors.Is(err, storeErr) || errors.Is(err, secrets.ErrSecretStore) {
			t.Fatalf("AddRegistry: got %v, want %v and not secrets.ErrSecretStore", err, storeErr)
		}
		var rows int64
		if err := db.Model(&RegistryRecord{}).Count(&rows).Error; err != nil {
			t.Fatalf("count: %v", err)
		}
		if rows != 1 {
			t.Fatalf("a refused add left %d rows, want the 1 that was there", rows)
		}
		_, err = svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: r.ID, Secret: ptr("s3cret")})
		if !errors.Is(err, storeErr) || errors.Is(err, secrets.ErrSecretStore) {
			t.Fatalf("UpdateRegistry: got %v, want %v and not secrets.ErrSecretStore", err, storeErr)
		}

		secretStore.FailGet(fmt.Errorf("%w: detail", storeErr))
		_, err = svc.GetRegistry(ctx, r.ID)
		if !errors.Is(err, storeErr) || errors.Is(err, secrets.ErrSecretStore) {
			t.Fatalf("GetRegistry: got %v, want %v and not secrets.ErrSecretStore", err, storeErr)
		}
	}
}

// A new registry has kind "oci" and no settings, in what AddRegistry
// returns, in what is stored and in what reads return. No request sets
// either, and an update leaves them alone.
func TestNewRegistryIsOCIWithNoSettings(t *testing.T) {
	svc, _, db := newTestService(t)
	ctx := context.Background()
	added, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "ghcr.io/nebari-dev"})
	if err != nil {
		t.Fatalf("AddRegistry: %v", err)
	}
	updated, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: added.ID, Name: ptr("renamed")})
	if err != nil {
		t.Fatalf("UpdateRegistry: %v", err)
	}
	read, err := svc.GetRegistry(ctx, added.ID)
	if err != nil {
		t.Fatalf("GetRegistry: %v", err)
	}
	list, err := svc.ListRegistries(ctx)
	if err != nil || len(list) != 1 {
		t.Fatalf("ListRegistries: %d registries, %v", len(list), err)
	}
	for what, r := range map[string]*RegistrySummary{"added": added, "updated": updated, "read": read, "listed": &list[0]} {
		if r.Kind != KindOCI || KindOCI != "oci" || len(r.Settings) != 0 {
			t.Errorf("%s: kind %q and settings %v, want oci and none", what, r.Kind, r.Settings)
		}
		js, err := json.Marshal(r)
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(js), `"kind":"oci"`) || strings.Contains(string(js), "settings") {
			t.Errorf("%s: JSON is %s, want kind oci and no settings", what, js)
		}
	}
	var kind string
	if err := db.Raw("SELECT kind FROM client_registries WHERE id = ?", added.ID).Scan(&kind).Error; err != nil || kind != "oci" {
		t.Fatalf("the stored kind is %q (%v), want oci", kind, err)
	}

	// Settings of a later kind are stored and read back, and reach the
	// Registry that is built for the record.
	if err := db.Exec(`UPDATE client_registries SET settings = '{"region":"eu"}' WHERE id = ?`, added.ID).Error; err != nil {
		t.Fatalf("storing settings: %v", err)
	}
	read, err = svc.GetRegistry(ctx, added.ID)
	if err != nil || read.Settings["region"] != "eu" {
		t.Fatalf("settings read back: %+v, %v", read, err)
	}
	if cfg := registryConfig(&read.RegistryRecord, "tok"); cfg.Settings["region"] != "eu" || cfg.Secret != "tok" {
		t.Fatalf("the registry would be built from %v", cfg)
	}
}
