package server

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/nebari-dev/nebi/internal/client/api"
)

// handlerFunc is a route handler. It writes the response itself on
// success, and returns an error, without writing anything, on failure; the
// router turns the error into an ErrorResponse with the router's errorMap.
type handlerFunc func(w http.ResponseWriter, r *http.Request) error

// router dispatches /api/v1 requests to the handlers routes registers,
// and writes every error in the API's error format, including a route or
// method it does not have.
type router struct {
	mux    *http.ServeMux
	errors errorMap
	logger *slog.Logger
	// routes maps a mux pattern to its handlers by method.
	routes map[string]map[string]handlerFunc
}

func newRouter(logger *slog.Logger, errs errorMap) *router {
	r := &router{mux: http.NewServeMux(), errors: errs, logger: logger, routes: map[string]map[string]handlerFunc{}}
	r.mux.HandleFunc("/", func(w http.ResponseWriter, req *http.Request) {
		r.writeError(w, req, &Error{Status: http.StatusNotFound, Code: api.CodeNotFound,
			Message: fmt.Sprintf("no route %s", req.URL.Path)})
	})
	return r
}

// handle registers h for method and path, which is relative to Prefix and
// may hold net/http wildcards such as {id}. It panics when the route is
// registered twice.
func (r *router) handle(method, path string, h handlerFunc) {
	pattern := api.Prefix + path
	methods, ok := r.routes[pattern]
	if !ok {
		methods = map[string]handlerFunc{}
		r.routes[pattern] = methods
		r.mux.Handle(pattern, r.dispatch(methods))
	}
	if _, dup := methods[method]; dup {
		panic(fmt.Sprintf("server: route %s %s is registered twice", method, pattern))
	}
	methods[method] = h
}

// dispatch picks the handler for the request's method, so that a known path
// with an unknown method gets a 405 in the API's error format rather than
// net/http's plain text.
func (r *router) dispatch(methods map[string]handlerFunc) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		method := req.Method
		if method == http.MethodHead {
			method = http.MethodGet
		}
		h, ok := methods[method]
		if !ok {
			allowed := make([]string, 0, len(methods))
			for m := range methods {
				allowed = append(allowed, m)
			}
			slices.Sort(allowed)
			w.Header().Set("Allow", strings.Join(allowed, ", "))
			r.writeError(w, req, &Error{Status: http.StatusMethodNotAllowed, Code: api.CodeMethodNotAllowed,
				Message: fmt.Sprintf("%s is not allowed on %s", req.Method, req.URL.Path)})
			return
		}
		if err := h(w, req); err != nil {
			r.writeError(w, req, err)
		}
	})
}

// ServeHTTP serves an API request. Responses are never cached: the UI polls
// and must see fresh data, and the desktop webview would otherwise cache
// them.
func (r *router) ServeHTTP(w http.ResponseWriter, req *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	defer func() {
		if v := recover(); v != nil {
			if v == http.ErrAbortHandler {
				panic(v) // net/http's way to abort a response; let it through
			}
			r.writeError(w, req, fmt.Errorf("panic: %v", v))
		}
	}()
	r.mux.ServeHTTP(w, req)
}

// writeError writes err as an ErrorResponse. Server errors are logged with
// the method and path, never the query, which can hold a token. A request
// cancelled because its client went away, or because the server is
// shutting down, is not a server error and is not logged.
func (r *router) writeError(w http.ResponseWriter, req *http.Request, err error) {
	status, body := r.errors.resolve(err)
	if status >= http.StatusInternalServerError && !cancelled(req, err) {
		r.logger.Error("client API request failed", "method", req.Method, "path", req.URL.Path, "status", status, "error", err)
	}
	writeJSON(w, status, api.ErrorResponse{Error: body})
}

// cancelled reports whether err is what a request fails with once its
// context is done. A database transaction that was open at that moment is
// rolled back by database/sql, and its next statement fails with
// sql.ErrTxDone, not with the context's error.
func cancelled(req *http.Request, err error) bool {
	if req.Context().Err() == nil {
		return false
	}
	return errors.Is(err, context.Canceled) || errors.Is(err, sql.ErrTxDone)
}

// writeJSON writes v as the JSON response body with status.
func writeJSON(w http.ResponseWriter, status int, v any) {
	data, err := json.Marshal(v)
	if err != nil {
		status = http.StatusInternalServerError
		data, _ = json.Marshal(api.ErrorResponse{Error: api.ErrorBody{Code: api.CodeInternal, Message: "encoding the response failed", Details: map[string]any{}}})
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_, _ = w.Write(append(data, '\n'))
}

// maxRequestBody caps a request body. The largest is a pixi.toml, a few
// KiB.
const maxRequestBody = 1 << 20

// decodeBody decodes the request body, one JSON object with only the
// fields of v, into v.
func decodeBody(w http.ResponseWriter, r *http.Request, v any) error {
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, maxRequestBody))
	dec.DisallowUnknownFields()
	err := dec.Decode(v)
	if err == nil {
		if _, err = dec.Token(); errors.Is(err, io.EOF) {
			return nil
		}
		// Reading past the object can also hit the cap, which is a body
		// that is too large, not data after the object.
		if tooLarge := new(http.MaxBytesError); !errors.As(err, &tooLarge) {
			err = errors.New("data after the JSON object")
		}
	}
	if tooLarge := new(http.MaxBytesError); errors.As(err, &tooLarge) {
		return &Error{Status: http.StatusRequestEntityTooLarge, Code: api.CodeBodyTooLarge,
			Message: fmt.Sprintf("the request body is over %d bytes", tooLarge.Limit)}
	}
	return &Error{Status: http.StatusBadRequest, Code: api.CodeInvalidBody, Message: fmt.Sprintf("decoding the request body: %v", err)}
}
