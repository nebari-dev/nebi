package boot

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	"github.com/nebari-dev/nebi/internal/client/setup"
)

// callAPI sends a request to the instance's in-process handler and decodes
// the JSON response into out, when out is not nil.
func callAPI(t *testing.T, inst *Instance, method, path, body string, out any) int {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, "http://wails.localhost"+api.Prefix+path, r)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	inst.InProcessHandler().ServeHTTP(rec, req)
	if out != nil {
		if err := json.Unmarshal(rec.Body.Bytes(), out); err != nil {
			t.Fatalf("%s %s = %d %q: %v", method, path, rec.Code, rec.Body, err)
		}
	}
	return rec.Code
}

// The app serves the registry routes, with the secret store
// setup.OpenSecretStore picks: the (mock) keyring when NEBI_SECRETS_KEY is
// not set.
func TestServesRegistries(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	inst := start(t, testOptions(t, jobs.OwnerWeb, t.TempDir()))

	var added api.Registry
	if code := callAPI(t, inst, http.MethodPost, "/registries", `{"name": "ghcr", "url": "ghcr.io", "username": "u", "secret": "tok"}`, &added); code != http.StatusCreated || !added.HasSecret {
		t.Fatalf("POST /registries = %d %+v", code, added)
	}
	var list api.RegistryList
	if code := callAPI(t, inst, http.MethodGet, "/registries", "", &list); code != http.StatusOK ||
		list.SecretStore != api.SecretStoreKeyring || len(list.Registries) != 1 {
		t.Fatalf("GET /registries = %d %+v, want one registry in the keyring", code, list)
	}
}

// A NEBI_SECRETS_KEY that cannot be used does not stop the app. It is
// logged, without the key, and every registry request that needs a secret
// answers 409 secret_key_invalid, so the user sees it where it matters.
func TestStartsWithUnusableSecretsKey(t *testing.T) {
	const key = "too-short-key"
	t.Setenv(setup.EnvSecretsKey, key)
	logs := &bytes.Buffer{}
	opts := testOptions(t, jobs.OwnerWeb, t.TempDir())
	opts.Logger = slog.New(slog.NewTextHandler(logs, nil))
	inst := start(t, opts)

	if !strings.Contains(logs.String(), setup.EnvSecretsKey) || strings.Contains(logs.String(), key) {
		t.Errorf("log %q, want a warning that names %s and not the key", logs, setup.EnvSecretsKey)
	}

	var list api.RegistryList
	if code := callAPI(t, inst, http.MethodGet, "/registries", "", &list); code != http.StatusOK || list.SecretStore != api.SecretStoreEncryptedFile {
		t.Fatalf("GET /registries = %d %+v, want the encrypted file", code, list)
	}
	var failed api.ErrorResponse
	code := callAPI(t, inst, http.MethodPost, "/registries", `{"name": "ghcr", "url": "ghcr.io", "username": "u", "secret": "tok"}`, &failed)
	if code != http.StatusConflict || failed.Error.Code != api.CodeSecretKeyInvalid || !strings.Contains(failed.Error.Message, setup.EnvSecretsKey) {
		t.Fatalf("POST /registries with a secret = %d %+v, want 409 secret_key_invalid", code, failed)
	}

	// A registry without a secret is added, and then every request that
	// reads the store fails the same way.
	var added api.Registry
	if code := callAPI(t, inst, http.MethodPost, "/registries", `{"name": "public", "url": "quay.io"}`, &added); code != http.StatusCreated {
		t.Fatalf("POST /registries without a secret = %d", code)
	}
	if code := callAPI(t, inst, http.MethodGet, "/registries", "", &failed); code != http.StatusConflict || failed.Error.Code != api.CodeSecretKeyInvalid {
		t.Fatalf("GET /registries = %d %+v, want 409 secret_key_invalid", code, failed)
	}
}

// Deleting a project deletes its publication rows, in the same
// transaction: the app passes registry.DeletePublications to the project
// SDK.
func TestProjectDeleteRemovesPublications(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	inst := start(t, testOptions(t, jobs.OwnerWeb, t.TempDir()))

	var created api.CreatedProject
	if code := callAPI(t, inst, http.MethodPost, "/projects",
		`{"name": "demo", "description": "First version", "spec": {"platforms": ["linux-64"], "channels": ["conda-forge"], "packages": []}}`, &created); code != http.StatusAccepted {
		t.Fatalf("POST /projects = %d %+v", code, created)
	}
	if _, err := inst.runner.Wait(context.Background(), uuid.MustParse(created.Job.ID)); err != nil {
		t.Fatal(err)
	}
	projectID := uuid.MustParse(created.Project.ID)
	pub := registry.Publication{ID: uuid.New(), ProjectID: projectID, VersionID: "v", Host: "ghcr.io",
		Repository: "nebari-dev/demo", Tag: "v1", Status: registry.PublicationPublished}
	if err := inst.db.Create(&pub).Error; err != nil {
		t.Fatal(err)
	}

	if code := callAPI(t, inst, http.MethodDelete, "/projects/"+created.Project.ID, "", nil); code != http.StatusNoContent {
		t.Fatalf("DELETE /projects/{id} = %d", code)
	}
	var count int64
	if err := inst.db.Model(&registry.Publication{}).Where("project_id = ?", projectID).Count(&count).Error; err != nil || count != 0 {
		t.Fatalf("%d publications left after the project was deleted, %v", count, err)
	}
}
