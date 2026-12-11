package api

import (
	"errors"
	"net/http"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
)

func TestPageRequest(t *testing.T) {
	if req := pageRequest(nil, nil); req.Limit != nil || req.Cursor != "" {
		t.Errorf("no parameters: %+v", req)
	}
	limit, cursor := 7, "abc"
	if req := pageRequest(&limit, &cursor); req.Limit == nil || *req.Limit != 7 || req.Cursor != "abc" {
		t.Errorf("limit and cursor: %+v", req)
	}
}

func TestPageItems(t *testing.T) {
	items, err := pageItems(core.Page[int]{}, func(i int) (int, error) { return i, nil })
	if err != nil || items == nil || len(items) != 0 {
		t.Errorf("an empty page: %v, %v", items, err)
	}
	items, err = pageItems(core.Page[int]{Items: []int{1, 2}}, func(i int) (int, error) { return i * 10, nil })
	if err != nil || len(items) != 2 || items[1] != 20 {
		t.Errorf("a page: %v, %v", items, err)
	}
	boom := errors.New("boom")
	if _, err := pageItems(core.Page[int]{Items: []int{1}}, func(int) (int, error) { return 0, boom }); !errors.Is(err, boom) {
		t.Errorf("a conversion error: %v", err)
	}
}

func TestParseID(t *testing.T) {
	want := uuid.New()
	if got, err := parseID("id", want.String()); err != nil || got != want {
		t.Errorf("a UUID: %v, %v", got, err)
	}
	_, err := parseID("id", "not-a-uuid")
	e := toAPIError(err)
	if e.status != http.StatusUnprocessableEntity || e.code != apigen.ErrorCodeInvalidParameter ||
		e.details["parameter"] != "id" || e.details["value"] != "not-a-uuid" {
		t.Errorf("not a UUID: %+v", e)
	}
}
