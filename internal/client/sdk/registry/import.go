package registry

// Inspect a bundle and import it as a new project (issue #719).

import (
	"context"
	"fmt"
	"io"
	"strings"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// BundleInfo describes a bundle before it is imported.
type BundleInfo struct {
	// Name and Description are [workspace].name and description from the
	// bundle's pixi.toml.
	Name        string
	Description string
	Platforms   []string
	// Digest is the manifest digest the reference resolved to.
	Digest string
}

// ImportProjectRequest describes the import of a bundle as a new project.
type ImportProjectRequest struct {
	// Reference is host/repository:tag or host/repository@sha256:<digest>.
	// With RegistryID set the host may be left out: the reference is then
	// read in that registry, under its namespace (see InspectBundle).
	Reference string
	// RegistryID picks the credentials. Nil means the registry that
	// matches the reference, or anonymous access when none matches.
	RegistryID *uuid.UUID
	// Name is the local project name. It is required.
	Name string
	// Path is the project directory. Empty means the default path.
	Path string
	// Install installs the version once it is recorded.
	Install bool
}

// RegistryCandidate is a saved registry an ambiguous reference could be
// read with.
type RegistryCandidate struct {
	ID   uuid.UUID `json:"id"`
	Name string    `json:"name"`
}

// AmbiguousRegistryError is returned when several saved registries match
// a reference's host and its repository does not tell them apart, and none
// was named. It matches ErrAmbiguousRegistry with errors.Is; errors.As
// gives the candidates, so a caller can ask the user to pick one and pass
// its ID.
type AmbiguousRegistryError struct {
	Host       string
	Candidates []RegistryCandidate
}

func (e *AmbiguousRegistryError) Error() string {
	names := make([]string, len(e.Candidates))
	for i, c := range e.Candidates {
		names[i] = fmt.Sprintf("%q", c.Name)
	}
	return fmt.Sprintf("%v: %s is the host of registries %s; name one", ErrAmbiguousRegistry, e.Host, strings.Join(names, ", "))
}

// Unwrap makes errors.Is(err, ErrAmbiguousRegistry) true.
func (e *AmbiguousRegistryError) Unwrap() error { return ErrAmbiguousRegistry }

// source is where a bundle is read from: the reference, resolved against
// the saved registries, and the connection that goes with it.
type source struct {
	host string
	ref  Ref
	// record is the saved registry whose credentials are used, or nil for
	// anonymous access.
	record *RegistryRecord
	// config holds the secret. It masks it when printed, but is never
	// printed or logged all the same.
	config RegistryConfig
}

// String is the reference as it is shown in logs and errors. It holds no
// credentials: ParseReference accepts none.
func (src *source) String() string {
	return src.host + "/" + refString(src.ref)
}

// resolveSource parses reference and picks the saved registry whose
// credentials read it. It reads the database and the secret store, and
// makes no request to the registry.
//
//   - With registryID, that registry is used. A reference with a host must
//     have the registry's host (ErrInvalidReference otherwise, as nothing
//     can be asked of a registry the reference is not in). A reference
//     without a host is read in that registry, and its repository goes
//     under the registry's namespace: "my-env:v1" in a registry for
//     ghcr.io with namespace "nebari-dev" is ghcr.io/nebari-dev/my-env:v1.
//   - Without it, the reference must have a host (ErrInvalidReference). One
//     saved registry with that host is used. Of several, the one whose
//     namespace is the longest prefix of the repository, by whole path
//     components, is used; an empty namespace is a prefix of every
//     repository, the least specific one. When that leaves none or a tie,
//     an *AmbiguousRegistryError names the candidates. No saved registry
//     with the host means anonymous access.
func (s *Service) resolveSource(ctx context.Context, reference string, registryID *uuid.UUID) (*source, error) {
	host, ref, err := ParseReference(reference)
	if err != nil {
		return nil, err
	}
	db := s.db.WithContext(ctx)
	var rec *RegistryRecord
	switch {
	case registryID != nil:
		if rec, err = getRegistry(db, *registryID); err != nil {
			return nil, err
		}
		if host == "" {
			host = rec.Host
			if rec.Namespace != "" {
				ref.Repository = rec.Namespace + "/" + ref.Repository
				if err := checkRepository(ref.Repository); err != nil {
					return nil, err
				}
			}
		} else if !strings.EqualFold(host, rec.Host) {
			return nil, fmt.Errorf("%w: the reference's host %s is not %s, the host of registry %q", ErrInvalidReference, host, rec.Host, rec.Name)
		}
	case host == "":
		return nil, fmt.Errorf("%w: the reference has no host; give one, or name a registry", ErrInvalidReference)
	default:
		if rec, err = matchRegistry(db, host, ref.Repository); err != nil {
			return nil, err
		}
	}

	src := &source{host: host, ref: ref, config: RegistryConfig{Kind: KindOCI, Host: host}}
	if rec != nil {
		secret, err := s.secret(rec.ID)
		if err != nil {
			return nil, err
		}
		src.record, src.host, src.config = rec, rec.Host, registryConfig(rec, secret)
	}
	return src, nil
}

// matchRegistry returns the saved registry for a reference with the given
// host and repository, as resolveSource describes, or nil when none has
// the host.
func matchRegistry(db *gorm.DB, host, repository string) (*RegistryRecord, error) {
	var all []RegistryRecord
	if err := db.Order("name").Order("id").Find(&all).Error; err != nil {
		return nil, fmt.Errorf("reading registries: %w", err)
	}
	var onHost []RegistryRecord
	for _, r := range all {
		if strings.EqualFold(r.Host, host) {
			onHost = append(onHost, r)
		}
	}
	switch len(onHost) {
	case 0:
		return nil, nil
	case 1:
		return &onHost[0], nil
	}
	longest := -1
	var best []RegistryRecord
	for _, r := range onHost {
		if r.Namespace != "" && repository != r.Namespace && !strings.HasPrefix(repository, r.Namespace+"/") {
			continue
		}
		switch n := len(r.Namespace); {
		case n > longest:
			longest, best = n, []RegistryRecord{r}
		case n == longest:
			best = append(best, r)
		}
	}
	if len(best) == 1 {
		return &best[0], nil
	}
	if len(best) == 0 {
		best = onHost
	}
	e := &AmbiguousRegistryError{Host: host}
	for _, r := range best {
		e.Candidates = append(e.Candidates, RegistryCandidate{ID: r.ID, Name: r.Name})
	}
	return nil, e
}

// InspectBundle reads the manifest and pixi.toml of a reference. It
// creates nothing.
//
// The reference and registryID are resolved as ImportProjectRequest's
// are, so a host-less reference with a registry ID names a repository
// under that registry's namespace. It calls Registry.Stat, then
// Registry.GetManifest for the digest Stat resolved, so both read the same
// bundle even if the tag moves in between; pixi.lock is not fetched.
//
// Besides the Registry errors (ErrReferenceNotFound, ErrAuthFailed,
// ErrDenied, ErrUnreachable, ErrNotNebiBundle, ErrBundleTooLarge,
// ErrBundleCorrupt), it returns ErrInvalidReference, ErrNotFound for an
// unknown registry, an *AmbiguousRegistryError, and ErrNotNebiBundle when
// the bundle's pixi.toml does not parse.
func (s *Service) InspectBundle(ctx context.Context, reference string, registryID *uuid.UUID) (*BundleInfo, error) {
	src, err := s.resolveSource(ctx, reference, registryID)
	if err != nil {
		return nil, err
	}
	reg, err := s.newRegistry(src.config)
	if err != nil {
		return nil, err
	}
	obj, err := reg.Stat(ctx, src.ref)
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", src, err)
	}
	data, _, err := reg.GetManifest(ctx, Ref{Repository: src.ref.Repository, ID: obj.ID})
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", src, err)
	}
	m, err := parseBundleManifest(src, data)
	if err != nil {
		return nil, err
	}
	platforms := m.Platforms
	if platforms == nil {
		platforms = []string{}
	}
	return &BundleInfo{Name: m.Name, Description: m.Description, Platforms: platforms, Digest: obj.ID}, nil
}

// parseBundleManifest parses a bundle's pixi.toml. One that does not parse
// is not a bundle nebi can import.
func parseBundleManifest(src *source, data []byte) (*artifact.Manifest, error) {
	m, err := artifact.ParseManifest(string(data))
	if err != nil {
		return nil, fmt.Errorf("%w: %s: its %s does not parse: %v", ErrNotNebiBundle, src, artifact.ManifestFile, err)
	}
	return m, nil
}

// ImportProject imports a bundle as a new local project, whose first
// version is the bundle's pixi.toml and pixi.lock byte for byte, with
// origin registry. It returns the project, reserved at once, and the
// registry_import job that fills it.
//
//  1. The reference and the registry are resolved, with no request to the
//     registry (see resolveSource): ErrInvalidReference, ErrNotFound and
//     *AmbiguousRegistryError are returned here.
//  2. The name and path are checked with the rules of project create, and
//     the project is reserved, by local.ImportProject: local.ErrInvalidName,
//     local.ErrNameTaken, local.ErrPathTaken, local.ErrPathNotEmpty,
//     local.ErrProtectedPath and local.ErrInvalidPath are returned here,
//     before any request to the registry.
//  3. The job resolves the reference with Registry.Stat, fetches the two
//     files with Registry.Get by the digest Stat returned, writes them,
//     checks the lock without solving (a stale one fails the job with
//     local.ErrLockStale) and records the version. Other layers of the
//     bundle, such as the asset files of older bundles, are ignored. With
//     req.Install it then installs the version.
//
// An import by tag records where the version came from: in the
// transaction that records the version, it writes a Publication with
// status published, the reference, the resolved digest and the saved
// registry that supplied the credentials (nil for anonymous access). When
// the reference is already held by another version's publication (the
// same tag imported into another project, or published from one), that
// row is kept, nothing is written, and the job log says so: the import
// does not fail over its source record. An import by digest records no
// publication; the job log has the digest.
//
// A failed or cancelled import leaves no project and no directory nebi
// created; a failed install keeps the project in install_failed (see
// local.ImportProject). Registry failures in the job are the job's error:
// it wraps the Registry errors, but a job keeps only its message.
func (s *Service) ImportProject(ctx context.Context, req ImportProjectRequest) (*local.Project, *jobs.Job, error) {
	src, err := s.resolveSource(ctx, req.Reference, req.RegistryID)
	if err != nil {
		return nil, nil, err
	}
	var digest string
	fetch := func(ctx context.Context, log io.Writer) (local.EnvironmentSpecification, error) {
		spec, d, err := s.fetchBundle(ctx, src, log)
		digest = d
		return spec, err
	}
	recorded := func(tx *gorm.DB, v *local.ProjectVersion, log io.Writer) error {
		return recordSource(tx, src, digest, v, log)
	}
	return s.local.ImportProject(ctx, local.ImportRequest{
		Name:     req.Name,
		Path:     req.Path,
		JobType:  jobs.TypeRegistryImport,
		Origin:   local.OriginRegistry,
		Install:  req.Install,
		Fetch:    fetch,
		Recorded: recorded,
	})
}

// fetchBundle reads the bundle src names, writing its progress to log, and
// returns its files and the digest the reference resolved to.
func (s *Service) fetchBundle(ctx context.Context, src *source, log io.Writer) (local.EnvironmentSpecification, string, error) {
	if src.record != nil {
		fmt.Fprintf(log, "reading %s with the credentials of registry %q\n", src, src.record.Name)
	} else {
		fmt.Fprintf(log, "reading %s anonymously: no saved registry has the host %s\n", src, src.host)
	}
	reg, err := s.newRegistry(src.config)
	if err != nil {
		return local.EnvironmentSpecification{}, "", err
	}
	obj, err := reg.Stat(ctx, src.ref)
	if err != nil {
		return local.EnvironmentSpecification{}, "", fmt.Errorf("reading %s: %w", src, err)
	}
	fmt.Fprintf(log, "resolved %s to %s\n", src, obj.ID)
	b, _, err := reg.Get(ctx, Ref{Repository: src.ref.Repository, ID: obj.ID})
	if err != nil {
		return local.EnvironmentSpecification{}, "", fmt.Errorf("reading %s: %w", src, err)
	}
	fmt.Fprintf(log, "fetched %s (%d bytes) and %s (%d bytes)\n", artifact.ManifestFile, len(b.Manifest), artifact.LockFile, len(b.Lock))
	if _, err := parseBundleManifest(src, b.Manifest); err != nil {
		return local.EnvironmentSpecification{}, "", err
	}
	return local.EnvironmentSpecification{Manifest: string(b.Manifest), Lock: string(b.Lock)}, obj.ID, nil
}

// recordSource writes, in the transaction tx that records v, the
// publication that marks v as published to the tag it was imported from.
// See ImportProject for what happens when the reference is taken and for
// an import by digest.
func recordSource(tx *gorm.DB, src *source, digest string, v *local.ProjectVersion, log io.Writer) error {
	if src.ref.Tag == "" {
		fmt.Fprintf(log, "imported by digest %s; no publication is recorded\n", digest)
		return nil
	}
	pub := Publication{
		ID:         uuid.New(),
		ProjectID:  v.ProjectID,
		VersionID:  v.ID,
		Host:       src.host,
		Repository: src.ref.Repository,
		Tag:        src.ref.Tag,
		Digest:     digest,
		Status:     PublicationPublished,
	}
	if src.record != nil {
		// The registry may have been removed since the request was made.
		// RemoveRegistry could not detach this row then, so it is written
		// as that would have left it.
		var n int64
		if err := tx.Model(&RegistryRecord{}).Where("id = ?", src.record.ID).Count(&n).Error; err != nil {
			return fmt.Errorf("reading registry %s: %w", src.record.Name, err)
		}
		if n > 0 {
			id := src.record.ID
			pub.RegistryID = &id
		}
	}
	if jobID, ok := jobs.IDFromContext(tx.Statement.Context); ok {
		pub.JobID = &jobID
	}
	res := tx.Clauses(clause.OnConflict{DoNothing: true}).Create(&pub)
	if res.Error != nil {
		return fmt.Errorf("recording the version as published to %s: %w", src, res.Error)
	}
	if res.RowsAffected == 0 {
		fmt.Fprintf(log, "%s is already recorded as the publication of another version; that record is kept\n", src)
		return nil
	}
	fmt.Fprintf(log, "recorded the version as published to %s (%s)\n", src, digest)
	return nil
}
