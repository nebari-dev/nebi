package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// memSecrets is a registry.SecretStore in memory. When err is set, every
// Set, Get and Delete returns it. A store of kind none refuses to store,
// as the SDK's does.
type memSecrets struct {
	mu      sync.Mutex
	kind    string
	secrets map[uuid.UUID]string
	err     error
}

func newMemSecrets(kind string) *memSecrets {
	return &memSecrets{kind: kind, secrets: map[uuid.UUID]string{}}
}

func (m *memSecrets) Set(id uuid.UUID, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	if m.kind == registry.SecretStoreNone {
		return registry.ErrNoSecretStore
	}
	m.secrets[id] = secret
	return nil
}

func (m *memSecrets) Get(id uuid.UUID) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return "", m.err
	}
	secret, ok := m.secrets[id]
	if !ok {
		return "", registry.ErrNoSecret
	}
	return secret, nil
}

func (m *memSecrets) Delete(id uuid.UUID) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.err != nil {
		return m.err
	}
	delete(m.secrets, id)
	return nil
}

func (m *memSecrets) Kind() string { return m.kind }

func (m *memSecrets) failWith(err error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.err = err
}

func (m *memSecrets) stored(id string) (string, bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	secret, ok := m.secrets[uuid.MustParse(id)]
	return secret, ok
}

// regEnv serves the client API with a registry SDK over memSecrets and a
// Registry whose Check returns checkErr. It records every response body
// and every log line, for the test that no secret is ever returned.
type regEnv struct {
	h       http.Handler
	secrets *memSecrets
	logs    *bytes.Buffer
	bodies  []string

	mu       sync.Mutex
	checkErr error
	checked  []registry.RegistryConfig
}

// checkRegistry is a Registry whose Check returns the env's checkErr, and
// which knows nothing of what its store can do. The registry routes call
// nothing else on it.
type checkRegistry struct {
	registry.Registry
	cfg registry.RegistryConfig
	env *regEnv
}

func (checkRegistry) Capabilities() registry.Capabilities {
	return registry.Capabilities{Delete: registry.Unknown, Browse: registry.Unknown}
}

func (c checkRegistry) Check(context.Context) error {
	c.env.mu.Lock()
	defer c.env.mu.Unlock()
	c.env.checked = append(c.env.checked, c.cfg)
	return c.env.checkErr
}

func newRegEnv(t *testing.T, storeKind string) *regEnv {
	t.Helper()
	e := &regEnv{secrets: newMemSecrets(storeKind), logs: &bytes.Buffer{}}
	opts := testOptionsFull(t, jobs.Options{}, fakePixi{}, e.secrets, func(cfg registry.RegistryConfig) (registry.Registry, error) {
		return checkRegistry{cfg: cfg, env: e}, nil
	})
	opts.Logger = slog.New(slog.NewTextHandler(e.logs, nil))
	e.h = newHandler(t, opts)
	return e
}

func (e *regEnv) setCheckErr(err error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.checkErr = err
}

// do sends a request with body, when it is not empty, and records the
// response body.
func (e *regEnv) do(method, path, body string) *httptest.ResponseRecorder {
	var edit []func(*http.Request)
	if body != "" {
		edit = append(edit, withBody(body))
	}
	rec := do(e.h, method, api.Prefix+path, edit...)
	e.bodies = append(e.bodies, rec.Body.String())
	return rec
}

func (e *regEnv) add(t *testing.T, body string) api.Registry {
	t.Helper()
	return decodeResponse[api.Registry](t, e.do(http.MethodPost, "/registries", body), http.StatusCreated)
}

func (e *regEnv) list(t *testing.T) api.RegistryList {
	t.Helper()
	return decodeResponse[api.RegistryList](t, e.do(http.MethodGet, "/registries", ""), http.StatusOK)
}

func TestRegistryAddListGet(t *testing.T) {
	e := newRegEnv(t, registry.SecretStoreKeyring)

	if rec := e.do(http.MethodGet, "/registries", ""); rec.Code != http.StatusOK ||
		strings.TrimSpace(rec.Body.String()) != `{"registries":[],"secret_store":"keyring"}` {
		t.Fatalf("empty list = %d %s, want no registries as [] and the keyring", rec.Code, rec.Body)
	}

	rec := e.do(http.MethodPost, "/registries", `{"name": "ghcr", "url": "https://ghcr.io/nebari-dev", "username": "octocat", "secret": "tok"}`)
	ghcr := decodeResponse[api.Registry](t, rec, http.StatusCreated)
	if _, err := uuid.Parse(ghcr.ID); err != nil || ghcr.Name != "ghcr" || ghcr.Host != "ghcr.io" || ghcr.Namespace != "nebari-dev" ||
		ghcr.Username != "octocat" || !ghcr.HasSecret || ghcr.PlainHTTP || ghcr.CreatedAt.IsZero() {
		t.Fatalf("added registry %+v", ghcr)
	}
	if secret, ok := e.secrets.stored(ghcr.ID); !ok || secret != "tok" {
		t.Fatalf("stored secret %q, %t, want tok", secret, ok)
	}
	raw := decodeResponse[map[string]json.RawMessage](t, rec, http.StatusCreated)
	if _, ok := raw["secret"]; ok {
		t.Fatalf("the response has a secret field: %s", rec.Body)
	}

	local := e.add(t, `{"name": "local", "url": "http://localhost:5000", "namespace": "team"}`)
	if !local.PlainHTTP || local.HasSecret || local.Host != "localhost:5000" || local.Namespace != "team" || local.Username != "" {
		t.Fatalf("added registry %+v", local)
	}

	list := e.list(t)
	if list.SecretStore != api.SecretStoreKeyring || len(list.Registries) != 2 ||
		list.Registries[0].ID != ghcr.ID || list.Registries[1].ID != local.ID || !list.Registries[0].HasSecret {
		t.Fatalf("list %+v, want ghcr then local, from the keyring", list)
	}

	got := decodeResponse[api.Registry](t, e.do(http.MethodGet, "/registries/"+ghcr.ID, ""), http.StatusOK)
	if got.ID != ghcr.ID || got.Name != "ghcr" || got.Host != "ghcr.io" || !got.HasSecret || got.Username != "octocat" {
		t.Fatalf("get %+v, want %+v", got, ghcr)
	}
}

// A PATCH without secret keeps the stored one, null does too, and an empty
// secret deletes it.
func TestRegistryUpdate(t *testing.T) {
	e := newRegEnv(t, registry.SecretStoreKeyring)
	reg := e.add(t, `{"name": "ghcr", "url": "ghcr.io/nebari-dev", "username": "octocat", "secret": "first"}`)
	path := "/registries/" + reg.ID

	update := func(body string) api.Registry {
		t.Helper()
		return decodeResponse[api.Registry](t, e.do(http.MethodPatch, path, body), http.StatusOK)
	}
	wantSecret := func(what, want string) {
		t.Helper()
		secret, ok := e.secrets.stored(reg.ID)
		if want == "" && ok || want != "" && secret != want {
			t.Fatalf("%s: stored secret %q (%t), want %q", what, secret, ok, want)
		}
	}

	got := update(`{"name": "renamed", "username": "someone"}`)
	if got.Name != "renamed" || got.Username != "someone" || got.Namespace != "nebari-dev" || !got.HasSecret || got.ID != reg.ID {
		t.Fatalf("after a rename %+v, want the secret kept", got)
	}
	wantSecret("without secret", "first")

	if got := update(`{"secret": null, "namespace": ""}`); !got.HasSecret || got.Namespace != "" {
		t.Fatalf("after a null secret %+v, want the secret kept and no namespace", got)
	}
	wantSecret("with a null secret", "first")

	if got := update(`{"secret": "second"}`); !got.HasSecret {
		t.Fatalf("after a new secret %+v", got)
	}
	wantSecret("with a new secret", "second")

	if got := update(`{"secret": ""}`); got.HasSecret {
		t.Fatalf("after an empty secret %+v, want none", got)
	}
	wantSecret("with an empty secret", "")

	if got := decodeResponse[api.Registry](t, e.do(http.MethodGet, path, ""), http.StatusOK); got.HasSecret || got.Name != "renamed" {
		t.Fatalf("get after the updates %+v", got)
	}
}

func TestRegistryRemove(t *testing.T) {
	e := newRegEnv(t, registry.SecretStoreKeyring)
	reg := e.add(t, `{"name": "ghcr", "url": "ghcr.io", "username": "octocat", "secret": "tok"}`)

	rec := e.do(http.MethodDelete, "/registries/"+reg.ID, "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("DELETE = %d %q, want 204 with no body", rec.Code, rec.Body)
	}
	if _, ok := e.secrets.stored(reg.ID); ok {
		t.Fatal("the secret is still stored after the registry was removed")
	}
	wantError(t, e.do(http.MethodGet, "/registries/"+reg.ID, ""), http.StatusNotFound, api.CodeNotFound)
	wantError(t, e.do(http.MethodDelete, "/registries/"+reg.ID, ""), http.StatusNotFound, api.CodeNotFound)
	if list := e.list(t); len(list.Registries) != 0 {
		t.Fatalf("list after remove %+v", list)
	}
}

func TestRegistryCheck(t *testing.T) {
	e := newRegEnv(t, registry.SecretStoreKeyring)
	reg := e.add(t, `{"name": "ghcr", "url": "ghcr.io", "username": "octocat", "secret": "tok"}`)
	path := "/registries/" + reg.ID + "/check"

	rec := e.do(http.MethodPost, path, "")
	if rec.Code != http.StatusNoContent || rec.Body.Len() != 0 {
		t.Fatalf("check = %d %q, want 204 with no body", rec.Code, rec.Body)
	}
	if len(e.checked) != 1 || e.checked[0].Host != "ghcr.io" || e.checked[0].Username != "octocat" || e.checked[0].Secret != "tok" {
		t.Fatalf("checked with %v, want ghcr.io with the stored credentials", e.checked)
	}

	e.setCheckErr(fmt.Errorf("%w: GET /v2/: 401", registry.ErrAuthFailed))
	wantError(t, e.do(http.MethodPost, path, ""), http.StatusConflict, api.CodeRegistryAuthFailed)

	e.setCheckErr(fmt.Errorf("%w: dial tcp: connection refused", registry.ErrUnreachable))
	wantError(t, e.do(http.MethodPost, path, ""), http.StatusBadGateway, api.CodeRegistryUnreachable)

	wantError(t, e.do(http.MethodPost, "/registries/"+uuid.NewString()+"/check", ""), http.StatusNotFound, api.CodeNotFound)
}

func TestRegistryErrors(t *testing.T) {
	e := newRegEnv(t, registry.SecretStoreKeyring)
	e.add(t, `{"name": "taken", "url": "ghcr.io"}`)
	other := e.add(t, `{"name": "other", "url": "quay.io"}`)
	missing := "/registries/" + uuid.NewString()

	for _, tt := range []struct {
		name, method, path, body string
		status                   int
		code                     string
	}{
		{"get missing", http.MethodGet, missing, "", http.StatusNotFound, api.CodeNotFound},
		{"get not a UUID", http.MethodGet, "/registries/nope", "", http.StatusNotFound, api.CodeNotFound},
		{"update missing", http.MethodPatch, missing, `{"name": "x"}`, http.StatusNotFound, api.CodeNotFound},
		{"remove missing", http.MethodDelete, missing, "", http.StatusNotFound, api.CodeNotFound},
		{"check missing", http.MethodPost, missing + "/check", "", http.StatusNotFound, api.CodeNotFound},
		{"add taken name", http.MethodPost, "/registries", `{"name": "taken", "url": "ghcr.io"}`, http.StatusConflict, api.CodeNameTaken},
		{"rename to taken name", http.MethodPatch, "/registries/" + other.ID, `{"name": "taken"}`, http.StatusConflict, api.CodeNameTaken},
		{"add empty name", http.MethodPost, "/registries", `{"name": "", "url": "ghcr.io"}`, http.StatusUnprocessableEntity, api.CodeInvalidRegistry},
		{"add no URL", http.MethodPost, "/registries", `{"name": "x", "url": ""}`, http.StatusUnprocessableEntity, api.CodeInvalidRegistry},
		{"add bad namespace", http.MethodPost, "/registries", `{"name": "x", "url": "ghcr.io", "namespace": "Not Valid"}`, http.StatusUnprocessableEntity, api.CodeInvalidRegistry},
		{"rename to empty", http.MethodPatch, "/registries/" + other.ID, `{"name": " "}`, http.StatusUnprocessableEntity, api.CodeInvalidRegistry},
		{"add unknown field", http.MethodPost, "/registries", `{"name": "x", "url": "ghcr.io", "password": "p"}`, http.StatusBadRequest, api.CodeInvalidBody},
		{"update unknown field", http.MethodPatch, "/registries/" + other.ID, `{"url": "ghcr.io"}`, http.StatusBadRequest, api.CodeInvalidBody},
	} {
		t.Run(tt.name, func(t *testing.T) {
			wantError(t, e.do(tt.method, tt.path, tt.body), tt.status, tt.code)
		})
	}
}

// With no OS keyring and no NEBI_SECRETS_KEY, the list says so, a secret
// is refused with a message that names the variable, and a registry
// without one is still added.
func TestRegistryNoSecretStore(t *testing.T) {
	e := newRegEnv(t, registry.SecretStoreNone)
	if list := e.list(t); list.SecretStore != api.SecretStoreNone {
		t.Fatalf("secret_store %q, want none", list.SecretStore)
	}

	body := wantError(t, e.do(http.MethodPost, "/registries", `{"name": "ghcr", "url": "ghcr.io", "username": "u", "secret": "tok"}`),
		http.StatusConflict, api.CodeSecretStoreNotConfigured)
	if !strings.Contains(body.Message, "NEBI_SECRETS_KEY") {
		t.Errorf("message %q does not name NEBI_SECRETS_KEY", body.Message)
	}
	if list := e.list(t); len(list.Registries) != 0 {
		t.Fatalf("a registry whose secret was refused was kept: %+v", list)
	}

	reg := e.add(t, `{"name": "ghcr", "url": "ghcr.io"}`)
	wantError(t, e.do(http.MethodPatch, "/registries/"+reg.ID, `{"secret": "tok"}`), http.StatusConflict, api.CodeSecretStoreNotConfigured)
}

// A NEBI_SECRETS_KEY that cannot be used is a 409 secret_key_invalid on
// every registry request that reads or writes a secret, and a store that
// fails is a 500 secret_store_unavailable with the store's message.
func TestRegistrySecretStoreFailures(t *testing.T) {
	for _, tt := range []struct {
		name   string
		err    error
		status int
		code   string
	}{
		{"key invalid", fmt.Errorf("%w: it is shorter than 32 characters", registry.ErrSecretKey), http.StatusConflict, api.CodeSecretKeyInvalid},
		{"store unavailable", errors.New("the keyring is locked"), http.StatusInternalServerError, api.CodeSecretStoreUnavailable},
	} {
		t.Run(tt.name, func(t *testing.T) {
			e := newRegEnv(t, registry.SecretStoreEncryptedFile)
			reg := e.add(t, `{"name": "ghcr", "url": "ghcr.io", "username": "u", "secret": "tok"}`)
			e.secrets.failWith(tt.err)
			path := "/registries/" + reg.ID
			for _, req := range []struct{ method, path, body string }{
				{http.MethodGet, "/registries", ""},
				{http.MethodPost, "/registries", `{"name": "other", "url": "quay.io", "secret": "tok"}`},
				{http.MethodGet, path, ""},
				{http.MethodPatch, path, `{"name": "renamed"}`},
				{http.MethodPatch, path, `{"secret": "new"}`},
				{http.MethodDelete, path, ""},
				{http.MethodPost, path + "/check", ""},
			} {
				body := wantError(t, e.do(req.method, req.path, req.body), tt.status, tt.code)
				if !strings.Contains(body.Message, tt.err.Error()) {
					t.Errorf("%s %s: message %q, want the store's error %q", req.method, req.path, body.Message, tt.err)
				}
			}
		})
	}
}

// Every registry error maps to the status and code of the issue's table,
// and an error that joins a key error to a store failure, as a write that
// could not be undone returns, is the key error.
func TestRegistryErrorTable(t *testing.T) {
	m := newErrorMap(errorTable)
	for _, tt := range []struct {
		err    error
		status int
		code   string
	}{
		{registry.ErrNotFound, http.StatusNotFound, api.CodeNotFound},
		{registry.ErrNameTaken, http.StatusConflict, api.CodeNameTaken},
		{registry.ErrInvalidRegistry, http.StatusUnprocessableEntity, api.CodeInvalidRegistry},
		{registry.ErrSecretStore, http.StatusInternalServerError, api.CodeSecretStoreUnavailable},
		{registry.ErrNoSecretStore, http.StatusConflict, api.CodeSecretStoreNotConfigured},
		{registry.ErrSecretKey, http.StatusConflict, api.CodeSecretKeyInvalid},
		{registry.ErrAuthFailed, http.StatusConflict, api.CodeRegistryAuthFailed},
		{registry.ErrUnreachable, http.StatusBadGateway, api.CodeRegistryUnreachable},
		{errors.Join(fmt.Errorf("%w: x", registry.ErrSecretKey), fmt.Errorf("%w: y", registry.ErrSecretStore)), http.StatusConflict, api.CodeSecretKeyInvalid},
		{errors.Join(fmt.Errorf("%w: x", registry.ErrNoSecretStore), fmt.Errorf("%w: y", registry.ErrSecretStore)), http.StatusConflict, api.CodeSecretStoreNotConfigured},
	} {
		wrapped := fmt.Errorf("doing something: %w", tt.err)
		if status, body := m.resolve(wrapped); status != tt.status || body.Code != tt.code || body.Message != wrapped.Error() {
			t.Errorf("resolve(%v) = %d %+v, want %d %s", wrapped, status, body, tt.status, tt.code)
		}
	}
}

// A secret is write-only: no response body and no log line holds it,
// whatever the route and whether it succeeds or fails.
func TestRegistrySecretIsWriteOnly(t *testing.T) {
	const first, second = "first-s3cret-7f3a91", "second-s3cret-c2d8e4"
	e := newRegEnv(t, registry.SecretStoreKeyring)

	reg := e.add(t, `{"name": "ghcr", "url": "ghcr.io/nebari-dev", "username": "octocat", "secret": "`+first+`"}`)
	path := "/registries/" + reg.ID
	e.do(http.MethodPost, "/registries", `{"name": "ghcr", "url": "ghcr.io", "secret": "`+first+`"}`)
	e.do(http.MethodPost, "/registries", `{"name": "", "url": "ghcr.io", "secret": "`+first+`"}`)
	e.do(http.MethodPost, "/registries", `{"name": "x", "url": "ghcr.io", "secret": "`+first+`", "password": "`+first+`"}`)
	e.do(http.MethodPost, "/registries", `{"name": "x", "secret": "`+first)
	e.list(t)
	e.do(http.MethodGet, path, "")
	e.do(http.MethodPatch, path, `{"name": "renamed"}`)
	e.do(http.MethodPatch, path, `{"secret": "`+second+`"}`)
	e.do(http.MethodPost, path+"/check", "")
	e.setCheckErr(fmt.Errorf("%w: refused", registry.ErrAuthFailed))
	e.do(http.MethodPost, path+"/check", "")
	// A store that fails is a server error, which the router logs.
	e.secrets.failWith(errors.New("the keyring is locked"))
	e.do(http.MethodPatch, path, `{"secret": "`+first+`"}`)
	e.do(http.MethodGet, "/registries", "")
	e.secrets.failWith(nil)
	e.do(http.MethodDelete, path, "")

	if !strings.Contains(e.logs.String(), "the keyring is locked") {
		t.Fatalf("the server errors were not logged: %q", e.logs)
	}
	for _, secret := range []string{first, second} {
		for i, body := range e.bodies {
			if strings.Contains(body, secret) {
				t.Errorf("response %d holds a secret: %s", i, body)
			}
		}
		if strings.Contains(e.logs.String(), secret) {
			t.Errorf("the log holds a secret: %s", e.logs)
		}
	}
}
