package core

import (
	"encoding/base64"
	"encoding/json"
	"strconv"
)

// The paging rule of https://github.com/nebari-dev/nebi/issues/737: every
// list takes a limit and a cursor and returns the next cursor.
const (
	// DefaultLimit is the limit of a page when none is given.
	DefaultLimit = 100
	// MaxLimit is the highest limit a page may have.
	MaxLimit = 500
)

// PageRequest asks a list for one page.
type PageRequest struct {
	// Limit is the most rows the page has: nil means DefaultLimit, and a
	// value outside 1 to MaxLimit is an *InvalidParameterError for
	// "limit". It is a pointer so that a limit of 0 is refused rather than
	// taken as no limit, and it is what the generated server code passes
	// for an optional query parameter.
	Limit *int
	// Cursor is empty for the first page, else the NextCursor of the page
	// before. A cursor the server did not issue for this list is an
	// *InvalidParameterError for "cursor".
	Cursor string
}

// Page is one page of a list.
type Page[T any] struct {
	Items []T
	// NextCursor asks for the page after this one. It is empty on the last
	// page.
	NextCursor string
}

// A cursor is opaque to clients. It holds the name of the list it was
// issued for and the sort key of the last row of its page, so a page is a
// keyed read: a row added or removed during a read does not make another
// row be skipped or repeated. It is not signed: a client that crafts one
// can only choose where a list it may read anyway starts.
type cursorBody struct {
	List string   `json:"l"`
	Key  []string `json:"k"`
}

// pageQuery is a PageRequest a list has checked.
type pageQuery struct {
	list  string
	limit int
	// after is the sort key of the last row of the page before, or nil for
	// the first page.
	after  []string
	cursor string
}

// parsePage checks a PageRequest of the named list, whose sort key has
// keyLen values.
func parsePage(list string, keyLen int, req PageRequest) (pageQuery, error) {
	q := pageQuery{list: list, limit: DefaultLimit, cursor: req.Cursor}
	if req.Limit != nil {
		if *req.Limit < 1 || *req.Limit > MaxLimit {
			return pageQuery{}, invalidParameter("limit", strconv.Itoa(*req.Limit), "the limit is 1 to "+strconv.Itoa(MaxLimit))
		}
		q.limit = *req.Limit
	}
	if req.Cursor == "" {
		return q, nil
	}
	if err := checkInputs(req.inputs()); err != nil {
		return pageQuery{}, err
	}
	raw, err := base64.RawURLEncoding.DecodeString(req.Cursor)
	if err != nil {
		return pageQuery{}, q.invalidCursor()
	}
	var body cursorBody
	if err := json.Unmarshal(raw, &body); err != nil || body.List != list || len(body.Key) != keyLen {
		return pageQuery{}, q.invalidCursor()
	}
	// The key goes into a query: a value both drivers cannot compare as
	// text was not issued by the server.
	for _, k := range body.Key {
		if !storable(k) {
			return pageQuery{}, q.invalidCursor()
		}
	}
	q.after = body.Key
	return q, nil
}

// invalidCursor is the error for a cursor the server did not issue for
// the list. A list returns it too when the cursor's key does not parse.
func (q pageQuery) invalidCursor() error {
	return invalidParameter("cursor", q.cursor, "not a cursor this list issued")
}

func encodeCursor(list string, key []string) string {
	raw, _ := json.Marshal(cursorBody{List: list, Key: key})
	return base64.RawURLEncoding.EncodeToString(raw)
}

// page makes the page from rows, read with a limit of q.limit+1: when
// there is a row past the limit, it is dropped and NextCursor holds the key
// of the last row kept.
func page[T any](q pageQuery, rows []T, key func(T) []string) Page[T] {
	if len(rows) <= q.limit {
		if rows == nil {
			rows = []T{}
		}
		return Page[T]{Items: rows}
	}
	rows = rows[:q.limit]
	return Page[T]{Items: rows, NextCursor: encodeCursor(q.list, key(rows[len(rows)-1]))}
}
