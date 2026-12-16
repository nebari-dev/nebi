package oidcclient

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/auth/authtest"
	"golang.org/x/oauth2"
)

// TestDeviceFlowAgainstProvider runs discovery, the device authorization and
// the token wait against an in-process provider that enforces PKCE, so the
// verifier must reach the token request.
func TestDeviceFlowAgainstProvider(t *testing.T) {
	idp, err := authtest.NewServer("cli")
	if err != nil {
		t.Fatal(err)
	}
	defer idp.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cfg, err := Discover(ctx, idp.URL, "cli", []string{"openid", OfflineAccessScope})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Endpoint.TokenURL != idp.URL+"/token" || cfg.Endpoint.DeviceAuthURL != idp.URL+"/device" {
		t.Fatalf("unexpected endpoint %+v", cfg.Endpoint)
	}
	da, err := StartDeviceAuthorization(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if da.Verifier == "" || da.BrowseURL() == "" {
		t.Fatalf("unexpected device authorization %+v", da)
	}
	if err := idp.ApproveDevice(da.UserCode, authtest.Identity{Subject: "sub-1", Username: "alice"}); err != nil {
		t.Fatal(err)
	}
	tok, err := WaitForDeviceToken(ctx, cfg, da)
	if err != nil {
		t.Fatal(err)
	}
	if tok.AccessToken == "" || tok.RefreshToken == "" {
		t.Fatalf("unexpected token %+v", tok)
	}
}

func TestWaitForDeviceTokenAccessDenied(t *testing.T) {
	idp, err := authtest.NewServer("cli")
	if err != nil {
		t.Fatal(err)
	}
	defer idp.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	cfg, err := Discover(ctx, idp.URL, "cli", nil)
	if err != nil {
		t.Fatal(err)
	}
	da, err := StartDeviceAuthorization(ctx, cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := idp.DenyDevice(da.UserCode); err != nil {
		t.Fatal(err)
	}
	if _, err := WaitForDeviceToken(ctx, cfg, da); !errors.Is(err, ErrAccessDenied) {
		t.Fatalf("got %v, want ErrAccessDenied", err)
	}
}

// tokenEndpoint serves a fixed RFC 8628 error from a token endpoint.
func tokenEndpoint(t *testing.T, code string) *oauth2.Config {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(`{"error":"` + code + `"}`))
	}))
	t.Cleanup(srv.Close)
	return &oauth2.Config{ClientID: "cli", Endpoint: oauth2.Endpoint{TokenURL: srv.URL, AuthStyle: oauth2.AuthStyleInParams}}
}

func pendingDevice(expiresIn time.Duration) *DeviceAuthorization {
	return &DeviceAuthorization{
		DeviceAuthResponse: oauth2.DeviceAuthResponse{DeviceCode: "dc", Interval: 1, Expiry: time.Now().Add(expiresIn)},
		Verifier:           "verifier",
	}
}

func TestWaitForDeviceTokenExpiredTokenError(t *testing.T) {
	_, err := WaitForDeviceToken(context.Background(), tokenEndpoint(t, "expired_token"), pendingDevice(time.Minute))
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("got %v, want ErrExpired", err)
	}
}

// TestWaitForDeviceTokenStopsAtExpiry pins that polling ends at the device
// code's expiry even while the provider keeps answering authorization_pending.
func TestWaitForDeviceTokenStopsAtExpiry(t *testing.T) {
	_, err := WaitForDeviceToken(context.Background(), tokenEndpoint(t, "authorization_pending"), pendingDevice(1500*time.Millisecond))
	if !errors.Is(err, ErrExpired) {
		t.Fatalf("got %v, want ErrExpired", err)
	}
}

func TestWaitForDeviceTokenStopsOnContextCancel(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	_, err := WaitForDeviceToken(ctx, tokenEndpoint(t, "authorization_pending"), pendingDevice(time.Minute))
	if !errors.Is(err, context.DeadlineExceeded) || errors.Is(err, ErrExpired) {
		t.Fatalf("got %v, want the caller's context deadline", err)
	}
}

// staticTokenEndpoint answers every token request with status and body, and
// counts the requests.
func staticTokenEndpoint(t *testing.T, status int, body string, calls *atomic.Int32) *oauth2.Config {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if got := r.PostFormValue("grant_type"); got != "refresh_token" {
			t.Errorf("grant_type = %q, want refresh_token", got)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	}))
	t.Cleanup(srv.Close)
	return &oauth2.Config{ClientID: "cli", Endpoint: oauth2.Endpoint{TokenURL: srv.URL, AuthStyle: oauth2.AuthStyleInParams}}
}

func TestRefresh(t *testing.T) {
	t.Run("rotated", func(t *testing.T) {
		var calls atomic.Int32
		cfg := staticTokenEndpoint(t, http.StatusOK, `{"access_token":"a2","token_type":"Bearer","expires_in":300,"refresh_token":"r2"}`, &calls)
		tok, err := Refresh(context.Background(), cfg, "r1")
		if err != nil {
			t.Fatal(err)
		}
		if tok.AccessToken != "a2" || tok.RefreshToken != "r2" || tok.ExpiresIn != 300 || calls.Load() != 1 {
			t.Fatalf("got %+v after %d calls", tok, calls.Load())
		}
	})
	t.Run("not rotated keeps the refresh token", func(t *testing.T) {
		var calls atomic.Int32
		cfg := staticTokenEndpoint(t, http.StatusOK, `{"access_token":"a2","token_type":"Bearer","expires_in":300}`, &calls)
		tok, err := Refresh(context.Background(), cfg, "r1")
		if err != nil || tok.RefreshToken != "r1" {
			t.Fatalf("got %+v, %v", tok, err)
		}
	})
	t.Run("refused", func(t *testing.T) {
		var calls atomic.Int32
		cfg := staticTokenEndpoint(t, http.StatusBadRequest, `{"error":"invalid_grant","error_description":"Token is not active r1"}`, &calls)
		_, err := Refresh(context.Background(), cfg, "r1")
		if !errors.Is(err, ErrRefreshRefused) {
			t.Fatalf("got %v, want ErrRefreshRefused", err)
		}
		if strings.Contains(err.Error(), "r1") {
			t.Errorf("message %q repeats the provider's description", err)
		}
	})
	t.Run("server error is not a refusal", func(t *testing.T) {
		var calls atomic.Int32
		cfg := staticTokenEndpoint(t, http.StatusServiceUnavailable, `{"error":"temporarily_unavailable"}`, &calls)
		_, err := Refresh(context.Background(), cfg, "r1")
		if err == nil || errors.Is(err, ErrRefreshRefused) {
			t.Fatalf("got %v, want an error that is not ErrRefreshRefused", err)
		}
	})
}

// TestWithHTTPClient pins that a client the caller puts in the context is
// the one discovery, the device flow and the refresh use.
func TestWithHTTPClient(t *testing.T) {
	idp, err := authtest.NewServer("cli")
	if err != nil {
		t.Fatal(err)
	}
	defer idp.Close()
	var requests atomic.Int32
	client := &http.Client{Transport: roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests.Add(1)
		return http.DefaultTransport.RoundTrip(r)
	})}
	ctx := WithHTTPClient(context.Background(), client)
	cfg, err := Discover(ctx, idp.URL, "cli", nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := StartDeviceAuthorization(ctx, cfg); err != nil {
		t.Fatal(err)
	}
	if _, err := Refresh(ctx, cfg, "unknown"); !errors.Is(err, ErrRefreshRefused) {
		t.Fatalf("got %v, want ErrRefreshRefused", err)
	}
	if got := requests.Load(); got != 3 {
		t.Errorf("the caller's client made %d requests, want 3", got)
	}
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
