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

	// After redirects, the answer has to come from /v2/ itself. One that
	// comes from another path is not an OCI registry's, whatever its
	// status and whether or not credentials are stored.
	t.Run("redirected away from /v2/", func(t *testing.T) {
		other := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(other.Close)
		cases := []struct {
			name   string
			to     string
			status int
			header string // WWW-Authenticate of the final answer
			// credentialsOnly leaves out the run without credentials, which
			// tries a 5xx again for several seconds.
			credentialsOnly bool
		}{
			{name: "to a page that answers 200", to: "/login", status: http.StatusOK},
			{name: "to a page that answers 400", to: "/maintenance", status: http.StatusBadRequest},
			{name: "to a page that answers 401", to: "/login", status: http.StatusUnauthorized, header: `Basic realm="test"`},
			{name: "to a page that answers 403", to: "/denied", status: http.StatusForbidden},
			{name: "to a page that answers 404", to: "/gone", status: http.StatusNotFound},
			{name: "to a page that answers 500", to: "/error", status: http.StatusInternalServerError, credentialsOnly: true},
			{name: "to a path that only starts with /v2/", to: "/v2/login", status: http.StatusOK},
			{name: "to a path that only starts with /v2", to: "/v2x", status: http.StatusOK},
			{name: "to another host's page", to: other.URL + "/welcome", status: http.StatusOK},
		}
		for _, tc := range cases {
			for _, withCredentials := range []bool{true, false} {
				if tc.credentialsOnly && !withCredentials {
					continue
				}
				srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
					if req.URL.Path == "/v2/" {
						http.Redirect(w, req, tc.to, http.StatusFound)
						return
					}
					if tc.header != "" {
						w.Header().Set("WWW-Authenticate", tc.header)
					}
					w.WriteHeader(tc.status)
				}))
				t.Cleanup(srv.Close)
				svc, _, _ := newTestService(t)
				req := AddRegistryRequest{Name: "r", URL: srv.URL}
				if withCredentials {
					req.Username, req.Secret = "bot", "tok"
				}
				r, err := svc.AddRegistry(ctx, req)
				if err != nil {
					t.Fatalf("AddRegistry: %v", err)
				}
				err = svc.CheckRegistry(ctx, r.ID)
				if !errors.Is(err, ErrUnreachable) || errors.Is(err, ErrAuthFailed) {
					t.Errorf("%s, credentials %v: CheckRegistry: got %v, want ErrUnreachable", tc.name, withCredentials, err)
				}
			}
		}
	})

	t.Run("redirected in a loop", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, "/v2/?again", http.StatusFound)
		}))
		t.Cleanup(srv.Close)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: srv.URL})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("CheckRegistry: got %v, want ErrUnreachable", err)
		}
	})

	// A redirect that ends at /v2/ or /v2, on this host or another, is
	// still a registry's own answer.
	t.Run("redirected to /v2 without the slash", func(t *testing.T) {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			switch req.URL.Path {
			case "/v2/":
				http.Redirect(w, req, "/v2", http.StatusMovedPermanently)
			case "/v2":
				user, pass, _ := req.BasicAuth()
				if user != "bot" || pass != "tok" {
					w.Header().Set("WWW-Authenticate", `Basic realm="test"`)
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				w.WriteHeader(http.StatusOK)
			default:
				http.NotFound(w, req)
			}
		}))
		t.Cleanup(srv.Close)
		svc, _, _ := newTestService(t)
		for name, tc := range map[string]struct {
			username, secret string
			want             error
		}{
			"accepted credentials": {username: "bot", secret: "tok"},
			"refused credentials":  {username: "bot", secret: "wrong", want: ErrAuthFailed},
			"no credentials":       {},
		} {
			r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: name, URL: srv.URL, Username: tc.username, Secret: tc.secret})
			if err != nil {
				t.Fatalf("AddRegistry: %v", err)
			}
			if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, tc.want) {
				t.Errorf("%s: CheckRegistry: got %v, want %v", name, err, tc.want)
			}
		}
	})

	t.Run("redirected to /v2/ on another host", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		redirectTo := func(target string) string {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
				http.Redirect(w, req, target+"/v2/", http.StatusTemporaryRedirect)
			}))
			t.Cleanup(srv.Close)
			return srv.URL
		}

		// A registry that asks for nothing answers, so the check passes.
		open := newTestRegistry(t, "", "")
		for name, username := range map[string]string{"open, with credentials": "bot", "open, without": ""} {
			req := AddRegistryRequest{Name: name, URL: redirectTo(open.URL), Username: username}
			if username != "" {
				req.Secret = "tok"
			}
			r, err := svc.AddRegistry(ctx, req)
			if err != nil {
				t.Fatalf("AddRegistry: %v", err)
			}
			if err := svc.CheckRegistry(ctx, r.ID); err != nil {
				t.Errorf("%s: CheckRegistry: %v", name, err)
			}
		}

		// One that asks for credentials is not given them: they were stored
		// for the host that redirected, not for the host it redirected to.
		private := newTestRegistry(t, "bot", "tok")
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "private", URL: redirectTo(private.URL), Username: "bot", Secret: "tok"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrAuthFailed) {
			t.Errorf("private, with credentials: CheckRegistry: got %v, want ErrAuthFailed", err)
		}
		if private.sawUsername("bot") {
			t.Error("the credentials were sent to the host /v2/ was redirected to")
		}
		anonymous, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "anonymous", URL: redirectTo(private.URL)})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, anonymous.ID); err != nil {
			t.Errorf("private, without credentials: CheckRegistry: %v", err)
		}
	})

	// /v2 without the slash is the registry's own path too: a 400 from it
	// is not a token server's refusal.
	t.Run("not an OCI registry at /v2 without the slash", func(t *testing.T) {
		svc, _, _ := newTestService(t)
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/v2/" {
				http.Redirect(w, req, "/v2", http.StatusMovedPermanently)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		}))
		t.Cleanup(srv.Close)
		r, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: srv.URL, Username: "bot", Secret: "tok"})
		if err != nil {
			t.Fatalf("AddRegistry: %v", err)
		}
		if err := svc.CheckRegistry(ctx, r.ID); !errors.Is(err, ErrUnreachable) {
			t.Fatalf("CheckRegistry: got %v, want ErrUnreachable", err)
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
