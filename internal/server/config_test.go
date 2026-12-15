package server

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/core"
)

func load(t *testing.T, yaml string, env map[string]string, cfg Config) settings {
	t.Helper()
	cfg.ConfigFile = filepath.Join(t.TempDir(), "config.yaml")
	if err := os.WriteFile(cfg.ConfigFile, []byte(yaml), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.LookupEnv = func(k string) (string, bool) {
		v, ok := env[k]
		return v, ok
	}
	s, err := loadSettings(cfg)
	if err != nil {
		t.Fatalf("loadSettings: %v", err)
	}
	return s
}

func TestSettingsDefaults(t *testing.T) {
	s := load(t, "auth:\n  type: dummy\n", nil, Config{})
	if s.Server.Host != "" || s.Server.Port != 8460 || s.Server.BasePath != "" {
		t.Errorf("server: %+v", s.Server)
	}
	db := s.databaseOptions()
	if db.Driver != core.DriverSQLite || db.DSN != "./nebi.db" || db.MaxOpenConns != 100 || db.MaxIdleConns != 10 || db.ConnMaxLifetime != time.Hour {
		t.Errorf("database: %+v", db)
	}
	if s.Limits.RequestBodyBytes != api.DefaultBodyLimit {
		t.Errorf("limits.request_body_bytes: %d", s.Limits.RequestBodyBytes)
	}
	// 20 MiB at 256 KiB/s.
	if s.Server.ReadTimeoutSeconds != 80 {
		t.Errorf("server.read_timeout_seconds: %d", s.Server.ReadTimeoutSeconds)
	}
	if s.Log.Format != "text" || s.Log.Level != "info" {
		t.Errorf("log: %+v", s.Log)
	}
	if got := splitList(s.Auth.OIDCAdminGroups); !slices.Equal(got, []string{"admin"}) {
		t.Errorf("auth.oidc_admin_groups: %v", got)
	}
	if a := s.authOptions(); a.Type != api.AuthDummy {
		t.Errorf("auth: %+v", a)
	}
}

func TestSettingsOIDC(t *testing.T) {
	yaml := `
auth:
  oidc_issuer_url: " https://idp.example.com/realms/nebi "
  oidc_client_id: nebi
  oidc_discovery_url: http://keycloak:8080/realms/nebi
  oidc_scopes: "openid, profile ,groups,"
  oidc_admin_groups: "/nebi-admin, ops"
`
	s := load(t, yaml, nil, Config{})
	a := s.authOptions()
	if a.Type != api.AuthOIDC || a.IssuerURL != "https://idp.example.com/realms/nebi" || a.ClientID != "nebi" ||
		a.DiscoveryURL != "http://keycloak:8080/realms/nebi" || !slices.Equal(a.Scopes, []string{"openid", "profile", "groups"}) {
		t.Errorf("auth: %+v", a)
	}
	if got := splitList(s.Auth.OIDCAdminGroups); !slices.Equal(got, []string{"/nebi-admin", "ops"}) {
		t.Errorf("auth.oidc_admin_groups: %v", got)
	}
}

func TestSettingsReadTimeout(t *testing.T) {
	cases := []struct {
		yaml string
		want int
	}{
		// Derived from the body limit, and at least 30 seconds.
		{"limits:\n  request_body_bytes: 1048576\n", 30},
		{"limits:\n  request_body_bytes: 52428800\n", 200},
		// Set, it is kept, 0 included.
		{"server:\n  read_timeout_seconds: 0\n", 0},
		{"server:\n  read_timeout_seconds: 5\n", 5},
	}
	for _, c := range cases {
		s := load(t, "auth:\n  type: dummy\n"+c.yaml, nil, Config{})
		if s.Server.ReadTimeoutSeconds != c.want {
			t.Errorf("%q: read timeout %d, want %d", c.yaml, s.Server.ReadTimeoutSeconds, c.want)
		}
	}
	s := load(t, "auth:\n  type: dummy\n", map[string]string{"NEBI_SERVER_READ_TIMEOUT_SECONDS": "7"}, Config{})
	if s.Server.ReadTimeoutSeconds != 7 {
		t.Errorf("from the environment: %d", s.Server.ReadTimeoutSeconds)
	}
}

func TestSettingsPrecedence(t *testing.T) {
	yaml := "server:\n  host: 10.0.0.1\n  port: 9000\n  base_path: /file\nauth:\n  type: dummy\n"
	env := map[string]string{
		"NEBI_SERVER_PORT":      "9001",
		"NEBI_SERVER_BASE_PATH": "/env",
		// An empty variable is not set.
		"NEBI_SERVER_HOST": "",
		"NEBI_LOG_LEVEL":   "",
	}
	s := load(t, yaml, env, Config{})
	if s.Server.Host != "10.0.0.1" || s.Server.Port != 9001 || s.Server.BasePath != "/env" || s.Log.Level != "info" {
		t.Errorf("file and environment: %+v %+v", s.Server, s.Log)
	}
	s = load(t, yaml, env, Config{Host: " 127.0.0.1 ", Port: 9002})
	if s.Server.Host != "127.0.0.1" || s.Server.Port != 9002 {
		t.Errorf("flags: %+v", s.Server)
	}
}

func TestSettingsBasePath(t *testing.T) {
	for in, want := range map[string]string{"": "", "/": "", "nebi": "/nebi", "/nebi/": "/nebi", " /a/b/ ": "/a/b"} {
		s := load(t, "auth:\n  type: dummy\n", map[string]string{"NEBI_SERVER_BASE_PATH": in}, Config{})
		if s.Server.BasePath != want {
			t.Errorf("server.base_path %q is %q, want %q", in, s.Server.BasePath, want)
		}
	}
}

// TestLoggerSource checks that a log line names the source line that wrote
// it only at log.level debug: in production it would be the absolute path
// of the source file on the machine that built the executable.
func TestLoggerSource(t *testing.T) {
	for _, format := range []string{"text", "json"} {
		for level, want := range map[string]bool{"debug": true, "info": false, "warn": false} {
			s := load(t, "auth:\n  type: dummy\n", map[string]string{"NEBI_LOG_FORMAT": format, "NEBI_LOG_LEVEL": level}, Config{})
			var out bytes.Buffer
			s.logger(&out).Warn("a line")
			if got := strings.Contains(out.String(), "source"); got != want {
				t.Errorf("log.format %s, log.level %s: %q; want the source: %v", format, level, out.String(), want)
			}
		}
	}
}
