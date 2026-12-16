package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/contenthash"
)

// MaxCreationTimeAhead is how far after the server's clock a pushed
// version's creation time may be (assumption 20 of
// https://github.com/nebari-dev/nebi/issues/733). It is the only check on a
// creation time.
const MaxCreationTimeAhead = 5 * time.Minute

// MaxPublicationsPerPush is the most publication records a push or a
// first push may carry: each costs several statements and an audit entry
// in the push's transaction, which on SQLite holds the write lock of the
// whole server (about 65 microseconds a record on SQLite and 180 on
// Postgres, so 6 and 30 ms for 100). A version is published under a few
// references before its push, far fewer than 100. A client with more
// pushes the version with the first 100 and sets the others with
// SetPublication, one request each.
const MaxPublicationsPerPush = 100

// MaxMissing bounds NotLatestError.Missing.
const MaxMissing = DefaultLimit

// PushedVersion is a version as a client pushes it. Every field but
// Publications is stored as it is sent, with CreatedAt in UTC at
// microsecond precision, the precision of its ID.
type PushedVersion struct {
	// ID is the version hash the client computed, artifact.VersionID of
	// the base, the two files, the author and the creation time.
	ID string
	// BaseVersionID is the version it is based on. Nil, or empty, for the
	// first version of a project.
	BaseVersionID *string
	// ContentHash is contenthash.Hash of the two files.
	ContentHash string
	Author      string
	Description string
	CreatedAt   time.Time
	// Manifest and Lock are the version's pixi.toml and pixi.lock.
	Manifest string
	Lock     string
	// Publications are the references the version was published under
	// before its push. They are stored in the transaction that accepts the
	// version, as SetPublication stores one.
	Publications []ReportedPublication
}

// VersionSummary is a version without its files, as the version list and
// a refused push return it.
type VersionSummary struct {
	ID            string
	BaseVersionID *string
	ContentHash   string
	Author        string
	Description   string
	CreatedAt     time.Time
	PushedBy      UserRef
	PushedAt      time.Time
}

// Version is a version with its files.
type Version struct {
	VersionSummary
	// Manifest and Lock are the version's pixi.toml and pixi.lock.
	Manifest string
	Lock     string
}

// PushResult is the answer to a push.
type PushResult struct {
	// Version is the version as stored.
	Version VersionSummary
	// Created is false when the version was already in the line: the push
	// was accepted again and changed nothing, its publications included.
	Created bool
	// LatestVersionID is the project's latest version after the push.
	LatestVersionID string
	// Publications are the version's publication records after the push,
	// in reference order.
	Publications []Publication
}

// CreateProjectRequest is a first push: the project's name and its first
// version.
type CreateProjectRequest struct {
	// Name follows artifact.CheckProjectName and is unique on the server.
	Name string
	// Version has no base.
	Version PushedVersion
}

// CreatedProject is the answer to a first push.
type CreatedProject struct {
	// Project is the project. When Created, its LatestVersionID is
	// Version.ID.
	Project Project
	// Role is the caller's role on it: RoleOwner when Created, and the
	// role the caller holds when the push was sent again.
	Role Role
	// Owners are the users and the groups that were given Owner, as
	// ProjectEntry.Owners has them: the caller when Created.
	Owners []Subject
	// Version is the project's first version, the one the push sent.
	Version VersionSummary
	// Latest is the project's latest version: Version when Created.
	Latest VersionSummary
	// VersionCount is how many versions the project's line has: 1 when
	// Created.
	VersionCount int
	// Publications are the first version's publication records.
	Publications []Publication
	// Created is false when the first push was sent again: the project
	// existed with the pushed version as its first version, and nothing
	// was written.
	Created bool
}

// ListVersionsRequest asks for a page of a project's line.
type ListVersionsRequest struct {
	// After, when set, is a version of the line: the list holds only the
	// versions that follow it. Empty lists the line from its first
	// version. A version that is not in the line is a
	// *VersionNotFoundError.
	After string
	// Page is the page. A cursor is issued for one project and one After,
	// and is refused with another (see ListVersions).
	Page PageRequest
}

// CreateProject is the first push of a project
// (https://github.com/nebari-dev/nebi/issues/733): it creates the project
// with the name, gives the caller Owner and records its first version and
// that version's publication records, all in one transaction, with the
// entries project.create, version.push and publication.set. Any signed-in
// caller may create a project.
//
// The checks, in order: the name follows the project name rule
// (ErrInvalidName); the version has no base and is valid (see
// PushVersion, checks 2 to 4); its publication records name a reference
// and a digest (an *InvalidFieldError); and no project on the server has
// the name, whether or not the caller can see it (ErrNameTaken). Two
// first pushes of one name that arrive together create one project: the
// other gets ErrNameTaken.
//
// A first push that is sent again is accepted again and changes nothing:
// when the project of that name has the pushed version as its first
// version and the caller can edit it, the answer is the project as it is
// now, with Created false, and nothing is written, no audit entry
// included. A project of that name with another first version, or one
// the caller cannot edit, is ErrNameTaken, which names no owner and no ID.
func (s *Service) CreateProject(ctx context.Context, caller Caller, req CreateProjectRequest) (*CreatedProject, error) {
	if err := artifact.CheckProjectName(req.Name); err != nil {
		return nil, invalidNameError{err}
	}
	if err := checkPublicationCount(req.Version, "version."); err != nil {
		return nil, err
	}
	if err := checkInputs(req.inputs()); err != nil {
		return nil, err
	}
	v := normalizePushed(req.Version)
	if err := checkPushedFields(v, "version."); err != nil {
		return nil, err
	}
	if v.BaseVersionID != nil {
		return nil, fmt.Errorf("%w: the first version of a project has no base, and this one is based on %s", ErrInvalidVersion, *v.BaseVersionID)
	}
	if err := s.checkPushed(v); err != nil {
		return nil, err
	}
	var out *CreatedProject
	err := s.transact(ctx, func(t tx) error {
		p := Project{ID: uuid.New(), CreatedBy: caller.User.ID, Name: req.Name, LatestVersionID: &v.ID}
		created, err := insertUnlessExists(t.DB, &p)
		if err != nil {
			return err
		}
		if !created {
			again, err := repeatedFirstPush(t.DB, caller, req.Name, v.ID)
			if err != nil {
				return err
			}
			if again == nil {
				return fmt.Errorf("%w: %q", ErrNameTaken, req.Name)
			}
			out = again
			return nil
		}
		if _, err := createShare(t, p.ID, SubjectUser, caller.User.ID, RoleOwner, caller.User.ID); err != nil {
			return err
		}
		if err := writeAudit(t, caller.User.ID, ActionProjectCreate, projectTarget(p), Details{
			"name":           p.Name,
			"owner_id":       caller.User.ID,
			"owner_username": caller.User.Username,
		}); err != nil {
			return err
		}
		row, err := insertVersion(t, caller, p, v, nil)
		if err != nil {
			return err
		}
		pubs, err := setPublications(t, caller, p, row.ID, v.Publications)
		if err != nil {
			return err
		}
		first := summaryOf(row, caller.User.Ref())
		out = &CreatedProject{
			Project:      p,
			Role:         RoleOwner,
			Owners:       []Subject{userSubject(caller.User)},
			Version:      first,
			Latest:       first,
			VersionCount: 1,
			Publications: pubs,
			Created:      true,
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// invalidNameError is the ErrInvalidName of a first push: the name rule's
// own error, which says what the rule is.
type invalidNameError struct{ err error }

func (e invalidNameError) Error() string   { return e.err.Error() }
func (e invalidNameError) Unwrap() []error { return []error{ErrInvalidName, e.err} }

// repeatedFirstPush returns the answer to a first push of the version
// firstID to the project named name, which exists, when that push was
// sent before: the project's first version is firstID and the caller can
// edit the project. It returns nil when it was not, for ErrNameTaken. It
// writes nothing.
func repeatedFirstPush(db *gorm.DB, caller Caller, name, firstID string) (*CreatedProject, error) {
	var p Project
	err := db.Take(&p, "name = ?", name).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		// Deleted since the insert found it: the name is not the
		// caller's project either.
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	_, role, err := authorize(db, caller, p.ID, RoleEdit)
	if errors.Is(err, ErrForbidden) || errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	first, err := readSummary(db, p.ID, firstID)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if first.BaseVersionID != nil || p.LatestVersionID == nil {
		return nil, nil // in the line, and not its first version
	}
	latest, err := readSummary(db, p.ID, *p.LatestVersionID)
	if err != nil {
		return nil, err
	}
	// The line only grows and holds every version of the project, so its
	// length is the number of rows.
	var n int64
	if err := db.Model(&ProjectVersion{}).Where("project_id = ?", p.ID).Count(&n).Error; err != nil {
		return nil, err
	}
	owners, err := projectOwners(db, []uuid.UUID{p.ID})
	if err != nil {
		return nil, err
	}
	pubs, err := versionPublications(db, p.ID, firstID)
	if err != nil {
		return nil, err
	}
	return &CreatedProject{
		Project:      p,
		Role:         role,
		Owners:       owners[p.ID],
		Version:      *first,
		Latest:       *latest,
		VersionCount: int(n),
		Publications: pubs,
	}, nil
}

// PushVersion pushes one version to a project's line, with its
// publication records. The checks, in order, as
// https://github.com/nebari-dev/nebi/issues/733 orders them, so that a
// caller who cannot edit the project learns nothing about the version:
//
//  1. the caller can edit the project (ErrNotFound, ErrForbidden);
//  2. pixi.toml parses and pixi.lock is not empty (ErrInvalidVersion);
//  3. the version hash and the content hash are the ones its fields hash
//     to (ErrVersionIDMismatch);
//  4. the creation time is at most MaxCreationTimeAhead after the
//     server's clock (a *CreationTimeError);
//  5. the line rule: its base is the project's latest version (a
//     *NotLatestError, whose details are read after the push's
//     transaction: see Service.notLatest).
//
// The fields are checked after 1 and before 2, each refusal an
// *InvalidFieldError that names the field: there are at most
// MaxPublicationsPerPush publication records, every string is text both
// drivers store as it is (checkInputs; a pixi.toml or a pixi.lock that is
// not is ErrInvalidVersion), the creation time can be stored and given
// back (checkCreationTime), and each publication record names a reference
// and a digest.
//
// The line rule is one conditional write, the move of the project's
// LatestVersionID from the base to the version, in the transaction that
// inserts the version, so of two pushes on one base that arrive together
// exactly one is accepted. A version that is already in the line is
// accepted again and changes nothing, its publication records included:
// Created is false and nothing is written, so a client that lost the
// answer to a push can send it again. An accepted version writes
// version.push, and publication.set for each record it sets.
func (s *Service) PushVersion(ctx context.Context, caller Caller, projectID uuid.UUID, pushed PushedVersion) (*PushResult, error) {
	// The role is checked first, outside the transaction, so that checks 2
	// to 4, which hash several MB, do not hold the SQLite write lock. It
	// is checked again in the transaction of the write.
	if _, _, err := s.Authorize(ctx, caller, projectID, RoleEdit); err != nil {
		return nil, err
	}
	if err := checkPublicationCount(pushed, ""); err != nil {
		return nil, err
	}
	if err := checkInputs(pushed.inputs("")); err != nil {
		return nil, err
	}
	v := normalizePushed(pushed)
	if err := checkPushedFields(v, ""); err != nil {
		return nil, err
	}
	if err := s.checkPushed(v); err != nil {
		return nil, err
	}
	var out *PushResult
	err := s.transactRetrying(ctx, func(t tx) error {
		p, _, err := authorize(t.DB, caller, projectID, RoleEdit)
		if err != nil {
			return err
		}
		res, err := pushInto(t, caller, *p, v)
		out = res
		return err
	})
	if errors.Is(err, errNotLatestBase) {
		return nil, s.notLatest(ctx, caller, projectID, v.BaseVersionID)
	}
	if err != nil {
		return nil, err
	}
	return out, nil
}

// errNotLatestBase is pushInto's refusal of a version whose base is not
// the latest version. PushVersion answers it with s.notLatest, after the
// transaction, so that the walk of the line its details need does not hold
// the SQLite write lock of the whole server.
var errNotLatestBase = errors.New("the base is not the latest version")

// pushInto applies the line rule to v on p, read in t, and records it.
func pushInto(t tx, caller Caller, p Project, v PushedVersion) (*PushResult, error) {
	repeat, err := repeatedPush(t.DB, p, v.ID)
	if repeat != nil || err != nil {
		return repeat, err
	}
	if v.BaseVersionID == nil || p.LatestVersionID == nil || *v.BaseVersionID != *p.LatestVersionID {
		return nil, errNotLatestBase
	}
	// The line rule: the latest version moves from the base to v only if
	// it is still the base. On Postgres a push that committed in between
	// makes this update match no row; on SQLite the transaction holds the
	// write lock from its start, so p is current.
	res := t.Model(&Project{}).
		Where("id = ? AND latest_version_id = ?", p.ID, *v.BaseVersionID).
		Updates(map[string]any{"latest_version_id": v.ID, "updated_at": t.now()})
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected != 1 {
		// Another push moved the latest version first. It may have been
		// this same version.
		repeat, err := repeatedPush(t.DB, p, v.ID)
		if repeat != nil || err != nil {
			return repeat, err
		}
		return nil, errNotLatestBase
	}
	row, err := insertVersion(t, caller, p, v, p.LatestVersionID)
	if err != nil {
		return nil, err
	}
	pubs, err := setPublications(t, caller, p, row.ID, v.Publications)
	if err != nil {
		return nil, err
	}
	return &PushResult{Version: summaryOf(row, caller.User.Ref()), Created: true, LatestVersionID: row.ID, Publications: pubs}, nil
}

// repeatedPush returns the answer to a push of a version that is already
// in p's line, or nil when it is not.
func repeatedPush(db *gorm.DB, p Project, id string) (*PushResult, error) {
	v, err := readSummary(db, p.ID, id)
	if errors.Is(err, ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	latest, err := latestVersionID(db, p.ID)
	if err != nil {
		return nil, err
	}
	pubs, err := versionPublications(db, p.ID, id)
	if err != nil {
		return nil, err
	}
	out := &PushResult{Version: *v, Publications: pubs}
	if latest != nil {
		out.LatestVersionID = *latest
	}
	return out, nil
}

// insertVersion inserts v in p's line, pushed by the caller now, and
// writes version.push with the latest version before (nil for a first
// push) and after.
func insertVersion(t tx, caller Caller, p Project, v PushedVersion, latestBefore *string) (ProjectVersion, error) {
	row := ProjectVersion{
		ProjectID:     p.ID,
		ID:            v.ID,
		BaseVersionID: v.BaseVersionID,
		ContentHash:   v.ContentHash,
		Author:        v.Author,
		Description:   v.Description,
		CreatedAt:     v.CreatedAt,
		PushedBy:      caller.User.ID,
		PushedAt:      t.now(),
		Manifest:      v.Manifest,
		Lock:          v.Lock,
	}
	if err := t.Create(&row).Error; err != nil {
		return ProjectVersion{}, fmt.Errorf("inserting version %s: %w", v.ID, err)
	}
	if err := writeAudit(t, caller.User.ID, ActionVersionPush, projectTarget(p), Details{
		"version_id":        v.ID,
		"base_version_id":   v.BaseVersionID,
		"latest_version_id": Change{Old: latestBefore, New: v.ID},
	}); err != nil {
		return ProjectVersion{}, err
	}
	return row, nil
}

// normalizePushed gives an empty base as nil, which is how
// artifact.VersionID hashes it, and the creation time in UTC with
// microseconds, the precision of the hash.
func normalizePushed(v PushedVersion) PushedVersion {
	if v.BaseVersionID != nil && *v.BaseVersionID == "" {
		v.BaseVersionID = nil
	}
	v.CreatedAt = utcMicro(v.CreatedAt)
	return v
}

// checkPublicationCount refuses a pushed version with more than
// MaxPublicationsPerPush publication records, as an *InvalidFieldError for
// its publications, named with prefix. It runs before the other field
// checks, which read every record.
func checkPublicationCount(v PushedVersion, prefix string) error {
	if n := len(v.Publications); n > MaxPublicationsPerPush {
		return invalidField(prefix+"publications", fmt.Sprintf(
			"a push carries at most %d publication records, and this one has %d: push with %d and set the others one at a time",
			MaxPublicationsPerPush, n, MaxPublicationsPerPush))
	}
	return nil
}

// checkPushedFields checks the fields of v, normalized, that its other
// checks do not read: the creation time can be stored and given back
// (checkCreationTime), and each publication record names a reference and
// a digest. prefix starts the names of v's fields in the request, such as
// "version." in a first push. The strings of v are checked before it
// (checkInputs).
func checkPushedFields(v PushedVersion, prefix string) error {
	if err := checkCreationTime(v.CreatedAt, prefix+"created_at"); err != nil {
		return err
	}
	for i, rp := range v.Publications {
		if part := rp.emptyPart(); part != "" {
			return invalidField(fmt.Sprintf("%spublications[%d].%s", prefix, i, part), recordNeeds)
		}
	}
	return nil
}

// checkPushed runs checks 2 to 4 of PushVersion on v, whose fields have
// been checked (checkPushedFields). Nothing in an error quotes the files
// beyond what the pixi.toml parser reports to the caller who sent them.
func (s *Service) checkPushed(v PushedVersion) error {
	if _, err := artifact.ParseManifest(v.Manifest); err != nil {
		return fmt.Errorf("%w: pixi.toml: %w", ErrInvalidVersion, err)
	}
	if strings.TrimSpace(v.Lock) == "" {
		return fmt.Errorf("%w: pixi.lock is empty", ErrInvalidVersion)
	}
	want := artifact.VersionID(artifact.VersionInputs{
		Base:      v.BaseVersionID,
		Manifest:  v.Manifest,
		Lock:      v.Lock,
		Author:    v.Author,
		CreatedAt: v.CreatedAt,
	})
	if v.ID != want {
		return fmt.Errorf("%w: the version ID is %q, and its base, files, author and creation time hash to %s", ErrVersionIDMismatch, v.ID, want)
	}
	if hash := contenthash.Hash(v.Manifest, v.Lock); v.ContentHash != hash {
		return fmt.Errorf("%w: the content hash is %q, and its files hash to %s", ErrVersionIDMismatch, v.ContentHash, hash)
	}
	if now := s.now(); v.CreatedAt.After(now.Add(MaxCreationTimeAhead)) {
		return &CreationTimeError{CreatedAt: v.CreatedAt, ServerTime: now}
	}
	return nil
}

// notLatest is the *NotLatestError of a push based on base to the project,
// which the push's transaction refused. It reads the line in a snapshot of
// its own (s.snapshot): counting a long line walks all of it, and on
// SQLite the push's transaction holds the write lock of the whole server.
//
// So the details are the line as it is just after the refusal, not as the
// refusal saw it. Lines only grow, so the line may have grown in between:
// the latest version and the missing versions are then the newer ones, and
// they still answer the refusal, as the base is still not the latest
// version. A version pushed in between that is the pushed version itself
// is among the missing ones, and the push sent again is accepted as the
// repeat it is. A project deleted, or a role lost, in between is
// ErrNotFound or ErrForbidden, as the push would be now.
func (s *Service) notLatest(ctx context.Context, caller Caller, projectID uuid.UUID, base *string) error {
	var e *NotLatestError
	err := s.snapshot(ctx, func(db *gorm.DB) error {
		if _, _, err := authorize(db, caller, projectID, RoleEdit); err != nil {
			return err
		}
		var err error
		e, err = notLatestIn(db, projectID, base)
		return err
	})
	if err != nil {
		return err
	}
	return e
}

// notLatestIn reads the *NotLatestError of a push based on base to the
// project in db.
func notLatestIn(db *gorm.DB, projectID uuid.UUID, base *string) (*NotLatestError, error) {
	latest, err := latestVersionID(db, projectID)
	if err != nil {
		return nil, err
	}
	e := &NotLatestError{}
	if latest != nil {
		e.LatestVersionID = *latest
	}
	start := base
	if base != nil {
		in, err := versionExists(db, projectID, *base)
		if err != nil {
			return nil, err
		}
		e.BaseInLine = in
		if !in {
			start = nil
		}
	}
	missing, err := lineAfter(db, projectID, start, MaxMissing)
	if err != nil {
		return nil, err
	}
	e.Missing = missing
	e.MissingCount = len(missing)
	if len(missing) == MaxMissing {
		if e.MissingCount, err = countAfter(db, projectID, start); err != nil {
			return nil, err
		}
	}
	return e, nil
}

// versionsListName names the cursors of ListVersions for one project and
// one After, so a cursor is refused for another project or another After.
func versionsListName(projectID uuid.UUID, after string) string {
	return "versions/" + projectID.String() + "/" + after
}

// ListVersions returns a page of a project's line in the order of its
// bases, first version first, without files. It needs Can view.
//
// After and the page combine as follows. After says where the list
// starts: with it, the list holds only the versions that follow that
// version. The page's cursor continues the list it was issued for: the
// next page starts after the last version of the page before. A cursor is
// issued for one project and one After, and with another project or
// another After it is an *InvalidParameterError for "cursor"; a client
// that reads a list page by page sends the same After with every cursor.
//
// Each page is a keyed read: it follows the bases from the version it
// starts after, one index lookup per version, for at most limit+1
// versions, so a page costs the same at the end of a line of thousands of
// versions as at its start, on both drivers. A line only grows at its end,
// so a version pushed during a read is not skipped or repeated: it shows
// on the last page.
func (s *Service) ListVersions(ctx context.Context, caller Caller, projectID uuid.UUID, req ListVersionsRequest) (Page[VersionSummary], error) {
	db := s.db.WithContext(ctx)
	if _, _, err := authorize(db, caller, projectID, RoleView); err != nil {
		return Page[VersionSummary]{}, err
	}
	if err := checkInputs(req.inputs()); err != nil {
		return Page[VersionSummary]{}, err
	}
	q, err := parsePage(versionsListName(projectID, req.After), 1, req.Page)
	if err != nil {
		return Page[VersionSummary]{}, err
	}
	var start *string
	if req.After != "" {
		in, err := versionExists(db, projectID, req.After)
		if err != nil {
			return Page[VersionSummary]{}, err
		}
		if !in {
			return Page[VersionSummary]{}, versionNotFound(projectID, req.After)
		}
		start = &req.After
	}
	if q.after != nil {
		in, err := versionExists(db, projectID, q.after[0])
		if err != nil {
			return Page[VersionSummary]{}, err
		}
		if !in {
			return Page[VersionSummary]{}, q.invalidCursor()
		}
		start = &q.after[0]
	}
	rows, err := lineAfter(db, projectID, start, q.limit+1)
	if err != nil {
		return Page[VersionSummary]{}, err
	}
	return page(q, rows, func(v VersionSummary) []string { return []string{v.ID} }), nil
}

// GetVersion returns one version of a project's line with its files. It
// needs Can view, and returns a *VersionNotFoundError for a version that
// is not in the line.
func (s *Service) GetVersion(ctx context.Context, caller Caller, projectID uuid.UUID, versionID string) (*Version, error) {
	db := s.db.WithContext(ctx)
	if _, _, err := authorize(db, caller, projectID, RoleView); err != nil {
		return nil, err
	}
	if err := checkInputs([]input{{name: "version", value: versionID, kind: inParameter}}); err != nil {
		return nil, err
	}
	var row versionRow
	res := db.Table("project_versions").
		Select(versionColumns+", project_versions.manifest, project_versions.lock").
		Joins("LEFT JOIN users ON users.id = project_versions.pushed_by").
		Where("project_versions.project_id = ? AND project_versions.id = ?", projectID, versionID).
		Limit(1).
		Scan(&row)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, versionNotFound(projectID, versionID)
	}
	return &Version{VersionSummary: row.summary(), Manifest: row.Manifest, Lock: row.Lock}, nil
}

// versionRow is a version as the reads scan it: the columns of a summary,
// the username of who pushed it and, when they are read, the files.
type versionRow struct {
	ID               string
	BaseVersionID    *string
	ContentHash      string
	Author           string
	Description      string
	CreatedAt        time.Time
	PushedBy         uuid.UUID
	PushedByUsername string
	PushedAt         time.Time
	Manifest         string
	Lock             string
}

// versionColumns are the columns of a versionRow, from project_versions
// joined with users on pushed_by. They leave out the files.
const versionColumns = "project_versions.id, project_versions.base_version_id, project_versions.content_hash, " +
	"project_versions.author, project_versions.description, project_versions.created_at, " +
	"project_versions.pushed_by, users.username AS pushed_by_username, project_versions.pushed_at"

func (r versionRow) summary() VersionSummary {
	return VersionSummary{
		ID:            r.ID,
		BaseVersionID: r.BaseVersionID,
		ContentHash:   r.ContentHash,
		Author:        r.Author,
		Description:   r.Description,
		CreatedAt:     r.CreatedAt.UTC(),
		PushedBy:      UserRef{ID: r.PushedBy, Username: r.PushedByUsername},
		PushedAt:      r.PushedAt.UTC(),
	}
}

// summaryOf is the summary of a row just inserted by the user.
func summaryOf(v ProjectVersion, pushedBy UserRef) VersionSummary {
	return VersionSummary{
		ID:            v.ID,
		BaseVersionID: v.BaseVersionID,
		ContentHash:   v.ContentHash,
		Author:        v.Author,
		Description:   v.Description,
		CreatedAt:     v.CreatedAt.UTC(),
		PushedBy:      pushedBy,
		PushedAt:      v.PushedAt.UTC(),
	}
}

// readSummary returns one version of the project without its files, or
// ErrNotFound.
func readSummary(db *gorm.DB, projectID uuid.UUID, id string) (*VersionSummary, error) {
	var row versionRow
	res := db.Table("project_versions").
		Select(versionColumns).
		Joins("LEFT JOIN users ON users.id = project_versions.pushed_by").
		Where("project_versions.project_id = ? AND project_versions.id = ?", projectID, id).
		Limit(1).
		Scan(&row)
	if res.Error != nil {
		return nil, res.Error
	}
	if res.RowsAffected == 0 {
		return nil, fmt.Errorf("version %s of project %s: %w", id, projectID, ErrNotFound)
	}
	v := row.summary()
	return &v, nil
}

// latestVersionID reads the project's latest version as it is now: on
// Postgres a statement in a transaction sees what other transactions
// committed before it.
func latestVersionID(db *gorm.DB, projectID uuid.UUID) (*string, error) {
	var p Project
	if err := db.Select("latest_version_id").Take(&p, "id = ?", projectID).Error; err != nil {
		return nil, err
	}
	return p.LatestVersionID, nil
}

// versionExists says whether the version is in the project's line.
func versionExists(db *gorm.DB, projectID uuid.UUID, id string) (bool, error) {
	var n int64
	if err := db.Model(&ProjectVersion{}).Where("project_id = ? AND id = ?", projectID, id).Count(&n).Error; err != nil {
		return false, err
	}
	return n > 0, nil
}

// lineStart is the first step of a walk of a project's line: the version
// based on start, or the first version when start is nil.
func lineStart(start *string) (string, []any) {
	if start == nil {
		return "base_version_id IS NULL", nil
	}
	return "base_version_id = ?", []any{*start}
}

// lineAfter returns, first first, up to limit versions of the project's
// line that follow start, or that start the line when start is nil. It
// follows the bases with a recursive query that stops after limit
// versions, each found through the unique index on the project and the
// base, so it reads no more of the line than it returns.
func lineAfter(db *gorm.DB, projectID uuid.UUID, start *string, limit int) ([]VersionSummary, error) {
	cond, condArgs := lineStart(start)
	args := append([]any{projectID}, condArgs...)
	args = append(args, projectID, limit, projectID)
	sql := `WITH RECURSIVE line(id, depth) AS (
	SELECT id, 1 FROM project_versions WHERE project_id = ? AND ` + cond + `
	UNION ALL
	SELECT v.id, line.depth + 1 FROM line JOIN project_versions v ON v.project_id = ? AND v.base_version_id = line.id
	WHERE line.depth < ?
)
SELECT ` + versionColumns + ` FROM line
JOIN project_versions ON project_versions.project_id = ? AND project_versions.id = line.id
LEFT JOIN users ON users.id = project_versions.pushed_by
ORDER BY line.depth`
	var rows []versionRow
	if err := db.Raw(sql, args...).Scan(&rows).Error; err != nil {
		return nil, fmt.Errorf("reading the line of project %s: %w", projectID, err)
	}
	out := make([]VersionSummary, len(rows))
	for i, r := range rows {
		out[i] = r.summary()
	}
	return out, nil
}

// countAfter counts the versions of the project's line that follow start,
// or the whole line when start is nil. It walks the line's IDs, so it is
// for a refused push, not for a page.
func countAfter(db *gorm.DB, projectID uuid.UUID, start *string) (int, error) {
	cond, condArgs := lineStart(start)
	args := append([]any{projectID}, condArgs...)
	args = append(args, projectID)
	sql := `WITH RECURSIVE line(id) AS (
	SELECT id FROM project_versions WHERE project_id = ? AND ` + cond + `
	UNION ALL
	SELECT v.id FROM line JOIN project_versions v ON v.project_id = ? AND v.base_version_id = line.id
)
SELECT COUNT(*) FROM line`
	var n int
	if err := db.Raw(sql, args...).Scan(&n).Error; err != nil {
		return 0, fmt.Errorf("counting the line of project %s: %w", projectID, err)
	}
	return n, nil
}

// projectTarget is the target of an entry about the project.
func projectTarget(p Project) auditTarget {
	return auditTarget{Kind: TargetProject, ID: p.ID.String(), Name: p.Name}
}
