package core

import (
	"fmt"
	"reflect"
	"testing"
)

// stringLeaves calls set for every string a value of v's type holds,
// through structs, pointers and slices, with a function that sets it. A
// slice gets one element and a nil pointer a value, so their strings are
// reached. path is the Go path of the leaf, for messages.
func stringLeaves(v reflect.Value, path string, leaf func(path string, set func(string))) {
	switch v.Kind() {
	case reflect.String:
		leaf(path, func(s string) { v.SetString(s) })
	case reflect.Pointer:
		if v.IsNil() {
			v.Set(reflect.New(v.Type().Elem()))
		}
		stringLeaves(v.Elem(), path, leaf)
	case reflect.Slice:
		if v.Len() == 0 {
			v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		}
		for i := range v.Len() {
			stringLeaves(v.Index(i), fmt.Sprintf("%s[%d]", path, i), leaf)
		}
	case reflect.Struct:
		for i := range v.NumField() {
			if v.Type().Field(i).IsExported() {
				stringLeaves(v.Field(i), path+"."+v.Type().Field(i).Name, leaf)
			}
		}
	}
}

// TestInputsListEveryString checks that the inputs method of each request
// type lists every string the type holds, so checkInputs checks a field
// that is added later once it is listed, and this test fails until it is.
func TestInputsListEveryString(t *testing.T) {
	for _, c := range []struct {
		name   string
		value  any
		inputs func(v any) []input
	}{
		{"CreateProjectRequest", &CreateProjectRequest{}, func(v any) []input { return v.(*CreateProjectRequest).inputs() }},
		{"PushedVersion", &PushedVersion{}, func(v any) []input { return v.(*PushedVersion).inputs("") }},
		{"SetTagRequest", &SetTagRequest{}, func(v any) []input { return v.(*SetTagRequest).inputs() }},
		{"RemoveTagRequest", &RemoveTagRequest{}, func(v any) []input { return v.(*RemoveTagRequest).inputs() }},
		{"SetPublicationRequest", &SetPublicationRequest{}, func(v any) []input { return v.(*SetPublicationRequest).inputs() }},
		{"PublicationRef", &PublicationRef{}, func(v any) []input { return v.(*PublicationRef).inputs() }},
		{"ListVersionsRequest", &ListVersionsRequest{}, func(v any) []input { return v.(*ListVersionsRequest).inputs() }},
		{"PageRequest", &PageRequest{}, func(v any) []input { return v.(*PageRequest).inputs() }},
		{"SearchRequest", &SearchRequest{}, func(v any) []input { return v.(*SearchRequest).inputs() }},
	} {
		var leaves []string
		stringLeaves(reflect.ValueOf(c.value), c.name, func(path string, set func(string)) {
			leaves = append(leaves, path)
			set("marker " + path)
		})
		if len(leaves) == 0 {
			t.Errorf("%s holds no string", c.name)
		}
		listed := map[string]bool{}
		for _, in := range c.inputs(c.value) {
			listed[in.value] = true
		}
		for _, path := range leaves {
			if !listed["marker "+path] {
				t.Errorf("%s is not in the inputs of %s: checkInputs never checks it", path, c.name)
			}
		}
	}
}
