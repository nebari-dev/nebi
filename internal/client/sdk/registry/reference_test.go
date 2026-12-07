package registry

import (
	"strings"
	"testing"
)

func TestParseReference(t *testing.T) {
	sum := strings.Repeat("ab", 32)
	cases := []struct {
		in   string
		host string
		ref  Ref
	}{
		{"ghcr.io/nebari-dev/my-env:v1", "ghcr.io", Ref{Repository: "nebari-dev/my-env", Tag: "v1"}},
		{"quay.io/org/team/env:2026.12-rc_1", "quay.io", Ref{Repository: "org/team/env", Tag: "2026.12-rc_1"}},
		{"localhost:5000/env@sha256:" + sum, "localhost:5000", Ref{Repository: "env", ID: "sha256:" + sum}},
		{"localhost/env:v1", "localhost", Ref{Repository: "env", Tag: "v1"}},
		{"127.0.0.1:5000/a/b:v1", "127.0.0.1:5000", Ref{Repository: "a/b", Tag: "v1"}},
		{"[::1]:5000/env:v1", "[::1]:5000", Ref{Repository: "env", Tag: "v1"}},
		{"xn--bcher-kva.example/env:v1", "xn--bcher-kva.example", Ref{Repository: "env", Tag: "v1"}},
		// With a tag and a digest, the digest is used.
		{"ghcr.io/org/env:v1@sha256:" + sum, "ghcr.io", Ref{Repository: "org/env", ID: "sha256:" + sum}},
		// No host: the first component has no "." or ":" and is not
		// localhost.
		{"nebari-dev/my-env:v1", "", Ref{Repository: "nebari-dev/my-env", Tag: "v1"}},
		{"my-env:a3f9c1b", "", Ref{Repository: "my-env", Tag: "a3f9c1b"}},
		{"my-env@sha256:" + sum, "", Ref{Repository: "my-env", ID: "sha256:" + sum}},
	}
	for _, c := range cases {
		host, ref, err := ParseReference(c.in)
		if err != nil || host != c.host || ref != c.ref {
			t.Errorf("ParseReference(%q) = %q, %+v, %v; want %q, %+v", c.in, host, ref, err, c.host, c.ref)
		}
		if checkRef(ref) != nil {
			t.Errorf("ParseReference(%q) returned a Ref checkRef refuses: %+v", c.in, ref)
		}
	}

	for _, in := range []string{
		"",
		"ghcr.io/org/env", // no tag or digest
		"my-env",          // no tag or digest
		"https://ghcr.io/org/env:v1",
		"oci://ghcr.io/org/env:v1",
		"ghcr.io/Org/env:v1", // uppercase repository
		"ghcr.io/org/env:bad tag",
		"ghcr.io/org/env:" + strings.Repeat("v", 129),
		"ghcr.io/org/env@sha256:abc",
		"ghcr.io/org/env@md5:" + sum,
		"ghcr.io/:v1",
		"ghcr.io//env:v1",
		"user:s3cr3t@ghcr.io/org/env:v1",
		// Hosts NewRegistry refuses.
		"qu\u0430y.io/org/env:v1", // Cyrillic a
		"gh\u200bcr.io/org/env:v1",
		"ghcr.io\uff0fevil.com/org/env:v1",
		":5000/env:v1",
		"ghcr.io:99999/env:v1",
		"ghcr.io:443:443/env:v1",
		"../env:v1",
		"::1/env:v1",
	} {
		host, ref, err := ParseReference(in)
		wantErr(t, "ParseReference "+in, err, ErrInvalidReference)
		if host != "" || ref != (Ref{}) {
			t.Errorf("ParseReference(%q) = %q, %+v with an error", in, host, ref)
		}
		if err != nil && strings.Contains(err.Error(), "s3cr3t") {
			t.Errorf("the error carries the reference's credentials: %v", err)
		}
	}
}
