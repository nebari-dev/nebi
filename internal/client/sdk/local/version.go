package local

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/contenthash"
	"gorm.io/gorm"
)

// VersionOrigin records how a version entered this machine's history.
type VersionOrigin string

const (
	OriginCreated  VersionOrigin = "created"  // CreateProject and CreateVersion, solved by nebi
	OriginResolved VersionOrigin = "resolved" // CreateResolvedVersion, solved outside nebi
	OriginPulled   VersionOrigin = "pulled"   // pulled from a server by sdk/server, see RecordPulledVersion
	OriginRegistry VersionOrigin = "registry" // ImportProject from a registry, by sdk/registry
)

// EnvironmentSpecification is a pixi.toml together with the pixi.lock
// solved from it: everything needed to reproduce one environment. Two
// specifications with the same Hash are the same environment, on any
// machine.
type EnvironmentSpecification struct {
	Manifest string `gorm:"type:text;not null" json:"-"` // pixi.toml
	Lock     string `gorm:"type:text;not null" json:"-"` // pixi.lock
}

// Hash is the content hash of the specification, the identity of its
// environment across machines.
func (e EnvironmentSpecification) Hash() string {
	return contenthash.Hash(e.Manifest, e.Lock)
}

// ProjectVersion is an immutable environment specification of a project
// with its history. No column is updated after insert: every change to a
// project's environment is a new version.
//
// The versions of a project are one chain, like the commits of a git
// branch: every version but the first is based on the version that was
// the latest when it was recorded, and no two versions have the same base.
// The latest version is the one no other version is based on (see
// latestVersion), and the version list follows the bases back from it.
//
// Every version is complete. Its specification never depends on another
// version, so reading, installing, pushing or publishing a version reads
// that one row.
type ProjectVersion struct {
	// ID is the version's identity on every machine: the hash of its
	// specification, base, author and creation time (see
	// artifact.VersionID), computed once by the machine that made the
	// version, and computed again here when a pulled version is recorded. The
	// key is (ID, ProjectID): the hash does not cover the project, so the
	// same version can be in two local projects linked to one server
	// project.
	ID        string    `gorm:"type:text;primaryKey" json:"id"`
	ProjectID uuid.UUID `gorm:"type:text;primaryKey;uniqueIndex:idx_client_version_base,priority:1" json:"project_id"`

	// BaseVersionID is the version this one is recorded on: the project's
	// latest version when it was recorded, whatever version its files
	// started from. It orders the chain; the specification is complete
	// without it. Nil only for the first version of a project.
	//
	// The unique index on the project and the base keeps the chain from
	// forking. SQLite does not compare NULLs in a unique index, so it does
	// not stop a second version with no base; recordVersion and
	// recordPulled give a version no base only when the project has no
	// version yet.
	BaseVersionID *string `gorm:"type:text;uniqueIndex:idx_client_version_base,priority:2" json:"base_version_id,omitempty"`

	// EnvironmentSpecification is the version's pixi.toml and pixi.lock,
	// served by GetVersionFile. Its columns are manifest and lock.
	EnvironmentSpecification `gorm:"embedded"`

	// ContentHash is EnvironmentSpecification.Hash(), stored so versions
	// can be looked up by it. Two versions on different machines with the
	// same hash are the same environment.
	ContentHash string `gorm:"type:text;not null;index" json:"content_hash"`

	Origin      VersionOrigin `gorm:"not null" json:"origin"`
	Author      string        `gorm:"not null" json:"author"`
	Description string        `gorm:"type:text" json:"description,omitempty"`

	// CreatedAt is when the version was recorded, by the clock of the
	// machine that recorded it, in UTC at microsecond precision. It is
	// shown and is part of the version's ID, and it orders nothing: clocks
	// of two machines can disagree, so the chain of bases gives the order.
	CreatedAt time.Time `json:"created_at"`

	// Project gives the table its foreign key to client_projects. It is
	// never loaded or written.
	Project *Project `gorm:"foreignKey:ProjectID" json:"-"`
}

// TableName keeps the client table apart from the server's versions table.
func (ProjectVersion) TableName() string { return "client_project_versions" }

// ProjectTag is a movable name pointing at one version of a project.
// "latest" is reserved and never stored: it resolves to the latest
// version (see latestVersion), so it cannot drift. Names starting with
// "sha-" are reserved for content-hash tags created by push and publish.
type ProjectTag struct {
	ProjectID uuid.UUID `gorm:"type:text;primaryKey" json:"project_id"`
	Name      string    `gorm:"primaryKey" json:"name"`
	VersionID string    `gorm:"type:text;not null;index" json:"version_id"`
	UpdatedAt time.Time `json:"updated_at"`

	// Project and Version give the table its foreign keys. They are never
	// loaded or written.
	Project *Project        `gorm:"foreignKey:ProjectID" json:"-"`
	Version *ProjectVersion `gorm:"foreignKey:VersionID,ProjectID;references:ID,ProjectID" json:"-"`
}

// TableName keeps the client table apart from the server's tags table.
func (ProjectTag) TableName() string { return "client_project_tags" }

// LatestTag is the reserved tag that always names the latest version, the
// one no other version of the project is based on (artifact.LatestTag).
const LatestTag = artifact.LatestTag

// ProjectVersionSummary is a version as the version list and GetVersion
// return it. Manifest and Lock are not loaded; GetVersionFile serves them.
type ProjectVersionSummary struct {
	ProjectVersion
	Tags      []string `json:"tags"` // includes "latest" on the latest version
	Installed bool     `json:"installed"`
}

// WorkingCopyStatus compares pixi.toml and pixi.lock in the project
// directory with the installed version.
type WorkingCopyStatus string

const (
	WorkingCopyClean    WorkingCopyStatus = "clean"    // files hold the installed version or another version of the project
	WorkingCopyModified WorkingCopyStatus = "modified" // files hold changes that are in no version, e.g. hand-edited pixi.toml
	WorkingCopyMissing  WorkingCopyStatus = "missing"  // directory or pixi.toml is gone
	WorkingCopyNoBase   WorkingCopyStatus = "no_base"  // nothing installed to compare with
)

// VersionFile names one of the two files a version holds.
type VersionFile string

const (
	FileManifest VersionFile = artifact.ManifestFile
	FileLock     VersionFile = artifact.LockFile
)

// summaryColumns are the version columns read for summaries: everything
// but the file contents, which can be several MB per version.
var summaryColumns = []string{"id", "project_id", "base_version_id", "content_hash", "origin", "author", "description", "created_at"}

// ValidateTagName returns ErrInvalidTag when name cannot be put on a
// version: it applies the tag name rule of artifact.CheckTagName, which
// the server applies too. The error wraps both ErrInvalidTag and
// artifact.ErrInvalidTagName, and its message is the rule's. SetTag,
// CreateVersion and every other write that puts a tag on a version check
// it; a caller that makes several changes checks every name with it first,
// so none is made when one is refused.
func ValidateTagName(name string) error {
	if err := artifact.CheckTagName(name); err != nil {
		return invalidTagError{err}
	}
	return nil
}

// invalidTagError adds ErrInvalidTag to an error of the tag name rule
// without changing its message.
type invalidTagError struct{ err error }

func (e invalidTagError) Error() string   { return e.err.Error() }
func (e invalidTagError) Unwrap() []error { return []error{ErrInvalidTag, e.err} }

// checkTags trims tags, drops empty and repeated ones, and validates the
// rest.
func checkTags(tags []string) ([]string, error) {
	tags = cleanTags(tags)
	for _, t := range tags {
		if err := ValidateTagName(t); err != nil {
			return nil, err
		}
	}
	return tags, nil
}

// recordVersionRequest is everything recordVersion needs to write one
// version.
type recordVersionRequest struct {
	ProjectID uuid.UUID
	// EnvironmentSpecification is the complete pixi.toml and pixi.lock;
	// both are required.
	EnvironmentSpecification
	Origin VersionOrigin
	Author string
	// Description is the version's description, not the workspace's.
	Description string
	Tags        []string
}

// versionTx runs fn in a transaction while holding the lock that
// serializes every version write in this process. recordVersion and
// recordPulled read the project's latest version and record the new one on
// it, so two writers must not interleave between that read and the commit:
// both would record on the same base, and the unique index on the base
// would refuse the second. Callers of both go through here. Other processes
// write through the job runner of the one process that owns the data
// directory (see jobs.Owner).
func (s *Service) versionTx(ctx context.Context, fn func(tx *gorm.DB) error) error {
	s.versionMu.Lock()
	defer s.versionMu.Unlock()
	return s.db.WithContext(ctx).Transaction(fn)
}

// recordVersion validates the tags, records the new version on the
// project's latest version (a project with no versions gets a first
// version with no base), sets CreatedAt from the clock, computes
// ContentHash and the ID, and inserts the version and its tags in tx. Call
// it inside versionTx.
//
// It is one of exactly two functions that write client_project_versions,
// both through insertVersion: recordVersion for a version made on this
// machine, and recordPulled (RecordPulledVersion) for one that keeps the ID
// and creation time it was given by a server. No other code inserts a
// version row, and none updates one.
//
// Every call records a new version, even when another version of the
// project has the same content.
func (s *Service) recordVersion(tx *gorm.DB, req recordVersionRequest) (*ProjectVersion, error) {
	tags, err := checkTags(req.Tags)
	if err != nil {
		return nil, err
	}
	if err := checkComplete(req.EnvironmentSpecification); err != nil {
		return nil, err
	}
	if err := checkVersionText(req.Author, req.Description); err != nil {
		return nil, err
	}
	switch req.Origin {
	case OriginCreated, OriginResolved, OriginPulled, OriginRegistry:
	default:
		return nil, fmt.Errorf("unknown version origin %q", req.Origin)
	}
	if err := checkProjectExists(tx, req.ProjectID); err != nil {
		return nil, err
	}
	// The base is read here, in the transaction that inserts the version,
	// so it is the latest version at the moment of the write. Only a
	// project with no versions gives a version no base, which is the check
	// the unique index on the base cannot make (see BaseVersionID).
	latest, err := latestVersion(tx, req.ProjectID, "id")
	if err != nil {
		return nil, err
	}
	var base *string
	if latest != nil {
		base = &latest.ID
	}
	if err := tagsFree(tx, req.ProjectID, "", tags); err != nil {
		return nil, err
	}

	createdAt := s.now().UTC().Truncate(time.Microsecond)
	v := &ProjectVersion{
		ID: artifact.VersionID(artifact.VersionInputs{
			Base:      base,
			Manifest:  req.Manifest,
			Lock:      req.Lock,
			Author:    req.Author,
			CreatedAt: createdAt,
		}),
		ProjectID:                req.ProjectID,
		BaseVersionID:            base,
		EnvironmentSpecification: req.EnvironmentSpecification,
		ContentHash:              req.Hash(),
		Origin:                   req.Origin,
		Author:                   req.Author,
		Description:              req.Description,
		CreatedAt:                createdAt,
	}
	if err := insertVersion(tx, v, tags); err != nil {
		return nil, err
	}
	return v, nil
}

// insertVersion inserts v and tags on it in tx. recordVersion and
// recordPulled are its only callers; see recordVersion.
func insertVersion(tx *gorm.DB, v *ProjectVersion, tags []string) error {
	if err := tx.Create(v).Error; err != nil {
		return fmt.Errorf("inserting version %s: %w", ShortID(v.ID), err)
	}
	for _, name := range tags {
		if err := tx.Create(&ProjectTag{ProjectID: v.ProjectID, Name: name, VersionID: v.ID}).Error; err != nil {
			return fmt.Errorf("tagging version %s %q: %w", ShortID(v.ID), name, err)
		}
	}
	return nil
}

// checkComplete refuses a version without a pixi.toml or a pixi.lock.
// Every version is complete: without a lock it could not be installed as
// recorded.
func checkComplete(spec EnvironmentSpecification) error {
	if strings.TrimSpace(spec.Manifest) == "" {
		return fmt.Errorf("%w: a version needs a pixi.toml", ErrInvalidManifest)
	}
	if strings.TrimSpace(spec.Lock) == "" {
		return fmt.Errorf("%w: a version needs a pixi.lock", ErrInvalidRequest)
	}
	return nil
}

// checkVersionText refuses, with ErrInvalidRequest, an author or a
// description longer than a server stores (artifact.MaxAuthorLen and
// artifact.MaxDescriptionLen, in characters), so no version is recorded
// that a push could never send. recordVersion and checkPulled, which every
// version write goes through, call it.
func checkVersionText(author, description string) error {
	if n := utf8.RuneCountInString(author); n > artifact.MaxAuthorLen {
		return fmt.Errorf("%w: the author has %d characters, and a version's author has at most %d", ErrInvalidRequest, n, artifact.MaxAuthorLen)
	}
	if n := utf8.RuneCountInString(description); n > artifact.MaxDescriptionLen {
		return &FieldError{Field: "description", Reason: fmt.Sprintf("the description has %d characters, and a version's description has at most %d", n, artifact.MaxDescriptionLen)}
	}
	return nil
}

// newVersionDescription returns the description of a version made on this
// machine, trimmed, or a *FieldError for the description when it is empty
// or blank: every new version is named by its description (answer 8 of
// https://github.com/nebari-dev/nebi/issues/739). CreateProject,
// AdoptProject, CreateVersion and CreateResolvedVersion check it before
// anything is written. Versions recorded as they come, pulled, imported or
// rebased, are not checked: a version that already exists without a
// description keeps its empty one.
func newVersionDescription(description string) (string, error) {
	d := strings.TrimSpace(description)
	if d == "" {
		return "", &FieldError{Field: "description", Reason: "a new version needs a description"}
	}
	return d, nil
}

// checkProjectExists returns ErrNotFound when the project has no row.
func checkProjectExists(tx *gorm.DB, projectID uuid.UUID) error {
	var projects int64
	if err := tx.Model(&Project{}).Where("id = ?", projectID).Count(&projects).Error; err != nil {
		return fmt.Errorf("checking project %s: %w", projectID, err)
	}
	if projects == 0 {
		return fmt.Errorf("%w: project %s", ErrNotFound, projectID)
	}
	return nil
}

// tagsFree returns ErrTagExists when one of names already points at a
// version of the project other than versionID ("": any version).
func tagsFree(tx *gorm.DB, projectID uuid.UUID, versionID string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	var taken []ProjectTag
	if err := tx.Where("project_id = ? AND name IN ?", projectID, names).Find(&taken).Error; err != nil {
		return fmt.Errorf("checking tags: %w", err)
	}
	for _, t := range taken {
		if t.VersionID != versionID {
			return fmt.Errorf("%w: %q is on another version; move it with SetTag", ErrTagExists, t.Name)
		}
	}
	return nil
}

// latestWhere selects the latest version of a project: the one no other
// version of the project is based on. Its two arguments are the project
// ID, twice. latestVersion and versionCounts share it, so the latest
// version they report is the same one. NULL bases are left out of the
// subquery, since NOT IN with a NULL in the list matches nothing.
const latestWhere = `project_id = ? AND id NOT IN (SELECT base_version_id
	FROM client_project_versions WHERE project_id = ? AND base_version_id IS NOT NULL)`

// latestVersion returns the project's latest version, the one no other
// version of the project is based on, reading only cols (all when none
// are given), or nil when there is none. The versions of a project are one
// chain, so there is one such version.
func latestVersion(tx *gorm.DB, projectID uuid.UUID, cols ...string) (*ProjectVersion, error) {
	var list []ProjectVersion
	q := tx.Where(latestWhere, projectID, projectID).Limit(1)
	if len(cols) > 0 {
		q = q.Select(cols)
	}
	if err := q.Find(&list).Error; err != nil {
		return nil, fmt.Errorf("reading the latest version: %w", err)
	}
	if len(list) == 0 {
		return nil, nil
	}
	return &list[0], nil
}

// versionChain returns the project's versions in the order of the chain,
// newest first: the latest version (see latestVersion), then its base, and
// so on back to the first version. It reads only cols, which must include
// id and base_version_id. Creation times play no part: they come from the
// clocks of the machines that recorded the versions, which can disagree.
func versionChain(tx *gorm.DB, projectID uuid.UUID, cols ...string) ([]ProjectVersion, error) {
	latest, err := latestVersion(tx, projectID, "id")
	if err != nil || latest == nil {
		return nil, err
	}
	var all []ProjectVersion
	if err := tx.Select(cols).Where("project_id = ?", projectID).Find(&all).Error; err != nil {
		return nil, fmt.Errorf("listing versions: %w", err)
	}
	byID := make(map[string]int, len(all))
	for i, v := range all {
		byID[v.ID] = i
	}
	// Bases are hashed into IDs, so the chain has no loop; the length check
	// only keeps a damaged table from looping forever.
	out := make([]ProjectVersion, 0, len(all))
	for id := &latest.ID; id != nil && len(out) < len(all); {
		i, ok := byID[*id]
		if !ok {
			break
		}
		out = append(out, all[i])
		id = all[i].BaseVersionID
	}
	return out, nil
}

// versionByID returns a whole version of the project, or ErrNotFound.
func versionByID(tx *gorm.DB, projectID uuid.UUID, id string) (*ProjectVersion, error) {
	var v ProjectVersion
	err := tx.Where("id = ? AND project_id = ?", id, projectID).First(&v).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: version %s of project %s", ErrNotFound, ShortID(id), projectID)
	}
	if err != nil {
		return nil, fmt.Errorf("reading version %s: %w", ShortID(id), err)
	}
	return &v, nil
}

// ListVersions returns the project's versions in the order of the chain,
// newest first: the latest version, then its base, and so on back to the
// first version (see versionChain). Each comes with its tags ("latest" on
// the latest), origin and whether it is the installed one. File contents
// are left out; GetVersionFile serves them.
func (s *Service) ListVersions(ctx context.Context, projectID uuid.UUID) ([]ProjectVersionSummary, error) {
	var out []ProjectVersionSummary
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := projectIn(tx, projectID)
		if err != nil {
			return err
		}
		list, err := versionChain(tx, projectID, summaryColumns...)
		if err != nil {
			return err
		}
		out, err = summarize(tx, p, list)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetVersion returns one version of the project, like an entry of
// ListVersions. ref is a tag, "latest", a version ID or a prefix of one
// (see resolveRef).
func (s *Service) GetVersion(ctx context.Context, projectID uuid.UUID, ref string) (*ProjectVersionSummary, error) {
	var out *ProjectVersionSummary
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := projectIn(tx, projectID)
		if err != nil {
			return err
		}
		id, err := resolveRef(tx, p, ref)
		if err != nil {
			return err
		}
		v, err := versionByIDCols(tx, p.ID, id)
		if err != nil {
			return err
		}
		sums, err := summarize(tx, p, []ProjectVersion{*v})
		if err != nil {
			return err
		}
		out = &sums[0]
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// GetVersionFile returns the raw pixi.toml or pixi.lock of a version. ref
// names the version as for GetVersion.
func (s *Service) GetVersionFile(ctx context.Context, projectID uuid.UUID, ref string, file VersionFile) (string, error) {
	var col string
	switch file {
	case FileManifest:
		col = "manifest"
	case FileLock:
		col = "lock"
	default:
		return "", fmt.Errorf("unknown version file %q: use %q or %q", file, FileManifest, FileLock)
	}
	var v ProjectVersion
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := projectIn(tx, projectID)
		if err != nil {
			return err
		}
		id, err := resolveRef(tx, p, ref)
		if err != nil {
			return err
		}
		if err := tx.Select("id", col).Where("project_id = ? AND id = ?", projectID, id).First(&v).Error; err != nil {
			return fmt.Errorf("reading version %s: %w", ShortID(id), err)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	if file == FileManifest {
		return v.Manifest, nil
	}
	return v.Lock, nil
}

// ResolveVersion returns the whole version ref names: a tag, "latest", a
// version ID or a prefix of one (see resolveRef).
func (s *Service) ResolveVersion(ctx context.Context, projectID uuid.UUID, ref string) (*ProjectVersion, error) {
	var out *ProjectVersion
	err := s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		p, err := projectIn(tx, projectID)
		if err != nil {
			return err
		}
		id, err := resolveRef(tx, p, ref)
		if err != nil {
			return err
		}
		out, err = versionByID(tx, projectID, id)
		return err
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// SetTagRequest points a tag at a version.
type SetTagRequest struct {
	ProjectID uuid.UUID
	Name      string
	VersionID string
	// Move must be true to re-point a tag that already exists on another
	// version. Without it, SetTag returns ErrTagExists.
	Move bool
}

// SetTag creates a tag on a version of the project, or moves an existing
// one when req.Move is set. Setting a tag on the version it already points
// at changes nothing. Tags are local to this machine. It returns
// ErrInvalidRequest when req.VersionID is not set, and a *BusyError while
// the project's import has not ended (see checkNotImporting).
func (s *Service) SetTag(ctx context.Context, req SetTagRequest) (*ProjectTag, error) {
	if err := ValidateTagName(req.Name); err != nil {
		return nil, err
	}
	if req.VersionID == "" {
		return nil, fmt.Errorf("%w: a version ID is required", ErrInvalidRequest)
	}
	if err := s.checkNotImporting(ctx, req.ProjectID); err != nil {
		return nil, err
	}
	var out ProjectTag
	err := s.versionTx(ctx, func(tx *gorm.DB) error {
		if _, err := projectIn(tx, req.ProjectID); err != nil {
			return err
		}
		if _, err := versionByIDCols(tx, req.ProjectID, req.VersionID); err != nil {
			return err
		}
		var existing []ProjectTag
		if err := tx.Where("project_id = ? AND name = ?", req.ProjectID, req.Name).Find(&existing).Error; err != nil {
			return fmt.Errorf("reading tag %q: %w", req.Name, err)
		}
		if len(existing) == 0 {
			out = ProjectTag{ProjectID: req.ProjectID, Name: req.Name, VersionID: req.VersionID}
			if err := tx.Create(&out).Error; err != nil {
				return fmt.Errorf("creating tag %q: %w", req.Name, err)
			}
			return nil
		}
		out = existing[0]
		if out.VersionID == req.VersionID {
			return nil
		}
		if !req.Move {
			return fmt.Errorf("%w: %q is on another version; pass Move to re-point it", ErrTagExists, req.Name)
		}
		out.VersionID = req.VersionID
		if err := tx.Model(&ProjectTag{}).Where("project_id = ? AND name = ?", req.ProjectID, req.Name).
			Updates(map[string]any{"version_id": req.VersionID, "updated_at": time.Now()}).Error; err != nil {
			return fmt.Errorf("moving tag %q: %w", req.Name, err)
		}
		return tx.Where("project_id = ? AND name = ?", req.ProjectID, req.Name).First(&out).Error
	})
	if err != nil {
		return nil, err
	}
	return &out, nil
}

// ValidateTagDelete returns ErrInvalidTag when name can never be deleted:
// "latest", in any case, which is not stored. DeleteTag checks it; a caller
// that makes several changes checks every name with it first.
func ValidateTagDelete(name string) error {
	if strings.EqualFold(name, LatestTag) {
		return fmt.Errorf("%w: %q is reserved and cannot be deleted", ErrInvalidTag, name)
	}
	return nil
}

// DeleteTagRequest removes a tag.
type DeleteTagRequest struct {
	ProjectID uuid.UUID
	Name      string
	// VersionID, when set, is the full ID of the version the tag must be
	// on. It is checked in the transaction that deletes the tag, so a tag
	// another process moved since the caller read it is not deleted from
	// the version it is on now.
	VersionID string
}

// DeleteTag removes a tag. The version it pointed at stays. "latest" is not
// stored and cannot be deleted (see ValidateTagDelete). It returns
// ErrNotFound when the tag does not exist, or when req.VersionID is set and
// the tag is on another version; the tag then stays. It refuses with a
// *BusyError while the project's import has not ended (see
// checkNotImporting).
func (s *Service) DeleteTag(ctx context.Context, req DeleteTagRequest) error {
	if err := ValidateTagDelete(req.Name); err != nil {
		return err
	}
	if err := s.checkNotImporting(ctx, req.ProjectID); err != nil {
		return err
	}
	return s.versionTx(ctx, func(tx *gorm.DB) error {
		p, err := projectIn(tx, req.ProjectID)
		if err != nil {
			return err
		}
		q := tx.Where("project_id = ? AND name = ?", req.ProjectID, req.Name)
		if req.VersionID != "" {
			q = q.Where("version_id = ?", req.VersionID)
		}
		res := q.Delete(&ProjectTag{})
		if res.Error != nil {
			return fmt.Errorf("deleting tag %q: %w", req.Name, res.Error)
		}
		if res.RowsAffected > 0 {
			return nil
		}
		if req.VersionID != "" {
			return fmt.Errorf("%w: tag %q is not on version %s of project %s", ErrNotFound, req.Name, ShortID(req.VersionID), p.Name)
		}
		return fmt.Errorf("%w: tag %q of project %s", ErrNotFound, req.Name, p.Name)
	})
}

// WorkingCopyStatus says whether pixi.toml and pixi.lock in the project
// directory hold changes that are in no version, by content hash: they are
// clean when they hold the installed version or any other version of the
// project, and modified otherwise. A missing pixi.lock hashes as empty, so
// it is modified.
func (s *Service) WorkingCopyStatus(ctx context.Context, projectID uuid.UUID) (WorkingCopyStatus, error) {
	p, err := s.loadProject(ctx, projectID)
	if err != nil {
		return "", err
	}
	wc, err := readWorkingCopy(p.Path)
	if errors.Is(err, ErrWorkingCopyMissing) {
		return WorkingCopyMissing, nil
	}
	if err != nil {
		return "", err
	}
	if p.InstalledVersionID == nil {
		return WorkingCopyNoBase, nil
	}
	installed, err := versionByIDCols(s.db.WithContext(ctx), p.ID, *p.InstalledVersionID)
	if errors.Is(err, ErrNotFound) {
		return WorkingCopyNoBase, nil
	}
	if err != nil {
		return "", err
	}
	if wc.Hash() == installed.ContentHash {
		return WorkingCopyClean, nil
	}
	// The files of another version of the project are not changes that
	// are in no version: recording the project directory as a version
	// leaves the installed version as it is, and the directory then holds
	// the new version.
	if wc.HasLock {
		id, err := s.recordedVersionID(ctx, p.ID, wc)
		if err != nil {
			return "", err
		}
		if id != "" {
			return WorkingCopyClean, nil
		}
	}
	return WorkingCopyModified, nil
}

// versionByIDCols is versionByID without the file contents.
func versionByIDCols(tx *gorm.DB, projectID uuid.UUID, id string) (*ProjectVersion, error) {
	var list []ProjectVersion
	if err := tx.Select(summaryColumns).Where("id = ? AND project_id = ?", id, projectID).Find(&list).Error; err != nil {
		return nil, fmt.Errorf("reading version %s: %w", ShortID(id), err)
	}
	if len(list) == 0 {
		return nil, fmt.Errorf("%w: version %s of project %s", ErrNotFound, ShortID(id), projectID)
	}
	return &list[0], nil
}

// projectIn loads a project inside tx.
func projectIn(tx *gorm.DB, id uuid.UUID) (*Project, error) {
	var p Project
	err := tx.Where("id = ?", id).First(&p).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, fmt.Errorf("%w: project %s", ErrNotFound, id)
	}
	if err != nil {
		return nil, fmt.Errorf("loading project %s: %w", id, err)
	}
	return &p, nil
}

// summarize builds the summaries of list, versions of p, in order.
func summarize(tx *gorm.DB, p *Project, list []ProjectVersion) ([]ProjectVersionSummary, error) {
	if len(list) == 0 {
		return []ProjectVersionSummary{}, nil
	}
	latest, err := latestVersion(tx, p.ID, "id")
	if err != nil {
		return nil, err
	}

	var tags []ProjectTag
	if err := tx.Where("project_id = ?", p.ID).Order("name").Find(&tags).Error; err != nil {
		return nil, fmt.Errorf("reading tags: %w", err)
	}
	byVersion := make(map[string][]string)
	for _, t := range tags {
		byVersion[t.VersionID] = append(byVersion[t.VersionID], t.Name)
	}

	out := make([]ProjectVersionSummary, len(list))
	for i, v := range list {
		names := []string{}
		if latest != nil && v.ID == latest.ID {
			names = append(names, LatestTag)
		}
		names = append(names, byVersion[v.ID]...) // ordered by name
		out[i] = ProjectVersionSummary{
			ProjectVersion: v,
			Tags:           names,
			Installed:      p.InstalledVersionID != nil && *p.InstalledVersionID == v.ID,
		}
	}
	return out, nil
}

// versionCounts is the version data the project list shows.
type versionCounts struct {
	// Count is the number of versions of the project.
	Count int
	// Latest is the latest version's ID (see latestVersion); nil when
	// there are no versions.
	Latest *string
}

// versionCounts reports the project's version count and its latest version
// in one query.
func (s *Service) versionCounts(ctx context.Context, projectID uuid.UUID) (versionCounts, error) {
	var out versionCounts
	if err := s.db.WithContext(ctx).Raw(`SELECT
	(SELECT COUNT(*) FROM client_project_versions WHERE project_id = ?) AS count,
	(SELECT id FROM client_project_versions WHERE `+latestWhere+` LIMIT 1) AS latest`,
		projectID, projectID, projectID).Scan(&out).Error; err != nil {
		return versionCounts{}, fmt.Errorf("counting versions: %w", err)
	}
	return out, nil
}

// deleteProjectVersions deletes every tag and version of the project
// inside tx, the transaction that deletes the project row. Apart from it,
// only DeleteVersion, one head version at a time, and RebaseVersions, which
// records the versions it deletes again, delete versions.
func deleteProjectVersions(tx *gorm.DB, projectID uuid.UUID) error {
	if err := tx.Where("project_id = ?", projectID).Delete(&ProjectTag{}).Error; err != nil {
		return fmt.Errorf("deleting tags: %w", err)
	}
	if err := tx.Where("project_id = ?", projectID).Delete(&ProjectVersion{}).Error; err != nil {
		return fmt.Errorf("deleting versions: %w", err)
	}
	return nil
}

// workingCopy is pixi.toml and pixi.lock as read from a project directory.
type workingCopy struct {
	EnvironmentSpecification
	// HasLock is false when there is no pixi.lock; Lock is then empty.
	HasLock bool
}

// readWorkingCopy reads pixi.toml and pixi.lock from dir. It returns
// ErrWorkingCopyMissing when the directory or pixi.toml is gone, also when
// a regular file stands where the directory or one above it should be.
func readWorkingCopy(dir string) (workingCopy, error) {
	manifest, err := os.ReadFile(filepath.Join(dir, artifact.ManifestFile))
	if err != nil && dirGone(dir, err) {
		return workingCopy{}, fmt.Errorf("%w: no %s in %s", ErrWorkingCopyMissing, artifact.ManifestFile, dir)
	}
	if err != nil {
		return workingCopy{}, fmt.Errorf("reading %s: %w", artifact.ManifestFile, err)
	}
	wc := workingCopy{EnvironmentSpecification: EnvironmentSpecification{Manifest: string(manifest)}}
	lock, err := os.ReadFile(filepath.Join(dir, artifact.LockFile))
	switch {
	case err == nil:
		wc.Lock, wc.HasLock = string(lock), true
	case !isNotExist(err):
		return workingCopy{}, fmt.Errorf("reading %s: %w", artifact.LockFile, err)
	}
	return wc, nil
}

// isNotExist reports whether err, from a file system call on a path, means
// there is nothing at the path: it does not exist, or a component of it is
// a regular file, which is ENOTDIR on Unix. Windows reports a regular file
// in the path as ERROR_PATH_NOT_FOUND, which matches fs.ErrNotExist.
func isNotExist(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// dirGone reports whether err, from reading a file in dir, is because dir
// is gone: there is nothing at dir (see isNotExist), or a regular file
// stands at dir or above it, whatever error the system gave for reading
// through it.
func dirGone(dir string, err error) bool {
	return isNotExist(err) || fileInPath(dir)
}

// fileInPath reports whether the nearest of dir and the directories above
// it that exists is a regular file, so nothing can be below it.
func fileInPath(dir string) bool {
	for d := filepath.Clean(dir); ; {
		if info, err := os.Stat(d); err == nil {
			return !info.IsDir()
		}
		parent := filepath.Dir(d)
		if parent == d {
			return false
		}
		d = parent
	}
}
