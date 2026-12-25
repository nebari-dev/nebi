package registry

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/jobs"
)

func TestOCICheckNonRegistryServers(t *testing.T) {
	ctx := context.Background()
	servers := []struct {
		name    string
		handler http.HandlerFunc
	}{
		{
			name: "HTML 200 on every path",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprint(w, "<!doctype html><html><body>nebi-web</body></html>")
			},
		},
		{
			name: "JSON 200 on every path",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				fmt.Fprint(w, `{}`)
			},
		},
		{
			name: "JSON 404 without OCI errors array",
			handler: func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				if r.URL.Path == "/v2/" {
					fmt.Fprint(w, `{}`)
					return
				}
				w.WriteHeader(http.StatusNotFound)
				fmt.Fprint(w, `{"error":"not found"}`)
			},
		},
	}

	for _, tc := range servers {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(tc.handler)
			defer srv.Close()
			u, _ := url.Parse(srv.URL)

			for _, cred := range []struct {
				label, user, secret string
			}{
				{"anonymous", "", ""},
				{"with credentials", "u", "p"},
			} {
				t.Run(cred.label, func(t *testing.T) {
					b, err := NewRegistry(RegistryConfig{
						Kind:      KindOCI,
						Host:      u.Host,
						PlainHTTP: true,
						Username:  cred.user,
						Secret:    cred.secret,
					})
					if err != nil {
						t.Fatal(err)
					}
					err = b.Check(ctx)
					wantErr(t, "Check", err, ErrUnreachable)
					if !strings.Contains(err.Error(), "not answer as an OCI registry") {
						t.Errorf("Check error = %q, want mention of OCI registry", err)
					}
				})
			}
		})
	}
}

func TestOCICheckQuayStyleV2(t *testing.T) {
	ctx := context.Background()
	var srv *httptest.Server
	srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v2/auth":
			u, p, ok := r.BasicAuth()
			if !ok || u != "u" || p != "right" {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"token":"quay-tok"}`)
		case "/v2/":
			if r.Header.Get("Authorization") == "Bearer quay-tok" {
				// Quay.io answers authenticated /v2/ with text/html and body "true".
				w.Header().Set("Content-Type", "text/html; charset=utf-8")
				fmt.Fprint(w, "true")
				return
			}
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/v2/auth",service="quay.io"`, srv.URL))
			writeRegError(w, http.StatusUnauthorized, "UNAUTHORIZED", "access to the requested resource is not authorized")
		default:
			w.Header().Set("WWW-Authenticate", fmt.Sprintf(`Bearer realm="%s/v2/auth",service="quay.io"`, srv.URL))
			writeRegError(w, http.StatusUnauthorized, "UNAUTHORIZED", "access to the requested resource is not authorized")
		}
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)

	open := func(user, secret string) Registry {
		b, err := NewRegistry(RegistryConfig{
			Kind:      KindOCI,
			Host:      u.Host,
			PlainHTTP: true,
			Username:  user,
			Secret:    secret,
		})
		if err != nil {
			t.Fatal(err)
		}
		return b
	}

	if err := open("", "").Check(ctx); err != nil {
		t.Errorf("anonymous quay-style Check = %v, want nil", err)
	}
	if err := open("u", "right").Check(ctx); err != nil {
		t.Errorf("authenticated quay-style Check = %v, want nil", err)
	}
	wantErr(t, "wrong password quay-style Check", open("u", "wrong").Check(ctx), ErrAuthFailed)
}

func TestPublishToNonRegistryFailsAsUnreachable(t *testing.T) {
	ctx := context.Background()
	cases := []struct {
		name        string
		contentType string
		body        string
	}{
		{"HTML 200", "text/html; charset=utf-8", "<!doctype html><html><body>nebi-web</body></html>"},
		{"JSON 200", "application/json", `{"ok":true}`},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", tc.contentType)
				fmt.Fprint(w, tc.body)
			}))
			defer srv.Close()
			u, _ := url.Parse(srv.URL)

			// Direct OCI Stat / Get / GetManifest must report ErrUnreachable, not ErrNotNebiBundle.
			b, err := NewRegistry(RegistryConfig{Kind: KindOCI, Host: u.Host, PlainHTTP: true})
			if err != nil {
				t.Fatal(err)
			}
			ref := Ref{Repository: "team/env", Tag: "v1"}
			_, err = b.Stat(ctx, ref)
			wantErr(t, "Stat", err, ErrUnreachable)
			if errors.Is(err, ErrNotNebiBundle) {
				t.Errorf("Stat reported ErrNotNebiBundle: %v", err)
			}
			_, _, err = b.GetManifest(ctx, ref)
			wantErr(t, "GetManifest", err, ErrUnreachable)
			if errors.Is(err, ErrNotNebiBundle) {
				t.Errorf("GetManifest reported ErrNotNebiBundle: %v", err)
			}

			// End-to-end Publish must fail with CodeUnreachable, not CodeTagExists.
			e := newTestEnv(t, realRegistries)
			p, v := e.createProject("env")
			saved := e.addRegistry(AddRegistryRequest{Name: "web", URL: "http://" + u.Host})
			done := e.publish(p.ID, v.ID, PublishTarget{RegistryID: saved.ID, Repository: "team/env", Tag: "v1"})
			if done.Status != jobs.StatusFailed {
				t.Fatalf("publish status = %s, want failed", done.Status)
			}
			row := e.row(p.ID, v.ID, saved.ID)
			if row.ErrorCode != CodeUnreachable {
				t.Errorf("publication error_code = %q, want %q (error: %s)", row.ErrorCode, CodeUnreachable, row.Error)
			}
			if row.ErrorCode == CodeTagExists {
				t.Errorf("publication reported tag_exists for non-registry host")
			}
			if !strings.Contains(row.Error, "not answer as an OCI registry") {
				t.Errorf("publication error = %q, want mention of OCI registry", row.Error)
			}
		})
	}
}
