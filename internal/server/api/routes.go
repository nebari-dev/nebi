package api

import (
	"fmt"
	"net/http"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// operation is an operation of openapi.yaml, as the router needs it.
type operation struct {
	id string
	// pattern is its net/http pattern under the server's prefix, such as
	// "GET /api/v1/projects/{id}", as the generated code registers it.
	pattern string
	method  string
	// public says the operation needs no token: its security is `[]`.
	public bool
}

// specOperations reads the operations of spec, each with its pattern
// under prefix. Which operations are public is read from the spec, so it
// cannot drift from it.
func specOperations(spec []byte, prefix string) ([]operation, error) {
	var doc struct {
		Paths map[string]map[string]yaml.Node `yaml:"paths"`
	}
	if err := yaml.Unmarshal(spec, &doc); err != nil {
		return nil, fmt.Errorf("reading openapi.yaml: %w", err)
	}
	var ops []operation
	for path, item := range doc.Paths {
		for key, node := range item {
			method := strings.ToUpper(key)
			if !slices.Contains(specMethods, method) {
				continue // parameters, summary, ...
			}
			var op struct {
				OperationID string `yaml:"operationId"`
				// Security is nil when the operation states none, and
				// empty for `security: []`.
				Security *[]map[string][]string `yaml:"security"`
			}
			if err := node.Decode(&op); err != nil {
				return nil, fmt.Errorf("reading %s %s in openapi.yaml: %w", method, path, err)
			}
			ops = append(ops, operation{
				id:      op.OperationID,
				pattern: method + " " + prefix + path,
				method:  method,
				public:  op.Security != nil && len(*op.Security) == 0,
			})
		}
	}
	slices.SortFunc(ops, func(a, b operation) int { return strings.Compare(a.pattern, b.pattern) })
	return ops, nil
}

// specMethods are the methods an OpenAPI path item can have.
var specMethods = []string{
	http.MethodGet, http.MethodPut, http.MethodPost, http.MethodDelete,
	http.MethodOptions, http.MethodHead, http.MethodPatch, http.MethodTrace,
}

// router serves the generated routes and answers every request that is
// not one in the error format: a path that is not a route is a 404
// not_found, and a route that does not take the method a 405
// method_not_allowed with an Allow header.
type router struct {
	mux       *http.ServeMux
	byPattern map[string]operation
	// methods are the methods the spec uses, for working out Allow.
	methods []string
	errors  errorWriter
}

// recordingMux is the generated code's ServeMux, recording the patterns
// it registers.
type recordingMux struct {
	*http.ServeMux
	patterns []string
}

func (m *recordingMux) HandleFunc(pattern string, h func(http.ResponseWriter, *http.Request)) {
	m.patterns = append(m.patterns, pattern)
	m.ServeMux.HandleFunc(pattern, h)
}

// newRouter routes the operations of the spec to si under prefix. It
// fails when the generated code and the spec do not have the same routes,
// which means the generated code is stale.
func newRouter(si apigen.ServerInterface, ops []operation, prefix string, ew errorWriter) (*router, error) {
	mux := &recordingMux{ServeMux: http.NewServeMux()}
	apigen.HandlerWithOptions(si, apigen.StdHTTPServerOptions{
		BaseURL:          prefix,
		BaseRouter:       mux,
		ErrorHandlerFunc: ew.paramError,
	})
	rt := &router{mux: mux.ServeMux, byPattern: map[string]operation{}, errors: ew}
	for _, op := range ops {
		rt.byPattern[op.pattern] = op
		if !slices.Contains(rt.methods, op.method) {
			rt.methods = append(rt.methods, op.method)
		}
	}
	slices.Sort(mux.patterns)
	specPatterns := make([]string, len(ops))
	for i, op := range ops {
		specPatterns[i] = op.pattern
	}
	if !slices.Equal(mux.patterns, specPatterns) {
		return nil, fmt.Errorf("the generated routes %v are not the routes of openapi.yaml %v: run make swagger", mux.patterns, specPatterns)
	}
	return rt, nil
}

// lookup returns the operation the request is routed to, if any.
func (rt *router) lookup(r *http.Request) (operation, bool) {
	_, pattern := rt.mux.Handler(r)
	op, ok := rt.byPattern[pattern]
	return op, ok
}

func (rt *router) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if _, ok := rt.lookup(r); ok {
		rt.mux.ServeHTTP(w, r)
		return
	}
	var allowed []string
	for _, m := range rt.methods {
		// A shallow copy: lookup changes nothing in it.
		probe := r.WithContext(r.Context())
		probe.Method = m
		if _, ok := rt.lookup(probe); ok {
			allowed = append(allowed, m)
		}
	}
	if len(allowed) == 0 {
		rt.errors.write(w, r, &apiError{
			status: http.StatusNotFound, code: apigen.ErrorCodeNotFound,
			message: "no route " + r.URL.Path,
		})
		return
	}
	if slices.Contains(allowed, http.MethodGet) && !slices.Contains(allowed, http.MethodHead) {
		allowed = append(allowed, http.MethodHead)
	}
	slices.Sort(allowed)
	w.Header().Set("Allow", strings.Join(allowed, ", "))
	rt.errors.write(w, r, &apiError{
		status: http.StatusMethodNotAllowed, code: apigen.ErrorCodeMethodNotAllowed,
		message: r.Method + " is not allowed on " + r.URL.Path,
	})
}
