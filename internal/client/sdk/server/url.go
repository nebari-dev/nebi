package server

import (
	"fmt"
	"net/url"
	"strconv"
	"strings"
)

// apiPath is where a nebi server's routes are, under its base URL.
const apiPath = "/api/v1"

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

// normalizeURL turns what a user typed into a server's base URL:
//
//   - A URL with no scheme gets https://. http:// is kept, for a local server.
//   - The scheme and the host are lowercased. A port is kept as typed.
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
	if port := u.Port(); port != "" {
		if n, err := strconv.Atoi(port); err != nil || n < 1 || n > 65535 {
			return serverURL{}, fmt.Errorf("%w: the port is not between 1 and 65535", ErrInvalidURL)
		}
	}
	out := &url.URL{Scheme: scheme, Host: strings.ToLower(u.Host)}
	if path := strings.TrimRight(u.Path, "/"); path != "" {
		out.Path = path
		if raw := strings.TrimRight(u.RawPath, "/"); raw != "" {
			out.RawPath = raw
		}
	}
	return serverURL{u: out}, nil
}
