// Package registry is the client SDK for the stores this machine publishes
// to and pulls from.
//
// The Registry interface is the one seam between the publish, unpublish and
// pull logic and the place bundles are stored (issue #724). OCI registries
// are the only store today; the in-memory registry stands in for them in
// tests. An implementation holds no policy and no state: it does not use the
// database, jobs, projects or versions, and it does not decide whether an
// existing name may be replaced.
//
// The Service keeps the list of saved registries (RegistryRecord) and
// their credentials (issue #717). Credentials stay on this machine: a
// registry's password or token is kept in a SecretStore, never in the
// database, and no read returns it. It also publishes versions of local
// projects to those registries and unpublishes them, in jobs, and keeps a
// Publication row for each (issue #718). The Service owns its tables in the
// client database (nebi-client.db) and shares none with the server models
// in internal/models.
package registry

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"

	"github.com/nebari-dev/nebi/internal/limits"
	"oras.land/oras-go/v2/registry/remote/retry"
)

// Kind names a Registry implementation.
type Kind string

// KindOCI is the kind for OCI registries.
const KindOCI Kind = "oci"

// RegistryConfig is what a Registry needs to connect. The service fills
// it from a RegistryRecord and its secret.
type RegistryConfig struct {
	Kind Kind
	// Host is the address of the store: a registry host for OCI, an
	// endpoint for S3.
	Host      string
	PlainHTTP bool
	// Username and Secret are the credentials: a user and a password or
	// token for OCI, an access key ID and a secret access key for S3.
	// Both empty means the kind's default (anonymous access for OCI).
	Username string
	Secret   string
	// Settings holds what only one kind needs, and no secrets. OCI uses
	// none. S3 would put its bucket, region and key prefix here.
	Settings map[string]string
}

// String masks Secret, so a config can be printed or logged. A pointer
// to a config uses it too.
func (c RegistryConfig) String() string {
	if c.Secret != "" {
		c.Secret = "***"
	}
	type plain RegistryConfig // no String method, so no loop
	return fmt.Sprintf("%+v", plain(c))
}

// GoString masks Secret for %#v.
func (c RegistryConfig) GoString() string { return c.String() }

// LogValue masks Secret for log/slog.
func (c RegistryConfig) LogValue() slog.Value { return slog.StringValue(c.String()) }

// Bundle is what one version publishes.
type Bundle struct {
	Manifest []byte // pixi.toml
	Lock     []byte // pixi.lock
}

// Ref names a stored bundle. Exactly one of Tag and ID is set.
type Ref struct {
	// Repository has no host, for example "nebari-dev/my-env".
	Repository string
	Tag        string
	ID         string
}

// Object describes a stored bundle.
type Object struct {
	// ID identifies the object in this registry. Callers store it and pass
	// it back. They do not parse it.
	ID string
	// ManifestSHA256 and LockSHA256 are the hex SHA-256 of the two files.
	// They mean the same for every kind.
	ManifestSHA256 string
	LockSHA256     string
	// HasAssets reports files besides pixi.toml and pixi.lock.
	HasAssets bool
}

// TagInfo is one tag in a listing, with the ID of the object it names.
type TagInfo struct {
	Name string
	ID   string
}

// Page asks for one page of a listing.
type Page struct {
	// After is the cursor a previous call returned. Empty starts at the
	// beginning.
	After string
	// Limit is the most entries to return. Zero means the kind's default.
	Limit int
}

// Support says whether a store can do something.
type Support string

const (
	Supported   Support = "supported"
	Unsupported Support = "unsupported"
	Unknown     Support = "unknown"
)

// Capabilities is what is known about a store without trying.
type Capabilities struct {
	Delete Support
	Browse Support
}

// Registry is a store that bundles are published to and pulled from. A
// Registry value is one session: every request made through it shares one
// authentication. Cancelling the context stops a call, and no error, log
// line or progress line contains the secret.
type Registry interface {
	// Capabilities makes no request.
	Capabilities() Capabilities

	// Check reports whether the store is reachable and accepts the
	// credentials.
	Check(ctx context.Context) error

	// Stat describes what ref names, without fetching the files.
	Stat(ctx context.Context, ref Ref) (*Object, error)

	// Put stores the bundle under repository and tag. Progress lines go
	// to log. A file over the size limits is refused with
	// ErrBundleTooLarge before anything is stored.
	Put(ctx context.Context, repository, tag string, b Bundle, log io.Writer) (*Object, error)

	// Get fetches the two files ref names.
	Get(ctx context.Context, ref Ref) (*Bundle, *Object, error)

	// GetManifest fetches pixi.toml only.
	GetManifest(ctx context.Context, ref Ref) ([]byte, *Object, error)

	// Delete removes the object with the given ID and every tag that
	// names it.
	Delete(ctx context.Context, repository, id string) error

	// ListRepositories lists the repositories under namespace. next is
	// empty on the last page.
	ListRepositories(ctx context.Context, namespace string, p Page) (names []string, next string, err error)

	// ListTags lists the tags of a repository.
	ListTags(ctx context.Context, repository string, p Page) (tags []TagInfo, next string, err error)
}

// AssetFetcher is implemented by a Registry whose bundles can hold files
// besides the two pixi files. Only the OCI one does, for bundles
// published by older clients.
type AssetFetcher interface {
	WriteAssets(ctx context.Context, ref Ref, dir string) error
}

// Errors every implementation returns. Callers match them with errors.Is;
// the returned error usually wraps one of them with detail.
var (
	// ErrUnknownKind: NewRegistry: no implementation exists for the kind.
	ErrUnknownKind = errors.New("unknown store kind")
	// ErrInvalidConfig: NewRegistry: a setting the kind needs is missing or
	// wrong.
	ErrInvalidConfig = errors.New("invalid store configuration")
	// ErrAuthFailed: the store refused the credentials, or needs some and
	// got none.
	ErrAuthFailed = errors.New("the store refused the credentials")
	// ErrDenied: the credentials are valid but may not do this in the
	// repository.
	ErrDenied = errors.New("the credentials may not do this in the repository")
	// ErrUnreachable: the store could not be reached.
	ErrUnreachable = errors.New("the store could not be reached")
	// ErrInvalidReference: a repository name, tag, Ref or reference string
	// is not valid. Nothing is asked of the store.
	ErrInvalidReference = errors.New("invalid reference")
	// ErrReferenceNotFound: the repository, tag or ID is not in the store.
	ErrReferenceNotFound = errors.New("reference not found in the store")
	// ErrNotNebiBundle: what the reference names is not a nebi bundle.
	ErrNotNebiBundle = errors.New("not a nebi bundle")
	// ErrBundleCorrupt: the stored bundle is damaged: the bytes read do
	// not match the hashes recorded for them, or a file the bundle lists is
	// missing from the store.
	ErrBundleCorrupt = errors.New("the stored bundle is damaged")
	// ErrBundleTooLarge: a file is over the size limits in internal/limits,
	// or the manifest or the assets are over the caps an implementation
	// sets itself (the OCI one: maxManifestBytes and maxAssetBytes).
	ErrBundleTooLarge = errors.New("bundle file is over the size limit")
	// ErrDeleteUnsupported: the store does not delete objects.
	ErrDeleteUnsupported = errors.New("the store does not delete objects")
	// ErrBrowseUnsupported: the store does not list repositories or tags.
	ErrBrowseUnsupported = errors.New("the store does not list repositories or tags")
)

// NewRegistry returns the Registry for cfg.Kind.
func NewRegistry(cfg RegistryConfig) (Registry, error) {
	switch cfg.Kind {
	case KindOCI:
		// oras' retrying client: a request a registry fails for a moment
		// (a 5xx or 429) is tried again with a backoff.
		r, err := newOCIRegistry(cfg, retry.DefaultClient)
		if err != nil {
			// Not r: a nil *ociRegistry is a non-nil Registry.
			return nil, err
		}
		return r, nil
	default:
		return nil, fmt.Errorf("%w: %q", ErrUnknownKind, cfg.Kind)
	}
}

// defaultPageLimit is the page size an implementation uses when
// Page.Limit is not positive.
const defaultPageLimit = 100

func pageLimit(p Page) int {
	if p.Limit <= 0 {
		return defaultPageLimit
	}
	return p.Limit
}

// checkBundleSize refuses a bundle with a file over the size limits in
// internal/limits, which every Get would refuse to read.
func checkBundleSize(b Bundle) error {
	lim := limits.Defaults()
	for _, f := range []struct {
		name  string
		data  []byte
		limit int
	}{{"pixi.toml", b.Manifest, lim.ManifestBytes}, {"pixi.lock", b.Lock, lim.LockBytes}} {
		if len(f.data) > f.limit {
			return fmt.Errorf("%w: %s is %d bytes, over %d", ErrBundleTooLarge, f.name, len(f.data), f.limit)
		}
	}
	return nil
}

// cut returns the first limit names, and the cursor for the next page
// when there are more.
func cut(names []string, limit int) ([]string, string) {
	if len(names) > limit {
		return names[:limit], names[limit-1]
	}
	return names, ""
}

// checkRef checks that ref has a valid repository and exactly one of Tag
// and ID, and that its tag is valid. An ID is opaque, so it is not checked
// here: one the store does not know is ErrReferenceNotFound.
func checkRef(ref Ref) error {
	if (ref.Tag == "") == (ref.ID == "") {
		return fmt.Errorf("%w: a Ref needs exactly one of Tag and ID", ErrInvalidReference)
	}
	if err := checkRepository(ref.Repository); err != nil {
		return err
	}
	if ref.Tag != "" {
		return checkTag(ref.Tag)
	}
	return nil
}

func refString(ref Ref) string {
	if ref.Tag != "" {
		return ref.Repository + ":" + ref.Tag
	}
	return ref.Repository + "@" + ref.ID
}
