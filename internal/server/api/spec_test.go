package api

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"regexp"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
)

// publicOperations are the operations that need no token
// (https://github.com/nebari-dev/nebi/issues/737, "Router and middleware"):
// health, version, the spec itself and auth/config.
var publicOperations = map[string]bool{
	"getHealth":        true,
	"getServerVersion": true,
	"getOpenAPISpec":   true,
	"getAuthConfig":    true,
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

// TestSpecUsersInResponses checks acceptance criterion "Users in
// responses" of https://github.com/nebari-dev/nebi/issues/737: every user
// in a response body is a UserRef, and no response but GET /auth/me holds
// an email. It walks every schema a response can reach, so a schema added
// later is checked without being listed. A project's owners are users and
// groups (https://github.com/nebari-dev/nebi/issues/742): a list of
// Subject, the shape of the access list.
func TestSpecUsersInResponses(t *testing.T) {
	doc := loadSpec(t)
	const userRef = "#/components/schemas/UserRef"
	const subject = "#/components/schemas/Subject"
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			for status, resp := range op.Responses.Map() {
				for _, media := range resp.Value.Content {
					if media.Schema == nil {
						continue
					}
					where := fmt.Sprintf("%s %s %s", method, path, status)
					self := op.OperationID == "getCurrentUser" && status == "200"
					walkSchema(media.Schema, map[*openapi3.Schema]bool{}, func(name string, prop *openapi3.SchemaRef) {
						switch {
						case name == "email" && !self:
							t.Errorf("%s: a response holds an email; only GET /auth/me may", where)
						case (strings.HasSuffix(name, "_by") || name == "actor") && prop.Ref != userRef:
							t.Errorf("%s: %s names a user and is not a UserRef", where, name)
						case name == "owners" && (prop.Value.Items == nil || prop.Value.Items.Ref != subject):
							t.Errorf("%s: owners is not a list of Subject", where)
						}
					}, func(ref string, s *openapi3.Schema) {
						if _, ok := s.Properties["username"]; ok && ref != userRef && !self {
							t.Errorf("%s: schema %q has a username and is not UserRef", where, ref)
						}
					})
				}
			}
		}
	}
}

// walkSchema calls prop for every property and visit for every schema
// reachable from ref, each once.
func walkSchema(ref *openapi3.SchemaRef, seen map[*openapi3.Schema]bool, prop func(string, *openapi3.SchemaRef), visit func(string, *openapi3.Schema)) {
	if ref == nil || ref.Value == nil || seen[ref.Value] {
		return
	}
	s := ref.Value
	seen[s] = true
	visit(ref.Ref, s)
	for name, p := range s.Properties {
		prop(name, p)
		walkSchema(p, seen, prop, visit)
	}
	walkSchema(s.Items, seen, prop, visit)
	if s.AdditionalProperties.Schema != nil {
		walkSchema(s.AdditionalProperties.Schema, seen, prop, visit)
	}
	for _, list := range [][]*openapi3.SchemaRef{s.AllOf, s.AnyOf, s.OneOf} {
		for _, r := range list {
			walkSchema(r, seen, prop, visit)
		}
	}
}

// TestServerAPIVersionIsTheSpecVersion keeps ServerAPIVersion, which GET
// /version returns, equal to the spec's info.version.
func TestServerAPIVersionIsTheSpecVersion(t *testing.T) {
	if v := loadSpec(t).Info.Version; v != ServerAPIVersion {
		t.Errorf("openapi.yaml info.version = %q, ServerAPIVersion = %q: change both together", v, ServerAPIVersion)
	}
}

// generatedFiles are the files make swagger writes from the spec, relative
// to this package.
var generatedFiles = []string{
	"apigen/apigen.gen.go",
	"../../client/sdk/server/serverapi/serverapi.gen.go",
}

// TestSpecDetailsSchemas checks the `details` schemas of refusals. Nothing
// refers to one by $ref, because ErrorBody.details stays a free-form
// object, so each must be named in the description of a response that
// carries it, and must still be generated (the generators skip pruning)
// so the server and the client share its Go type.
func TestSpecDetailsSchemas(t *testing.T) {
	doc := loadSpec(t)
	var descriptions []string
	for _, ref := range doc.Components.Responses {
		if ref.Value.Description != nil {
			descriptions = append(descriptions, *ref.Value.Description)
		}
	}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			for _, ref := range op.Responses.Map() {
				if ref.Value != nil && ref.Value.Description != nil {
					descriptions = append(descriptions, *ref.Value.Description)
				}
			}
		}
	}
	var generated []string
	for _, f := range generatedFiles {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		generated = append(generated, string(b))
	}
	found := 0
	for name := range doc.Components.Schemas {
		if !strings.HasSuffix(name, "Details") {
			continue
		}
		found++
		named := false
		for _, d := range descriptions {
			named = named || strings.Contains(d, name)
		}
		if !named {
			t.Errorf("schema %s is named in no response description", name)
		}
		for i, src := range generated {
			if !strings.Contains(src, "\ntype "+name+" struct {") {
				t.Errorf("schema %s is not generated in %s", name, generatedFiles[i])
			}
		}
	}
	if found == 0 {
		t.Error("no *Details schema in the spec")
	}
}
