package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nebari-dev/nebi/internal/limits"
	"github.com/opencontainers/go-digest"
	specs "github.com/opencontainers/image-spec/specs-go"
	ocispec "github.com/opencontainers/image-spec/specs-go/v1"
	"golang.org/x/sync/errgroup"
	"oras.land/oras-go/v2/content"
	"oras.land/oras-go/v2/errdef"
	orasregistry "oras.land/oras-go/v2/registry"
	"oras.land/oras-go/v2/registry/remote"
	"oras.land/oras-go/v2/registry/remote/auth"
	"oras.land/oras-go/v2/registry/remote/errcode"
)

// The bundle format: one OCI image manifest whose config marks a nebi
// bundle and whose layers are pixi.toml and pixi.lock, told apart by media
// type (https://github.com/nebari-dev/nebi/issues/718). Bundles published
// by older clients may also carry asset layers, which are not read: a
// bundle is its pixi.toml and pixi.lock
// (https://github.com/nebari-dev/nebi/issues/719). The values are the ones older releases published with.
const (
	mediaTypePixiConfig = "application/vnd.pixi.config.v1+toml"
	mediaTypePixiToml   = "application/vnd.pixi.toml.v1+toml"
	mediaTypePixiLock   = "application/vnd.pixi.lock.v1+yaml"
	mediaTypeNebiAsset  = "application/vnd.nebi.asset.v1"
)

// resolveConcurrency bounds the parallel requests ListTags makes to find
// each tag's ID.
const resolveConcurrency = 8

// maxListPageSize is the most entries a listing asks a registry for in one
// request. registry:2 (distribution 2.8.2 and later) refuses a catalog
// request for more than its catalog.maxentries, 1000 by default, with 400
// PAGINATION_NUMBER_INVALID. A larger Page.Limit is read over several
// requests.
const maxListPageSize = 1000

// maxManifestBytes caps the manifest read, as oras does by default for
// manifests it is not told the size of. A nebi bundle's manifest is a few
// hundred bytes per layer.
const maxManifestBytes = 4 << 20

// maxQuotedBytes is the most of a name from a manifest that an error
// message quotes.
const maxQuotedBytes = 128

// quoted returns s, a name the registry sent, as it goes in an error
// message: quoted, so that a control character in it does not reach a
// terminal or a log as it is, and cut short, as a manifest can hold a name
// that is megabytes long.
func quoted(s string) string {
	if len(s) > maxQuotedBytes {
		return strconv.Quote(s[:maxQuotedBytes]) + "..."
	}
	return strconv.Quote(s)
}

// errStop ends a paged listing early.
var errStop = errors.New("stop listing")

var (
	errCatalogOrder = errors.New("the catalog is not in lexical order")
	errTagOrder     = errors.New("the tag listing is paged but not in lexical order")
	errTagRepeat    = errors.New("the tag listing repeats a page, as the registry ignores last")
)

// ociRegistry is the Registry for OCI registries. One value is one session:
// its auth client and token cache serve every request made through it.
type ociRegistry struct {
	host      string
	plainHTTP bool
	anonymous bool
	client    *auth.Client
	// harbor is whether the registry is Harbor's, once isHarbor has asked.
	harbor *bool
	// maxPageSize is maxListPageSize; tests lower it to read a page over
	// several requests.
	maxPageSize int
}

func newOCIRegistry(cfg RegistryConfig, client *http.Client) (*ociRegistry, error) {
	if len(cfg.Settings) > 0 {
		return nil, fmt.Errorf("%w: the OCI implementation takes no settings", ErrInvalidConfig)
	}
	// The host is not quoted: a pasted URL can carry a token.
	if !validHost(cfg.Host) {
		return nil, fmt.Errorf("%w: the host is not a valid registry host", ErrInvalidConfig)
	}
	b := &ociRegistry{
		host:        cfg.Host,
		plainHTTP:   cfg.PlainHTTP,
		anonymous:   cfg.Username == "" && cfg.Secret == "",
		client:      &auth.Client{Client: tracing(client), Cache: authCache{auth.NewCache()}},
		maxPageSize: maxListPageSize,
	}
	if !b.anonymous {
		b.client.Credential = auth.StaticCredential(cfg.Host, auth.Credential{Username: cfg.Username, Password: cfg.Secret})
	}
	return b, nil
}

// apiHost is the host the registry's API is at, as oras resolves it:
// registry-1.docker.io for docker.io, and the saved host for any other.
func (b *ociRegistry) apiHost() string {
	return orasregistry.Reference{Registry: b.host}.Host()
}

// pingKey is the context key under which Check passes its pingTrace.
type pingKey struct{}

// pingTrace records where Check's GET /v2/ ended up.
type pingTrace struct {
	// ping is the URL Check asked for.
	ping string
	// inPing is set while the requests seen are that GET and the redirects
	// it is sent on, not a request to a token server.
	inPing bool
	// final is the URL of the last request made for the GET, after
	// redirects.
	final      *url.URL
	challenged bool
}

// tracing returns a copy of client whose requests are recorded in the
// pingTrace of their context, when they have one. The client's own
// redirect handling can't tell it: on success oras returns no response.
//
// It also keeps net/http's limit of 10 redirects. oras' auth.Client wraps
// the client's CheckRedirect in one of its own, and when the client has
// none that one never refuses, so the limit a nil CheckRedirect stands
// for is lost: a host that redirects in a loop would be followed until
// the context ends.
func tracing(client *http.Client) *http.Client {
	c := *client
	c.Transport = traceTransport{client.Transport}
	if c.CheckRedirect == nil {
		c.CheckRedirect = func(_ *http.Request, via []*http.Request) error {
			if len(via) >= maxRedirects {
				return fmt.Errorf("stopped after %d redirects", maxRedirects)
			}
			return nil
		}
	}
	return &c
}

// maxRedirects is the number of redirects net/http follows by default.
const maxRedirects = 10

type traceTransport struct{ base http.RoundTripper }

func (t traceTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	trace, hasTrace := req.Context().Value(pingKey{}).(*pingTrace)
	if hasTrace {
		// A request that follows a redirect carries the response that
		// redirected it. Any other is a new one: the first is the GET
		// itself, and later ones are that GET again, with credentials, or
		// a request to a token server.
		if req.Response == nil {
			if trace.ping == "" {
				trace.ping = req.URL.String()
			}
			trace.inPing = req.URL.String() == trace.ping
		}
		if trace.inPing {
			trace.final = req.URL
		}
	}
	base := t.base
	if base == nil {
		base = http.DefaultTransport
	}
	resp, err := base.RoundTrip(req)
	if err == nil && hasTrace && trace.inPing && resp.StatusCode == http.StatusUnauthorized && hasOCIChallenge(resp.Header.Values("WWW-Authenticate")) {
		trace.challenged = true
	}
	return resp, err
}

// authCache marks the errors of the authentication step (a token server's
// answer, or credentials the registry's scheme can't use), so they are not
// mistaken for an answer from the registry itself.
type authCache struct{ auth.Cache }

func (c authCache) Set(ctx context.Context, registry string, scheme auth.Scheme, key string, fetch func(context.Context) (string, error)) (string, error) {
	token, err := c.Cache.Set(ctx, registry, scheme, key, fetch)
	if err != nil {
		return "", &authError{err}
	}
	return token, nil
}

type authError struct{ err error }

func (e *authError) Error() string { return e.err.Error() }
func (e *authError) Unwrap() error { return e.err }

func (b *ociRegistry) registry() (*remote.Registry, error) {
	reg, err := remote.NewRegistry(b.host)
	if err != nil {
		return nil, err
	}
	reg.PlainHTTP = b.plainHTTP
	reg.Client = b.client
	return reg, nil
}

func (b *ociRegistry) repository(name string) (*remote.Repository, error) {
	repo, err := remote.NewRepository(b.host + "/" + name)
	if err != nil {
		return nil, fmt.Errorf("repository %q: %w", name, err)
	}
	repo.PlainHTTP = b.plainHTTP
	repo.Client = b.client
	return repo, nil
}

// mapError wraps err with the typed error that matches it. A cancelled
// context is reported as such, not as an unreachable store.
func (b *ociRegistry) mapError(ctx context.Context, err error) error {
	if err == nil {
		return nil
	}
	if ctxErr := ctx.Err(); ctxErr != nil {
		if errors.Is(err, ctxErr) {
			return err
		}
		return fmt.Errorf("%w: %w", ctxErr, err)
	}
	var authErr *authError
	var resp *errcode.ErrorResponse
	var urlErr *url.Error
	isResp := errors.As(err, &resp)
	unavailable := isResp && (resp.StatusCode >= http.StatusInternalServerError || resp.StatusCode == http.StatusTooManyRequests)
	switch {
	case errors.As(err, &authErr):
		if errors.As(err, &urlErr) || unavailable {
			return fmt.Errorf("%w: %w", ErrUnreachable, err)
		}
		return fmt.Errorf("%w: %w", ErrAuthFailed, err)
	case isResp && (resp.StatusCode == http.StatusForbidden || hasCode(resp, errcode.ErrorCodeDenied)):
		if b.anonymous {
			// No credentials were sent, so the store needs some: some
			// registries refuse an anonymous client with 403, not 401.
			return fmt.Errorf("%w: %w", ErrAuthFailed, err)
		}
		return fmt.Errorf("%w: %w", ErrDenied, err)
	case isResp && resp.StatusCode == http.StatusUnauthorized:
		if b.tokenLacksScope(ctx, resp) {
			refused := b.credentialsRefused(ctx)
			if ctxErr := ctx.Err(); ctxErr != nil {
				return fmt.Errorf("%w: %w", ctxErr, err)
			}
			if !refused {
				return fmt.Errorf("%w: %w", ErrDenied, err)
			}
		}
		return fmt.Errorf("%w: %w", ErrAuthFailed, err)
	case isResp && resp.StatusCode == http.StatusNotFound, errors.Is(err, errdef.ErrNotFound):
		return fmt.Errorf("%w: %w", ErrReferenceNotFound, err)
	case unavailable, errors.As(err, &urlErr):
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return err
}

// tokenLacksScope reports whether a registry's 401 refused a token that was
// fetched with credentials. Most token servers check the credentials before
// they hand out a token, so such a refusal means the token lacks the scope:
// distribution's token auth answers that with 401 and insufficient_scope,
// not 403. credentialsRefused tells it from wrong credentials.
func (b *ociRegistry) tokenLacksScope(ctx context.Context, resp *errcode.ErrorResponse) bool {
	if b.anonymous || resp.URL == nil {
		return false
	}
	scheme, err := b.client.Cache.GetScheme(ctx, resp.URL.Host)
	return err == nil && scheme == auth.SchemeBearer
}

// credentialsRefused reports whether the registry refuses the credentials
// for a request that needs no scope, GET /v2/. Some token servers (Harbor's)
// hand out an anonymous token for wrong credentials when a scope is asked
// for, and the registry then refuses that token with 401, as it refuses a
// token without the scope. Asked for no scope, the token server refuses the
// credentials itself, or the registry refuses the token. Any other answer,
// such as an unreachable store, is not taken as a refusal.
func (b *ociRegistry) credentialsRefused(ctx context.Context) bool {
	reg, err := b.registry()
	if err != nil {
		return false
	}
	err = reg.Ping(ctx)
	var resp *errcode.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	var authErr *authError
	if errors.As(err, &authErr) {
		// The token server answered: ghcr.io refuses wrong credentials
		// with 403, the others with 401.
		return resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden
	}
	return resp.StatusCode == http.StatusUnauthorized
}

func hasCode(resp *errcode.ErrorResponse, code string) bool {
	for _, e := range resp.Errors {
		if e.Code == code {
			return true
		}
	}
	return false
}

// refused reports whether err is the registry refusing the operation
// itself: a 405, an UNSUPPORTED code, or one of statuses.
func refused(err error, statuses ...int) bool {
	var resp *errcode.ErrorResponse
	if !errors.As(err, &resp) {
		return false
	}
	if resp.StatusCode == http.StatusMethodNotAllowed || hasCode(resp, errcode.ErrorCodeUnsupported) {
		return true
	}
	for _, s := range statuses {
		if resp.StatusCode == s {
			return true
		}
	}
	return false
}

// blobMissing reports whether a blob fetch was answered with 404.
func blobMissing(err error) bool {
	var resp *errcode.ErrorResponse
	return errors.Is(err, errdef.ErrNotFound) || (errors.As(err, &resp) && resp.StatusCode == http.StatusNotFound)
}

// blobError maps an error from fetching a blob the manifest lists. The
// manifest was found, so a blob the registry does not have means the
// stored bundle is damaged, not that the reference is missing.
func (b *ociRegistry) blobError(ctx context.Context, desc ocispec.Descriptor, err error) error {
	if ctx.Err() == nil && blobMissing(err) {
		return fmt.Errorf("%w: the registry has no blob %s", ErrBundleCorrupt, desc.Digest)
	}
	return b.mapError(ctx, err)
}

// fetchError maps an error from reading content that is verified against
// its descriptor. Bytes that don't match are corrupt; a body that ends
// early is a dropped connection.
func (b *ociRegistry) fetchError(ctx context.Context, err error) error {
	switch {
	case ctx.Err() != nil:
	case errors.Is(err, content.ErrMismatchedDigest), errors.Is(err, content.ErrTrailingData):
		return fmt.Errorf("%w: %w", ErrBundleCorrupt, err)
	case errors.Is(err, io.ErrUnexpectedEOF):
		return fmt.Errorf("%w: %w", ErrUnreachable, err)
	}
	return b.mapError(ctx, err)
}

// deleteSupport is the table of known hosts: whether a registry host
// deletes a manifest by digest (DELETE /v2/<repository>/manifests/<digest>).
// There is no safe way to ask a registry without deleting something, so a
// host is listed only once a real test has deleted a manifest there, or
// been refused, and a host that is not listed is Unknown: the first
// unpublish settles it for that saved registry
// (https://github.com/nebari-dev/nebi/issues/718).
//
// Tested with TestHostedRegistry, against an account on each host:
//   - ghcr.io answers a DELETE by digest with 405 Method Not Allowed and
//     the error code UNSUPPORTED, and the manifest stays. A package
//     version is deleted through GitHub's own API or web pages.
//   - quay.io answers 202 Accepted and removes the manifest and every tag
//     that names it; a second DELETE is 404 MANIFEST_UNKNOWN. It asks for
//     the scope pull,push for the request, and its token server answers
//     400 to a scope with the delete action (see deleteManifest).
//   - docker.io (registry-1.docker.io, which docker.io resolves to)
//     answers 202 Accepted and removes the manifest and every tag that
//     names it. A second DELETE of the same digest is 202 too. A tag in a
//     repository that does not exist yet is 404 after the token, and the
//     first push creates the repository, public unless the account's
//     default says otherwise.
//
// Harbor is self-hosted, so it is not listed: its host is each instance's
// own. Harbor v2.16 (demo.goharbor.io) answers 202 Accepted and removes
// the manifest and every tag that names it; a second DELETE is 404. A tag
// in a repository that does not exist yet is 404, as on the hosts above.
//
// The registry:2 image (distribution 2.8.3) is self-hosted, so its answer
// depends on how each instance is set up, not on its host:
//   - With REGISTRY_STORAGE_DELETE_ENABLED=true it answers 202 Accepted and
//     removes the manifest and every tag that names it.
//   - Without it, it answers every manifest DELETE, by digest or by tag,
//     with 405 Method Not Allowed and the error code UNSUPPORTED ("The
//     operation is unsupported.").
//
// distribution v3.0.0, run as a process, answers a DELETE by digest the
// same way, deletes on and off. It differs for a DELETE by tag, which it
// accepts (202) also with deletes off; Delete never sends one.
//
// Which answers mean "not supported" is in refused, which Delete uses: a
// 405, or the error code UNSUPPORTED with any status. Delete returns those
// as ErrDeleteUnsupported. Any other refusal (401, 403, DENIED) is about the
// credentials and is mapped as for every other request.
var deleteSupport = map[string]Support{
	"ghcr.io": Unsupported,
	"quay.io": Supported,
	// Looked up by apiHost, so docker.io is listed as the host it resolves to.
	"registry-1.docker.io": Supported,
}

// Capabilities looks the host up in deleteSupport. Whether a registry lists
// repositories and tags is not known without trying.
func (b *ociRegistry) Capabilities() Capabilities {
	del, ok := deleteSupport[b.apiHost()]
	if !ok {
		del = Unknown
	}
	return Capabilities{Delete: del, Browse: Unknown}
}

// Check makes an authenticated request to the registry's /v2/ endpoint.
// With no credentials there is nothing to accept, so a registry that
// answers is enough: public registries such as ghcr.io refuse an anonymous
// /v2/ request but serve public repositories. /v2/ needs no rights in any
// repository, so a refusal of credentials there is ErrAuthFailed, never
// ErrDenied.
//
// The answer has to come from /v2/. A host that redirects the request to
// another path, such as a login page, is not answering as an OCI registry,
// and is ErrUnreachable whatever that page answers, with or without
// credentials: its 401 is not a registry refusing them, and its 200 is not
// one accepting them. A redirect to /v2/ on another host is followed.
func (b *ociRegistry) Check(ctx context.Context) error {
	reg, err := b.registry()
	if err != nil {
		return err
	}
	trace := &pingTrace{}
	pingErr := reg.Ping(context.WithValue(ctx, pingKey{}, trace))
	if final := trace.final; ctx.Err() == nil && final != nil && final.Path != "/v2/" && final.Path != "/v2" {
		// The URL is not quoted: a redirect can carry a token.
		err := fmt.Errorf("%w: the host did not answer as an OCI registry: it redirects /v2/ to another path", ErrUnreachable)
		if pingErr != nil {
			err = fmt.Errorf("%w: %w", err, pingErr)
		}
		return err
	}
	err = b.mapError(ctx, pingErr)
	switch {
	case err == nil:
		if trace.challenged {
			return nil
		}
		return b.probeMissingManifest(ctx, trace.final)
	case b.anonymous && errors.Is(err, ErrAuthFailed):
		if trace.challenged {
			return nil
		}
		var resp *errcode.ErrorResponse
		if errors.As(pingErr, &resp) && resp.StatusCode == http.StatusForbidden && len(resp.Errors) > 0 {
			return nil
		}
		return fmt.Errorf("%w: the host did not answer as an OCI registry: %w", ErrUnreachable, pingErr)
	case ctx.Err() != nil, errors.Is(err, ErrAuthFailed), errors.Is(err, ErrUnreachable):
		return err
	case errors.Is(err, ErrDenied):
		return fmt.Errorf("%w: %w", ErrAuthFailed, pingErr)
	default:
		return fmt.Errorf("%w: the host did not answer as an OCI registry: %w", ErrUnreachable, pingErr)
	}
}

// bundleManifest is a nebi bundle's manifest: its pixi.toml and pixi.lock
// layers.
type bundleManifest struct {
	toml, lock ocispec.Descriptor
}

// classify checks that m is a nebi bundle and finds its pixi.toml and
// pixi.lock layers. It rejects a missing, duplicated or misnamed pixi.toml
// or pixi.lock layer, a layer of an unknown media type, pixi files not
// addressed by SHA-256, and a negative size. Asset layers, which bundles
// published by older clients can hold, are skipped unread: nebi no longer
// imports asset files, so their digests, sizes and paths do not matter.
func classify(m ocispec.Manifest) (*bundleManifest, error) {
	if m.Config.MediaType != mediaTypePixiConfig {
		return nil, fmt.Errorf("%w: config media type %s", ErrNotNebiBundle, quoted(m.Config.MediaType))
	}
	var out bundleManifest
	var haveToml, haveLock bool
	for _, layer := range m.Layers {
		var have *bool
		var name string
		switch layer.MediaType {
		case mediaTypePixiToml:
			have, name, out.toml = &haveToml, "pixi.toml", layer
		case mediaTypePixiLock:
			have, name, out.lock = &haveLock, "pixi.lock", layer
		case mediaTypeNebiAsset:
			continue
		default:
			return nil, fmt.Errorf("%w: layer of unknown media type %s", ErrNotNebiBundle, quoted(layer.MediaType))
		}
		if *have {
			return nil, fmt.Errorf("%w: two %s layers", ErrNotNebiBundle, name)
		}
		if title := layer.Annotations[ocispec.AnnotationTitle]; title != name {
			return nil, fmt.Errorf("%w: %s layer has title %s", ErrNotNebiBundle, name, quoted(title))
		}
		if layer.Digest.Validate() != nil || layer.Digest.Algorithm() != digest.SHA256 {
			return nil, fmt.Errorf("%w: %s layer is not addressed by SHA-256", ErrNotNebiBundle, name)
		}
		if layer.Size < 0 {
			return nil, fmt.Errorf("%w: %s layer has a negative size", ErrNotNebiBundle, name)
		}
		*have = true
	}
	if !haveToml || !haveLock {
		return nil, fmt.Errorf("%w: missing pixi.toml or pixi.lock layer", ErrNotNebiBundle)
	}
	return &out, nil
}

// resolve fetches and checks the manifest ref names.
func (b *ociRegistry) resolve(ctx context.Context, ref Ref) (*remote.Repository, *bundleManifest, *Object, error) {
	if err := checkRef(ref); err != nil {
		return nil, nil, nil, err
	}
	reference := ref.Tag
	if ref.ID != "" {
		if _, err := digest.Parse(ref.ID); err != nil {
			return nil, nil, nil, fmt.Errorf("%w: %s", ErrReferenceNotFound, refString(ref))
		}
		reference = ref.ID
	}
	repo, err := b.repository(ref.Repository)
	if err != nil {
		return nil, nil, nil, err
	}
	desc, rc, err := repo.FetchReference(ctx, reference)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", refString(ref), b.mapError(ctx, err))
	}
	defer rc.Close()
	// Every nebi bundle is an OCI image manifest. Other kinds are not read:
	// a Docker schema 1 manifest's digest is not that of its body.
	if desc.MediaType != ocispec.MediaTypeImageManifest {
		if !isOCIManifestMediaType(desc.MediaType) {
			return nil, nil, nil, fmt.Errorf("%w: %s: the host did not answer as an OCI registry (media type %s)", ErrUnreachable, refString(ref), quoted(desc.MediaType))
		}
		return nil, nil, nil, fmt.Errorf("%w: %s: manifest media type %s", ErrNotNebiBundle, refString(ref), quoted(desc.MediaType))
	}
	if desc.Size > maxManifestBytes {
		return nil, nil, nil, fmt.Errorf("%w: %s: the manifest is %d bytes, over %d", ErrBundleTooLarge, refString(ref), desc.Size, maxManifestBytes)
	}
	data, err := content.ReadAll(rc, desc)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", refString(ref), b.fetchError(ctx, err))
	}
	var m ocispec.Manifest
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, nil, nil, fmt.Errorf("%w: %s: %w", ErrNotNebiBundle, refString(ref), err)
	}
	bm, err := classify(m)
	if err != nil {
		return nil, nil, nil, fmt.Errorf("%s: %w", refString(ref), err)
	}
	obj := &Object{
		ID:             desc.Digest.String(),
		ManifestSHA256: bm.toml.Digest.Encoded(),
		LockSHA256:     bm.lock.Digest.Encoded(),
	}
	return repo, bm, obj, nil
}

// fetchFile reads one pixi file, refusing it before the read when the
// manifest says it is over limit, and checking its bytes against the
// digest. The read stops at the declared size, so it never exceeds limit.
func (b *ociRegistry) fetchFile(ctx context.Context, repo *remote.Repository, desc ocispec.Descriptor, limit int, name string) ([]byte, error) {
	if desc.Size > int64(limit) {
		return nil, fmt.Errorf("%w: %s is %d bytes, over %d", ErrBundleTooLarge, name, desc.Size, limit)
	}
	if desc.Size == 0 {
		// Some registries (Quay) refuse to serve the empty blob.
		if desc.Digest != digest.FromBytes(nil) {
			return nil, fmt.Errorf("%w: %s is empty but its digest is not", ErrBundleCorrupt, name)
		}
		return []byte{}, nil
	}
	rc, err := repo.Blobs().Fetch(ctx, desc)
	if err != nil {
		return nil, fmt.Errorf("fetching %s: %w", name, b.blobError(ctx, desc, err))
	}
	defer rc.Close()
	data, err := content.ReadAll(rc, desc)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", name, b.fetchError(ctx, err))
	}
	return data, nil
}

func (b *ociRegistry) Stat(ctx context.Context, ref Ref) (*Object, error) {
	_, _, obj, err := b.resolve(ctx, ref)
	return obj, err
}

func (b *ociRegistry) Get(ctx context.Context, ref Ref) (*Bundle, *Object, error) {
	repo, bm, obj, err := b.resolve(ctx, ref)
	if err != nil {
		return nil, nil, err
	}
	lim := limits.Defaults()
	manifest, err := b.fetchFile(ctx, repo, bm.toml, lim.ManifestBytes, "pixi.toml")
	if err != nil {
		return nil, nil, err
	}
	lock, err := b.fetchFile(ctx, repo, bm.lock, lim.LockBytes, "pixi.lock")
	if err != nil {
		return nil, nil, err
	}
	return &Bundle{Manifest: manifest, Lock: lock}, obj, nil
}

func (b *ociRegistry) GetManifest(ctx context.Context, ref Ref) ([]byte, *Object, error) {
	repo, bm, obj, err := b.resolve(ctx, ref)
	if err != nil {
		return nil, nil, err
	}
	manifest, err := b.fetchFile(ctx, repo, bm.toml, limits.Defaults().ManifestBytes, "pixi.toml")
	if err != nil {
		return nil, nil, err
	}
	return manifest, obj, nil
}

// Put stores the config, pixi.toml and pixi.lock blobs one after another,
// then the manifest under the tag. The tag moves last, so a Put that fails
// leaves it as it was, and the blobs it stored are reused by a repeat.
// The blobs go one at a time so that every request after the first reuses
// the session's token.
func (b *ociRegistry) Put(ctx context.Context, repository, tag string, bun Bundle, log io.Writer) (*Object, error) {
	if err := checkRepository(repository); err != nil {
		return nil, err
	}
	if err := checkTag(tag); err != nil {
		return nil, err
	}
	if err := checkBundleSize(bun); err != nil {
		return nil, err
	}
	if log == nil {
		log = io.Discard
	}
	repo, err := b.repository(repository)
	if err != nil {
		return nil, err
	}
	configData := []byte("{}")
	config := descriptor(mediaTypePixiConfig, configData, "")
	toml := descriptor(mediaTypePixiToml, bun.Manifest, "pixi.toml")
	lock := descriptor(mediaTypePixiLock, bun.Lock, "pixi.lock")
	for _, blob := range []struct {
		name string
		desc ocispec.Descriptor
		data []byte
	}{{"config", config, configData}, {"pixi.toml", toml, bun.Manifest}, {"pixi.lock", lock, bun.Lock}} {
		if err := repo.Blobs().Push(ctx, blob.desc, bytes.NewReader(blob.data)); err != nil {
			return nil, fmt.Errorf("storing %s: %w", blob.name, b.mapError(ctx, err))
		}
		fmt.Fprintf(log, "stored %s (%d bytes)\n", blob.name, len(blob.data))
	}

	manifest, err := json.Marshal(ocispec.Manifest{
		Versioned: specs.Versioned{SchemaVersion: 2},
		MediaType: ocispec.MediaTypeImageManifest,
		Config:    config,
		Layers:    []ocispec.Descriptor{toml, lock},
		Annotations: map[string]string{
			ocispec.AnnotationDescription: fmt.Sprintf("%s/%s:%s", b.host, repository, tag),
			ocispec.AnnotationCreated:     time.Now().UTC().Format(time.RFC3339),
		},
	})
	if err != nil {
		return nil, err
	}
	desc := descriptor(ocispec.MediaTypeImageManifest, manifest, "")
	if err := repo.PushReference(ctx, desc, bytes.NewReader(manifest), tag); err != nil {
		return nil, fmt.Errorf("storing the manifest: %w", b.mapError(ctx, err))
	}
	fmt.Fprintf(log, "tagged %s:%s\n", repository, tag)
	return &Object{ID: desc.Digest.String(), ManifestSHA256: toml.Digest.Encoded(), LockSHA256: lock.Digest.Encoded()}, nil
}

func descriptor(mediaType string, data []byte, title string) ocispec.Descriptor {
	desc := ocispec.Descriptor{MediaType: mediaType, Digest: digest.FromBytes(data), Size: int64(len(data))}
	if title != "" {
		desc.Annotations = map[string]string{ocispec.AnnotationTitle: title}
	}
	return desc
}

// Delete sends DELETE /v2/<repository>/manifests/<digest>, which removes
// the manifest and every tag that names it. The tag delete is not used: it
// would leave the content pullable by digest and under other tags.
func (b *ociRegistry) Delete(ctx context.Context, repository, id string) error {
	if err := checkRepository(repository); err != nil {
		return err
	}
	d, err := digest.Parse(id)
	if err != nil {
		return fmt.Errorf("%w: %s@%s", ErrReferenceNotFound, repository, id)
	}
	err = b.deleteManifest(ctx, repository, d)
	if refused(err) {
		return fmt.Errorf("%w: %w", ErrDeleteUnsupported, err)
	}
	return b.mapError(ctx, err)
}

// deleteManifest sends the DELETE through the authenticating client and
// not through oras' repository, which first asks the token server for the
// delete action. Which scope a delete needs is the registry's to say, in
// the challenge that answers the request: distribution asks for delete,
// and quay.io for pull,push, and quay.io's token server answers 400 to a
// scope with delete in it. So no scope is asked for ahead of the
// challenge.
//
// The request goes to the host oras sends every other request to, which
// for docker.io is registry-1.docker.io: docker.io itself redirects to
// www.docker.com. An answer from another path, after a redirect, is not
// the registry's, as in Check: www.docker.com's home page answers 200, and
// taking that for a delete records one that never happened.
func (b *ociRegistry) deleteManifest(ctx context.Context, repository string, d digest.Digest) error {
	scheme := "https"
	if b.plainHTTP {
		scheme = "http"
	}
	target := fmt.Sprintf("%s://%s/v2/%s/manifests/%s", scheme, b.apiHost(), repository, d)
	req, err := http.NewRequestWithContext(ctx, http.MethodDelete, target, nil)
	if err != nil {
		return err
	}
	resp, err := b.client.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.Request.URL.Path != req.URL.Path {
		// The URL is not quoted: a redirect can carry a token.
		return fmt.Errorf("%w: the host did not answer as an OCI registry: it redirects the delete to another path", ErrUnreachable)
	}
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode == http.StatusNotFound:
		return fmt.Errorf("%s@%s: %w", repository, d, errdef.ErrNotFound)
	}
	refusal := &errcode.ErrorResponse{Method: req.Method, URL: resp.Request.URL, StatusCode: resp.StatusCode}
	var body struct {
		Errors errcode.Errors `json:"errors"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxErrorBodyBytes)).Decode(&body); err == nil {
		refusal.Errors = body.Errors
	}
	return refusal
}

// maxErrorBodyBytes is the most of a refusal's body deleteManifest reads.
const maxErrorBodyBytes = 8 << 10

// ListRepositories pages through the registry's catalog, or for Harbor
// through Harbor's own API (harborRepositories). The catalog is in
// lexical order, so the repositories under namespace follow namespace+"/"
// and end at the first name without that prefix. Lexical order is byte
// order, or path order as registry:2 sorts its catalog, where "/" comes
// before every other character ("ns/a" before "ns-x/a"). Both keep the
// repositories under a namespace together.
func (b *ociRegistry) ListRepositories(ctx context.Context, namespace string, p Page) ([]string, string, error) {
	if namespace != "" {
		if err := checkRepository(namespace); err != nil {
			return nil, "", err
		}
	}
	if b.isHarbor(ctx) {
		return b.harborRepositories(ctx, namespace, p)
	}
	reg, err := b.registry()
	if err != nil {
		return nil, "", err
	}
	limit := pageLimit(p)
	reg.RepositoryListPageSize = b.requestPageSize(limit)
	prefix := ""
	if namespace != "" {
		prefix = namespace + "/"
	}
	last := p.After
	if last == "" {
		last = prefix
	}
	var names []string
	prev := last
	byteOrder, pathOrder := true, true
	pages := 0
	err = reg.Repositories(ctx, last, func(page []string) error {
		// A next page with nothing on it ends the listing, as in ListTags:
		// a registry that kept linking empty pages would be followed
		// forever.
		if pages++; len(page) == 0 && pages > 1 {
			return errStop
		}
		// Paging by name needs the catalog in one lexical order, checked
		// over the whole page before any of it is used. Quay's catalog, for
		// one, pages by its own token.
		for _, name := range page {
			byteOrder = byteOrder && prev < name
			pathOrder = pathOrder && pathLess(prev, name)
			if !byteOrder && !pathOrder {
				return errCatalogOrder
			}
			prev = name
		}
		for _, name := range page {
			if !strings.HasPrefix(name, prefix) {
				return errStop
			}
			// One name past the limit tells whether there is a next page.
			if names = append(names, name); len(names) > limit {
				return errStop
			}
		}
		return nil
	})
	if err != nil && !errors.Is(err, errStop) {
		return nil, "", b.catalogError(ctx, err)
	}
	names, next := cut(names, limit)
	return names, next, nil
}

// requestPageSize is the page size a listing of limit entries asks for: one
// name past the limit, which tells whether there is a next page, but no
// more than maxPageSize. Past that, the rest comes from the next pages the
// registry links to.
func (b *ociRegistry) requestPageSize(limit int) int {
	if limit >= b.maxPageSize {
		return b.maxPageSize
	}
	return limit + 1
}

// catalogError maps an error from reading the catalog. A registry without
// a catalog may refuse it rather than say so: Docker Hub refuses the
// catalog scope at the token server, also to valid credentials, and a
// token without the scope is denied. (ghcr.io grants it, and its catalog
// lists every repository on the host, in order, from last.) Harbor answers 400 to a last
// that is not a repository it holds, so its catalog can't be started at a
// namespace. Those are ErrBrowseUnsupported. A store that can't be
// reached, and credentials that are refused, are not.
func (b *ociRegistry) catalogError(ctx context.Context, err error) error {
	mapped := b.mapError(ctx, err)
	unsupported := fmt.Errorf("%w: %w", ErrBrowseUnsupported, err)
	var authErr *authError
	switch {
	case ctx.Err() != nil, errors.Is(mapped, ErrUnreachable):
		return mapped
	case errors.Is(err, errCatalogOrder), refused(err, http.StatusNotFound, http.StatusBadRequest), errors.Is(mapped, ErrDenied):
		return unsupported
	case errors.As(err, &authErr):
		// The token server refused the catalog scope. Whether it refused
		// the credentials too is told by a request that needs no scope.
		if b.anonymous {
			return unsupported
		}
		if checkErr := b.Check(ctx); errors.Is(checkErr, ErrAuthFailed) || errors.Is(checkErr, ErrUnreachable) || ctx.Err() != nil {
			return checkErr
		}
		return unsupported
	}
	return mapped
}

// pathLess reports whether a sorts before b in path order: byte order with
// "/" before every other byte.
func pathLess(a, b string) bool {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] == b[i] {
			continue
		}
		if a[i] == '/' || b[i] == '/' {
			return a[i] == '/'
		}
		return a[i] < b[i]
	}
	return len(a) < len(b)
}

// ListTags pages through the repository's tags and resolves each to the
// ID of the object it names.
func (b *ociRegistry) ListTags(ctx context.Context, repository string, p Page) ([]TagInfo, string, error) {
	if err := checkRepository(repository); err != nil {
		return nil, "", err
	}
	repo, err := b.repository(repository)
	if err != nil {
		return nil, "", err
	}
	limit := pageLimit(p)
	repo.TagListPageSize = b.requestPageSize(limit)
	// The names are filtered and sorted here as well: registry:2
	// (distribution 2.8) ignores n and last and returns every tag, in no
	// particular order, on one page. That is fine, as every call then sees
	// every tag. A registry that pages must page in lexical order, or the
	// names after the cursor in its order may sort before it and be left
	// out. And it must honour last: one that ignores it serves its first
	// page again as every next page, so the tags past that page can't be
	// reached.
	seen := map[string]bool{}
	var names []string
	pages := 0
	ordered := true
	prev := p.After
	err = repo.Tags(ctx, p.After, func(page []string) error {
		pages++
		added := false
		for _, name := range page {
			if name > p.After && !seen[name] {
				ordered = ordered && name > prev
				prev = name
				seen[name] = true
				names = append(names, name)
				added = true
			}
		}
		switch {
		case !added && pages == 1:
			// Nothing after the cursor on the first page. The listing ends
			// here, unless the registry links a next page: then that page
			// tells whether it ignored last.
			return nil
		case !added && len(page) > 0:
			// A next page with nothing new on it is one already read.
			return errTagRepeat
		case !added:
			return errStop
		case !ordered && pages > 1:
			return errTagOrder
		case ordered && len(names) > limit:
			return errStop
		}
		// A page out of order is read on, to learn whether it was the
		// whole listing.
		return nil
	})
	if errors.Is(err, errTagOrder) || errors.Is(err, errTagRepeat) {
		return nil, "", fmt.Errorf("%w: %w", ErrBrowseUnsupported, err)
	}
	if err != nil && !errors.Is(err, errStop) {
		return nil, "", b.mapError(ctx, err)
	}
	slices.Sort(names)
	names, next := cut(names, limit)

	ids := make([]string, len(names))
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(resolveConcurrency)
	for i, name := range names {
		g.Go(func() error {
			desc, err := repo.Resolve(gctx, name)
			if errors.Is(err, errdef.ErrNotFound) {
				return nil // removed since it was listed
			}
			if err != nil {
				return fmt.Errorf("resolving tag %s: %w", name, b.mapError(ctx, err))
			}
			ids[i] = desc.Digest.String()
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, "", err
	}
	tags := make([]TagInfo, 0, len(names))
	for i, name := range names {
		if ids[i] != "" {
			tags = append(tags, TagInfo{Name: name, ID: ids[i]})
		}
	}
	return tags, next, nil
}
