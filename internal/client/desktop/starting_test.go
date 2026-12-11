package desktop

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func get(t *testing.T, h http.Handler, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, path, nil))
	return rec
}

// statusOf is the message GET /starting/status answers, or fails t when
// it does not answer one.
func statusOf(t *testing.T, h http.Handler) string {
	t.Helper()
	rec := get(t, h, startingStatusPath)
	if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != "application/json" {
		t.Fatalf("GET %s = %d %q, want 200 application/json", startingStatusPath, rec.Code, rec.Header().Get("Content-Type"))
	}
	var body startingStatus
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("GET %s: %v", startingStatusPath, err)
	}
	return body.Message
}

// The page shows the last message boot.Start wrote to its Status, both in
// the page it serves and in the status the page asks for. Its files carry
// a CSP that allows only its own origin.
func TestStartingPageShowsStatus(t *testing.T) {
	waiting := 0
	page := newStartingPage(func() { waiting++ })

	rec := get(t, page, "/")
	if rec.Code != http.StatusOK || !strings.Contains(rec.Body.String(), "Starting Nebi...") {
		t.Fatalf("GET / = %d %s, want the starting page", rec.Code, rec.Body)
	}
	if got := statusOf(t, page); got != "" {
		t.Fatalf("status before any message = %q, want none", got)
	}
	if waiting != 0 {
		t.Fatal("the window was shown before boot.Start waited")
	}

	if _, err := page.Write([]byte("Waiting for process 1234 (a nebi CLI command) to finish with /data...\n")); err != nil {
		t.Fatal(err)
	}
	if got, want := statusOf(t, page), "Waiting for process 1234 (a nebi CLI command) to finish with /data..."; got != want {
		t.Fatalf("status = %q, want %q", got, want)
	}
	if !strings.Contains(get(t, page, "/").Body.String(), "Waiting for process 1234") {
		t.Fatal("GET / does not show the message")
	}

	// A message is text, never markup.
	if _, err := page.Write([]byte("Waiting for <script>alert(1)</script>\n")); err != nil {
		t.Fatal(err)
	}
	body := get(t, page, "/").Body.String()
	if strings.Contains(body, "<script>alert") || !strings.Contains(body, "&lt;script&gt;") {
		t.Fatalf("GET / does not escape the message: %s", body)
	}
	if waiting != 1 {
		t.Fatalf("the window was shown %d times for two messages, want once", waiting)
	}

	for path, wantType := range map[string]string{
		"/":                      "text/html; charset=utf-8",
		"/starting/starting.js":  "text/javascript; charset=utf-8",
		"/starting/starting.css": "text/css; charset=utf-8",
		startingStatusPath:       "application/json",
	} {
		rec := get(t, page, path)
		if rec.Code != http.StatusOK || rec.Header().Get("Content-Type") != wantType {
			t.Errorf("GET %s = %d %q, want 200 %q", path, rec.Code, rec.Header().Get("Content-Type"), wantType)
		}
		if csp := rec.Header().Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'self'") {
			t.Errorf("GET %s has CSP %q", path, csp)
		}
	}
	if rec := get(t, page, "/projects/1"); rec.Code != http.StatusNotFound {
		t.Errorf("GET /projects/1 = %d, want 404", rec.Code)
	}
}
