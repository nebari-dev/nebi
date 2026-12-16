package api_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/contenthash"
	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// specInput is a string a request of an operation carries, as the spec
// has it: a field of the body, named as details.field names it, or a
// parameter.
type specInput struct {
	// name is the field's path, such as version.publications[0].host, or
	// the parameter's name.
	name string
	// in is "body", "query" or "path".
	in     string
	schema *openapi3.Schema
}

// specOperation is an operation of the spec with the strings its
// requests carry.
type specOperation struct {
	id, method, path string
	inputs           []specInput
}

// specStringInputs walks the spec for the string parameters and the
// string fields of the request body of every operation. An array's items
// are named with [0].
func specStringInputs(t *testing.T) []specOperation {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPISpec)
	if err != nil {
		t.Fatal(err)
	}
	var out []specOperation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			so := specOperation{id: op.OperationID, method: method, path: path}
			params := slices.Concat(item.Parameters, op.Parameters)
			for _, p := range params {
				if p.Value.Schema.Value.Type.Is(openapi3.TypeString) {
					so.inputs = append(so.inputs, specInput{name: p.Value.Name, in: p.Value.In, schema: p.Value.Schema.Value})
				}
			}
			if op.RequestBody != nil {
				media := op.RequestBody.Value.Content.Get("application/json")
				if media == nil {
					t.Fatalf("%s takes a body that is not JSON", op.OperationID)
				}
				walkBody(media.Schema, "", func(name string, s *openapi3.Schema) {
					so.inputs = append(so.inputs, specInput{name: name, in: "body", schema: s})
				})
			}
			slices.SortFunc(so.inputs, func(a, b specInput) int { return strings.Compare(a.in+a.name, b.in+b.name) })
			out = append(out, so)
		}
	}
	slices.SortFunc(out, func(a, b specOperation) int { return strings.Compare(a.id, b.id) })
	return out
}

// walkBody calls leaf for every string field of a body schema.
func walkBody(ref *openapi3.SchemaRef, prefix string, leaf func(string, *openapi3.Schema)) {
	s := ref.Value
	for _, r := range s.AllOf {
		walkBody(r, prefix, leaf)
	}
	switch {
	case s.Type.Is(openapi3.TypeString):
		leaf(prefix, s)
	case s.Type.Is(openapi3.TypeArray):
		walkBody(s.Items, prefix+"[0]", leaf)
	default:
		for name, p := range s.Properties {
			if prefix != "" {
				name = prefix + "." + name
			}
			walkBody(p, name, leaf)
		}
	}
}

// specRequest is a request of an operation that the server accepts, or
// refuses only for what the line or the tags hold: a test changes one of
// its strings and checks the refusal.
type specRequest struct {
	path  map[string]string
	query url.Values
	body  map[string]any
}

// asJSONMap is v as the map its JSON decodes to.
func asJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(b, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

// specRequests are a request of each operation that carries strings,
// against f's project.
func specRequests(t *testing.T, f *lineServer) map[string]specRequest {
	t.Helper()
	latest := f.latest()
	pub := core.ReportedPublication{PublicationRef: core.PublicationRef{Host: "ghcr.io", Repository: "acme/demo", Tag: "v1"}, Digest: "sha256:1"}
	push := f.next(1)
	push.Publications = []core.ReportedPublication{pub}
	first := coretest.NewVersion(nil, coretest.Manifest("other", 1), coretest.Lock(1), "ada", coretest.VersionTime(1))
	first.Publications = []core.ReportedPublication{pub}
	project := map[string]string{"id": f.project.ID}
	cursor := url.Values{"cursor": {"x"}}
	return map[string]specRequest{
		"createProject": {body: asJSONMap(t, apigen.CreateProjectRequest{Name: "other", Version: pushRequest(first)})},
		"pushVersion":   {path: project, body: asJSONMap(t, pushRequest(push))},
		"listVersions":  {path: project, query: url.Values{"after": {f.line[0].ID}, "cursor": {"x"}}},
		"getVersion":    {path: map[string]string{"id": f.project.ID, "version": latest}},
		"getProject":    {path: project},
		"deleteProject": {path: project},
		"listTags":      {path: project, query: cursor},
		"setTag": {path: map[string]string{"id": f.project.ID, "tag": "v2"},
			body: asJSONMap(t, apigen.SetTagRequest{VersionID: latest, ExpectedVersionID: &latest})},
		"deleteTag":        {path: map[string]string{"id": f.project.ID, "tag": "v2"}, query: url.Values{"expected_version_id": {latest}}},
		"listPublications": {path: project, query: cursor},
		"setPublication": {path: project, body: asJSONMap(t, apigen.SetPublicationRequest{
			VersionID: latest, Host: "quay.io", Repository: "acme/demo", Tag: "v2", Digest: "sha256:2"})},
		"deletePublication": {path: project, query: url.Values{"host": {"ghcr.io"}, "repository": {"acme/demo"}, "tag": {"v1"}}},
		"listProjects":      {query: cursor},
		"listAuditEntries":  {query: cursor},
		// Access (https://github.com/nebari-dev/nebi/issues/742): ed's
		// share, which the admin may change.
		"listAccess": {path: project},
		"setAccess": {path: map[string]string{"id": f.project.ID, "kind": "user", "subject_id": f.users["ed"].ID.String()},
			body: asJSONMap(t, apigen.SetAccessRequest{Role: apigen.RoleView})},
		"removeAccess": {path: map[string]string{"id": f.project.ID, "kind": "user", "subject_id": f.users["ed"].ID.String()}},
		"searchUsers":  {query: url.Values{"search": {"a"}, "cursor": {"x"}}},
		"searchGroups": {query: url.Values{"search": {"a"}, "cursor": {"x"}}},
	}
}

// setField sets the field at path, such as version.publications[0].host,
// in a decoded JSON body.
func setField(t *testing.T, body map[string]any, path string, v any) {
	t.Helper()
	var cur any = body
	parts := strings.Split(path, ".")
	for i, part := range parts {
		name, index := part, -1
		if open := strings.IndexByte(part, '['); open >= 0 {
			name = part[:open]
			n, err := strconv.Atoi(strings.TrimSuffix(part[open+1:], "]"))
			if err != nil {
				t.Fatalf("path %s", path)
			}
			index = n
		}
		m, ok := cur.(map[string]any)
		if !ok {
			t.Fatalf("path %s: %s is not an object", path, name)
		}
		last := i == len(parts)-1
		if index < 0 {
			if last {
				m[name] = v
				return
			}
			cur = m[name]
			continue
		}
		list, ok := m[name].([]any)
		if !ok || len(list) <= index {
			t.Fatalf("path %s: %s has no item %d", path, name, index)
		}
		if last {
			list[index] = v
			return
		}
		cur = list[index]
	}
}

// rehashBody gives the version in body (at prefix: "" or "version.") the
// IDs its fields hash to, so a test that changes a field is refused for
// that field and not for the IDs.
func rehashBody(t *testing.T, body map[string]any, prefix string) {
	t.Helper()
	m := body
	if prefix != "" {
		m = body[strings.TrimSuffix(prefix, ".")].(map[string]any)
	}
	var v apigen.PushVersionRequest
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &v); err != nil {
		t.Fatal(err)
	}
	m["id"] = artifact.VersionID(artifact.VersionInputs{Base: v.BaseVersionID, Manifest: v.Manifest, Lock: v.Lock, Author: v.Author, CreatedAt: v.CreatedAt})
	m["content_hash"] = contenthash.Hash(v.Manifest, v.Lock)
}

// send sends the request of the operation with one string changed to
// value.
func (r specRequest) send(t *testing.T, f *lineServer, op specOperation, in specInput, value string) result {
	t.Helper()
	path := op.path
	for name, v := range r.path {
		if in.in == "path" && in.name == name {
			v = value
		}
		path = strings.ReplaceAll(path, "{"+name+"}", url.PathEscape(v))
	}
	query := url.Values{}
	for k, v := range r.query {
		query[k] = slices.Clone(v)
	}
	if in.in == "query" {
		query.Set(in.name, value)
	}
	if len(query) > 0 {
		path += "?" + query.Encode()
	}
	if r.body == nil {
		return call(t, f.srv, strings.ToUpper(op.method), path, f.admin)
	}
	var body map[string]any
	b, err := json.Marshal(r.body)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, &body); err != nil {
		t.Fatal(err)
	}
	if in.in == "body" {
		setField(t, body, in.name, value)
		prefix, field := "", in.name
		if op.id == "createProject" {
			prefix, field = "version.", strings.TrimPrefix(in.name, "version.")
		}
		if (op.id == "pushVersion" || op.id == "createProject") && field != "id" && field != "content_hash" && in.name != "name" && in.schema.Format != "date-time" {
			rehashBody(t, body, prefix)
		}
	}
	raw, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	return sendJSON(t, f.srv, f.admin, strings.ToUpper(op.method), path, bytes.NewReader(raw))
}

// TestUnstorableStringsEndpoint walks every string the spec lets a client
// send, in a body, a query or a path, sets it to a NUL character (and, in
// a query or a path, to a byte that is not UTF-8), and checks the answer
// is the refusal of that string: a 400 invalid_body naming the field, a
// 422 invalid_parameter naming the parameter, or the refusal the
// operation's own rule gives it (invalid_name for a project name,
// invalid_version for a file). On Postgres such a string would be a 500,
// and SQLite would store it. An operation added to the spec with a string
// fails the test until it has a request here.
func TestUnstorableStringsEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		reqs := specRequests(t, f)
		before := map[string]int64{}
		tables := map[string]any{"versions": &core.ProjectVersion{}, "projects": &core.Project{}, "tags": &core.ProjectTag{},
			"publications": &core.ProjectPublication{}, "entries": &core.AuditEntry{}}
		for name, model := range tables {
			before[name] = countRowsOf(t, f.srv, model)
		}
		for _, op := range specStringInputs(t) {
			if len(op.inputs) == 0 {
				continue
			}
			r, ok := reqs[op.id]
			if !ok {
				t.Errorf("%s takes strings and has no request in specRequests", op.id)
				continue
			}
			for _, in := range op.inputs {
				values := []string{"a\x00b", "\xff"}
				if in.in == "body" {
					// encoding/json reads a byte that is not UTF-8 as
					// U+FFFD, so a body never holds one.
					values = values[:1]
				}
				for _, value := range values {
					what := fmt.Sprintf("%s, %s %s = %q", op.id, in.in, in.name, value)
					res := r.send(t, f, op, in, value)
					switch {
					case in.name == "name" && op.id == "createProject":
						wantError(t, what, res, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidName)
					case in.schema.Format == "date-time":
						// Not a time: the body does not decode.
						wantError(t, what, res, http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
					case in.in == "body" && (strings.HasSuffix(in.name, "manifest") || strings.HasSuffix(in.name, "lock")):
						wantError(t, what, res, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidVersion)
					case in.in == "body":
						if e := wantError(t, what, res, http.StatusBadRequest, apigen.ErrorCodeInvalidBody); e.Details["field"] != in.name {
							t.Errorf("%s: details %v", what, e.Details)
						}
					default:
						if e := wantError(t, what, res, http.StatusUnprocessableEntity, apigen.ErrorCodeInvalidParameter); e.Details["parameter"] != in.name {
							t.Errorf("%s: details %v", what, e.Details)
						}
					}
				}
			}
		}
		for name, model := range tables {
			if n := countRowsOf(t, f.srv, model); n != before[name] {
				t.Errorf("the refusals changed the %s: %d, then %d", name, before[name], n)
			}
		}
	})
}

// violations are values that break the constraints the spec puts on a
// string field, one for each constraint: a value that does not match the
// pattern and has a length the field allows, an empty value under a
// minLength, and a value one character over a maxLength.
func violations(s *openapi3.Schema) map[string]string {
	out := map[string]string{}
	if s.Pattern != "" {
		re := regexp.MustCompile(s.Pattern)
		for _, v := range []string{"zz", "z", "zzzz", strings.Repeat("z", 64)} {
			n := uint64(len(v))
			if !re.MatchString(v) && n >= s.MinLength && (s.MaxLength == nil || n <= *s.MaxLength) {
				out["pattern"] = v
				break
			}
		}
		if _, ok := out["pattern"]; !ok {
			panic("no value breaks the pattern " + s.Pattern)
		}
	}
	if s.MinLength > 0 {
		out["minLength"] = ""
	}
	if s.MaxLength != nil {
		out["maxLength"] = strings.Repeat("é", int(*s.MaxLength)+1)
	}
	return out
}

// TestBodyConstraintsEndpoint walks the request body of every operation of
// the spec for the constraints on its string fields (pattern, minLength,
// maxLength), sends a value that breaks each, and checks the answer is a
// 400 invalid_body that names the field. The generated code checks none of
// them; checkBodies does, from the spec. A constraint added to the spec is
// tested without being listed.
func TestBodyConstraintsEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		reqs := specRequests(t, f)
		before := countRowsOf(t, f.srv, &core.AuditEntry{})
		checked := 0
		for _, op := range specStringInputs(t) {
			for _, in := range op.inputs {
				if in.in != "body" {
					continue
				}
				for constraint, value := range violations(in.schema) {
					what := fmt.Sprintf("%s, %s breaking its %s with %q", op.id, in.name, constraint, value)
					e := wantError(t, what, reqs[op.id].send(t, f, op, in, value), http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
					if e.Details["field"] != in.name {
						t.Errorf("%s: details %v", what, e.Details)
					}
					checked++
				}
			}
		}
		if checked == 0 {
			t.Fatal("the spec has no constraint on a body field")
		}
		if n := countRowsOf(t, f.srv, &core.AuditEntry{}); n != before {
			t.Errorf("the refusals wrote %d entries", n-before)
		}
	})
}

// TestBodyPatternsEndpoint checks the two cases of the review that found
// the spec's patterns unenforced: an empty base_version_id is not "no
// base", and an expected_version_id that is not a version ID is not a tag
// conflict.
func TestBodyPatternsEndpoint(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		first := coretest.VersionOn(nil, 5)
		first.BaseVersionID = coretest.Ptr("")
		e := wantError(t, "a first push with an empty base", postJSON(t, f.srv, f.owner, http.MethodPost, "/projects",
			apigen.CreateProjectRequest{Name: "other", Version: pushRequest(first)}), http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
		if e.Details["field"] != "version.base_version_id" {
			t.Errorf("details %v", e.Details)
		}
		e = wantError(t, "a tag write expecting no version ID", postJSON(t, f.srv, f.owner, http.MethodPut, f.path("/tags/v1"),
			apigen.SetTagRequest{VersionID: f.latest(), ExpectedVersionID: coretest.Ptr("not a version")}), http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
		if e.Details["field"] != "expected_version_id" {
			t.Errorf("details %v", e.Details)
		}
	})
}

// TestSpecLengthsAreTheSharedBounds keeps the maxLength of each text field
// a client sends equal to the bound internal/artifact gives it, which the
// client and core apply.
func TestSpecLengthsAreTheSharedBounds(t *testing.T) {
	want := map[string]int{
		"author": artifact.MaxAuthorLen, "description": artifact.MaxDescriptionLen,
		"host": artifact.MaxRegistryHostLen, "repository": artifact.MaxRepositoryLen,
		"tag": artifact.MaxRegistryTagLen, "digest": artifact.MaxDigestLen,
	}
	seen := map[string]bool{}
	for _, op := range specStringInputs(t) {
		for _, in := range op.inputs {
			last := in.name[strings.LastIndexByte(in.name, '.')+1:]
			bound, ok := want[last]
			if !ok || (last == "tag" && in.in == "path") {
				continue
			}
			seen[last] = true
			if in.schema.MaxLength == nil || *in.schema.MaxLength != uint64(bound) {
				t.Errorf("%s %s %s: maxLength %v, want %d", op.id, in.in, in.name, in.schema.MaxLength, bound)
			}
		}
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("no request of the spec has a field %s", name)
		}
	}
}

// specArrays walks the request body of every operation of the spec for
// its arrays, named as details.field names them.
func specArrays(t *testing.T) map[string]map[string]*openapi3.Schema {
	t.Helper()
	doc, err := openapi3.NewLoader().LoadFromData(api.OpenAPISpec)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]map[string]*openapi3.Schema{}
	var walk func(ref *openapi3.SchemaRef, prefix string, found func(string, *openapi3.Schema))
	walk = func(ref *openapi3.SchemaRef, prefix string, found func(string, *openapi3.Schema)) {
		s := ref.Value
		for _, r := range s.AllOf {
			walk(r, prefix, found)
		}
		if s.Type.Is(openapi3.TypeArray) {
			found(prefix, s)
			walk(s.Items, prefix+"[0]", found)
			return
		}
		for name, p := range s.Properties {
			if prefix != "" {
				name = prefix + "." + name
			}
			walk(p, name, found)
		}
	}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.RequestBody == nil {
				continue
			}
			walk(op.RequestBody.Value.Content.Get("application/json").Schema, "", func(name string, s *openapi3.Schema) {
				if out[op.OperationID] == nil {
					out[op.OperationID] = map[string]*openapi3.Schema{}
				}
				out[op.OperationID][name] = s
			})
		}
	}
	return out
}

// TestBodyMaxItemsEndpoint sends, for every array of a request body that
// has a maxItems in the spec, one item more than it allows, and checks the
// answer is a 400 invalid_body that names the array. It checks that the
// bound of a push's publication records is core.MaxPublicationsPerPush.
func TestBodyMaxItemsEndpoint(t *testing.T) {
	arrays := specArrays(t)
	if s := arrays["pushVersion"]["publications"]; s == nil || s.MaxItems == nil || *s.MaxItems != core.MaxPublicationsPerPush {
		t.Fatalf("the spec bounds a push's publications at %v, core at %d", s, core.MaxPublicationsPerPush)
	}
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		f := newLineServer(t, d, 2)
		reqs := specRequests(t, f)
		checked := 0
		for id, fields := range arrays {
			for name, s := range fields {
				if s.MaxItems == nil {
					continue
				}
				r := reqs[id]
				var body map[string]any
				b, _ := json.Marshal(r.body)
				if err := json.Unmarshal(b, &body); err != nil {
					t.Fatal(err)
				}
				var list []any
				cur := any(body)
				for _, part := range strings.Split(name, ".") {
					cur = cur.(map[string]any)[part]
				}
				item := cur.([]any)[0]
				for range *s.MaxItems + 1 {
					list = append(list, item)
				}
				setField(t, body, name, list)
				path := strings.NewReplacer("{id}", f.project.ID).Replace(specPath(t, id))
				what := fmt.Sprintf("%s, %d items in %s", id, len(list), name)
				e := wantError(t, what, postJSON(t, f.srv, f.admin, specMethod(t, id), path, body), http.StatusBadRequest, apigen.ErrorCodeInvalidBody)
				if e.Details["field"] != name {
					t.Errorf("%s: details %v", what, e.Details)
				}
				checked++
			}
		}
		if checked == 0 {
			t.Fatal("no array of a body has a maxItems")
		}
	})
}

// specPath and specMethod are the path and the method of an operation.
func specPath(t *testing.T, id string) string {
	t.Helper()
	for _, op := range specStringInputs(t) {
		if op.id == id {
			return op.path
		}
	}
	t.Fatalf("no operation %s", id)
	return ""
}

func specMethod(t *testing.T, id string) string {
	t.Helper()
	for _, op := range specStringInputs(t) {
		if op.id == id {
			return strings.ToUpper(op.method)
		}
	}
	t.Fatalf("no operation %s", id)
	return ""
}
