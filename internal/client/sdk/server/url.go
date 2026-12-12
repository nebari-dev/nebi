package server

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// apiPath is where a nebi server's routes are, under its base URL.
const apiPath = "/api/v1"

// defaultPorts are the ports a scheme uses when a URL names none.
var defaultPorts = map[string]int{"http": 80, "https": 443}

// serverURL is a normalized server URL: the server's identity on this
// machine.
type serverURL struct {
	u *url.URL
}

// String is the normalized base URL: scheme, lowercase host, optional port
// and optional path, with no trailing slash.
func (s serverURL) String() string { return s.u.String() }

// Host is the normalized host and port, the only part of a URL a message
// names.
func (s serverURL) Host() string { return s.u.Host }

// APIBase is the base URL of the server's routes, for serverapi.
func (s serverURL) APIBase() string { return s.String() + apiPath }

// APIBasePath is the path of APIBase, unescaped, as http.Request.URL.Path
// has it.
func (s serverURL) APIBasePath() string { return s.u.Path + apiPath }

// normalizeURL turns what a user typed into a server's base URL:
//
//   - A URL with no scheme gets https://. http:// is kept, for a local server.
//   - The scheme and the host are lowercased. An empty port and the
//     scheme's default port (443 for https, 80 for http) are dropped, and
//     another port loses its leading zeros, so each spelling of one server
//     is one identity.
//   - A path is kept, for a server behind a base path, and trailing
//     slashes are dropped.
//   - User info, a query or a fragment is ErrInvalidURL, as are a URL with
//     no host and a scheme other than http and https.
//
// No error repeats raw, nor the error of url.Parse, which quotes it: a
// pasted URL can carry a token (https://user:token@host).
func normalizeURL(raw string) (serverURL, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return serverURL{}, fmt.Errorf("%w: the URL is empty", ErrInvalidURL)
	}
	if !strings.Contains(s, "://") {
		s = "https://" + s
	}
	u, err := url.Parse(s)
	if err != nil {
		return serverURL{}, fmt.Errorf("%w: the URL cannot be parsed", ErrInvalidURL)
	}
	switch {
	case u.User != nil:
		return serverURL{}, fmt.Errorf("%w: the URL has user info: pass a token on its own, not in the URL", ErrInvalidURL)
	case u.RawQuery != "" || u.ForceQuery:
		return serverURL{}, fmt.Errorf("%w: the URL has a query", ErrInvalidURL)
	case u.Fragment != "" || strings.Contains(s, "#"):
		return serverURL{}, fmt.Errorf("%w: the URL has a fragment", ErrInvalidURL)
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return serverURL{}, fmt.Errorf("%w: the scheme must be http or https", ErrInvalidURL)
	}
	if u.Opaque != "" || u.Hostname() == "" {
		return serverURL{}, fmt.Errorf("%w: the URL has no host", ErrInvalidURL)
	}
	// The host without its port: u.Host up to the colon of the port, which
	// keeps the brackets of an IPv6 address and its zone as typed.
	host := u.Host
	if i := strings.LastIndex(host, ":"); i >= 0 && !strings.Contains(host[i:], "]") {
		host = host[:i]
	}
	host = strings.ToLower(host)
	if port := u.Port(); port != "" {
		n, err := strconv.Atoi(port)
		if err != nil || n < 1 || n > 65535 {
			return serverURL{}, fmt.Errorf("%w: the port is not between 1 and 65535", ErrInvalidURL)
		}
		if n != defaultPorts[scheme] {
			host += ":" + strconv.Itoa(n)
		}
	}
	out := &url.URL{Scheme: scheme, Host: host}
	if path := strings.TrimRight(u.Path, "/"); path != "" {
		out.Path = path
		if raw := strings.TrimRight(u.RawPath, "/"); raw != "" {
			out.RawPath = raw
		}
	}
	return serverURL{u: out}, nil
}
