package api

import (
	"context"
	"net/http"
	"regexp"
	"strconv"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// publicOperations are the operations that need no token
// (https://github.com/nebari-dev/nebi/issues/737, "Router and middleware").
// health, version and the spec itself join them when they are added.
var publicOperations = map[string]bool{
	"getAuthConfig": true,
}

var operationIDStyle = regexp.MustCompile(`^[a-z][a-zA-Z0-9]*$`)

func loadSpec(t *testing.T) *openapi3.T {
	t.Helper()
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	doc, err := loader.LoadFromData(OpenAPISpec)
	if err != nil {
		t.Fatalf("load openapi.yaml: %v", err)
	}
	return doc
}

func TestSpecIsValidOpenAPI30(t *testing.T) {
	doc := loadSpec(t)
	if err := doc.Validate(context.Background()); err != nil {
		t.Fatalf("openapi.yaml is not valid: %v", err)
	}
	if doc.OpenAPI[:4] != "3.0." {
		t.Errorf("openapi = %q, want 3.0.x", doc.OpenAPI)
	}
	if len(doc.Servers) != 1 || doc.Servers[0].URL != "/api/v1" {
		t.Errorf("servers must be exactly /api/v1, got %v", doc.Servers)
	}
}

// TestSpecOperations checks the rules every operation follows, so that a
// later addition cannot skip them.
func TestSpecOperations(t *testing.T) {
	doc := loadSpec(t)
	if _, ok := doc.Components.SecuritySchemes["bearerAuth"]; !ok {
		t.Fatal("components.securitySchemes has no bearerAuth")
	}
	seen := map[string]bool{}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			name := method + " " + path
			id := op.OperationID
			switch {
			case id == "":
				t.Errorf("%s: no operationId", name)
				continue
			case !operationIDStyle.MatchString(id):
				t.Errorf("%s: operationId %q is not lowerCamelCase", name, id)
			case seen[id]:
				t.Errorf("%s: operationId %q is used twice", name, id)
			}
			seen[id] = true
			if op.Description == "" {
				t.Errorf("%s: no description", id)
			}
			if len(op.Tags) == 0 {
				t.Errorf("%s: no tag", id)
			}
			checkSecurity(t, id, op)
			checkResponses(t, id, op)
		}
	}
	for id := range publicOperations {
		if !seen[id] {
			t.Errorf("public operation %q is not in the spec", id)
		}
	}
}

// checkSecurity requires an explicit security on every operation: an
// empty one only on a public operation, and the bearer scheme otherwise.
func checkSecurity(t *testing.T, id string, op *openapi3.Operation) {
	t.Helper()
	if op.Security == nil {
		t.Errorf("%s: no security; state `security: []` or the bearer scheme", id)
		return
	}
	if len(*op.Security) == 0 {
		if !publicOperations[id] {
			t.Errorf("%s: has `security: []` and is not a public operation", id)
		}
		return
	}
	if publicOperations[id] {
		t.Errorf("%s: is public and requires a token", id)
	}
	for _, req := range *op.Security {
		if _, ok := req["bearerAuth"]; !ok || len(req) != 1 {
			t.Errorf("%s: security requirement %v is not bearerAuth", id, req)
		}
	}
}

// checkResponses requires the error shape on every response with a status
// of 400 or more and on the default response, which every operation has.
func checkResponses(t *testing.T, id string, op *openapi3.Operation) {
	t.Helper()
	if op.Responses.Default() == nil {
		t.Errorf("%s: no default response", id)
	}
	for status, ref := range op.Responses.Map() {
		code, err := strconv.Atoi(status)
		if status != "default" && (err != nil || code < http.StatusBadRequest) {
			continue
		}
		media := ref.Value.Content.Get("application/json")
		if media == nil || media.Schema == nil || media.Schema.Ref != "#/components/schemas/ErrorResponse" {
			t.Errorf("%s: response %s is not the ErrorResponse schema", id, status)
		}
		if code == http.StatusUnauthorized && ref.Value.Headers["WWW-Authenticate"] == nil {
			t.Errorf("%s: 401 has no WWW-Authenticate header", id)
		}
	}
}

// TestSpecErrorCodes checks that the codes are listed once, in ErrorCode,
// and that the error body refers to that list.
func TestSpecErrorCodes(t *testing.T) {
	doc := loadSpec(t)
	codes := doc.Components.Schemas["ErrorCode"]
	if codes == nil || len(codes.Value.Enum) == 0 {
		t.Fatal("components.schemas.ErrorCode has no enum")
	}
	body := doc.Components.Schemas["ErrorBody"].Value
	if ref := body.Properties["code"].Ref; ref != "#/components/schemas/ErrorCode" {
		t.Errorf("ErrorBody.code refers to %q, want ErrorCode", ref)
	}
	for _, want := range []string{"code", "message", "details"} {
		found := false
		for _, r := range body.Required {
			found = found || r == want
		}
		if !found {
			t.Errorf("ErrorBody.%s is not required", want)
		}
	}
}
