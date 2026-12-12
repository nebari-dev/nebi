package core

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

// PublicationRef is a reference a version is published under: a registry
// host, a repository and a tag. It names one version of a project.
type PublicationRef struct {
	Host       string
	Repository string
	Tag        string
}

// ReportedPublication is a publication record as a client reports it: the
// reference and the digest of what was published there. It holds no
// credential.
type ReportedPublication struct {
	PublicationRef
	Digest string
}

// Publication is a publication record as the server holds it.
type Publication struct {
	PublicationRef
	VersionID string
	Digest    string
	// ReportedBy is the user who sent the record, and ReportedAt when.
	ReportedBy UserRef
	ReportedAt time.Time
}

// SetPublicationRequest sets the record of a reference, or moves it to
// another version.
type SetPublicationRequest struct {
	// VersionID is a version of the project's line.
	VersionID string
	PublicationRef
	Digest string
}

// PublicationWrite is the answer to SetPublication.
type PublicationWrite struct {
	// Publication is the record as it is after the write.
	Publication Publication
	// Changed is false when the record was already on the version with
	// the digest: nothing was written.
	Changed bool
}

// recordNeeds is the reason a record or a reference with an empty part
// is refused.
const recordNeeds = "a publication record needs a host, a repository, a tag and a digest"

// emptyPart is the name of the first empty part of the reference, or ""
// when it has none.
func (r PublicationRef) emptyPart() string {
	for _, f := range []struct{ name, value string }{
		{"host", r.Host}, {"repository", r.Repository}, {"tag", r.Tag},
	} {
		if f.value == "" {
			return f.name
		}
	}
	return ""
}

// emptyPart is the name of the first empty part of the record, its digest
// included, or "" when it has none.
func (r ReportedPublication) emptyPart() string {
	if part := r.PublicationRef.emptyPart(); part != "" {
		return part
	}
	if r.Digest == "" {
		return "digest"
	}
	return ""
}

// publicationsListName names the cursors of ListPublications for one
// project.
func publicationsListName(projectID uuid.UUID) string {
	return "publications/" + projectID.String()
}

// ListPublications returns a page of the project's publication records,
// in reference order: host, repository, then tag, byte by byte. It needs
// Can view. The cursor is issued for one project.
func (s *Service) ListPublications(ctx context.Context, caller Caller, projectID uuid.UUID, req PageRequest) (Page[Publication], error) {
	db := s.db.WithContext(ctx)
	if _, _, err := authorize(db, caller, projectID, RoleView); err != nil {
		return Page[Publication]{}, err
	}
	q, err := parsePage(publicationsListName(projectID), 3, req)
	if err != nil {
		return Page[Publication]{}, err
	}
	host, repo, tag := byteSort(db, "project_publications.host"), byteSort(db, "project_publications.repository"), byteSort(db, "project_publications.tag")
	query := publicationQuery(db).Where("project_publications.project_id = ?", projectID)
	if q.after != nil {
		h, r, t := q.after[0], q.after[1], q.after[2]
		query = query.Where("("+host+" > ? OR ("+host+" = ? AND ("+repo+" > ? OR ("+repo+" = ? AND "+tag+" > ?))))", h, h, r, r, t)
	}
	rows, err := scanPublications(query.Order(host + ", " + repo + ", " + tag).Limit(q.limit + 1))
	if err != nil {
		return Page[Publication]{}, err
	}
	return page(q, rows, func(p Publication) []string { return []string{p.Host, p.Repository, p.Tag} }), nil
}

// SetPublication sets the record of a reference on a version of the
// project's line, or moves it there from another version, with the
// digest. It needs Can edit. A version that is not in the line is a
// *VersionNotFoundError, and an empty version ID, reference part or digest
// an *InvalidFieldError. There is no comparison: the last write wins, as
// the tag in the registry has already moved. A write that changes nothing
// is accepted and writes nothing; any other writes publication.set.
func (s *Service) SetPublication(ctx context.Context, caller Caller, projectID uuid.UUID, req SetPublicationRequest) (*PublicationWrite, error) {
	rp := ReportedPublication{PublicationRef: req.PublicationRef, Digest: req.Digest}
	var out *PublicationWrite
	err := s.transactRetrying(ctx, func(t tx) error {
		p, _, err := authorize(t.DB, caller, projectID, RoleEdit)
		if err != nil {
			return err
		}
		if err := checkInputs(req.inputs()); err != nil {
			return err
		}
		if req.VersionID == "" {
			return invalidField("version_id", "a publication record needs a version")
		}
		if part := rp.emptyPart(); part != "" {
			return invalidField(part, recordNeeds)
		}
		in, err := versionExists(t.DB, p.ID, req.VersionID)
		if err != nil {
			return err
		}
		if !in {
			return versionNotFound(p.ID, req.VersionID)
		}
		pub, changed, err := setPublication(t, caller, *p, req.VersionID, rp)
		if err != nil {
			return err
		}
		out = &PublicationWrite{Publication: pub, Changed: changed}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RemovePublication removes the record of a reference. It needs Can edit.
// A reference with an empty part is an *InvalidParameterError: the
// reference is the query of the delete. It succeeds when the project has
// no record of the reference, and then writes nothing; else it writes
// publication.remove. It says whether it removed a record.
func (s *Service) RemovePublication(ctx context.Context, caller Caller, projectID uuid.UUID, ref PublicationRef) (bool, error) {
	var removed bool
	err := s.transactRetrying(ctx, func(t tx) error {
		removed = false
		p, _, err := authorize(t.DB, caller, projectID, RoleEdit)
		if err != nil {
			return err
		}
		if err := checkInputs(ref.inputs()); err != nil {
			return err
		}
		if part := ref.emptyPart(); part != "" {
			return invalidParameter(part, "", "a reference needs a host, a repository and a tag")
		}
		cur, err := lockedPublication(t, p.ID, ref)
		if err != nil || cur == nil {
			return err
		}
		res := t.Where("project_id = ? AND host = ? AND repository = ? AND tag = ? AND version_id = ? AND digest = ?",
			p.ID, ref.Host, ref.Repository, ref.Tag, cur.VersionID, cur.Digest).
			Delete(&ProjectPublication{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errRetry
		}
		removed = true
		return writeAudit(t, caller.User.ID, ActionPublicationRemove, projectTarget(*p), Details{
			"host":       ref.Host,
			"repository": ref.Repository,
			"tag":        ref.Tag,
			"version_id": cur.VersionID,
			"digest":     cur.Digest,
		})
	})
	if err != nil {
		return false, err
	}
	return removed, nil
}

// setPublications sets each record on the version, as a push carries
// them, and returns the version's records afterwards.
func setPublications(t tx, caller Caller, p Project, versionID string, rps []ReportedPublication) ([]Publication, error) {
	for _, rp := range rps {
		if _, _, err := setPublication(t, caller, p, versionID, rp); err != nil {
			return nil, err
		}
	}
	return versionPublications(t.DB, p.ID, versionID)
}

// setPublication sets the record of rp's reference on the version, which
// is in p's line, and writes publication.set when that changes something.
// The write is conditional on the record read: when another transaction
// changed it in between, the transaction is run again.
func setPublication(t tx, caller Caller, p Project, versionID string, rp ReportedPublication) (Publication, bool, error) {
	cur, err := lockedPublication(t, p.ID, rp.PublicationRef)
	if err != nil {
		return Publication{}, false, err
	}
	if cur != nil && cur.VersionID == versionID && cur.Digest == rp.Digest {
		pub, err := readPublication(t.DB, p.ID, rp.PublicationRef)
		return pub, false, err
	}
	now := t.now()
	details := Details{
		"host":       rp.Host,
		"repository": rp.Repository,
		"tag":        rp.Tag,
	}
	if cur == nil {
		created, err := insertUnlessExists(t.DB, &ProjectPublication{
			ProjectID:  p.ID,
			Host:       rp.Host,
			Repository: rp.Repository,
			Tag:        rp.Tag,
			VersionID:  versionID,
			Digest:     rp.Digest,
			ReportedBy: caller.User.ID,
			ReportedAt: now,
		})
		if err != nil {
			return Publication{}, false, err
		}
		if !created {
			return Publication{}, false, errRetry
		}
		details["version_id"] = Change{Old: nil, New: versionID}
		details["digest"] = Change{Old: nil, New: rp.Digest}
	} else {
		res := t.Model(&ProjectPublication{}).
			Where("project_id = ? AND host = ? AND repository = ? AND tag = ? AND version_id = ? AND digest = ?",
				p.ID, rp.Host, rp.Repository, rp.Tag, cur.VersionID, cur.Digest).
			Updates(map[string]any{"version_id": versionID, "digest": rp.Digest, "reported_by": caller.User.ID, "reported_at": now})
		if res.Error != nil {
			return Publication{}, false, res.Error
		}
		if res.RowsAffected != 1 {
			return Publication{}, false, errRetry
		}
		details["version_id"] = Change{Old: cur.VersionID, New: versionID}
		details["digest"] = Change{Old: cur.Digest, New: rp.Digest}
	}
	if err := writeAudit(t, caller.User.ID, ActionPublicationSet, projectTarget(p), details); err != nil {
		return Publication{}, false, err
	}
	return Publication{
		PublicationRef: rp.PublicationRef,
		VersionID:      versionID,
		Digest:         rp.Digest,
		ReportedBy:     caller.User.Ref(),
		ReportedAt:     now,
	}, true, nil
}

// lockedPublication reads the record of the reference, or nil. On
// Postgres it locks the row until the transaction ends, so a write that
// follows does not lose to another one and run again; on SQLite the
// transaction holds the write lock already.
func lockedPublication(t tx, projectID uuid.UUID, ref PublicationRef) (*ProjectPublication, error) {
	var cur ProjectPublication
	err := forUpdate(t.DB).Take(&cur, "project_id = ? AND host = ? AND repository = ? AND tag = ?", projectID, ref.Host, ref.Repository, ref.Tag).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cur, nil
}

// forUpdate locks the rows a read in a transaction returns, on Postgres.
// SQLite has no row locks and no FOR UPDATE: its transactions hold the
// write lock from their start (see Open).
func forUpdate(db *gorm.DB) *gorm.DB {
	if db.Dialector.Name() == string(DriverPostgres) {
		return db.Clauses(clause.Locking{Strength: clause.LockingStrengthUpdate})
	}
	return db
}

// publicationQuery reads publication records with the username of who
// reported each.
func publicationQuery(db *gorm.DB) *gorm.DB {
	return db.Table("project_publications").
		Select("project_publications.*, users.username AS reported_by_username").
		Joins("LEFT JOIN users ON users.id = project_publications.reported_by")
}

func scanPublications(q *gorm.DB) ([]Publication, error) {
	var rows []struct {
		ProjectPublication `gorm:"embedded"`
		ReportedByUsername string
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Publication, len(rows))
	for i, r := range rows {
		out[i] = Publication{
			PublicationRef: PublicationRef{Host: r.Host, Repository: r.Repository, Tag: r.Tag},
			VersionID:      r.VersionID,
			Digest:         r.Digest,
			ReportedBy:     UserRef{ID: r.ReportedBy, Username: r.ReportedByUsername},
			ReportedAt:     r.ReportedAt.UTC(),
		}
	}
	return out, nil
}

// readPublication reads the record of the reference, which exists.
func readPublication(db *gorm.DB, projectID uuid.UUID, ref PublicationRef) (Publication, error) {
	rows, err := scanPublications(publicationQuery(db).Where(
		"project_publications.project_id = ? AND project_publications.host = ? AND project_publications.repository = ? AND project_publications.tag = ?",
		projectID, ref.Host, ref.Repository, ref.Tag))
	if err != nil {
		return Publication{}, err
	}
	if len(rows) == 0 {
		return Publication{}, errRetry
	}
	return rows[0], nil
}

// versionPublications returns the records of one version, in reference
// order.
func versionPublications(db *gorm.DB, projectID uuid.UUID, versionID string) ([]Publication, error) {
	host, repo, tag := byteSort(db, "project_publications.host"), byteSort(db, "project_publications.repository"), byteSort(db, "project_publications.tag")
	return scanPublications(publicationQuery(db).
		Where("project_publications.project_id = ? AND project_publications.version_id = ?", projectID, versionID).
		Order(host + ", " + repo + ", " + tag))
}
