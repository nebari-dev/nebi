package api

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// Tests of each middleware in isolation, and of the error format.

// lockedBuffer is a log destination safe for concurrent use.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// bareServer is a Server with only what the middleware uses.
func bareServer(limit int64) (*Server, *lockedBuffer) {
	logs := &lockedBuffer{}
	logger := slog.New(slog.NewJSONHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	return &Server{logger: logger, errors: errorWriter{logger: logger}, bodyLimit: limit}, logs
}

// decodeError decodes an error response and checks its shape.
func decodeError(t *testing.T, rec *httptest.ResponseRecorder) apigen.ErrorBody {
	t.Helper()
	if ct := rec.Header().Get("Content-Type"); ct != "application/json" {
		t.Errorf("Content-Type = %q, want application/json", ct)
	}
	var body apigen.ErrorResponse
	dec := json.NewDecoder(rec.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil {
		t.Fatalf("the body is not the error shape: %v", err)
	}
	if !body.Error.Code.Valid() {
		t.Errorf("code %q is not in the spec's ErrorCode", body.Error.Code)
	}
	if body.Error.Details == nil {
		t.Error("details is missing")
	}
	return body.Error
}

// logLines decodes the JSON log lines.
func logLines(t *testing.T, logs string) []map[string]any {
	t.Helper()
	var out []map[string]any
	for line := range strings.Lines(logs) {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("log line %q: %v", line, err)
		}
		out = append(out, m)
	}
	return out
}

func TestChainOrder(t *testing.T) {
	s, _ := bareServer(1)
	var names []string
	for _, m := range s.chain() {
		names = append(names, m.name)
	}
	want := []string{"recover", "limit_body", "log", "security_headers", "authenticate"}
	if !slices.Equal(names, want) {
		t.Errorf("middleware = %v, want %v (the order of https://github.com/nebari-dev/nebi/issues/737)", names, want)
	}
}

func TestRecoverPanics(t *testing.T) {
	s, logs := bareServer(1)
	h := s.recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		panic("the secret cause")
	}))
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/x", nil))
	if rec.Code != http.StatusInternalServerError {
		t.Fatalf("status = %d, want 500", rec.Code)
	}
	if raw := rec.Body.String(); strings.Contains(raw, "secret cause") {
		t.Errorf("the response carries the panic: %s", raw)
	}
	if got := decodeError(t, rec).Code; got != apigen.ErrorCodeInternalError {
		t.Errorf("code = %q, want internal_error", got)
	}
	if !strings.Contains(logs.String(), "the secret cause") || !strings.Contains(logs.String(), "stack") {
		t.Errorf("the panic and its stack are not logged: %s", logs.String())
	}

	t.Run("after the response began", func(t *testing.T) {
		h := s.recoverPanics(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
			panic("late")
		}))
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Errorf("recovered %v, want http.ErrAbortHandler so net/http cuts the response", v)
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})

	t.Run("ErrAbortHandler passes", func(t *testing.T) {
		h := s.recoverPanics(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic(http.ErrAbortHandler)
		}))
		defer func() {
			if v := recover(); v != http.ErrAbortHandler {
				t.Errorf("recovered %v, want http.ErrAbortHandler", v)
			}
		}()
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
	})
}

// countingReader counts what is read from it.
type countingReader struct {
	r    io.Reader
	read int
}

func (c *countingReader) Read(p []byte) (int, error) {
	n, err := c.r.Read(p)
	c.read += n
	return n, err
}

func TestLimitBody(t *testing.T) {
	const limit = 100
	s, _ := bareServer(limit)
	var handlerErr error
	var got []byte
	readAll := s.limitBody(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got, handlerErr = io.ReadAll(r.Body)
		if handlerErr != nil {
			s.errors.write(w, r, fmt.Errorf("reading the body: %w", handlerErr))
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))

	t.Run("under the limit", func(t *testing.T) {
		body := strings.Repeat("a", limit)
		rec := httptest.NewRecorder()
		readAll.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/", strings.NewReader(body)))
		if rec.Code != http.StatusNoContent || string(got) != body {
			t.Fatalf("status %d, read %d bytes, err %v", rec.Code, len(got), handlerErr)
		}
	})

	t.Run("Content-Length over the limit", func(t *testing.T) {
		s, logs := bareServer(limit)
		readAll := s.limitBody(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			t.Error("the handler ran")
		}))
		body := &countingReader{r: strings.NewReader(strings.Repeat("a", 10*limit))}
		req := httptest.NewRequest(http.MethodPost, "/api/v1/things?cursor=the-query-string", body)
		req.ContentLength = 10 * limit
		req.Header.Set("Authorization", "Bearer the-token")
		rec := httptest.NewRecorder()
		readAll.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
		if code := decodeError(t, rec).Code; code != apigen.ErrorCodeBodyTooLarge {
			t.Errorf("code = %q, want body_too_large", code)
		}
		if body.read != 0 {
			t.Errorf("read %d bytes of a body refused by its Content-Length", body.read)
		}
		// The log middleware comes after this one and never sees the
		// request: the line is written here, in the shape logRequests
		// writes.
		lines := logLines(t, logs.String())
		if len(lines) != 1 {
			t.Fatalf("%d log lines, want 1: %s", len(lines), logs.String())
		}
		for key, want := range map[string]any{
			"msg": "request", "level": "INFO", "method": "POST", "path": "/api/v1/things",
			"status": float64(http.StatusRequestEntityTooLarge), "user_id": "",
		} {
			if lines[0][key] != want {
				t.Errorf("%s = %v, want %v", key, lines[0][key], want)
			}
		}
		if _, ok := lines[0]["duration"]; !ok {
			t.Error("no duration")
		}
		for _, secret := range []string{"the-query-string", "the-token"} {
			if strings.Contains(logs.String(), secret) {
				t.Errorf("the log line holds %q", secret)
			}
		}
	})

	t.Run("unknown length over the limit", func(t *testing.T) {
		body := &countingReader{r: strings.NewReader(strings.Repeat("a", 1000*limit))}
		req := httptest.NewRequest(http.MethodPost, "/", body)
		req.ContentLength = -1
		rec := httptest.NewRecorder()
		readAll.ServeHTTP(rec, req)
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Fatalf("status = %d, want 413", rec.Code)
		}
		if code := decodeError(t, rec).Code; code != apigen.ErrorCodeBodyTooLarge {
			t.Errorf("code = %q, want body_too_large", code)
		}
		// MaxBytesReader reads at most one buffer past the limit; the body
		// is far from read to the end.
		if body.read >= 1000*limit {
			t.Errorf("the whole body was read: %d bytes", body.read)
		}
	})

	t.Run("a decoding error of the strict handler", func(t *testing.T) {
		rec := httptest.NewRecorder()
		s.errors.requestError(rec, httptest.NewRequest(http.MethodPost, "/", nil),
			fmt.Errorf("can't decode JSON body: %w", &http.MaxBytesError{Limit: limit}))
		if rec.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("status = %d, want 413", rec.Code)
		}
		rec = httptest.NewRecorder()
		s.errors.requestError(rec, httptest.NewRequest(http.MethodPost, "/", nil), errors.New("can't decode JSON body: unexpected EOF"))
		if rec.Code != http.StatusBadRequest || decodeError(t, rec).Code != apigen.ErrorCodeInvalidBody {
			t.Errorf("status = %d, want 400 invalid_body", rec.Code)
		}
	})
}

func TestSecurityHeaders(t *testing.T) {
	rec := httptest.NewRecorder()
	securityHeaders(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
	})).ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/", nil))
	if got := rec.Header().Get("X-Content-Type-Options"); got != "nosniff" {
		t.Errorf("X-Content-Type-Options = %q", got)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q", got)
	}
}

func TestLogRequests(t *testing.T) {
	s, logs := bareServer(1)
	userID := uuid.New().String()
	h := s.logRequests(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// What the authenticate middleware does.
		r.Context().Value(requestLogKey{}).(*requestLog).userID = userID
		w.WriteHeader(http.StatusTeapot)
	}))
	req := httptest.NewRequest(http.MethodPost, "/api/v1/things?cursor=the-query-string", strings.NewReader("the-body"))
	req.Header.Set("Authorization", "Bearer the-token")
	h.ServeHTTP(httptest.NewRecorder(), req)

	lines := logLines(t, logs.String())
	if len(lines) != 1 {
		t.Fatalf("%d log lines, want 1: %s", len(lines), logs.String())
	}
	line := lines[0]
	for key, want := range map[string]any{
		"method": "POST", "path": "/api/v1/things", "status": float64(http.StatusTeapot), "user_id": userID,
	} {
		if line[key] != want {
			t.Errorf("%s = %v, want %v", key, line[key], want)
		}
	}
	if _, ok := line["duration"]; !ok {
		t.Error("no duration")
	}
	for _, secret := range []string{"the-query-string", "cursor", "the-body", "the-token"} {
		if strings.Contains(logs.String(), secret) {
			t.Errorf("the log line holds %q: %s", secret, logs.String())
		}
	}

	t.Run("a panic is logged as a 500", func(t *testing.T) {
		s, logs := bareServer(1)
		h := s.recoverPanics(s.logRequests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
			panic("boom")
		})))
		h.ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/p", nil))
		var found bool
		for _, l := range logLines(t, logs.String()) {
			if l["msg"] == "request" {
				found = true
				if l["status"] != float64(http.StatusInternalServerError) {
					t.Errorf("status = %v, want 500", l["status"])
				}
			}
		}
		if !found {
			t.Error("no request line")
		}
	})

	t.Run("no write is a 200", func(t *testing.T) {
		s, logs := bareServer(1)
		s.logRequests(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {})).
			ServeHTTP(httptest.NewRecorder(), httptest.NewRequest(http.MethodGet, "/", nil))
		if l := logLines(t, logs.String()); len(l) != 1 || l[0]["status"] != float64(http.StatusOK) || l[0]["user_id"] != "" {
			t.Errorf("log = %v", l)
		}
	})
}

// fakeAuth answers with a fixed caller or error, and counts its calls.
type fakeAuth struct {
	caller core.Caller
	err    error
	calls  int
}

func (f *fakeAuth) authenticate(*http.Request) (core.Caller, error) {
	f.calls++
	return f.caller, f.err
}

func (f *fakeAuth) start(context.Context) {}

func TestAuthenticateMiddleware(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		svc, db := d.Service(t, core.Options{AuthDisabled: true})
		s, err := New(Options{Core: svc, Auth: AuthOptions{Type: AuthNone}, Logger: slog.New(slog.DiscardHandler)})
		if err != nil {
			t.Fatal(err)
		}
		alice := coretest.AddUser(t, db, "alice")
		fake := &fakeAuth{caller: core.Caller{User: alice}}
		s.auth = fake

		var seen *core.Caller
		next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if c, err := callerFrom(r.Context()); err == nil {
				seen = &c
			} else {
				seen = nil
			}
			w.WriteHeader(http.StatusOK)
		})
		serve := func(method, path string) (*httptest.ResponseRecorder, *requestLog) {
			seen = nil
			info := &requestLog{}
			req := httptest.NewRequest(method, path, nil)
			req = req.WithContext(context.WithValue(req.Context(), requestLogKey{}, info))
			rec := httptest.NewRecorder()
			s.authenticate(next).ServeHTTP(rec, req)
			return rec, info
		}

		for _, path := range []string{"/api/v1/health", "/api/v1/version", "/api/v1/openapi.yaml", "/api/v1/auth/config"} {
			if _, _ = serve(http.MethodGet, path); fake.calls != 0 || seen != nil {
				t.Errorf("GET %s is public and was authenticated", path)
			}
		}
		for _, path := range []string{"/api/v1/nope", "/elsewhere"} {
			if _, _ = serve(http.MethodGet, path); fake.calls != 0 {
				t.Errorf("GET %s is not a route and was authenticated", path)
			}
		}
		if _, _ = serve(http.MethodPost, "/api/v1/auth/me"); fake.calls != 0 {
			t.Error("a method the route does not take was authenticated")
		}

		rec, info := serve(http.MethodGet, "/api/v1/auth/me")
		if fake.calls != 1 || seen == nil || seen.User.ID != alice.ID {
			t.Fatalf("GET /auth/me: calls %d, caller %v", fake.calls, seen)
		}
		if rec.Code != http.StatusOK || info.userID != alice.ID.String() {
			t.Errorf("status %d, logged user %q", rec.Code, info.userID)
		}

		fake.err = errUnauthorized
		rec, info = serve(http.MethodGet, "/api/v1/admin/audit-log")
		if rec.Code != http.StatusUnauthorized || seen != nil || info.userID != "" {
			t.Fatalf("a refused caller: status %d, handler ran %v", rec.Code, seen != nil)
		}
		if got := rec.Header().Get("WWW-Authenticate"); got != "Bearer" {
			t.Errorf("WWW-Authenticate = %q", got)
		}
		if decodeError(t, rec).Code != apigen.ErrorCodeUnauthorized {
			t.Error("not unauthorized")
		}
	})
}

func TestErrorMapping(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		status  int
		code    apigen.ErrorCode
		details map[string]any
	}{
		{"not found", fmt.Errorf("project x: %w", core.ErrNotFound), 404, apigen.ErrorCodeNotFound, map[string]any{}},
		{"forbidden", fmt.Errorf("admins only: %w", core.ErrForbidden), 403, apigen.ErrorCodeForbidden, map[string]any{}},
		{"invalid parameter", fmt.Errorf("listing: %w", &core.InvalidParameterError{Name: "limit", Value: "0", Reason: "the limit is 1 to 500"}),
			422, apigen.ErrorCodeInvalidParameter, map[string]any{"parameter": "limit", "value": "0"}},
		{"body too large", fmt.Errorf("decoding: %w", &http.MaxBytesError{Limit: 3}), 413, apigen.ErrorCodeBodyTooLarge, map[string]any{}},
		{"not implemented", errNotImplemented, 501, apigen.ErrorCodeNotImplemented, map[string]any{}},
		{"unauthorized", errUnauthorized, 401, apigen.ErrorCodeUnauthorized, map[string]any{}},
		{"identity provider", errIdentityProviderUnavailable, 503, apigen.ErrorCodeIdentityProviderUnavailable, map[string]any{}},
		{"anything else", errors.New("the secret cause"), 500, apigen.ErrorCodeInternalError, map[string]any{}},
		{"a core error that has no mapping", core.ErrOldServerDatabase, 500, apigen.ErrorCodeInternalError, map[string]any{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s, logs := bareServer(1)
			rec := httptest.NewRecorder()
			s.errors.write(rec, httptest.NewRequest(http.MethodGet, "/x", nil), tt.err)
			if rec.Code != tt.status {
				t.Errorf("status = %d, want %d", rec.Code, tt.status)
			}
			raw := rec.Body.String()
			body := decodeError(t, rec)
			if body.Code != tt.code {
				t.Errorf("code = %q, want %q", body.Code, tt.code)
			}
			if fmt.Sprint(body.Details) != fmt.Sprint(tt.details) {
				t.Errorf("details = %v, want %v", body.Details, tt.details)
			}
			if (tt.status == 401) != (rec.Header().Get("WWW-Authenticate") == "Bearer") {
				t.Errorf("WWW-Authenticate = %q on a %d", rec.Header().Get("WWW-Authenticate"), tt.status)
			}
			if rec.Header().Get("X-Content-Type-Options") != "nosniff" || rec.Header().Get("Cache-Control") != "no-store" {
				t.Error("an error response lacks the security headers")
			}
			if tt.status == 500 {
				if strings.Contains(raw, "secret cause") || strings.Contains(raw, "older nebi server") {
					t.Errorf("a 500 carries its cause: %s", raw)
				}
				if !strings.Contains(logs.String(), tt.err.Error()) {
					t.Errorf("the cause of a 500 is not logged: %s", logs.String())
				}
			}
		})
	}
}

func TestTokenCache(t *testing.T) {
	c := tokenCache{entries: map[[32]byte]cachedToken{}}
	now := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	key := [32]byte{1}
	id := uuid.New()
	c.put(key, id, now.Add(time.Minute), now)
	if got, ok := c.get(key, now.Add(59*time.Second)); !ok || got != id {
		t.Errorf("get before the entry runs out = %v, %v", got, ok)
	}
	if _, ok := c.get(key, now.Add(time.Minute)); ok {
		t.Error("an entry is served when it runs out")
	}
	if _, ok := c.get([32]byte{2}, now); ok {
		t.Error("an unknown key is served")
	}

	// When full, the entries that ran out go first.
	for i := range maxCachedTokens - 1 {
		k := sha256.Sum256([]byte(strconv.Itoa(i)))
		c.put(k, id, now.Add(time.Second), now)
	}
	if len(c.entries) != maxCachedTokens {
		t.Fatalf("%d entries", len(c.entries))
	}
	later := now.Add(2 * time.Second)
	c.put([32]byte{3}, id, later.Add(time.Minute), later)
	if len(c.entries) != 2 {
		t.Errorf("after a sweep: %d entries, want the two live ones", len(c.entries))
	}
}
