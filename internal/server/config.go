package server

import (
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/viper"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/core"
)

// The HTTP server's fixed time limits. They are variables only so the
// tests can shorten them (export_test.go).
var (
	readHeaderTimeout = 10 * time.Second
	// writeTimeoutGrace is how long a request has to be answered once the
	// read timeout has passed.
	writeTimeoutGrace = time.Minute
)

// The HTTP server's fixed limits.
const (
	idleTimeout    = 120 * time.Second
	maxHeaderBytes = 1 << 20
	// readTimeoutBytesPerSecond and minReadTimeoutSeconds derive the
	// default of server.read_timeout_seconds from the body limit: the time
	// a body of that size takes at 256 KiB/s, and at least 30 seconds.
	readTimeoutBytesPerSecond = 256 * 1024
	minReadTimeoutSeconds     = 30
)

// envPrefix starts the environment variable of every key: NEBI_, then the
// key in upper case with "." as "_", such as NEBI_DATABASE_DSN for
// database.dsn.
const envPrefix = "NEBI_"

// settings are the keys of the configuration the server reads (assumption
// 34 of https://github.com/nebari-dev/nebi/issues/737): server.*,
// database.*, auth.*, log.* and limits.request_body_bytes. Any other key,
// such as the old server's worker.*, storage.*, registries.*, server.mode
// or encryption_key, is not read, and a file that sets one still loads.
type settings struct {
	Server   serverSettings   `mapstructure:"server"`
	Database databaseSettings `mapstructure:"database"`
	Auth     authSettings     `mapstructure:"auth"`
	Log      logSettings      `mapstructure:"log"`
	Limits   limitSettings    `mapstructure:"limits"`
}

type serverSettings struct {
	// Host is the address to listen on; empty means every interface.
	Host string `mapstructure:"host"`
	Port int    `mapstructure:"port"`
	// BasePath is a prefix every route is under, for a server behind a
	// proxy, such as "/nebi". loadSettings leaves it as
	// api.CleanBasePath returns it: "" or one leading "/" and no trailing
	// one.
	BasePath string `mapstructure:"base_path"`
	// ReadTimeoutSeconds bounds the time to read a whole request. Zero
	// turns the bound off. When the key is not set it is derived from
	// limits.request_body_bytes.
	ReadTimeoutSeconds int `mapstructure:"read_timeout_seconds"`
}

type databaseSettings struct {
	Driver string `mapstructure:"driver"`
	DSN    string `mapstructure:"dsn"`
	// The Postgres connection pool. ConnMaxLifetime is in minutes.
	MaxIdleConns    int `mapstructure:"max_idle_conns"`
	MaxOpenConns    int `mapstructure:"max_open_conns"`
	ConnMaxLifetime int `mapstructure:"conn_max_lifetime"`
}

type authSettings struct {
	Type             string `mapstructure:"type"`
	OIDCIssuerURL    string `mapstructure:"oidc_issuer_url"`
	OIDCDiscoveryURL string `mapstructure:"oidc_discovery_url"`
	OIDCClientID     string `mapstructure:"oidc_client_id"`
	// OIDCScopes and OIDCAdminGroups are comma-separated lists.
	OIDCScopes      string `mapstructure:"oidc_scopes"`
	OIDCAdminGroups string `mapstructure:"oidc_admin_groups"`
}

type logSettings struct {
	Format string `mapstructure:"format"`
	Level  string `mapstructure:"level"`
}

type limitSettings struct {
	RequestBodyBytes int64 `mapstructure:"request_body_bytes"`
}

// defaults are the keys the server reads, with their defaults. Every key
// the server reads is here, so each gets its environment variable.
// server.read_timeout_seconds has no default: it is derived.
var defaults = []struct {
	key   string
	value any
}{
	{"server.host", ""},
	{"server.port", 8460},
	{"server.base_path", ""},
	{"server.read_timeout_seconds", nil},
	{"database.driver", string(core.DriverSQLite)},
	{"database.dsn", "./nebi.db"},
	{"database.max_idle_conns", 10},
	{"database.max_open_conns", 100},
	{"database.conn_max_lifetime", 60},
	{"auth.type", string(api.AuthOIDC)},
	{"auth.oidc_issuer_url", ""},
	{"auth.oidc_discovery_url", ""},
	{"auth.oidc_client_id", ""},
	{"auth.oidc_scopes", strings.Join(api.DefaultScopes, ",")},
	{"auth.oidc_admin_groups", "admin"},
	{"log.format", "text"},
	{"log.level", "info"},
	{"limits.request_body_bytes", api.DefaultBodyLimit},
}

// envName is the environment variable of a key.
func envName(key string) string {
	return envPrefix + strings.ToUpper(strings.ReplaceAll(key, ".", "_"))
}

// loadSettings reads the configuration: the defaults, then the
// configuration file, then the environment variables, then the flags in
// cfg. It returns an error that names the key for a value that is not
// valid.
func loadSettings(cfg Config) (settings, error) {
	v := viper.New()
	for _, d := range defaults {
		if d.value != nil {
			v.SetDefault(d.key, d.value)
		}
	}

	v.SetConfigType("yaml")
	if cfg.ConfigFile != "" {
		v.SetConfigFile(cfg.ConfigFile)
		if err := v.ReadInConfig(); err != nil {
			return settings{}, fmt.Errorf("reading the configuration file %s: %w", cfg.ConfigFile, err)
		}
	} else {
		v.SetConfigName("config")
		v.AddConfigPath(".")
		v.AddConfigPath("/etc/nebi/")
		if err := v.ReadInConfig(); err != nil {
			var notFound viper.ConfigFileNotFoundError
			if !errors.As(err, &notFound) {
				return settings{}, fmt.Errorf("reading the configuration file: %w", err)
			}
		}
	}

	lookupEnv := cfg.LookupEnv
	if lookupEnv == nil {
		lookupEnv = os.LookupEnv
	}
	for _, d := range defaults {
		// An empty variable counts as unset, as it does for viper.
		if val, ok := lookupEnv(envName(d.key)); ok && val != "" {
			v.Set(d.key, val)
		}
	}

	var s settings
	if err := v.Unmarshal(&s); err != nil {
		return settings{}, fmt.Errorf("reading the configuration: %w", err)
	}
	if !v.IsSet("server.read_timeout_seconds") {
		s.Server.ReadTimeoutSeconds = defaultReadTimeoutSeconds(s.Limits.RequestBodyBytes)
	}
	if h := strings.TrimSpace(cfg.Host); h != "" {
		s.Server.Host = h
	}
	if cfg.Port != 0 {
		s.Server.Port = cfg.Port
	}
	s.Server.Host = strings.TrimSpace(s.Server.Host)
	s.Auth.Type = strings.ToLower(strings.TrimSpace(s.Auth.Type))
	s.Log.Format = strings.ToLower(strings.TrimSpace(s.Log.Format))
	s.Log.Level = strings.ToLower(strings.TrimSpace(s.Log.Level))
	if err := s.validate(); err != nil {
		return settings{}, err
	}
	s.Server.BasePath, _ = api.CleanBasePath(s.Server.BasePath) // checked by validate
	return s, nil
}

// defaultReadTimeoutSeconds is the default of server.read_timeout_seconds
// for a body limit.
func defaultReadTimeoutSeconds(bodyBytes int64) int {
	seconds := int((bodyBytes + readTimeoutBytesPerSecond - 1) / readTimeoutBytesPerSecond)
	return max(seconds, minReadTimeoutSeconds)
}

// invalid returns the error of a key whose value is not valid.
func invalid(key, format string, args ...any) error {
	return fmt.Errorf("%s (%s) %s", key, envName(key), fmt.Sprintf(format, args...))
}

func (s settings) validate() error {
	if s.Server.Port < 1 || s.Server.Port > 65535 {
		return invalid("server.port", "is %d: it must be from 1 to 65535", s.Server.Port)
	}
	if s.Server.ReadTimeoutSeconds < 0 {
		return invalid("server.read_timeout_seconds", "is %d: it must be 0 (no limit) or more", s.Server.ReadTimeoutSeconds)
	}
	if _, err := api.CleanBasePath(s.Server.BasePath); err != nil {
		return invalid("server.base_path", "is not valid: %v", err)
	}

	switch core.Driver(s.Database.Driver) {
	case core.DriverSQLite, core.DriverPostgres:
	default:
		return invalid("database.driver", "is %q: it must be %q or %q", s.Database.Driver, core.DriverSQLite, core.DriverPostgres)
	}
	if strings.TrimSpace(s.Database.DSN) == "" {
		return invalid("database.dsn", "must be set")
	}
	if core.Driver(s.Database.Driver) == core.DriverSQLite {
		// SQLite creates the file but not its directory, and its own
		// error for a missing directory is "out of memory".
		dir := filepath.Dir(s.Database.DSN)
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return invalid("database.dsn", "is %q: the directory %q does not exist", s.Database.DSN, dir)
		}
	}
	for key, n := range map[string]int{
		"database.max_idle_conns":    s.Database.MaxIdleConns,
		"database.max_open_conns":    s.Database.MaxOpenConns,
		"database.conn_max_lifetime": s.Database.ConnMaxLifetime,
	} {
		if n < 0 {
			return invalid(key, "is %d: it must be 0 (the default) or more", n)
		}
	}

	switch api.AuthType(s.Auth.Type) {
	case api.AuthDummy:
	case api.AuthOIDC:
		if strings.TrimSpace(s.Auth.OIDCIssuerURL) == "" {
			return invalid("auth.oidc_issuer_url", "must be set when auth.type is %q", api.AuthOIDC)
		}
		if strings.TrimSpace(s.Auth.OIDCClientID) == "" {
			return invalid("auth.oidc_client_id", "must be set when auth.type is %q", api.AuthOIDC)
		}
		if err := checkHTTPURL(s.Auth.OIDCIssuerURL); err != nil {
			return invalid("auth.oidc_issuer_url", "%v", err)
		}
		if s.Auth.OIDCDiscoveryURL != "" {
			if err := checkHTTPURL(s.Auth.OIDCDiscoveryURL); err != nil {
				return invalid("auth.oidc_discovery_url", "%v", err)
			}
		}
	default:
		return invalid("auth.type", "is %q: it must be %q or %q", s.Auth.Type, api.AuthOIDC, api.AuthDummy)
	}

	switch s.Log.Format {
	case "text", "json":
	default:
		return invalid("log.format", "is %q: it must be \"text\" or \"json\"", s.Log.Format)
	}
	if _, err := s.logLevel(); err != nil {
		return err
	}

	if s.Limits.RequestBodyBytes < 1 {
		return invalid("limits.request_body_bytes", "is %d: it must be 1 or more", s.Limits.RequestBodyBytes)
	}
	return nil
}

// checkHTTPURL says why u is not an absolute http or https URL.
func checkHTTPURL(u string) error {
	parsed, err := url.Parse(strings.TrimSpace(u))
	if err != nil {
		return fmt.Errorf("is not a URL: %w", err)
	}
	if (parsed.Scheme != "http" && parsed.Scheme != "https") || parsed.Host == "" {
		return fmt.Errorf("is %q: it must be an http or https URL", u)
	}
	return nil
}

func (s settings) logLevel() (slog.Level, error) {
	switch s.Log.Level {
	case "debug":
		return slog.LevelDebug, nil
	case "info":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	}
	return 0, invalid("log.level", "is %q: it must be \"debug\", \"info\", \"warn\" or \"error\"", s.Log.Level)
}

// logger returns the logger log.format and log.level ask for, writing to w.
// Only at debug does a line name the source line that wrote it: that is
// the absolute path of the file on the machine that built the executable,
// noise to an operator and of use only to someone reading the code.
func (s settings) logger(w io.Writer) *slog.Logger {
	level, _ := s.logLevel() // checked by validate
	opts := &slog.HandlerOptions{Level: level, AddSource: level <= slog.LevelDebug}
	if s.Log.Format == "json" {
		return slog.New(slog.NewJSONHandler(w, opts))
	}
	return slog.New(slog.NewTextHandler(w, opts))
}

// splitList splits a comma-separated list, trimming each item and dropping
// the empty ones.
func splitList(s string) []string {
	var out []string
	for item := range strings.SplitSeq(s, ",") {
		if item = strings.TrimSpace(item); item != "" {
			out = append(out, item)
		}
	}
	return out
}

// databaseOptions are the options core.Open takes.
func (s settings) databaseOptions() core.DatabaseOptions {
	return core.DatabaseOptions{
		Driver:          core.Driver(s.Database.Driver),
		DSN:             s.Database.DSN,
		MaxOpenConns:    s.Database.MaxOpenConns,
		MaxIdleConns:    s.Database.MaxIdleConns,
		ConnMaxLifetime: time.Duration(s.Database.ConnMaxLifetime) * time.Minute,
	}
}

// authOptions are the options of the HTTP layer's sign-in.
func (s settings) authOptions() api.AuthOptions {
	if api.AuthType(s.Auth.Type) == api.AuthDummy {
		return api.AuthOptions{Type: api.AuthDummy}
	}
	return api.AuthOptions{
		Type:         api.AuthOIDC,
		IssuerURL:    strings.TrimSpace(s.Auth.OIDCIssuerURL),
		DiscoveryURL: strings.TrimSpace(s.Auth.OIDCDiscoveryURL),
		ClientID:     strings.TrimSpace(s.Auth.OIDCClientID),
		Scopes:       splitList(s.Auth.OIDCScopes),
	}
}
