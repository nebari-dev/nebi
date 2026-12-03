package registry

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
)

// testRegistry is an OCI registry's /v2/ endpoint. It accepts the basic
// credentials it was given, or anyone when it has none.
type testRegistry struct {
	*httptest.Server
	username, password string

	mu        sync.Mutex
	usernames []string // basic auth usernames it received
}

func newTestRegistry(t *testing.T, username, password string) *testRegistry {
	t.Helper()
	r := &testRegistry{username: username, password: password}
	r.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v2/" {
			http.NotFound(w, req)
			return
		}
		user, pass, ok := req.BasicAuth()
		if ok {
			r.mu.Lock()
			r.usernames = append(r.usernames, user)
			r.mu.Unlock()
		}
		if r.username != "" && (!ok || user != r.username || pass != r.password) {
			w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Docker-Distribution-API-Version", "registry/2.0")
		w.WriteHeader(http.StatusOK)
	}))
	t.Cleanup(r.Close)
	return r
}

func (r *testRegistry) sawUsername(name string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, u := range r.usernames {
		if u == name {
			return true
		}
	}
	return false
}

// newTokenRegistry is an OCI registry that sends every /v2/ request to its
// token server, which answers with tokenStatus.
func newTokenRegistry(t *testing.T, tokenStatus int) *httptest.Server {
	t.Helper()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		switch req.URL.Path {
		case "/v2/":
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+srv.URL+`/token",service="test"`)
			w.WriteHeader(http.StatusUnauthorized)
		case "/token":
			w.WriteHeader(tokenStatus)
		default:
			http.NotFound(w, req)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestCheckRegistry(t *testing.T) {
	ctx := context.Background()

	t.Run("accepted credentials", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "bot", "tok")
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL, Username: "bot", Secret: "tok"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); err != nil {
			t.Fatalf("CheckRegistry: %v", err)
		}
		if !reg.sawUsername("bot") {
			t.Fatal("the stored credentials were not sent")
		}
	})

	t.Run("refused credentials", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "bot", "tok")
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL, Username: "bot", Secret: "wrong"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("CheckRegistry: got %v, want ErrAuthFailed", err)
		}
	})

	t.Run("username without a secret for basic auth", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "bot", "tok")
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL, Username: "bot"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrAuthFailed) {
			t.Fatalf("CheckRegistry: got %v, want ErrAuthFailed", err)
		}
	})

	// With no credentials only reachability is checked: public registries
	// refuse an anonymous /v2/ request, with a basic challenge or by
	// refusing the anonymous token.
	t.Run("no credentials, basic challenge", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "bot", "tok")
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); err != nil {
			t.Fatalf("CheckRegistry: %v", err)
		}
	})

	t.Run("no credentials, anonymous token refused", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		for _, status := range []int{http.StatusForbidden, http.StatusBadRequest} {
			srv := newTokenRegistry(t, status)
			r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: srv.URL, URL: srv.URL})
			if err != nil {
				t.Fatalf("AddRegistry: %v", err)
			}
			if err := svc.CheckRegistry(ctx, r.ID); err != nil {
				t.Fatalf("token status %d: CheckRegistry: %v", status, err)
			}
		}
	})

	// The registry answered /v2/ and sent the client to its token server,
	// so a 4xx from the token server is a refusal of the credentials, and
	// a 5xx is the registry failing to answer.
	t.Run("token server refuses the credentials", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		for _, status := range []int{http.StatusUnauthorized, http.StatusBadRequest} {
			srv := newTokenRegistry(t, status)
			r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: srv.URL, URL: srv.URL, Username: "bot", Secret: "tok"})
			if err != nil {
				t.Fatalf("AddRegistry: %v", err)
			}
			if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrAuthFailed) {
				t.Fatalf("token status %d: CheckRegistry: got %v, want ErrAuthFailed", status, err)
			}
		}
	})

	t.Run("token server fails", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		srv := newTokenRegistry(t, http.StatusNotImplemented)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: srv.URL, Username: "bot", Secret: "tok"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("CheckRegistry: got %v, want ErrUnreachable", err)
		}
	})

	t.Run("no credentials, open registry", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "", "")
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); err != nil {
			t.Fatalf("CheckRegistry: %v", err)
		}
	})

	t.Run("unreachable", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "", "")
		reg.Close()
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL, Username: "bot", Secret: "tok"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("CheckRegistry: got %v, want ErrUnreachable", err)
		}
	})

	t.Run("unreachable without credentials", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		reg := newTestRegistry(t, "", "")
		reg.Close()
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: reg.URL})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("CheckRegistry: got %v, want ErrUnreachable", err)
		}
	})

	t.Run("not an OCI registry", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		for _, status := range []int{http.StatusNotFound, http.StatusBadRequest} {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(status)
			}))
			t.Cleanup(srv.Close)
			r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: srv.URL, URL: srv.URL, Username: "bot", Secret: "tok"})
			if err != nil {
				t.Fatalf("AddRegistry: %v", err)
			}
			if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnreachable) {
				t.Fatalf("/v2/ status %d: CheckRegistry: got %v, want ErrUnreachable", status, err)
			}
		}
	})

	t.Run("cancelled while waiting for the registry", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		arrived := make(chan struct{}, 1)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			arrived <- struct{}{}
			<-req.Context().Done()
		}))
		t.Cleanup(srv.Close)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: srv.URL, Username: "bot", Secret: "tok"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		cctx, cancel := context.WithCancel(ctx)
		go func() {
			<-arrived
			cancel()
		}()
		err = svc.CheckRegistry(cctx, r.ID)
		if !errors.Is(err, ErrUnreachable) || !errors.Is(err, context.Canceled) {
			t.Fatalf("CheckRegistry: got %v, want ErrUnreachable wrapping context.Canceled", err)
		}
	})
}
