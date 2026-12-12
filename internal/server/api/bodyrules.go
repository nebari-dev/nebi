package api

import (
	"context"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/getkin/kin-openapi/openapi3"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
)

// The constraints openapi.yaml puts on the fields of request bodies, which
// the generated code does not check: pattern, minLength and maxLength on a
// string (lengths in characters, as JSON Schema counts them) and maxItems
// on an array. bodyRules reads them from the spec, so a constraint added to
// the spec is enforced without code, and checkBodies enforces them on
// every decoded body before its handler runs: a field that breaks one is a
// 400 invalid_body whose details name the field, as core names it (for
// example version.publications[0].tag).

// bodyRule is the constraints on one value of a body and on what it holds.
type bodyRule struct {
	pattern   *regexp.Regexp
	minLength uint64
	maxLength *uint64
	maxItems  *uint64
	// props are the rules of an object's properties, by JSON name, and
	// items the rule of an array's items.
	props map[string]*bodyRule
	items *bodyRule
}

// bodyRules returns the rule of the request body of each operation of the
// spec, by the operation's Go name, as the generated code passes it to a
// strict middleware. Operations without a body have none.
func bodyRules(spec []byte) (map[string]*bodyRule, error) {
	loader := openapi3.NewLoader()
	loader.IsExternalRefsAllowed = false
	doc, err := loader.LoadFromData(spec)
	if err != nil {
		return nil, fmt.Errorf("reading openapi.yaml: %w", err)
	}
	rules := map[string]*bodyRule{}
	for _, item := range doc.Paths.Map() {
		for _, op := range item.Operations() {
			if op.RequestBody == nil || op.RequestBody.Value == nil {
				continue
			}
			media := op.RequestBody.Value.Content.Get("application/json")
			if media == nil || media.Schema == nil {
				return nil, fmt.Errorf("openapi.yaml: %s takes a body that is not JSON", op.OperationID)
			}
			r, err := ruleOf(media.Schema)
			if err != nil {
				return nil, fmt.Errorf("openapi.yaml: %s: %w", op.OperationID, err)
			}
			// The generated code names an operation to a strict middleware
			// by its Go name: CreateProject for createProject.
			rules[strings.ToUpper(op.OperationID[:1])+op.OperationID[1:]] = r
		}
	}
	return rules, nil
}

// specBodyRules are the rules of OpenAPISpec, read once.
var specBodyRules = sync.OnceValues(func() (map[string]*bodyRule, error) { return bodyRules(OpenAPISpec) })

// ruleOf is the rule of a schema, with the properties of its allOf.
func ruleOf(ref *openapi3.SchemaRef) (*bodyRule, error) {
	s := ref.Value
	r := &bodyRule{minLength: s.MinLength, maxLength: s.MaxLength, maxItems: s.MaxItems, props: map[string]*bodyRule{}}
	if s.Pattern != "" {
		re, err := regexp.Compile(s.Pattern)
		if err != nil {
			return nil, fmt.Errorf("the pattern %q: %w", s.Pattern, err)
		}
		r.pattern = re
	}
	if s.Items != nil {
		items, err := ruleOf(s.Items)
		if err != nil {
			return nil, err
		}
		r.items = items
	}
	return r, r.addProps(s)
}

// addProps adds the rules of the properties of s and of its allOf.
func (r *bodyRule) addProps(s *openapi3.Schema) error {
	for name, p := range s.Properties {
		pr, err := ruleOf(p)
		if err != nil {
			return err
		}
		r.props[name] = pr
	}
	for _, part := range s.AllOf {
		if err := r.addProps(part.Value); err != nil {
			return err
		}
	}
	return nil
}

// check checks v, the decoded value at path, against r. A nil pointer is
// a field that was left out: an optional field, or a required one that
// the handler refuses.
func (r *bodyRule) check(v reflect.Value, path string) error {
	for v.Kind() == reflect.Pointer || v.Kind() == reflect.Interface {
		if v.IsNil() {
			return nil
		}
		v = v.Elem()
	}
	switch v.Kind() {
	case reflect.String:
		s := v.String()
		n := uint64(utf8.RuneCountInString(s))
		switch {
		case n < r.minLength:
			return invalidBodyField(path, fmt.Sprintf("is shorter than %d characters", r.minLength))
		case r.maxLength != nil && n > *r.maxLength:
			return invalidBodyField(path, fmt.Sprintf("is longer than %d characters", *r.maxLength))
		case r.pattern != nil && !r.pattern.MatchString(s):
			return invalidBodyField(path, fmt.Sprintf("does not match %s", r.pattern))
		}
	case reflect.Slice, reflect.Array:
		if r.maxItems != nil && uint64(v.Len()) > *r.maxItems {
			return invalidBodyField(path, fmt.Sprintf("has more than %d items", *r.maxItems))
		}
		if r.items != nil {
			for i := range v.Len() {
				if err := r.items.check(v.Index(i), fmt.Sprintf("%s[%d]", path, i)); err != nil {
					return err
				}
			}
		}
	case reflect.Struct:
		fields := jsonFields(v.Type())
		for name, pr := range r.props {
			i, ok := fields[name]
			if !ok {
				continue
			}
			p := name
			if path != "" {
				p = path + "." + name
			}
			if err := pr.check(v.Field(i), p); err != nil {
				return err
			}
		}
	}
	return nil
}

// invalidBodyField is the 400 invalid_body of one field.
func invalidBodyField(path, problem string) *apiError {
	return &apiError{
		status: http.StatusBadRequest, code: apigen.ErrorCodeInvalidBody,
		message: path + " " + problem,
		details: map[string]any{"field": path},
	}
}

// jsonFieldsCache holds jsonFields' answer for each type.
var jsonFieldsCache sync.Map

// jsonFields maps the JSON names of a struct type's fields to their
// indexes, as encoding/json names them.
func jsonFields(t reflect.Type) map[string]int {
	if m, ok := jsonFieldsCache.Load(t); ok {
		return m.(map[string]int)
	}
	m := map[string]int{}
	for i := range t.NumField() {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if name == "" {
			name = f.Name
		}
		m[name] = i
	}
	jsonFieldsCache.Store(t, m)
	return m
}

// checkBodies is the strict middleware that checks the decoded body of
// each operation that has a rule before its handler runs.
func checkBodies(rules map[string]*bodyRule) apigen.StrictMiddlewareFunc {
	return func(next apigen.StrictHandlerFunc, operationID string) apigen.StrictHandlerFunc {
		rule := rules[operationID]
		if rule == nil {
			return next
		}
		return func(ctx context.Context, w http.ResponseWriter, r *http.Request, request any) (any, error) {
			v := reflect.ValueOf(request)
			if v.Kind() == reflect.Struct {
				if body := v.FieldByName("Body"); body.IsValid() {
					if err := rule.check(body, ""); err != nil {
						return nil, err
					}
				}
			}
			return next(ctx, w, r, request)
		}
	}
}
