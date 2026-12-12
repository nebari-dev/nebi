package server

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/api/openapi"
	"github.com/nebari-dev/nebi/internal/client/jobs"
)

// The generated spec must describe every route the API serves, and carry
// the client API version. A route added without annotations, or a spec not
// regenerated with `make swagger`, fails here.
func TestOpenAPISpecCoversEveryRoute(t *testing.T) {
	var spec struct {
		Info struct {
			Version string `json:"version"`
		} `json:"info"`
		BasePath string                                `json:"basePath"`
		Paths    map[string]map[string]json.RawMessage `json:"paths"`
	}
	if err := json.Unmarshal([]byte(openapi.SwaggerInfoclientapi.ReadDoc()), &spec); err != nil {
		t.Fatalf("decoding the generated spec: %v", err)
	}
	if spec.Info.Version != api.ClientAPIVersion {
		t.Errorf("spec version %q, want api.ClientAPIVersion %q: change @version in api.go", spec.Info.Version, api.ClientAPIVersion)
	}
	if spec.BasePath != api.Prefix {
		t.Errorf("spec base path %q, want %q", spec.BasePath, api.Prefix)
	}

	h := newHandler(t, testOptions(t))
	r := h.(*router)
	served := map[string]bool{}
	for pattern, methods := range r.routes {
		path := strings.TrimPrefix(pattern, api.Prefix)
		for method := range methods {
			key := strings.ToLower(method) + " " + path
			served[key] = true
			if _, ok := spec.Paths[path][strings.ToLower(method)]; !ok {
				t.Errorf("the spec lacks %s %s: annotate its handler and run make swagger", method, path)
			}
		}
	}
	for path, ops := range spec.Paths {
		for method := range ops {
			if !served[method+" "+path] {
				t.Errorf("the spec has %s %s, which the API does not serve", strings.ToUpper(method), path)
			}
		}
	}
}

// The spec's values for a job's type and status must be the runner's: a
// type added in internal/client/jobs without updating the enums tag on Job
// fails here.
func TestOpenAPISpecJobEnums(t *testing.T) {
	var spec struct {
		Definitions map[string]struct {
			Properties map[string]struct {
				Enum []string `json:"enum"`
			} `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(openapi.SwaggerInfoclientapi.ReadDoc()), &spec); err != nil {
		t.Fatalf("decoding the generated spec: %v", err)
	}
	job, ok := spec.Definitions["api.Job"]
	if !ok {
		t.Fatal("the spec has no api.Job definition")
	}
	var types, statuses []string
	for _, typ := range jobs.Types() {
		types = append(types, string(typ))
	}
	for _, s := range jobs.Statuses() {
		statuses = append(statuses, string(s))
	}
	if got := job.Properties["type"].Enum; !slices.Equal(got, types) {
		t.Errorf("spec job types %v, want jobs.Types() %v", got, types)
	}
	if got := job.Properties["status"].Enum; !slices.Equal(got, statuses) {
		t.Errorf("spec job statuses %v, want jobs.Statuses() %v", got, statuses)
	}
}

// A secret is write-only, and no example in the spec holds one: the secret
// fields of the registry requests and the token of a server connect have
// no example, and no response type has a secret or token field.
func TestOpenAPISpecHasNoSecretExample(t *testing.T) {
	var spec struct {
		Definitions map[string]struct {
			Properties map[string]map[string]json.RawMessage `json:"properties"`
		} `json:"definitions"`
	}
	if err := json.Unmarshal([]byte(openapi.SwaggerInfoclientapi.ReadDoc()), &spec); err != nil {
		t.Fatalf("decoding the generated spec: %v", err)
	}
	for _, name := range []string{"api.AddRegistryRequest", "api.UpdateRegistryRequest"} {
		secret, ok := spec.Definitions[name].Properties["secret"]
		if !ok {
			t.Fatalf("the spec's %s has no secret", name)
		}
		if _, ok := secret["example"]; ok {
			t.Errorf("the spec's %s.secret has an example", name)
		}
	}
	token, ok := spec.Definitions["api.ConnectServerRequest"].Properties["token"]
	if !ok {
		t.Fatal("the spec's api.ConnectServerRequest has no token")
	}
	if _, ok := token["example"]; ok {
		t.Error("the spec's api.ConnectServerRequest.token has an example")
	}
	for _, name := range []string{"api.ServerConnection", "api.ServerStatus", "api.SignIn", "api.SignInStatus", "api.ServerInfo",
		"api.ServerProject", "api.ServerProjectList", "api.ServerLink", "api.ServerLinkList", "api.ProjectServerLink"} {
		def, ok := spec.Definitions[name]
		if !ok {
			t.Fatalf("the spec has no %s", name)
		}
		for prop := range def.Properties {
			if strings.Contains(prop, "token") && prop != "token_expiry" {
				t.Errorf("the response type %s has the field %s", name, prop)
			}
		}
	}
	for _, name := range []string{"api.Registry", "api.RegistryList"} {
		def, ok := spec.Definitions[name]
		if !ok {
			t.Fatalf("the spec has no %s", name)
		}
		for prop := range def.Properties {
			if strings.Contains(prop, "secret") && prop != "has_secret" && prop != "secret_store" {
				t.Errorf("the response type %s has the field %s", name, prop)
			}
		}
	}
}
