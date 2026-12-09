package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/limits"
	"github.com/nebari-dev/nebi/internal/oci"
	"github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"oras.land/oras-go/v2/registry/remote"
)

func newOCIEnv(t *testing.T) contractEnv {
	return ociEnv(t, newTestRegistry(t))
}

func ociEnv(t *testing.T, reg *testRegistry) contractEnv {
	return contractEnv{
		registry: reg.open("", ""),
		failPutPartway: func(b Bundle) {
			// Put stores pixi.toml before pixi.lock.
			reg.set(func(r *testRegistry) { r.failUpload[digest.FromBytes(b.Lock).String()] = true })
		},
		failDeletePartway: func() { reg.set(func(r *testRegistry) { r.failDeletes = 1 }) },
		corrupt: func(data []byte) {
			reg.set(func(r *testRegistry) { r.corrupt[digest.FromBytes(data).String()] = true })
		},
		tag: func(repository, id, tag string) {
			repo := reg.repository(repository)
			desc, err := repo.Resolve(context.Background(), id)
			if err != nil {
				t.Fatalf("resolving %s: %v", id, err)
			}
			if err := repo.Tag(context.Background(), desc, tag); err != nil {
				t.Fatalf("tagging %s: %v", id, err)
			}
		},
		requests:      func() int { return len(reg.requestLog()) },
		refuseDeletes: func() { reg.set(func(r *testRegistry) { r.deletesDisabled = true }) },
		refuseBrowse:  func() { reg.set(func(r *testRegistry) { r.noCatalog = true }) },
		store: func(repository, tag string, b Bundle) {
			reg.pushManifestTo(repository, tag, oci.MediaTypePixiConfig,
				testLayer{oci.MediaTypePixiToml, "pixi.toml", b.Manifest},
				testLayer{oci.MediaTypePixiLock, "pixi.lock", b.Lock})
		},
	}
}

// repository is a plain oras client for the test registry, standing in
// for other tools.
func (r *testRegistry) repository(name string) *remote.Repository {
	r.t.Helper()
	repo, err := remote.NewRepository(r.host + "/" + name)
	if err != nil {
		r.t.Fatal(err)
	}
	repo.PlainHTTP = true
	return repo
}

type testLayer struct {
	mediaType, title string
	data             []byte
}

// pushManifest stores an artifact built by hand in the repository "env",
// for bundles the OCI implementation would not write itself.
func (r *testRegistry) pushManifest(tag, configMediaType string, layers ...testLayer) {
	r.t.Helper()
	r.pushManifestTo("env", tag, configMediaType, layers...)
}

// pushManifestTo is pushManifest into the given repository.
func (r *testRegistry) pushManifestTo(repository, tag, configMediaType string, layers ...testLayer) {
	r.t.Helper()
	ctx := context.Background()
	repo := r.repository(repository)
	push := func(mediaType string, data []byte, annotations map[string]string) ocispec.Descriptor {
		desc := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data)), Annotations: annotations}
		if err := repo.Push(ctx, desc, bytes.NewReader(data)); err != nil {
			r.t.Fatalf("pushing blob: %v", err)
		}
		return desc
	}
	m := ocispec.Manifest{MediaType: ocispec.MediaTypeImageManifest, Config: push(configMediaType, []byte("{}"), nil)}
	m.SchemaVersion = 2
	for _, l := range layers {
		m.Layers = append(m.Layers, push(l.mediaType, l.data, map[string]string{ocispec.AnnotationTitle: l.title}))
	}
	data, err := json.Marshal(m)
	if err != nil {
		r.t.Fatal(err)
	}
	desc := ocispec.Descriptor{MediaType: ocispec.MediaTypeImageManifest, Digest: digest.FromBytes(data), Size: int64(len(data))}
	if err := repo.PushReference(ctx, desc, bytes.NewReader(data), tag); err != nil {
		r.t.Fatalf("pushing manifest: %v", err)
	}
}

func TestOCIContract(t *testing.T) {
	runContract(t, newOCIEnv)
}

// The contract suite against a real registry process, behind the adapter
// that only makes single requests fail. Every subtest gets a namespace of
// its own, so each sees an empty registry.
func TestRealRegistryContract(t *testing.T) {
	if os.Getenv(realRegistryEnv) == "" {
		t.Skipf("%s is not set", realRegistryEnv)
	}
	runContract(t, func(t *testing.T) contractEnv { return ociEnv(t, newRealTestRegistry(t)) })
}

func TestNewRegistry(t *testing.T) {
	for _, kind := range []Kind{"", "s3"} {
		r, err := NewRegistry(RegistryConfig{Kind: kind, Host: "ghcr.io"})
		wantErr(t, fmt.Sprintf("kind %q", kind), err, ErrUnknownKind)
		if r != nil {
			t.Errorf("kind %q: NewRegistry returned %#v with its error", kind, r)
		}
	}
	for name, cfg := range map[string]RegistryConfig{
		"unknown setting": {Kind: KindOCI, Host: "ghcr.io", Settings: map[string]string{"bucket": "b"}},
		"no host":         {Kind: KindOCI},
		"bad host":        {Kind: KindOCI, Host: "not a host"},
	} {
		r, err := NewRegistry(cfg)
		wantErr(t, name, err, ErrInvalidConfig)
		// A nil *ociRegistry in the interface would not compare equal to nil.
		if r != nil {
			t.Errorf("%s: NewRegistry returned %#v with its error", name, r)
		}
	}
	// A host outside ASCII is dialled under another name than the one it
	// reads as, with the credentials, and oras takes it.
	for name, host := range map[string]string{
		"lookalike letter":           "qu\u0430y.io",
		"no-break space":             "ghcr.io\u00a0",
		"zero-width space":           "gh\u200bcr.io",
		"text direction override":    "ghcr.io\u202e",
		"fullwidth slash":            "ghcr.io\uff0fevil.com",
		"port without a host":        ":5000",
		"empty port":                 "ghcr.io:",
		"port out of range":          "ghcr.io:99999",
		"two ports":                  "ghcr.io:443:443",
		"host of dots":               "..",
		"ending in a dot and a dash": "ghcr.io.-",
		"stray bracket":              "ghcr.io]",
		"name in brackets":           "[ghcr.io]:443",
		"IPv6 without brackets":      "::1",
		"IPv6 and port, no brackets": "::1:5000",
		"credentials":                "bot:tok@ghcr.io",
		"path":                       "ghcr.io/nebari-dev",
	} {
		r, err := NewRegistry(RegistryConfig{Kind: KindOCI, Host: host, Username: "u", Secret: "s"})
		wantErr(t, name, err, ErrInvalidConfig)
		if r != nil {
			t.Errorf("%s: NewRegistry returned a registry with its error", name)
		}
	}
	for _, host := range []string{
		"ghcr.io", "GHCR.IO", "localhost", "my-registry_1.internal:5000", "xn--bcher-kva.example",
		"127.0.0.1:65535", "[::1]", "[::1]:5000",
	} {
		if _, err := NewRegistry(RegistryConfig{Kind: KindOCI, Host: host}); err != nil {
			t.Errorf("host %s: %v", host, err)
		}
	}
	b, err := NewRegistry(RegistryConfig{Kind: KindOCI, Host: "localhost:5000", Settings: map[string]string{}})
	if err != nil {
		t.Fatalf("NewRegistry: %v", err)
	}
	if _, ok := b.(AssetFetcher); !ok {
		t.Error("the OCI implementation is not an AssetFetcher")
	}
}

// Opening a registry makes no request, and Delete comes from the table of
// known hosts: a host that is not in it is Unknown. That Capabilities makes
// no request is in the contract suite.
func TestOCICapabilities(t *testing.T) {
	reg := newTestRegistry(t)
	b := reg.open("u", "p")
	if got := reg.requestLog(); len(got) != 0 {
		t.Errorf("opening made requests: %q", got)
	}
	if got := b.Capabilities(); got != (Capabilities{Delete: Unknown, Browse: Unknown}) {
		t.Errorf("Capabilities = %+v", got)
	}

	for _, want := range []Support{Supported, Unsupported} {
		withKnownHost(t, reg.host, want)
		if got := reg.open("u", "p").Capabilities(); got != (Capabilities{Delete: want, Browse: Unknown}) {
			t.Errorf("listed as %s: Capabilities = %+v", want, got)
		}
	}
	if got := reg.requestLog(); len(got) != 0 {
		t.Errorf("Capabilities made requests: %q", got)
	}
}

// withKnownHost lists host in the table of known hosts for the rest of the
// test. Tests that use it must not run in parallel.
func withKnownHost(t *testing.T, host string, s Support) {
	t.Helper()
	prev, had := deleteSupport[host]
	deleteSupport[host] = s
	t.Cleanup(func() {
		if had {
			deleteSupport[host] = prev
		} else {
			delete(deleteSupport, host)
		}
	})
}

func TestOCICheck(t *testing.T) {
	ctx := context.Background()
	basic := func(r *testRegistry) { r.user, r.pass = "u", "right" }
	bearer := func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", true }
	cases := []struct {
		name             string
		setup            func(r *testRegistry)
		username, secret string
		want             error
	}{
		{"open registry", nil, "", "", nil},
		{"basic, accepted", basic, "u", "right", nil},
		{"basic, refused", basic, "u", "wrong", ErrAuthFailed},
		{"basic, username without secret", basic, "u", "", ErrAuthFailed},
		{"bearer, accepted", bearer, "u", "right", nil},
		{"bearer, refused by the token server", bearer, "u", "wrong", ErrAuthFailed},
		{"bearer, token server lenient with a scope", func(r *testRegistry) { bearer(r); r.lenientToken = true }, "u", "wrong", ErrAuthFailed},
		{"basic, credentials refused with 403", func(r *testRegistry) { basic(r); r.status = http.StatusForbidden }, "u", "right", ErrAuthFailed},
		{"bearer, token server fails", func(r *testRegistry) { bearer(r); r.tokenStatus = http.StatusBadGateway }, "u", "right", ErrUnreachable},
		// With no credentials there is nothing to accept: a registry that
		// answers is reachable, as public registries that refuse an
		// anonymous /v2/ request still serve public repositories.
		{"no credentials, registry asks for basic", basic, "", "", nil},
		{"no credentials, registry asks for a token", bearer, "", "", nil},
		{"no credentials, registry refuses with 403", func(r *testRegistry) { r.denyAnonymous = true }, "", "", nil},
		{"server error", func(r *testRegistry) { r.status = http.StatusServiceUnavailable }, "", "", ErrUnreachable},
		// A token server's 4xx is its refusal of the credentials, and with
		// no credentials there is nothing for it to refuse.
		{"bearer, token server refuses with 400", func(r *testRegistry) { bearer(r); r.tokenStatus = http.StatusBadRequest }, "u", "right", ErrAuthFailed},
		{"no credentials, token server refuses with 403", func(r *testRegistry) { bearer(r); r.tokenStatus = http.StatusForbidden }, "", "", nil},
		{"no credentials, token server refuses with 400", func(r *testRegistry) { bearer(r); r.tokenStatus = http.StatusBadRequest }, "", "", nil},
		// A 400 from /v2/ itself is not a registry's answer.
		{"credentials, /v2/ answers 400", func(r *testRegistry) { r.status = http.StatusBadRequest }, "u", "right", ErrUnreachable},
		{"no credentials, /v2/ answers 400", func(r *testRegistry) { r.status = http.StatusBadRequest }, "", "", ErrUnreachable},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			reg := newTestRegistry(t)
			if c.setup != nil {
				reg.set(c.setup)
			}
			err := reg.open(c.username, c.secret).Check(ctx)
			if c.want == nil && err != nil {
				t.Fatalf("Check = %v, want nil", err)
			}
			if c.want != nil {
				wantErr(t, "Check", err, c.want)
			}
		})
	}

	t.Run("not a registry", func(t *testing.T) {
		srv := httptest.NewServer(http.NotFoundHandler())
		defer srv.Close()
		u, _ := url.Parse(srv.URL)
		b, err := NewRegistry(RegistryConfig{Kind: KindOCI, Host: u.Host, PlainHTTP: true})
		if err != nil {
			t.Fatal(err)
		}
		err = b.Check(ctx)
		wantErr(t, "Check", err, ErrUnreachable)
		if errors.Is(err, ErrReferenceNotFound) {
			t.Errorf("Check also reports a missing reference: %v", err)
		}
	})
	t.Run("stopped", func(t *testing.T) {
		reg := newTestRegistry(t)
		reg.srv.Close()
		wantErr(t, "Check", reg.open("", "").Check(ctx), ErrUnreachable)
	})
}

func TestOCITypedErrors(t *testing.T) {
	ctx := context.Background()
	ref := Ref{Repository: "env", Tag: "v1"}

	t.Run("wrong credentials", func(t *testing.T) {
		for _, bearer := range []bool{false, true} {
			reg := newTestRegistry(t)
			reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", bearer })
			b := reg.open("u", "wrong")
			_, err := b.Put(ctx, "env", "v1", bundle("a"), io.Discard)
			wantErr(t, fmt.Sprintf("Put (bearer %v)", bearer), err, ErrAuthFailed)
			_, err = b.Stat(ctx, ref)
			wantErr(t, fmt.Sprintf("Stat (bearer %v)", bearer), err, ErrAuthFailed)
		}
	})
	// A token server that hands wrong credentials an anonymous token
	// (Harbor's, when a scope is asked for): the registry refuses that token
	// with 401, as it refuses one without the scope, and /v2/ tells them
	// apart.
	t.Run("wrong credentials, lenient token server", func(t *testing.T) {
		reg := newTestRegistry(t)
		obj := mustPut(t, reg.open("", ""), "env", "v1", bundle("a"))
		reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer, r.lenientToken = "u", "right", true, true })
		b := reg.open("u", "wrong")
		_, err := b.Put(ctx, "env", "v2", bundle("b"), io.Discard)
		wantErr(t, "Put", err, ErrAuthFailed)
		_, err = b.Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrAuthFailed)
		wantErr(t, "Delete", b.Delete(ctx, "env", obj.ID), ErrAuthFailed)
		_, _, err = b.ListTags(ctx, "env", Page{})
		wantErr(t, "ListTags", err, ErrAuthFailed)
		if errors.Is(err, ErrDenied) {
			t.Errorf("wrong credentials are reported as denied: %v", err)
		}
	})
	t.Run("needs credentials and got none", func(t *testing.T) {
		for _, bearer := range []bool{false, true} {
			reg := newTestRegistry(t)
			reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", bearer })
			_, err := reg.open("", "").Stat(ctx, ref)
			wantErr(t, fmt.Sprintf("Stat (bearer %v)", bearer), err, ErrAuthFailed)
		}
	})
	// A registry that refuses an anonymous client with 403 needs
	// credentials: there are none that could lack the rights.
	t.Run("needs credentials, refused with 403", func(t *testing.T) {
		reg := newTestRegistry(t)
		obj := mustPut(t, reg.open("", ""), "env", "v1", bundle("a"))
		reg.set(func(r *testRegistry) { r.denyAnonymous = true })
		b := reg.open("", "")
		_, err := b.Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrAuthFailed)
		if errors.Is(err, ErrDenied) {
			t.Errorf("Stat without credentials reports denied credentials: %v", err)
		}
		_, err = b.Put(ctx, "env", "v2", bundle("b"), io.Discard)
		wantErr(t, "Put", err, ErrAuthFailed)
		wantErr(t, "Delete", b.Delete(ctx, "env", obj.ID), ErrAuthFailed)
		_, _, err = b.ListTags(ctx, "env", Page{})
		wantErr(t, "ListTags", err, ErrAuthFailed)
	})
	t.Run("token server refuses with 400", func(t *testing.T) {
		reg := newTestRegistry(t)
		reg.set(func(r *testRegistry) {
			r.user, r.pass, r.bearer, r.tokenStatus = "u", "right", true, http.StatusBadRequest
		})
		_, err := reg.open("u", "right").Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrAuthFailed)
	})
	t.Run("no push rights", func(t *testing.T) {
		for _, bearer := range []bool{false, true} {
			reg := newTestRegistry(t)
			obj := mustPut(t, reg.open("", ""), "env", "v1", bundle("a"))
			// The lenient token server only changes what wrong
			// credentials get.
			reg.set(func(r *testRegistry) {
				r.user, r.pass, r.bearer, r.readOnly, r.lenientToken = "u", "right", bearer, true, bearer
			})
			b := reg.open("u", "right")
			_, err := b.Put(ctx, "env", "v2", bundle("b"), io.Discard)
			wantErr(t, fmt.Sprintf("Put (bearer %v)", bearer), err, ErrDenied)
			wantErr(t, fmt.Sprintf("Delete (bearer %v)", bearer), b.Delete(ctx, "env", obj.ID), ErrDenied)
			if _, err := b.Stat(ctx, ref); err != nil {
				t.Errorf("Stat with read rights: %v", err)
			}
		}
	})
	t.Run("unreachable", func(t *testing.T) {
		reg := newTestRegistry(t)
		b := reg.open("", "")
		reg.srv.Close()
		_, err := b.Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrUnreachable)
		_, err = b.Put(ctx, "env", "v1", bundle("a"), io.Discard)
		wantErr(t, "Put", err, ErrUnreachable)
	})
	t.Run("server error", func(t *testing.T) {
		reg := newTestRegistry(t)
		reg.set(func(r *testRegistry) { r.status = http.StatusInternalServerError })
		_, err := reg.open("", "").Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrUnreachable)
	})
	t.Run("rate limited", func(t *testing.T) {
		reg := newTestRegistry(t)
		reg.set(func(r *testRegistry) { r.status = http.StatusTooManyRequests })
		_, err := reg.open("", "").Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrUnreachable)

		reg = newTestRegistry(t)
		reg.set(func(r *testRegistry) {
			r.user, r.pass, r.bearer, r.tokenStatus = "u", "right", true, http.StatusTooManyRequests
		})
		_, err = reg.open("u", "right").Stat(ctx, ref)
		wantErr(t, "Stat with a rate-limited token server", err, ErrUnreachable)
	})
	t.Run("connection dropped while reading", func(t *testing.T) {
		reg := newTestRegistry(t)
		b := reg.open("", "")
		mustPut(t, b, "env", "v1", bundle("a"))
		reg.set(func(r *testRegistry) { r.truncate[digest.FromBytes(bundle("a").Lock).String()] = true })
		_, _, err := b.Get(ctx, ref)
		wantErr(t, "Get", err, ErrUnreachable)
		if errors.Is(err, ErrBundleCorrupt) {
			t.Errorf("a dropped connection is reported as corrupt content: %v", err)
		}
	})
	t.Run("corrupt manifest", func(t *testing.T) {
		reg := newTestRegistry(t)
		body := []byte(`{"schemaVersion":2}`)
		reg.set(func(r *testRegistry) {
			r.manifests["v1"] = fakeManifest{ocispec.MediaTypeImageManifest, body, digest.FromBytes([]byte("other")).String()}
		})
		_, err := reg.open("", "").Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrBundleCorrupt)
	})
	t.Run("manifest over the size limit", func(t *testing.T) {
		reg := newTestRegistry(t)
		body := bytes.Repeat([]byte(" "), maxManifestBytes+1)
		reg.set(func(r *testRegistry) {
			r.manifests["v1"] = fakeManifest{ocispec.MediaTypeImageManifest, body, digest.FromBytes(body).String()}
		})
		_, err := reg.open("", "").Stat(ctx, ref)
		wantErr(t, "Stat", err, ErrBundleTooLarge)
	})
	t.Run("not a nebi bundle", func(t *testing.T) {
		reg := newTestRegistry(t)
		toml := testLayer{oci.MediaTypePixiToml, "pixi.toml", bundle("a").Manifest}
		lock := testLayer{oci.MediaTypePixiLock, "pixi.lock", bundle("a").Lock}
		reg.pushManifest("image", ocispec.MediaTypeImageConfig, testLayer{ocispec.MediaTypeImageLayer, "layer", []byte("x")})
		reg.pushManifest("wrong-config", ocispec.MediaTypeImageConfig, toml, lock)
		reg.pushManifest("no-lock", oci.MediaTypePixiConfig, toml)
		reg.pushManifest("two-tomls", oci.MediaTypePixiConfig, toml, toml, lock)
		reg.pushManifest("unknown-layer", oci.MediaTypePixiConfig, toml, lock, testLayer{"application/x-other", "x", []byte("x")})
		reg.pushManifest("wrong-title", oci.MediaTypePixiConfig, testLayer{oci.MediaTypePixiToml, "other.toml", bundle("a").Manifest}, lock)
		// A Docker schema 1 manifest's digest is not the digest of the
		// body served, because the signature is stripped.
		sha512Manifest, _ := json.Marshal(ocispec.Manifest{
			Versioned: specs.Versioned{SchemaVersion: 2},
			MediaType: ocispec.MediaTypeImageManifest,
			Config:    descriptor(oci.MediaTypePixiConfig, []byte("{}"), ""),
			Layers: []ocispec.Descriptor{
				{MediaType: oci.MediaTypePixiToml, Digest: digest.SHA512.FromBytes(bundle("a").Manifest), Size: int64(len(bundle("a").Manifest)), Annotations: map[string]string{ocispec.AnnotationTitle: "pixi.toml"}},
				descriptor(oci.MediaTypePixiLock, bundle("a").Lock, "pixi.lock"),
			},
		})
		negativeLock := descriptor(oci.MediaTypePixiLock, bundle("a").Lock, "pixi.lock")
		negativeLock.Size = -1
		negativeManifest, _ := json.Marshal(ocispec.Manifest{
			Versioned: specs.Versioned{SchemaVersion: 2},
			MediaType: ocispec.MediaTypeImageManifest,
			Config:    descriptor(oci.MediaTypePixiConfig, []byte("{}"), ""),
			Layers:    []ocispec.Descriptor{descriptor(oci.MediaTypePixiToml, bundle("a").Manifest, "pixi.toml"), negativeLock},
		})
		reg.set(func(r *testRegistry) {
			r.manifests["negative-size"] = fakeManifest{ocispec.MediaTypeImageManifest, negativeManifest, digest.FromBytes(negativeManifest).String()}
			r.manifests["sha512"] = fakeManifest{ocispec.MediaTypeImageManifest, sha512Manifest, digest.FromBytes(sha512Manifest).String()}
			r.manifests["schema1"] = fakeManifest{"application/vnd.docker.distribution.manifest.v1+prettyjws", []byte("{}"), digest.FromBytes([]byte("signed")).String()}
		})
		b := reg.open("", "")
		for _, tag := range []string{"sha512", "negative-size", "schema1", "image", "wrong-config", "no-lock", "two-tomls", "unknown-layer", "wrong-title"} {
			r := Ref{Repository: "env", Tag: tag}
			_, err := b.Stat(ctx, r)
			wantErr(t, "Stat "+tag, err, ErrNotNebiBundle)
			_, _, err = b.Get(ctx, r)
			wantErr(t, "Get "+tag, err, ErrNotNebiBundle)
			_, _, err = b.GetManifest(ctx, r)
			wantErr(t, "GetManifest "+tag, err, ErrNotNebiBundle)
		}
	})
	t.Run("deletes turned off", func(t *testing.T) {
		reg := newTestRegistry(t)
		b := reg.open("", "")
		obj := mustPut(t, b, "env", "v1", bundle("a"))
		reg.set(func(r *testRegistry) { r.deletesDisabled = true })
		wantErr(t, "Delete", b.Delete(ctx, "env", obj.ID), ErrDeleteUnsupported)
		if _, err := b.Stat(ctx, ref); err != nil {
			t.Errorf("the refused Delete removed the object: %v", err)
		}
	})
	t.Run("no catalog", func(t *testing.T) {
		reg := newTestRegistry(t)
		b := reg.open("", "")
		mustPut(t, b, "env", "v1", bundle("a"))
		reg.set(func(r *testRegistry) { r.noCatalog = true })
		_, _, err := b.ListRepositories(ctx, "", Page{})
		wantErr(t, "ListRepositories", err, ErrBrowseUnsupported)
		// A registry that refuses the credentials themselves says so.
		basic := newTestRegistry(t)
		basic.set(func(r *testRegistry) { r.user, r.pass = "u", "right" })
		_, _, err = basic.open("u", "wrong").ListRepositories(ctx, "", Page{})
		wantErr(t, "ListRepositories with refused credentials", err, ErrAuthFailed)
		// A token server refusing the credentials themselves is not a
		// registry without a catalog either.
		bearer := newTestRegistry(t)
		bearer.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", true })
		_, _, err = bearer.open("u", "wrong").ListRepositories(ctx, "", Page{})
		wantErr(t, "ListRepositories with credentials the token server refuses", err, ErrAuthFailed)
		if errors.Is(err, ErrBrowseUnsupported) {
			t.Errorf("refused credentials reported as no catalog: %v", err)
		}
		// Nor is a token server that is down or rate limiting.
		for _, status := range []int{http.StatusServiceUnavailable, http.StatusTooManyRequests} {
			reg := newTestRegistry(t)
			reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer, r.tokenStatus = "u", "right", true, status })
			_, _, err := reg.open("u", "right").ListRepositories(ctx, "", Page{})
			wantErr(t, fmt.Sprintf("ListRepositories, token server answers %d", status), err, ErrUnreachable)
			if errors.Is(err, ErrBrowseUnsupported) {
				t.Errorf("token server answering %d reported as no catalog: %v", status, err)
			}
		}
		// ghcr.io and Docker Hub refuse the catalog scope at the token
		// server, also to valid credentials.
		for _, status := range []int{http.StatusForbidden, http.StatusBadRequest, http.StatusUnauthorized} {
			reg := newTestRegistry(t)
			reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer, r.catalogTokenStatus = "u", "right", true, status })
			_, _, err := reg.open("u", "right").ListRepositories(ctx, "", Page{})
			wantErr(t, fmt.Sprintf("ListRepositories, token server answers %d", status), err, ErrBrowseUnsupported)
		}
		if _, _, err := b.ListTags(ctx, "env", Page{}); err != nil {
			t.Errorf("ListTags without a catalog: %v", err)
		}
	})
}

// registry:2 (distribution 2.8) ignores n and last on tag listings and
// returns every tag; the pages are still right.
func TestOCIListTagsWhenRegistryIgnoresPaging(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	var tags []string
	for _, tag := range []string{"t1", "t2", "t3", "t4", "t5"} {
		tags = append(tags, tag)
		mustPut(t, b, "env", tag, bundle(tag))
	}
	reg.set(func(r *testRegistry) { r.ignoreTagPaging = true })
	for _, limit := range []int{1, 2, 0} {
		got := listAll(t, limit, func(p Page) ([]string, string, error) {
			page, next, err := b.ListTags(ctx, "env", p)
			var names []string
			for _, info := range page {
				names = append(names, info.Name)
			}
			return names, next, err
		})
		if !slices.Equal(got, tags) {
			t.Errorf("limit %d: listed %q, want %q", limit, got, tags)
		}
	}
}

// A registry that ignores last but links a next page serves its first page
// again as every next page, so the tags past it can't be reached. Paging
// through it ends with ErrBrowseUnsupported, not with a short listing, and
// no call goes on forever.
func TestOCIListTagsWhenRegistryIgnoresLast(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	var tags []string
	for i := 1; i <= 9; i++ {
		tag := fmt.Sprintf("t%d", i)
		tags = append(tags, tag)
		mustPut(t, b, "env", tag, bundle(tag))
	}
	reg.set(func(r *testRegistry) { r.ignoreTagLast = true })
	for _, limit := range []int{1, 2, 4} {
		var got []string
		after := ""
		for calls := 0; ; calls++ {
			if calls > len(tags) {
				t.Fatalf("limit %d: listing did not end", limit)
			}
			page, next, err := b.ListTags(ctx, "env", Page{After: after, Limit: limit})
			if err != nil {
				wantErr(t, fmt.Sprintf("limit %d, after %q", limit, after), err, ErrBrowseUnsupported)
				break
			}
			for _, info := range page {
				got = append(got, info.Name)
			}
			if next == "" {
				t.Errorf("limit %d: the listing ended without an error after %q", limit, got)
				break
			}
			after = next
		}
		if !slices.Equal(got, tags[:len(got)]) {
			t.Errorf("limit %d: listed %q before the error, want a prefix of %q", limit, got, tags)
		}
	}

	// When the rest of the listing fits on the first page, no next page is
	// linked and the listing is whole.
	got := listAll(t, 20, func(p Page) ([]string, string, error) {
		page, next, err := b.ListTags(ctx, "env", p)
		var names []string
		for _, info := range page {
			names = append(names, info.Name)
		}
		return names, next, err
	})
	if !slices.Equal(got, tags) {
		t.Errorf("one page: listed %q, want %q", got, tags)
	}
	page, next, err := b.ListTags(ctx, "env", Page{After: "t7", Limit: 20})
	if err != nil || len(page) != 2 || page[0].Name != "t8" || page[1].Name != "t9" || next != "" {
		t.Errorf("after t7, one page: %+v, %q, %v; want t8 and t9 and no next page", page, next, err)
	}
	// A cursor past the first page the registry serves can't be reached;
	// before, the listing came back empty and complete.
	_, _, err = b.ListTags(ctx, "env", Page{After: "t7", Limit: 2})
	wantErr(t, "after t7, past the first page", err, ErrBrowseUnsupported)
}

// A registry that pages its tags in another order can't be paged with a
// name cursor: names after the cursor in its order may sort before it. The
// listing says so instead of leaving tags out. When the whole listing fits
// in one page, the order does not matter.
func TestOCIListTagsOutOfOrderPages(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	tags := []string{"t1", "t2", "t3", "t4", "t5"}
	for _, tag := range tags {
		mustPut(t, b, "env", tag, bundle(tag))
	}
	reg.set(func(r *testRegistry) { r.reverseTags = true })
	for _, limit := range []int{1, 2} {
		var got []string
		after := ""
		for i := 0; i < 10; i++ {
			page, next, err := b.ListTags(ctx, "env", Page{After: after, Limit: limit})
			if err != nil {
				wantErr(t, fmt.Sprintf("limit %d", limit), err, ErrBrowseUnsupported)
				break
			}
			for _, info := range page {
				got = append(got, info.Name)
			}
			if next == "" {
				if !slices.Equal(got, tags) {
					t.Errorf("limit %d: listed %q, want %q or ErrBrowseUnsupported", limit, got, tags)
				}
				break
			}
			after = next
		}
	}
	got := listAll(t, 0, func(p Page) ([]string, string, error) {
		page, next, err := b.ListTags(ctx, "env", p)
		var names []string
		for _, info := range page {
			names = append(names, info.Name)
		}
		return names, next, err
	})
	if !slices.Equal(got, tags) {
		t.Errorf("one page: listed %q, want %q", got, tags)
	}
}

// registry:2 sorts its catalog in path order, with "/" before every other
// character, so "ns/sub/f" comes before "ns-x/a". That order pages as well
// as byte order does.
func TestOCICatalogInPathOrder(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	repos := []string{"ns-x/a", "ns/a", "ns/b", "ns/sub/f", "ns.y/a", "nsx/a"}
	for _, repo := range repos {
		mustPut(t, b, repo, "v1", bundle(repo))
	}
	reg.set(func(r *testRegistry) { r.pathOrderCatalog = true })
	for _, limit := range []int{1, 2, 0} {
		got := listAll(t, limit, func(p Page) ([]string, string, error) {
			return b.ListRepositories(ctx, "", p)
		})
		want := []string{"ns/a", "ns/b", "ns/sub/f", "ns-x/a", "ns.y/a", "nsx/a"}
		if !slices.Equal(got, want) {
			t.Errorf("limit %d: listed %q, want %q", limit, got, want)
		}
		got = listAll(t, limit, func(p Page) ([]string, string, error) {
			return b.ListRepositories(ctx, "ns", p)
		})
		if want := []string{"ns/a", "ns/b", "ns/sub/f"}; !slices.Equal(got, want) {
			t.Errorf("namespace ns, limit %d: listed %q, want %q", limit, got, want)
		}
	}
}

func TestPathLess(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{
		{"ns/a", "ns-x/a", true},
		{"ns-x/a", "ns/a", false},
		{"ns/sub/f", "ns.y", true},
		{"a", "a/b", true},
		{"a/b", "a", false},
		{"a", "a", false},
		{"", "a", true},
		{"a", "b", true},
	} {
		if got := pathLess(c.a, c.b); got != c.want {
			t.Errorf("pathLess(%q, %q) = %v, want %v", c.a, c.b, got, c.want)
		}
	}
}

// A catalog that is not in lexical order, or ignores last, can't be paged
// with a name cursor, so it counts as no listing.
func TestOCICatalogOutOfOrder(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	for _, repo := range []string{"ns/a", "ns/b", "zed/a"} {
		mustPut(t, b, repo, "v1", bundle(repo))
	}
	reg.set(func(r *testRegistry) { r.unorderedCatalog = true })
	for _, namespace := range []string{"ns", ""} {
		_, _, err := b.ListRepositories(ctx, namespace, Page{Limit: 2})
		wantErr(t, fmt.Sprintf("namespace %q", namespace), err, ErrBrowseUnsupported)
	}
}

// A catalog that links a next page after every empty page ends at the
// first empty next page, instead of being followed until the context ends.
func TestOCICatalogEmptyPagesEnd(t *testing.T) {
	var requests atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.URL.Path != "/v2/_catalog" {
			w.WriteHeader(http.StatusOK)
			return
		}
		n := requests.Add(1)
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Link", fmt.Sprintf(`</v2/_catalog?n=2&last=x%d>; rel="next"`, n))
		fmt.Fprint(w, `{"repositories":[]}`)
	}))
	defer srv.Close()
	u, _ := url.Parse(srv.URL)
	b, err := newOCIRegistry(RegistryConfig{Kind: KindOCI, Host: u.Host, PlainHTTP: true}, &http.Client{})
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	for _, namespace := range []string{"", "ns"} {
		requests.Store(0)
		names, next, err := b.ListRepositories(ctx, namespace, Page{Limit: 10})
		if err != nil || len(names) != 0 || next != "" {
			t.Errorf("namespace %q: ListRepositories = %q, %q, %v; want an empty, complete listing", namespace, names, next, err)
		}
		if n := requests.Load(); n != 2 {
			t.Errorf("namespace %q: %d catalog requests, want 2", namespace, n)
		}
	}
}

// NewRegistry's registry retries a request the registry failed for a
// moment (a 5xx or 429), as oras' default client does.
func TestNewRegistryRetries(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	a := bundle("a")
	b, err := NewRegistry(reg.config("", ""))
	if err != nil {
		t.Fatal(err)
	}
	reg.set(func(r *testRegistry) { r.failUpload[digest.FromBytes(a.Lock).String()] = true })
	if _, err := b.Put(ctx, "env", "v1", a, io.Discard); err != nil {
		t.Fatalf("Put after one failed upload: %v", err)
	}
	reg.set(func(r *testRegistry) { r.transient = 2 })
	if _, err := b.Stat(ctx, Ref{Repository: "env", Tag: "v1"}); err != nil {
		t.Fatalf("Stat after two 503s: %v", err)
	}
	if err := b.Check(ctx); err != nil {
		t.Fatalf("Check: %v", err)
	}
}

// A Registry value is one session: a Put of one bundle authenticates once.
func TestOCIPutAuthenticatesOnce(t *testing.T) {
	reg := newTestRegistry(t)
	reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", true })
	b := reg.open("u", "right")
	mustPut(t, b, "env", "v1", bundle("a"))
	if n := reg.tokenCount(); n != 1 {
		t.Errorf("one Put made %d token requests, want 1", n)
	}
}

// Calls on one Registry value share its authentication.
func TestOCISessionSpansCalls(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	mustPut(t, reg.open("", ""), "env", "v1", bundle("a"))
	reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", true })
	b := reg.open("u", "right")
	ref := Ref{Repository: "env", Tag: "v1"}
	for i := 0; i < 2; i++ {
		if _, err := b.Stat(ctx, ref); err != nil {
			t.Fatal(err)
		}
		mustGet(t, b, ref)
	}
	if n := reg.tokenCount(); n != 1 {
		t.Errorf("four reads made %d token requests, want 1", n)
	}
}

// A listing asks the registry for one page, not the whole listing.
func TestOCIListingsAskForOnePage(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	for _, tag := range []string{"t1", "t2", "t3", "t4", "t5"} {
		mustPut(t, b, "ns/env", tag, bundle(tag))
	}
	for _, repo := range []string{"ns/a", "ns/b", "ns/c"} {
		mustPut(t, b, repo, "v1", bundle(repo))
	}
	var sizes []string
	reg.set(func(r *testRegistry) {
		r.onRequest = func(req *http.Request) {
			if strings.HasSuffix(req.URL.Path, "/tags/list") || strings.HasSuffix(req.URL.Path, "/_catalog") {
				sizes = append(sizes, req.URL.Path+"?n="+req.URL.Query().Get("n"))
			}
		}
	})
	// A page of 2 with more after it: one request, for the page and one
	// name more, which tells that there is a next page.
	tags, next, err := b.ListTags(ctx, "ns/env", Page{Limit: 2})
	if err != nil || len(tags) != 2 || next == "" {
		t.Fatalf("ListTags = %+v, %q, %v", tags, next, err)
	}
	names, next, err := b.ListRepositories(ctx, "ns", Page{Limit: 2})
	if err != nil || len(names) != 2 || next == "" {
		t.Fatalf("ListRepositories = %q, %q, %v", names, next, err)
	}
	reg.set(func(r *testRegistry) { r.onRequest = nil })
	want := []string{"/v2/ns/env/tags/list?n=3", "/v2/_catalog?n=3"}
	if !slices.Equal(sizes, want) {
		t.Errorf("listing requests = %q, want %q", sizes, want)
	}
}

// A large limit asks for no more than maxListPageSize names per request:
// registry:2 refuses a catalog request for more than 1000.
func TestOCIListingsCapPageSize(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	mustPut(t, b, "ns/env", "v1", bundle("a"))
	var sizes []string
	reg.set(func(r *testRegistry) {
		r.onRequest = func(req *http.Request) {
			if strings.HasSuffix(req.URL.Path, "/tags/list") || strings.HasSuffix(req.URL.Path, "/_catalog") {
				sizes = append(sizes, req.URL.Path+"?n="+req.URL.Query().Get("n"))
			}
		}
	})
	for _, limit := range []int{maxListPageSize - 1, maxListPageSize, 5000} {
		if tags, next, err := b.ListTags(ctx, "ns/env", Page{Limit: limit}); err != nil || len(tags) != 1 || next != "" {
			t.Errorf("ListTags limit %d = %+v, %q, %v", limit, tags, next, err)
		}
		if names, next, err := b.ListRepositories(ctx, "ns", Page{Limit: limit}); err != nil || len(names) != 1 || next != "" {
			t.Errorf("ListRepositories limit %d = %q, %q, %v", limit, names, next, err)
		}
	}
	reg.set(func(r *testRegistry) { r.onRequest = nil })
	want := []string{
		"/v2/ns/env/tags/list?n=1000", "/v2/_catalog?n=1000",
		"/v2/ns/env/tags/list?n=1000", "/v2/_catalog?n=1000",
		"/v2/ns/env/tags/list?n=1000", "/v2/_catalog?n=1000",
	}
	if !slices.Equal(sizes, want) {
		t.Errorf("listing requests = %q, want %q", sizes, want)
	}
}

// A limit over the page size the registry allows is read over several
// requests, following the registry's next links, with nothing skipped or
// repeated.
func TestOCIListingsReadSeveralPages(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	var tags []string
	for i := 1; i <= 7; i++ {
		tag := fmt.Sprintf("t%d", i)
		tags = append(tags, tag)
		mustPut(t, b, "ns/env", tag, bundle(tag))
	}
	repos := []string{"ns/a", "ns/b", "ns/c", "ns/d", "ns/e", "ns/env"}
	for _, repo := range append([]string{"ns-x/a", "other/a"}, repos[:5]...) {
		mustPut(t, b, repo, "v1", bundle(repo))
	}
	b.(*ociRegistry).maxPageSize = 2
	var requests atomic.Int32
	var badSizes atomic.Int32
	reg.set(func(r *testRegistry) {
		r.maxCatalogEntries = 2
		r.onRequest = func(req *http.Request) {
			if strings.HasSuffix(req.URL.Path, "/tags/list") || strings.HasSuffix(req.URL.Path, "/_catalog") {
				requests.Add(1)
				if req.URL.Query().Get("n") != "2" {
					badSizes.Add(1)
				}
			}
		}
	})
	for _, limit := range []int{3, 5, 0} {
		requests.Store(0)
		got := listAll(t, limit, func(p Page) ([]string, string, error) {
			return b.ListRepositories(ctx, "ns", p)
		})
		if !slices.Equal(got, repos) {
			t.Errorf("ListRepositories limit %d: listed %q, want %q", limit, got, repos)
		}
		gotTags := listAll(t, limit, func(p Page) ([]string, string, error) {
			page, next, err := b.ListTags(ctx, "ns/env", p)
			var names []string
			for _, info := range page {
				names = append(names, info.Name)
			}
			return names, next, err
		})
		if !slices.Equal(gotTags, tags) {
			t.Errorf("ListTags limit %d: listed %q, want %q", limit, gotTags, tags)
		}
		if n := requests.Load(); n <= 2 {
			t.Errorf("limit %d: %d listing requests; a page was not read over several", limit, n)
		}
	}
	reg.set(func(r *testRegistry) { r.onRequest = nil })
	if n := badSizes.Load(); n != 0 {
		t.Errorf("%d listing requests asked for a page size other than 2", n)
	}
}

// A name the registry would refuse is refused before any request, so a Put
// with a bad tag stores no blobs.
func TestOCIInvalidNamesMakeNoRequest(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	b.Put(ctx, "env", "bad/tag", bundle("a"), io.Discard)
	b.Put(ctx, "Env", "v1", bundle("a"), io.Discard)
	b.Stat(ctx, Ref{Repository: "env", Tag: "bad tag"})
	b.Delete(ctx, "env name", "sha256:"+sha256Hex(nil))
	b.ListTags(ctx, "Env", Page{})
	b.ListRepositories(ctx, "Ns", Page{})
	b.Put(ctx, "env", "v1", Bundle{Lock: make([]byte, limits.Defaults().LockBytes+1)}, io.Discard)
	if got := reg.requestLog(); len(got) != 0 {
		t.Errorf("requests made: %q", got)
	}
}

// Stat and GetManifest do not fetch pixi.lock.
func TestOCICheapInspect(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	a := bundle("a")
	mustPut(t, b, "env", "v1", a)
	ref := Ref{Repository: "env", Tag: "v1"}
	blob := func(data []byte) string { return "GET /v2/env/blobs/" + digest.FromBytes(data).String() }

	reg.resetLog()
	if _, err := b.Stat(ctx, ref); err != nil {
		t.Fatal(err)
	}
	for _, req := range reg.requestLog() {
		if strings.Contains(req, "/blobs/") {
			t.Errorf("Stat fetched a blob: %s", req)
		}
	}

	reg.resetLog()
	if _, _, err := b.GetManifest(ctx, ref); err != nil {
		t.Fatal(err)
	}
	log := reg.requestLog()
	if slices.Contains(log, blob(a.Lock)) {
		t.Error("GetManifest fetched pixi.lock")
	}
	if !slices.Contains(log, blob(a.Manifest)) {
		t.Errorf("GetManifest did not fetch pixi.toml; requests %q", log)
	}

	reg.resetLog()
	mustGet(t, b, ref)
	if !slices.Contains(reg.requestLog(), blob(a.Lock)) {
		t.Error("the request log does not show blob fetches, so the checks above prove nothing")
	}
}

// Delete is one DELETE of the manifest by digest; the tag delete is never
// used.
func TestOCIDeleteIsByDigest(t *testing.T) {
	reg := newTestRegistry(t)
	b := reg.open("", "")
	obj := mustPut(t, b, "env", "v1", bundle("a"))
	reg.resetLog()
	if err := b.Delete(context.Background(), "env", obj.ID); err != nil {
		t.Fatal(err)
	}
	if got, want := reg.requestLog(), []string{"DELETE /v2/env/manifests/" + obj.ID}; !slices.Equal(got, want) {
		t.Errorf("requests = %q, want %q", got, want)
	}
}

// Some registries (Quay) refuse to serve the empty blob, so an empty file
// is read without fetching it.
func TestOCIEmptyFiles(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	reg.set(func(r *testRegistry) { r.refuseEmptyBlob = true })
	empty := Bundle{Manifest: bundle("a").Manifest, Lock: []byte{}}
	mustPut(t, b, "env", "v1", empty)
	got, _ := mustGet(t, b, Ref{Repository: "env", Tag: "v1"})
	if !bytes.Equal(got.Manifest, empty.Manifest) || len(got.Lock) != 0 {
		t.Errorf("Get = %q, %q", got.Manifest, got.Lock)
	}

	reg.pushManifest("assets", oci.MediaTypePixiConfig,
		testLayer{oci.MediaTypePixiToml, "pixi.toml", empty.Manifest},
		testLayer{oci.MediaTypePixiLock, "pixi.lock", bundle("a").Lock},
		testLayer{oci.MediaTypeNebiAsset, "pkg/__init__.py", nil})
	dir := t.TempDir()
	if err := b.(AssetFetcher).WriteAssets(ctx, Ref{Repository: "env", Tag: "assets"}, dir); err != nil {
		t.Fatalf("WriteAssets: %v", err)
	}
	if info, err := os.Stat(filepath.Join(dir, "pkg", "__init__.py")); err != nil || info.Size() != 0 {
		t.Errorf("empty asset: %v, %v", info, err)
	}
	if slices.Contains(reg.requestLog(), "GET /v2/env/blobs/"+emptyDigest) {
		t.Error("the empty blob was fetched")
	}
}

func TestOCIPutLogsProgress(t *testing.T) {
	reg := newTestRegistry(t)
	var log bytes.Buffer
	if _, err := reg.open("", "").Put(context.Background(), "env", "v1", bundle("a"), &log); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"pixi.toml", "pixi.lock"} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("progress log does not mention %s:\n%s", want, log.String())
		}
	}
}

// Cancelling the context stops a call that is waiting on the registry,
// and the tag is left as it was.
func TestOCICancelStopsPut(t *testing.T) {
	reg := newTestRegistry(t)
	b := reg.open("", "")
	a := bundle("a")
	waiting := make(chan struct{})
	// The handler holds the upload until the test ends; the server only
	// sees a closed connection once the body is read.
	release := make(chan struct{})
	t.Cleanup(func() { close(release) })
	lockDigest := digest.FromBytes(a.Lock).String()
	reg.set(func(r *testRegistry) {
		r.onRequest = func(req *http.Request) {
			if req.Method == http.MethodPut && req.URL.Query().Get("digest") == lockDigest {
				close(waiting)
				<-release
			}
		}
	})
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, err := b.Put(ctx, "env", "v1", a, io.Discard)
		done <- err
	}()
	select {
	case <-waiting:
	case err := <-done:
		t.Fatalf("Put returned before its upload reached the registry: %v", err)
	}
	cancel()
	select {
	case err := <-done:
		wantErr(t, "Put", err, context.Canceled)
	case <-time.After(10 * time.Second):
		t.Fatal("Put did not stop after the context was cancelled")
	}
	reg.set(func(r *testRegistry) { r.onRequest = nil })
	assertGone(t, b, Ref{Repository: "env", Tag: "v1"})
}

func TestOCINoSecretLeaks(t *testing.T) {
	ctx := context.Background()
	const secret = "s3cr3t-registry-token-7f3a"
	for _, bearer := range []bool{false, true} {
		// The registry accepts only another secret, so every call fails
		// with the secret in play.
		reg := newTestRegistry(t)
		obj := mustPut(t, reg.open("", ""), "env", "v1", bundle("a"))
		reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "other", bearer })
		var log bytes.Buffer
		b := reg.open("u", secret)
		ref := Ref{Repository: "env", Tag: "v1"}
		var errs []error
		_, err := b.Put(ctx, "env", "v2", bundle("b"), &log)
		errs = append(errs, err, b.Check(ctx), b.Delete(ctx, "env", obj.ID))
		_, err = b.Stat(ctx, ref)
		errs = append(errs, err)
		_, _, err = b.Get(ctx, ref)
		errs = append(errs, err)
		_, _, err = b.GetManifest(ctx, ref)
		errs = append(errs, err)
		_, _, err = b.ListRepositories(ctx, "", Page{})
		errs = append(errs, err)
		_, _, err = b.ListTags(ctx, "env", Page{})
		errs = append(errs, err)
		errs = append(errs, b.(AssetFetcher).WriteAssets(ctx, ref, t.TempDir()))

		// The same secret, accepted but without push rights.
		reg.set(func(r *testRegistry) { r.pass, r.readOnly = secret, true })
		_, err = b.Put(ctx, "env", "v2", bundle("b"), &log)
		errs = append(errs, err, b.Delete(ctx, "env", obj.ID))

		for i, err := range errs {
			if err == nil {
				t.Errorf("bearer %v: call %d returned no error", bearer, i)
				continue
			}
			if text := fmt.Sprintf("%v %+v", err, err); strings.Contains(text, secret) {
				t.Errorf("bearer %v: error contains the secret: %s", bearer, text)
			}
		}
		if strings.Contains(log.String(), secret) {
			t.Errorf("bearer %v: progress log contains the secret", bearer)
		}
	}
}

// Bundles published by today's nebi publish are read by the OCI
// implementation, and today's nebi import reads what it stored.
func TestOCICompatibility(t *testing.T) {
	testCompatibility(t, newTestRegistry(t))
}

func TestRealRegistryCompatibility(t *testing.T) {
	testCompatibility(t, newRealTestRegistry(t))
}

func testCompatibility(t *testing.T, reg *testRegistry) {
	ctx := context.Background()
	b := reg.open("", "")
	a := bundle("a")

	t.Run("reads today's publish", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "pixi.toml"), a.Manifest)
		writeFile(t, filepath.Join(dir, "pixi.lock"), a.Lock)
		res, err := oci.PublishPixiOnly(ctx, dir, oci.Registry{Host: reg.host, PlainHTTP: true}, "old/env", "v1")
		if err != nil {
			t.Fatalf("PublishPixiOnly: %v", err)
		}
		got, obj := mustGet(t, b, Ref{Repository: "old/env", Tag: "v1"})
		if !bytes.Equal(got.Manifest, a.Manifest) || !bytes.Equal(got.Lock, a.Lock) {
			t.Error("Get returned other bytes than today's publish stored")
		}
		if obj.ID != res.Digest || obj.ManifestSHA256 != sha256Hex(a.Manifest) || obj.LockSHA256 != sha256Hex(a.Lock) || obj.HasAssets {
			t.Errorf("object = %+v, publish digest %s", obj, res.Digest)
		}
	})

	t.Run("today's import reads it", func(t *testing.T) {
		obj := mustPut(t, b, "new/env", "v1", a)
		dir := t.TempDir()
		peek, err := oci.PullBundle(ctx, reg.host+"/new/env", "v1", oci.PullOptions{PlainHTTP: true})
		if err != nil || peek.Digest != obj.ID || peek.PixiToml != strings.TrimSpace(string(a.Manifest)) {
			t.Fatalf("PullBundle = %+v, %v", peek, err)
		}
		res, err := oci.ExtractBundle(ctx, reg.host+"/new/env", "v1", dir, oci.PullOptions{PlainHTTP: true})
		if err != nil {
			t.Fatalf("ExtractBundle: %v", err)
		}
		if res.Digest != obj.ID || len(res.Assets) != 0 {
			t.Errorf("import result = %+v, want digest %s and no assets", res, obj.ID)
		}
		for name, want := range map[string][]byte{"pixi.toml": a.Manifest, "pixi.lock": a.Lock} {
			got, err := os.ReadFile(filepath.Join(dir, name))
			if err != nil || !bytes.Equal(got, want) {
				t.Errorf("imported %s = %q, %v", name, got, err)
			}
		}
	})
}

func writeFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestOCIWriteAssets(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	fetcher := b.(AssetFetcher)
	a := bundle("a")

	// An older bundle with an asset file, published by today's nebi publish.
	project := t.TempDir()
	writeFile(t, filepath.Join(project, "pixi.toml"), a.Manifest)
	writeFile(t, filepath.Join(project, "pixi.lock"), a.Lock)
	asset := []byte("x,y\n1,2\n")
	writeFile(t, filepath.Join(project, "data", "points.csv"), asset)
	if _, err := oci.Publish(ctx, project, oci.Registry{Host: reg.host, PlainHTTP: true}, "env", "assets"); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	ref := Ref{Repository: "env", Tag: "assets"}

	t.Run("writes the asset files", func(t *testing.T) {
		obj, err := b.Stat(ctx, ref)
		if err != nil || !obj.HasAssets {
			t.Fatalf("Stat = %+v, %v; want HasAssets", obj, err)
		}
		dir := t.TempDir()
		if err := fetcher.WriteAssets(ctx, ref, dir); err != nil {
			t.Fatalf("WriteAssets: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "data", "points.csv"))
		if err != nil || !bytes.Equal(got, asset) {
			t.Errorf("asset = %q, %v", got, err)
		}
		for _, core := range []string{"pixi.toml", "pixi.lock"} {
			if _, err := os.Stat(filepath.Join(dir, core)); !os.IsNotExist(err) {
				t.Errorf("WriteAssets wrote %s", core)
			}
		}
	})

	t.Run("by ID", func(t *testing.T) {
		obj, err := b.Stat(ctx, ref)
		if err != nil {
			t.Fatal(err)
		}
		dir := t.TempDir()
		if err := fetcher.WriteAssets(ctx, Ref{Repository: "env", ID: obj.ID}, dir); err != nil {
			t.Fatalf("WriteAssets: %v", err)
		}
		if _, err := os.Stat(filepath.Join(dir, "data", "points.csv")); err != nil {
			t.Error(err)
		}
	})

	t.Run("a bundle without assets writes nothing", func(t *testing.T) {
		mustPut(t, b, "env", "plain", a)
		dir := t.TempDir()
		if err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: "plain"}, dir); err != nil {
			t.Fatalf("WriteAssets: %v", err)
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("wrote %d entries", len(entries))
		}
	})

	t.Run("does not overwrite a file", func(t *testing.T) {
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "data", "points.csv"), []byte("mine"))
		if err := fetcher.WriteAssets(ctx, ref, dir); err == nil {
			t.Fatal("WriteAssets over an existing file returned no error")
		}
		if got, _ := os.ReadFile(filepath.Join(dir, "data", "points.csv")); string(got) != "mine" {
			t.Errorf("existing file changed to %q", got)
		}
	})

	t.Run("refuses unsafe paths", func(t *testing.T) {
		toml := testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest}
		lock := testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock}
		deep := strings.Repeat("a/", maxAssetPathDepth) + "f.txt"
		long := strings.Repeat(strings.Repeat("b", 31)+"/", maxAssetPathBytes/32) + "f.txt"
		// ok.txt/inner and OK.TXT/inner need ok.txt to be a directory.
		for i, title := range []string{"../escape.txt", "/abs.txt", "data/../../escape.txt", `dir\file.txt`, "Pixi.toml", "ok.txt", deep, long, "ok.txt/inner", "OK.TXT/inner"} {
			tag := fmt.Sprintf("unsafe%d", i)
			// The safe title is paired with an unsafe one, so nothing at
			// all may be written.
			reg.pushManifest(tag, oci.MediaTypePixiConfig, toml, lock,
				testLayer{oci.MediaTypeNebiAsset, "ok.txt", []byte("ok")},
				testLayer{oci.MediaTypeNebiAsset, title, []byte("bad")})
			parent := t.TempDir()
			dir := filepath.Join(parent, "project")
			if err := os.Mkdir(dir, 0o755); err != nil {
				t.Fatal(err)
			}
			err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: tag}, dir)
			wantErr(t, "WriteAssets with title "+title, err, ErrNotNebiBundle)
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("title %q: wrote into the project", title)
			}
			if entries, _ := os.ReadDir(parent); len(entries) != 1 {
				t.Errorf("title %q: wrote next to the project", title)
			}
		}
	})

	t.Run("the deepest path allowed", func(t *testing.T) {
		toml := testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest}
		lock := testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock}
		title := strings.Repeat("a/", maxAssetPathDepth-1) + "f.txt"
		reg.pushManifest("deepest", oci.MediaTypePixiConfig, toml, lock,
			testLayer{oci.MediaTypeNebiAsset, title, []byte("deep")},
			testLayer{oci.MediaTypeNebiAsset, strings.Repeat("a/", maxAssetPathDepth/2) + "g.txt", nil})
		dir := t.TempDir()
		if err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: "deepest"}, dir); err != nil {
			t.Fatalf("WriteAssets: %v", err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(title))); err != nil || string(got) != "deep" {
			t.Errorf("asset = %q, %v", got, err)
		}
	})

	t.Run("invalid asset descriptor", func(t *testing.T) {
		for i, d := range []struct {
			digest string
			size   int64
		}{
			{"md5:d41d8cd98f00b204e9800998ecf8427e", 3},
			{"nocolon", 3},
			{"sha512:abc", 3},
			{digest.FromString("x").String(), -1},
		} {
			body, _ := json.Marshal(ocispec.Manifest{
				Versioned: specs.Versioned{SchemaVersion: 2},
				MediaType: ocispec.MediaTypeImageManifest,
				Config:    descriptor(oci.MediaTypePixiConfig, []byte("{}"), ""),
				Layers: []ocispec.Descriptor{
					descriptor(oci.MediaTypePixiToml, a.Manifest, "pixi.toml"),
					descriptor(oci.MediaTypePixiLock, a.Lock, "pixi.lock"),
					{
						MediaType:   oci.MediaTypeNebiAsset,
						Digest:      digest.Digest(d.digest),
						Size:        d.size,
						Annotations: map[string]string{ocispec.AnnotationTitle: "x.txt"},
					},
				},
			})
			tag := fmt.Sprintf("baddesc%d", i)
			reg.set(func(r *testRegistry) {
				r.manifests[tag] = fakeManifest{ocispec.MediaTypeImageManifest, body, digest.FromBytes(body).String()}
			})
			reg.resetLog()
			dir := t.TempDir()
			err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: tag}, dir)
			wantErr(t, "WriteAssets with digest "+d.digest, err, ErrNotNebiBundle)
			_, err = b.Stat(ctx, Ref{Repository: "env", Tag: tag})
			wantErr(t, "Stat with digest "+d.digest, err, ErrNotNebiBundle)
			for _, req := range reg.requestLog() {
				if strings.Contains(req, "/blobs/") {
					t.Errorf("digest %s: fetched a blob: %s", d.digest, req)
				}
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("digest %s: wrote %d entries", d.digest, len(entries))
			}
		}
	})

	t.Run("corrupt asset", func(t *testing.T) {
		reg.set(func(r *testRegistry) { r.corrupt[digest.FromBytes(asset).String()] = true })
		defer reg.set(func(r *testRegistry) { delete(r.corrupt, digest.FromBytes(asset).String()) })
		dir := t.TempDir()
		err := fetcher.WriteAssets(ctx, ref, dir)
		wantErr(t, "WriteAssets", err, ErrBundleCorrupt)
		if _, err := os.Stat(filepath.Join(dir, "data", "points.csv")); !os.IsNotExist(err) {
			t.Error("a corrupt asset was left on disk")
		}
	})

	t.Run("over the size cap", func(t *testing.T) {
		// A manifest can declare any size. The assets of this one add up to
		// more than the cap, so nothing is fetched or written.
		big := func(title string) ocispec.Descriptor {
			return ocispec.Descriptor{
				MediaType:   oci.MediaTypeNebiAsset,
				Digest:      digest.FromString(title),
				Size:        maxAssetBytes/2 + 1,
				Annotations: map[string]string{ocispec.AnnotationTitle: title},
			}
		}
		body, _ := json.Marshal(ocispec.Manifest{
			Versioned: specs.Versioned{SchemaVersion: 2},
			MediaType: ocispec.MediaTypeImageManifest,
			Config:    descriptor(oci.MediaTypePixiConfig, []byte("{}"), ""),
			Layers: []ocispec.Descriptor{
				descriptor(oci.MediaTypePixiToml, a.Manifest, "pixi.toml"),
				descriptor(oci.MediaTypePixiLock, a.Lock, "pixi.lock"),
				big("one.bin"), big("two.bin"),
			},
		})
		reg.set(func(r *testRegistry) {
			r.manifests["huge"] = fakeManifest{ocispec.MediaTypeImageManifest, body, digest.FromBytes(body).String()}
		})
		reg.resetLog()
		dir := t.TempDir()
		err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: "huge"}, dir)
		wantErr(t, "WriteAssets", err, ErrBundleTooLarge)
		for _, req := range reg.requestLog() {
			if strings.Contains(req, "/blobs/") {
				t.Errorf("fetched a blob: %s", req)
			}
		}
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("wrote %d entries", len(entries))
		}
	})

	t.Run("a failure leaves nothing behind", func(t *testing.T) {
		toml := testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest}
		lock := testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock}
		bad := []byte("corrupt in transit")
		reg.pushManifest("partial", oci.MediaTypePixiConfig, toml, lock,
			testLayer{oci.MediaTypeNebiAsset, "keep/one.txt", []byte("one")},
			testLayer{oci.MediaTypeNebiAsset, "new/sub/two.txt", []byte("two")},
			testLayer{oci.MediaTypeNebiAsset, "z/three.txt", bad})
		reg.set(func(r *testRegistry) { r.corrupt[digest.FromBytes(bad).String()] = true })
		defer reg.set(func(r *testRegistry) { delete(r.corrupt, digest.FromBytes(bad).String()) })
		dir := t.TempDir()
		// A directory that was there before stays, even empty.
		if err := os.Mkdir(filepath.Join(dir, "keep"), 0o755); err != nil {
			t.Fatal(err)
		}
		err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: "partial"}, dir)
		wantErr(t, "WriteAssets", err, ErrBundleCorrupt)
		var left []string
		filepath.WalkDir(dir, func(p string, _ os.DirEntry, _ error) error {
			if rel, _ := filepath.Rel(dir, p); rel != "." {
				left = append(left, filepath.ToSlash(rel))
			}
			return nil
		})
		if !slices.Equal(left, []string{"keep"}) {
			t.Errorf("left behind %q, want only the directory that was there", left)
		}
	})

	// The assets are fetched in parallel, as today's import does: each
	// fetch here waits until another one is in flight, and gives up after
	// a few seconds when none comes.
	t.Run("fetches in parallel", func(t *testing.T) {
		toml := testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest}
		lock := testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock}
		blobs := map[string]bool{}
		layers := []testLayer{toml, lock}
		for i := 1; i <= 4; i++ {
			data := []byte(fmt.Sprintf("asset %d", i))
			blobs["/v2/env/blobs/"+digest.FromBytes(data).String()] = true
			layers = append(layers, testLayer{oci.MediaTypeNebiAsset, fmt.Sprintf("p/%d.txt", i), data})
		}
		reg.pushManifest("parallel", oci.MediaTypePixiConfig, layers...)
		var inFlight, most atomic.Int32
		overlapped := make(chan struct{})
		var once sync.Once
		reg.set(func(r *testRegistry) {
			r.onRequest = func(req *http.Request) {
				if req.Method != http.MethodGet || !blobs[req.URL.Path] {
					return
				}
				n := inFlight.Add(1)
				defer inFlight.Add(-1)
				for {
					if m := most.Load(); n <= m || most.CompareAndSwap(m, n) {
						break
					}
				}
				if n >= 2 {
					once.Do(func() { close(overlapped) })
				}
				select {
				case <-overlapped:
				case <-time.After(5 * time.Second):
				}
			}
		})
		defer reg.set(func(r *testRegistry) { r.onRequest = nil })
		dir := t.TempDir()
		if err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: "parallel"}, dir); err != nil {
			t.Fatalf("WriteAssets: %v", err)
		}
		if n := most.Load(); n < 2 {
			t.Errorf("at most %d asset fetch in flight, want several", n)
		}
		for i := 1; i <= 4; i++ {
			got, err := os.ReadFile(filepath.Join(dir, "p", fmt.Sprintf("%d.txt", i)))
			if err != nil || string(got) != fmt.Sprintf("asset %d", i) {
				t.Errorf("asset %d = %q, %v", i, got, err)
			}
		}
	})

	t.Run("missing reference", func(t *testing.T) {
		err := fetcher.WriteAssets(ctx, Ref{Repository: "env", Tag: "missing"}, t.TempDir())
		wantErr(t, "WriteAssets", err, ErrReferenceNotFound)
	})

	t.Run("cancelled", func(t *testing.T) {
		cancelled, cancel := context.WithCancel(ctx)
		cancel()
		wantErr(t, "WriteAssets", fetcher.WriteAssets(cancelled, ref, t.TempDir()), context.Canceled)
	})

	// Empty assets make no request, so only WriteAssets itself can notice
	// a cancellation that comes after the manifest is read.
	t.Run("cancelled after the manifest is read", func(t *testing.T) {
		toml := testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest}
		lock := testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock}
		for _, title := range []string{"d/e/empty.txt", "empty.txt"} {
			reg.pushManifest("empty", oci.MediaTypePixiConfig, toml, lock,
				testLayer{oci.MediaTypeNebiAsset, title, nil})
			late := &lateCancel{Context: ctx}
			reg.set(func(r *testRegistry) {
				r.onRequest = func(req *http.Request) {
					if strings.Contains(req.URL.Path, "/manifests/") {
						late.cancelled.Store(true)
					}
				}
			})
			dir := t.TempDir()
			err := fetcher.WriteAssets(late, Ref{Repository: "env", Tag: "empty"}, dir)
			reg.set(func(r *testRegistry) { r.onRequest = nil })
			wantErr(t, "WriteAssets of "+title, err, context.Canceled)
			if entries, _ := os.ReadDir(dir); len(entries) != 0 {
				t.Errorf("%s: left %d entries", title, len(entries))
			}
		}
	})

	// A cancelled call does not go on to the next asset. The file in the
	// way shows it: writing the asset would fail on it with another error.
	t.Run("cancelled before an asset is written", func(t *testing.T) {
		reg.pushManifest("empty", oci.MediaTypePixiConfig,
			testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest},
			testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock},
			testLayer{oci.MediaTypeNebiAsset, "empty.txt", nil})
		late := &lateCancel{Context: ctx}
		reg.set(func(r *testRegistry) {
			r.onRequest = func(req *http.Request) {
				if strings.Contains(req.URL.Path, "/manifests/") {
					late.cancelled.Store(true)
				}
			}
		})
		defer reg.set(func(r *testRegistry) { r.onRequest = nil })
		dir := t.TempDir()
		writeFile(t, filepath.Join(dir, "empty.txt"), []byte("mine"))
		err := fetcher.WriteAssets(late, Ref{Repository: "env", Tag: "empty"}, dir)
		wantErr(t, "WriteAssets", err, context.Canceled)
		if errors.Is(err, fs.ErrExist) {
			t.Errorf("WriteAssets went on to write the asset: %v", err)
		}
		if got, err := os.ReadFile(filepath.Join(dir, "empty.txt")); err != nil || string(got) != "mine" {
			t.Errorf("the file that was there = %q, %v", got, err)
		}
	})
}

// A host that redirects GET /v2/ to another path is not answering as an OCI
// registry, whatever that path answers and whether or not credentials were
// given: a login page's 401 or 403 is not a registry refusing them, and its
// 200 is not a registry accepting them.
func TestOCICheckRedirect(t *testing.T) {
	ctx := context.Background()
	serve := func(handler http.HandlerFunc) string {
		srv := httptest.NewServer(handler)
		t.Cleanup(srv.Close)
		return srv.URL
	}
	check := func(t *testing.T, base string, creds bool) error {
		t.Helper()
		cfg := RegistryConfig{Kind: KindOCI, Host: strings.TrimPrefix(base, "http://"), PlainHTTP: true}
		if creds {
			cfg.Username, cfg.Secret = "u", "s3cr3t"
		}
		b, err := newOCIRegistry(cfg, &http.Client{})
		if err != nil {
			t.Fatal(err)
		}
		return b.Check(ctx)
	}
	both := func(t *testing.T, base string, want error) {
		t.Helper()
		for _, creds := range []bool{false, true} {
			err := check(t, base, creds)
			if want == nil && err != nil {
				t.Errorf("credentials %v: Check: %v", creds, err)
			}
			if want != nil {
				wantErr(t, fmt.Sprintf("Check (credentials %v)", creds), err, want)
			}
		}
	}

	for _, page := range []struct {
		name      string
		status    int
		challenge string
	}{
		{"401", http.StatusUnauthorized, ""},
		{"401 asking for basic auth", http.StatusUnauthorized, `Basic realm="login"`},
		{"403", http.StatusForbidden, ""},
		{"200", http.StatusOK, ""},
	} {
		t.Run("to a login page answering "+page.name, func(t *testing.T) {
			base := serve(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/v2/" {
					http.Redirect(w, req, "/login", http.StatusFound)
					return
				}
				if page.challenge != "" {
					w.Header().Set("WWW-Authenticate", page.challenge)
				}
				w.WriteHeader(page.status)
				fmt.Fprint(w, "<html>sign in</html>")
			})
			both(t, base, ErrUnreachable)
		})
	}

	// Where the page is and what it answers makes no difference, as long
	// as it is not /v2/: a path that only starts like it, a page on another
	// host, an error page.
	for _, page := range []struct {
		name   string
		to     string
		status int
	}{
		{"a page answering 400", "/maintenance", http.StatusBadRequest},
		{"a page answering 404", "/gone", http.StatusNotFound},
		{"a page answering 500", "/error", http.StatusInternalServerError},
		{"a path under /v2/", "/v2/login", http.StatusOK},
		{"a path that starts with /v2", "/v2x", http.StatusOK},
	} {
		t.Run("to "+page.name, func(t *testing.T) {
			base := serve(func(w http.ResponseWriter, req *http.Request) {
				if req.URL.Path == "/v2/" {
					http.Redirect(w, req, page.to, http.StatusFound)
					return
				}
				w.WriteHeader(page.status)
			})
			both(t, base, ErrUnreachable)
		})
	}
	t.Run("to a page on another host", func(t *testing.T) {
		other := serve(func(w http.ResponseWriter, req *http.Request) {})
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, other+"/welcome", http.StatusFound)
		})
		both(t, base, ErrUnreachable)
	})
	// A loop is given up on after 10 redirects, by Check and by every
	// other call, with the client NewRegistry uses too.
	t.Run("in a loop", func(t *testing.T) {
		var requests atomic.Int64
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			requests.Add(1)
			http.Redirect(w, req, req.URL.Path+"?again", http.StatusFound)
		})
		// A deadline, so that a loop that is followed for ever fails the
		// test instead of hanging it.
		ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		cfg := RegistryConfig{Kind: KindOCI, Host: strings.TrimPrefix(base, "http://"), PlainHTTP: true}
		plain, err := newOCIRegistry(cfg, &http.Client{})
		if err != nil {
			t.Fatal(err)
		}
		cfg.Username, cfg.Secret = "u", "s3cr3t"
		withCredentials, err := NewRegistry(cfg)
		if err != nil {
			t.Fatal(err)
		}
		wantErr(t, "Check", plain.Check(ctx), ErrUnreachable)
		wantErr(t, "Check with credentials", withCredentials.Check(ctx), ErrUnreachable)
		_, err = plain.Stat(ctx, Ref{Repository: "env", Tag: "v1"})
		wantErr(t, "Stat", err, ErrUnreachable)
		if ctx.Err() != nil {
			t.Fatal("the loop was followed until the deadline")
		}
		// 11 requests for each call: the first and 10 redirects.
		if n := requests.Load(); n > 3*(maxRedirects+1) {
			t.Fatalf("the loop was followed for %d requests", n)
		}
	})
	// /v2 without the slash is the registry's own path too: what it
	// answers counts as /v2/ answering it would.
	t.Run("to /v2 without the slash, which asks for credentials", func(t *testing.T) {
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			switch user, pass, _ := req.BasicAuth(); {
			case req.URL.Path == "/v2/":
				http.Redirect(w, req, "/v2", http.StatusMovedPermanently)
			case user != "u" || pass != "s3cr3t":
				w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
				w.WriteHeader(http.StatusUnauthorized)
			}
		})
		both(t, base, nil)
		cfg := RegistryConfig{Kind: KindOCI, Host: strings.TrimPrefix(base, "http://"), PlainHTTP: true, Username: "u", Secret: "wrong"}
		b, err := newOCIRegistry(cfg, &http.Client{})
		if err != nil {
			t.Fatal(err)
		}
		wantErr(t, "Check with refused credentials", b.Check(ctx), ErrAuthFailed)
	})
	t.Run("to /v2 without the slash, which answers 400", func(t *testing.T) {
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/v2/" {
				http.Redirect(w, req, "/v2", http.StatusMovedPermanently)
				return
			}
			w.WriteHeader(http.StatusBadRequest)
		})
		both(t, base, ErrUnreachable)
	})
	// The credentials are for the host that was saved. A host that /v2/ is
	// redirected to is not sent them, so one that asks for them refuses.
	t.Run("to /v2/ on another host, which asks for credentials", func(t *testing.T) {
		var mu sync.Mutex
		sawCredentials := false
		other := serve(func(w http.ResponseWriter, req *http.Request) {
			if _, _, ok := req.BasicAuth(); ok {
				mu.Lock()
				sawCredentials = true
				mu.Unlock()
			}
			w.Header().Set("WWW-Authenticate", `Basic realm="registry"`)
			w.WriteHeader(http.StatusUnauthorized)
		})
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, other+req.URL.Path, http.StatusTemporaryRedirect)
		})
		wantErr(t, "Check with credentials", check(t, base, true), ErrAuthFailed)
		if err := check(t, base, false); err != nil {
			t.Errorf("Check without credentials: %v", err)
		}
		mu.Lock()
		defer mu.Unlock()
		if sawCredentials {
			t.Error("the credentials were sent to the host /v2/ was redirected to")
		}
	})

	// The registry may be served from another host, as long as it is
	// still /v2/ there.
	t.Run("to /v2/ on another host", func(t *testing.T) {
		other := serve(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path != "/v2/" {
				http.NotFound(w, req)
			}
		})
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			http.Redirect(w, req, other+req.URL.Path, http.StatusTemporaryRedirect)
		})
		both(t, base, nil)
	})
	t.Run("to /v2 without the slash", func(t *testing.T) {
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			if req.URL.Path == "/v2/" {
				http.Redirect(w, req, "/v2", http.StatusMovedPermanently)
			}
		})
		both(t, base, nil)
	})
	// The path rule is about where /v2/ ends up, not about the token
	// server, whose path is its own.
	t.Run("token server on another path", func(t *testing.T) {
		reg := newTestRegistry(t)
		reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "u", "right", true })
		if err := reg.open("u", "right").Check(ctx); err != nil {
			t.Errorf("Check with accepted credentials: %v", err)
		}
		wantErr(t, "Check with refused credentials", reg.open("u", "wrong").Check(ctx), ErrAuthFailed)
	})
	// A login page that asks for registry credentials, and a registry that
	// then answers at /v2/ itself: the answer that counts is the last one.
	t.Run("redirected only without credentials", func(t *testing.T) {
		base := serve(func(w http.ResponseWriter, req *http.Request) {
			_, _, authed := req.BasicAuth()
			switch {
			case req.URL.Path == "/v2/" && !authed:
				http.Redirect(w, req, "/login", http.StatusFound)
			case req.URL.Path == "/login":
				w.Header().Set("WWW-Authenticate", `Basic realm="login"`)
				w.WriteHeader(http.StatusUnauthorized)
			}
		})
		if err := check(t, base, true); err != nil {
			t.Errorf("Check: %v", err)
		}
	})
}

// A name from a manifest is quoted and cut short in an error: it can hold
// control characters, and be megabytes long.
func TestOCIErrorsQuoteManifestNames(t *testing.T) {
	hostile := "\x1b[2J" + strings.Repeat("x", 1<<20)
	a := bundle("a")
	toml := descriptor(mediaTypePixiToml, a.Manifest, "pixi.toml")
	lock := descriptor(mediaTypePixiLock, a.Lock, "pixi.lock")
	config := descriptor(mediaTypePixiConfig, []byte("{}"), "")
	manifest := func(config ocispec.Descriptor, layers ...ocispec.Descriptor) error {
		_, err := classify(ocispec.Manifest{Config: config, Layers: layers})
		return err
	}
	for what, err := range map[string]error{
		"config media type": manifest(ocispec.Descriptor{MediaType: hostile}),
		"layer media type":  manifest(config, toml, lock, ocispec.Descriptor{MediaType: hostile}),
		"pixi layer title":  manifest(config, descriptor(mediaTypePixiToml, a.Manifest, hostile), lock),
		"asset title": manifest(config, toml, lock, ocispec.Descriptor{
			MediaType: mediaTypeNebiAsset, Digest: "nocolon", Annotations: map[string]string{ocispec.AnnotationTitle: hostile},
		}),
		"unsafe path":     validateAssetPaths([]string{hostile}),
		"colliding paths": validateAssetPaths([]string{"data/" + strings.Repeat("x", 900), "DATA/" + strings.Repeat("x", 900)}),
		"file and directory": validateAssetPaths([]string{
			"data/" + strings.Repeat("x", 900), "data/" + strings.Repeat("x", 900) + "/f",
		}),
	} {
		if err == nil {
			t.Errorf("%s: no error", what)
			continue
		}
		msg := err.Error()
		if strings.ContainsRune(msg, '\x1b') {
			t.Errorf("%s: the error holds a raw control character", what)
		}
		if len(msg) > 4*maxQuotedBytes {
			t.Errorf("%s: the error is %d bytes long", what, len(msg))
		}
	}
}

// lateCancel reports itself cancelled once cancelled is set. Its Done
// channel never closes, so a request in flight is not cut short.
type lateCancel struct {
	context.Context
	cancelled atomic.Bool
}

func (c *lateCancel) Err() error {
	if c.cancelled.Load() {
		return context.Canceled
	}
	return c.Context.Err()
}

func TestMakeDirs(t *testing.T) {
	newRoot := func(t *testing.T) *os.Root {
		root, err := os.OpenRoot(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { root.Close() })
		return root
	}

	t.Run("cancelled", func(t *testing.T) {
		root := newRoot(t)
		cancelled, cancel := context.WithCancel(context.Background())
		cancel()
		var made []string
		err := makeDirs(cancelled, root, []string{"a/b/f.txt"}, &made)
		wantErr(t, "makeDirs", err, context.Canceled)
		if entries, _ := os.ReadDir(root.Name()); len(made) != 0 || len(entries) != 0 {
			t.Errorf("made %q", made)
		}
	})

	// The walk does not rely on validateAssetPaths to end.
	t.Run("an unchecked absolute path", func(t *testing.T) {
		root := newRoot(t)
		var made []string
		_ = makeDirs(context.Background(), root, []string{"/abs.txt", "//x/y.txt"}, &made)
		if entries, _ := os.ReadDir(root.Name()); len(made) != 0 || len(entries) != 0 {
			t.Errorf("made %q", made)
		}
	})

	t.Run("makes each directory once, parents first", func(t *testing.T) {
		root := newRoot(t)
		if err := os.Mkdir(filepath.Join(root.Name(), "s"), 0o755); err != nil {
			t.Fatal(err)
		}
		var made []string
		paths := []string{"s/x/f", "s/y/g", "s/x/h", "s-t/f", "s/x/z/k", "top.txt", "s/x/z/k2"}
		if err := makeDirs(context.Background(), root, paths, &made); err != nil {
			t.Fatal(err)
		}
		// "s" was there already.
		want := []string{"s-t", filepath.Join("s", "x"), filepath.Join("s", "x", "z"), filepath.Join("s", "y")}
		if !slices.Equal(made, want) {
			t.Errorf("made %q, want %q", made, want)
		}
		for _, d := range want {
			if fi, err := os.Stat(filepath.Join(root.Name(), d)); err != nil || !fi.IsDir() {
				t.Errorf("%s: %v", d, err)
			}
		}
	})

	t.Run("a file in the way", func(t *testing.T) {
		root := newRoot(t)
		writeFile(t, filepath.Join(root.Name(), "f"), nil)
		var made []string
		if err := makeDirs(context.Background(), root, []string{"f/g.txt"}, &made); err == nil {
			t.Error("makeDirs through a file returned no error")
		}
	})
}

// A blob the manifest lists but the registry does not have is a damaged
// bundle, not a missing reference: the tag was found.
func TestOCIMissingBlob(t *testing.T) {
	ctx := context.Background()
	reg := newTestRegistry(t)
	b := reg.open("", "")
	a := bundle("a")
	ref := Ref{Repository: "env", Tag: "v1"}
	mustPut(t, b, "env", "v1", a)
	missing := func(data []byte) func() {
		d := digest.FromBytes(data).String()
		reg.set(func(r *testRegistry) { r.missingBlobs[d] = true })
		return func() { reg.set(func(r *testRegistry) { delete(r.missingBlobs, d) }) }
	}
	wantCorrupt := func(what string, err error) {
		t.Helper()
		wantErr(t, what, err, ErrBundleCorrupt)
		if errors.Is(err, ErrReferenceNotFound) {
			t.Errorf("%s: a missing blob is reported as a missing reference: %v", what, err)
		}
	}

	t.Run("Get without the lock", func(t *testing.T) {
		defer missing(a.Lock)()
		got, _, err := b.Get(ctx, ref)
		wantCorrupt("Get", err)
		if got != nil {
			t.Error("Get returned a bundle with its error")
		}
		if _, err := b.Stat(ctx, ref); err != nil {
			t.Errorf("Stat: %v", err)
		}
	})
	t.Run("GetManifest without the manifest", func(t *testing.T) {
		defer missing(a.Manifest)()
		_, _, err := b.GetManifest(ctx, ref)
		wantCorrupt("GetManifest", err)
	})
	t.Run("WriteAssets without an asset", func(t *testing.T) {
		asset := []byte("asset")
		reg.pushManifest("assets", oci.MediaTypePixiConfig,
			testLayer{oci.MediaTypePixiToml, "pixi.toml", a.Manifest},
			testLayer{oci.MediaTypePixiLock, "pixi.lock", a.Lock},
			testLayer{oci.MediaTypeNebiAsset, "data/f.txt", asset})
		defer missing(asset)()
		dir := t.TempDir()
		err := b.(AssetFetcher).WriteAssets(ctx, Ref{Repository: "env", Tag: "assets"}, dir)
		wantCorrupt("WriteAssets", err)
		if entries, _ := os.ReadDir(dir); len(entries) != 0 {
			t.Errorf("WriteAssets left %d entries", len(entries))
		}
	})
}
