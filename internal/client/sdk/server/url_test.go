package server

import (
	"errors"
	"strings"
	"testing"
)

func TestNormalizeURL(t *testing.T) {
	for _, tc := range []struct {
		in, want, host string
	}{
		// A bare host gets https://.
		{"nebi.example.com", "https://nebi.example.com", "nebi.example.com"},
		{"  nebi.example.com  ", "https://nebi.example.com", "nebi.example.com"},
		{"localhost:8460", "https://localhost:8460", "localhost:8460"},
		{"[::1]:8460", "https://[::1]:8460", "[::1]:8460"},
		// https:// and http:// are kept, the scheme lowercased.
		{"https://nebi.example.com", "https://nebi.example.com", "nebi.example.com"},
		{"http://localhost:8460", "http://localhost:8460", "localhost:8460"},
		{"HTTP://localhost:8460", "http://localhost:8460", "localhost:8460"},
		// The host is lowercased and a trailing slash is dropped.
		{"https://Nebi.Example.COM/", "https://nebi.example.com", "nebi.example.com"},
		{"https://nebi.example.com:8443//", "https://nebi.example.com:8443", "nebi.example.com:8443"},
		// A path is kept as typed, for a server behind a base path.
		{"nebi.example.com/team/Nebi", "https://nebi.example.com/team/Nebi", "nebi.example.com"},
		{"https://nebi.example.com/team/nebi/", "https://nebi.example.com/team/nebi", "nebi.example.com"},
		{"https://nebi.example.com/a%2Fb/", "https://nebi.example.com/a%2Fb", "nebi.example.com"},
		// An empty port and the scheme's default port are dropped, and a
		// port loses its leading zeros: each spelling is one server.
		{"https://nebi.example.com:", "https://nebi.example.com", "nebi.example.com"},
		{"nebi.example.com:443", "https://nebi.example.com", "nebi.example.com"},
		{"https://Nebi.Example.com:443/team/", "https://nebi.example.com/team", "nebi.example.com"},
		{"http://localhost:80", "http://localhost", "localhost"},
		{"http://localhost:", "http://localhost", "localhost"},
		{"https://nebi.example.com:0443", "https://nebi.example.com", "nebi.example.com"},
		{"https://nebi.example.com:08443", "https://nebi.example.com:8443", "nebi.example.com:8443"},
		{"[::1]:443", "https://[::1]", "[::1]"},
		{"https://[::1]:", "https://[::1]", "[::1]"},
		// Another scheme's default port is kept.
		{"http://nebi.example.com:443", "http://nebi.example.com:443", "nebi.example.com:443"},
		{"https://nebi.example.com:80", "https://nebi.example.com:80", "nebi.example.com:80"},
	} {
		got, err := normalizeURL(tc.in)
		if err != nil {
			t.Errorf("normalizeURL(%q): %v", tc.in, err)
			continue
		}
		if got.String() != tc.want || got.Host() != tc.host {
			t.Errorf("normalizeURL(%q) = %q host %q, want %q host %q", tc.in, got, got.Host(), tc.want, tc.host)
		}
		if got.APIBase() != tc.want+"/api/v1" {
			t.Errorf("APIBase of %q = %q", tc.in, got.APIBase())
		}
	}
}

func TestNormalizeURLInvalid(t *testing.T) {
	for _, in := range []string{
		"",
		"   ",
		// User info, a query or a fragment.
		"https://user:s3cret-token@nebi.example.com",
		"user:s3cret-token@nebi.example.com",
		"https://s3cret-token@nebi.example.com",
		"https://nebi.example.com/?token=s3cret-token",
		"https://nebi.example.com?",
		"https://nebi.example.com/#s3cret-token",
		"https://nebi.example.com#",
		// No host.
		"https://",
		"https:///path",
		"http://:8460",
		"https:s3cret-token",
		// Another scheme.
		"ftp://nebi.example.com",
		"ssh://git@nebi.example.com",
		// Not a URL.
		"nebi example.com",
		"nebi.example.com:port",
		"https://nebi.example.com:99999999999",
	} {
		_, err := normalizeURL(in)
		if !errors.Is(err, ErrInvalidURL) {
			t.Errorf("normalizeURL(%q) = %v, want ErrInvalidURL", in, err)
			continue
		}
		if strings.Contains(err.Error(), "s3cret") || (strings.TrimSpace(in) != "" && strings.Contains(err.Error(), strings.TrimSpace(in))) {
			t.Errorf("normalizeURL(%q): message %q repeats the URL", in, err)
		}
	}
}
