//go:build !linux

// Wails' asset server imports its webview package, which needs GTK and
// WebKit headers through cgo on Linux, so these tests do not build there.
// TestWindowHasNoAssets covers the same option on every OS.

package desktop

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/nebari-dev/nebi/internal/client/ui"
	wailsassets "github.com/wailsapp/wails/v2/pkg/assetserver"
)

// wailsRuntimeAssets stands in for the runtime scripts Wails serves.
type wailsRuntimeAssets struct{}

func (wailsRuntimeAssets) DesktopIPC() []byte       { return []byte("/* ipc */") }
func (wailsRuntimeAssets) WebsocketIPC() []byte     { return []byte("/* ws ipc */") }
func (wailsRuntimeAssets) RuntimeDesktopJS() []byte { return []byte("/* runtime */") }

// The window gets the UI from the in-process handler, through Wails' own
// asset server, with the UI's headers: index.html and the built files carry
// the Content-Security-Policy, and Wails still adds its runtime scripts.
func TestWindowGetsUIHeaders(t *testing.T) {
	assets := fstest.MapFS{
		"index.html": {Data: []byte(`<!doctype html><html><head><script type="module" src="/assets/app.js"></script>` +
			`</head><body><div id="root"></div></body></html>`)},
		"assets/app.js": {Data: []byte("console.log('nebi')")},
	}
	uiHandler, err := ui.New(ui.Options{Assets: assets})
	if err != nil {
		t.Fatal(err)
	}
	server, err := wailsassets.NewAssetServerMainPage("", appOptions(uiHandler), false, nil, wailsRuntimeAssets{})
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"/", "/projects/1", "/assets/app.js"} {
		rec := httptest.NewRecorder()
		server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "wails://wails"+path, nil))
		csp := rec.Header().Get("Content-Security-Policy")
		if rec.Code != http.StatusOK || !strings.Contains(csp, "script-src 'self'") || rec.Header().Get("X-Frame-Options") != "DENY" {
			t.Fatalf("GET %s = %d with headers %v, want the UI's headers", path, rec.Code, rec.Header())
		}
		if path == "/assets/app.js" {
			continue
		}
		// Wails adds its scripts to the page the window opens, /. They are
		// same-origin files, which the CSP's script-src 'self' allows.
		body := rec.Body.String()
		if path == "/" && (!strings.Contains(body, `<script src="/wails/runtime.js">`) || !strings.Contains(body, `<script src="/wails/ipc.js">`)) {
			t.Fatalf("GET %s served %s, want Wails' runtime scripts", path, body)
		}
		// The UI handler served it: it adds the style nonce the CSP names.
		if !strings.Contains(body, `<meta name="csp-style-nonce"`) {
			t.Fatalf("GET %s served %s, want the UI handler's index.html", path, body)
		}
		// The length of the page Wails rewrote, not of the UI's.
		if got := rec.Header().Get("Content-Length"); path == "/" && got != strconv.Itoa(len(body)) {
			t.Fatalf("GET %s Content-Length = %s, body is %d bytes", path, got, len(body))
		}
	}
}

// Before the owner has started, the window gets the "Starting..." page
// through Wails' asset server, with its CSP, and Wails adds its runtime
// scripts, which the CSP allows as same-origin files.
func TestWindowGetsStartingPage(t *testing.T) {
	a := newApp(Options{}, nil, func() {})
	server, err := wailsassets.NewAssetServerMainPage("", a.options(), false, nil, wailsRuntimeAssets{})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := a.page.Write([]byte("Waiting for process 1234 (a nebi CLI command) to finish with /data...\n")); err != nil {
		t.Fatal(err)
	}
	rec := httptest.NewRecorder()
	server.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "wails://wails/", nil))
	body := rec.Body.String()
	if rec.Code != http.StatusOK || !strings.Contains(rec.Header().Get("Content-Security-Policy"), "default-src 'self'") {
		t.Fatalf("GET / = %d with headers %v, want the starting page's CSP", rec.Code, rec.Header())
	}
	for _, want := range []string{"Waiting for process 1234", `<script src="/wails/runtime.js">`, `<script src="/starting/starting.js" defer="">`} {
		if !strings.Contains(body, want) {
			t.Fatalf("GET / served %s, want %s", body, want)
		}
	}
}
