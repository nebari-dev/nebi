package desktop

import (
	"bytes"
	"embed"
	"encoding/json"
	"html/template"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
)

// The "Starting..." page the window shows until boot.Start returns. It is
// served by Go from these files, not by the client UI, which needs the API
// that is not there yet.
//
//go:embed starting
var startingFiles embed.FS

var (
	startingTemplate = template.Must(template.ParseFS(startingFiles, "starting/index.html"))
	startingJS       = mustRead("starting/starting.js")
	startingCSS      = mustRead("starting/starting.css")
)

// startingStatusPath answers the page's question: what to show now.
const startingStatusPath = "/starting/status"

func mustRead(name string) []byte {
	b, err := startingFiles.ReadFile(name)
	if err != nil {
		panic(err)
	}
	return b
}

// startingCSP lets the page load only its own files and those Wails adds.
const startingCSP = "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'none'"

// startingPage serves the "Starting..." page. It is the io.Writer
// boot.Start gets as its Status: each write is a message for the person
// waiting, such as which process it waits for, and the page shows the last
// one. onMessage is called once, after the first message.
type startingPage struct {
	onMessage func()
	once      sync.Once

	mu      sync.Mutex
	message string

	mux *http.ServeMux
}

func newStartingPage(onMessage func()) *startingPage {
	p := &startingPage{onMessage: onMessage, mux: http.NewServeMux()}
	p.mux.HandleFunc("GET /{$}", p.serveIndex)
	p.mux.HandleFunc("GET "+startingStatusPath, p.serveStatus)
	p.mux.HandleFunc("GET /starting/starting.js", serveFile("text/javascript; charset=utf-8", startingJS))
	p.mux.HandleFunc("GET /starting/starting.css", serveFile("text/css; charset=utf-8", startingCSS))
	return p
}

// Write sets the message the page shows.
func (p *startingPage) Write(b []byte) (int, error) {
	msg := strings.TrimSpace(string(b))
	if msg == "" {
		return len(b), nil
	}
	p.mu.Lock()
	p.message = msg
	p.mu.Unlock()
	if p.onMessage != nil {
		p.once.Do(p.onMessage)
	}
	return len(b), nil
}

// Message is the message the page shows, empty before the first.
func (p *startingPage) Message() string {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.message
}

func (p *startingPage) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Content-Security-Policy", startingCSP)
	h.Set("Cache-Control", "no-store")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	p.mux.ServeHTTP(w, r)
}

func (p *startingPage) serveIndex(w http.ResponseWriter, _ *http.Request) {
	var buf bytes.Buffer
	if err := startingTemplate.Execute(&buf, p.Message()); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = w.Write(buf.Bytes())
}

// startingStatus is the body of GET /starting/status.
type startingStatus struct {
	Message string `json:"message"`
}

func (p *startingPage) serveStatus(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(startingStatus{Message: p.Message()})
}

func serveFile(contentType string, body []byte) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", contentType)
		_, _ = w.Write(body)
	}
}

// swapHandler is the window's AssetServer.Handler. Wails takes it once,
// before the window opens; it serves the "Starting..." page until swap
// gives it the client API and UI.
type swapHandler struct {
	current atomic.Pointer[handlerBox]
}

type handlerBox struct{ http.Handler }

func newSwapHandler(h http.Handler) *swapHandler {
	s := &swapHandler{}
	s.swap(h)
	return s
}

func (s *swapHandler) swap(h http.Handler) { s.current.Store(&handlerBox{h}) }

func (s *swapHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	s.current.Load().ServeHTTP(w, r)
}
