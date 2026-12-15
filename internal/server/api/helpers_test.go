package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/getkin/kin-openapi/openapi3"
	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// result is a response, read.
type result struct {
	status int
	header http.Header
	body   []byte
}

// call sends a request to srv, with the token when it is not empty, and
// reads the response. path is relative to srv.BaseURL.
func call(t *testing.T, srv *servertest.Server, method, path, token string) result {
	t.Helper()
	return send(t, srv, newRequest(t, method, srv.BaseURL+path, token, nil))
}

func newRequest(t *testing.T, method, url, token string, body io.Reader) *http.Request {
	t.Helper()
	req, err := http.NewRequest(method, url, body)
	if err != nil {
		t.Fatal(err)
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	return req
}

func send(t *testing.T, srv *servertest.Server, req *http.Request) result {
	t.Helper()
	resp, err := srv.Client().Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", req.Method, req.URL, err)
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatal(err)
	}
	return result{status: resp.StatusCode, header: resp.Header, body: body}
}

// statusOfCode is the status each code of the spec's ErrorCode goes with.
var statusOfCode = map[apigen.ErrorCode]int{
	apigen.ErrorCodeUnauthorized:                http.StatusUnauthorized,
	apigen.ErrorCodeIdentityProviderUnavailable: http.StatusServiceUnavailable,
	apigen.ErrorCodeDatabaseUnavailable:         http.StatusServiceUnavailable,
	apigen.ErrorCodeForbidden:                   http.StatusForbidden,
	apigen.ErrorCodeNotFound:                    http.StatusNotFound,
	apigen.ErrorCodeMethodNotAllowed:            http.StatusMethodNotAllowed,
	apigen.ErrorCodeInvalidBody:                 http.StatusBadRequest,
	apigen.ErrorCodeBodyTooLarge:                http.StatusRequestEntityTooLarge,
	apigen.ErrorCodeInvalidParameter:            http.StatusUnprocessableEntity,
	apigen.ErrorCodeNotImplemented:              http.StatusNotImplemented,
	apigen.ErrorCodeInternalError:               http.StatusInternalServerError,
	apigen.ErrorCodeNotLatest:                   http.StatusConflict,
	apigen.ErrorCodeTagConflict:                 http.StatusConflict,
	apigen.ErrorCodeNameTaken:                   http.StatusConflict,
	apigen.ErrorCodeVersionIDMismatch:           http.StatusUnprocessableEntity,
	apigen.ErrorCodeInvalidCreationTime:         http.StatusUnprocessableEntity,
	apigen.ErrorCodeInvalidVersion:              http.StatusUnprocessableEntity,
	apigen.ErrorCodeInvalidName:                 http.StatusUnprocessableEntity,
	apigen.ErrorCodeLastOwner:                   http.StatusConflict,
}

// errorOf decodes an error response, checks it has the error shape, a
// code of the spec that goes with its status, the security headers, and
// WWW-Authenticate on a 401, and returns its error object.
func errorOf(t *testing.T, what string, r result) apigen.ErrorBody {
	t.Helper()
	if r.status < http.StatusBadRequest {
		t.Fatalf("%s: status %d is not an error: %s", what, r.status, r.body)
	}
	if ct := r.header.Get("Content-Type"); ct != "application/json" {
		t.Errorf("%s: Content-Type = %q", what, ct)
	}
	var body apigen.ErrorResponse
	dec := json.NewDecoder(bytes.NewReader(r.body))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		t.Fatalf("%s: status %d, the body is not the error shape: %v: %s", what, r.status, err, r.body)
	}
	if !bytes.Contains(r.body, []byte(`"details":{`)) || body.Error.Details == nil {
		t.Errorf("%s: details is not an object: %s", what, r.body)
	}
	if !body.Error.Code.Valid() {
		t.Errorf("%s: code %q is not in the spec's ErrorCode", what, body.Error.Code)
	}
	if want, ok := statusOfCode[body.Error.Code]; !ok || want != r.status {
		t.Errorf("%s: code %q with status %d", what, body.Error.Code, r.status)
	}
	if body.Error.Message == "" {
		t.Errorf("%s: no message", what)
	}
	if (r.status == http.StatusUnauthorized) != (r.header.Get("WWW-Authenticate") == "Bearer") {
		t.Errorf("%s: status %d with WWW-Authenticate %q", what, r.status, r.header.Get("WWW-Authenticate"))
	}
	if r.header.Get("X-Content-Type-Options") != "nosniff" || r.header.Get("Cache-Control") != "no-store" {
		t.Errorf("%s: the security headers are missing", what)
	}
	return body.Error
}

// wantError checks r is an error with the status and code.
func wantError(t *testing.T, what string, r result, status int, code apigen.ErrorCode) apigen.ErrorBody {
	t.Helper()
	if r.status != status {
		t.Fatalf("%s: status %d, want %d: %s", what, r.status, status, r.body)
	}
	e := errorOf(t, what, r)
	if e.Code != code {
		t.Errorf("%s: code %q, want %q", what, e.Code, code)
	}
	return e
}

// specOp is an operation of openapi.yaml.
type specOp struct {
	id, method, path string
	public           bool
	paged            bool
	// query holds a value for each query parameter the operation requires.
	query []string
	// body says that the operation takes a request body.
	body bool
}

// specOps walks openapi.yaml.
func specOps(t *testing.T) []specOp {
	t.Helper()
	loader := openapi3.NewLoader()
	doc, err := loader.LoadFromData(api.OpenAPISpec)
	if err != nil {
		t.Fatal(err)
	}
	var ops []specOp
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			o := specOp{id: op.OperationID, method: method, path: path,
				public: op.Security != nil && len(*op.Security) == 0,
				body:   op.RequestBody != nil}
			for _, p := range op.Parameters {
				o.paged = o.paged || p.Ref == "#/components/parameters/Limit"
				if p.Value != nil && p.Value.In == "query" && p.Value.Required {
					o.query = append(o.query, p.Value.Name+"=x")
				}
			}
			ops = append(ops, o)
		}
	}
	slices.SortFunc(ops, func(a, b specOp) int { return strings.Compare(a.method+a.path, b.method+b.path) })
	if len(ops) == 0 {
		t.Fatal("no operations in the spec")
	}
	return ops
}

// concretePath fills the path parameters of a spec path with valid
// values: a share's kind is "user", and every other path parameter of the
// spec is an ID.
func concretePath(path string) string {
	var b strings.Builder
	for {
		start := strings.IndexByte(path, '{')
		if start < 0 {
			b.WriteString(path)
			return b.String()
		}
		end := strings.IndexByte(path[start:], '}')
		b.WriteString(path[:start])
		if path[start:start+end+1] == "{kind}" {
			b.WriteString("user")
		} else {
			b.WriteString(uuid.NewString())
		}
		path = path[start+end+1:]
	}
}

// goName is the Go name of an operation, as the generated code has it.
func goName(operationID string) string {
	return strings.ToUpper(operationID[:1]) + operationID[1:]
}

// passed says a request got past authentication: it was neither refused
// as unauthenticated nor held back for the identity provider.
func passed(r result) bool {
	return r.status != http.StatusUnauthorized && r.status != http.StatusServiceUnavailable
}
