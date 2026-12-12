package core

import (
	"context"
	"errors"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// Tag is a tag of a project on the server: a movable name on one version
// of its line. "latest" is never a Tag: it is Project.LatestVersionID.
type Tag struct {
	Name      string
	VersionID string
	// UpdatedBy is the user who set the tag or last moved it, and
	// UpdatedAt when.
	UpdatedBy UserRef
	UpdatedAt time.Time
}

// SetTagRequest sets a tag on a version, or moves it there.
type SetTagRequest struct {
	// Name follows artifact.CheckTagName, which refuses "latest".
	Name string
	// VersionID is a version of the project's line.
	VersionID string
	// ExpectedVersionID is where the caller believes the tag is: nil (or
	// empty) when it believes the project has no tag of that name.
	ExpectedVersionID *string
	// Overwrite skips the comparison with ExpectedVersionID.
	Overwrite bool
}

// TagWrite is the answer to SetTag.
type TagWrite struct {
	// Tag is the tag as it is after the write.
	Tag Tag
	// Changed is false when the tag was already on the version: nothing
	// was written.
	Changed bool
	// PreviousVersionID is the version the tag was on before the write:
	// nil when the project had no tag of that name (a set), another
	// version for a move, and the version itself when nothing changed.
	PreviousVersionID *string
}

// RemoveTagRequest removes a tag.
type RemoveTagRequest struct {
	// Name follows artifact.CheckTagName.
	Name string
	// ExpectedVersionID and Overwrite are as in SetTagRequest.
	ExpectedVersionID *string
	Overwrite         bool
}

// tagsListName names the cursors of ListTags for one project.
func tagsListName(projectID uuid.UUID) string {
	return "tags/" + projectID.String()
}

// ListTags returns a page of the project's tags, in name order, byte by
// byte. It needs Can view. The cursor is issued for one project.
func (s *Service) ListTags(ctx context.Context, caller Caller, projectID uuid.UUID, req PageRequest) (Page[Tag], error) {
	db := s.db.WithContext(ctx)
	if _, _, err := authorize(db, caller, projectID, RoleView); err != nil {
		return Page[Tag]{}, err
	}
	q, err := parsePage(tagsListName(projectID), 1, req)
	if err != nil {
		return Page[Tag]{}, err
	}
	name := byteSort(db, "project_tags.name")
	query := tagQuery(db).Where("project_tags.project_id = ?", projectID)
	if q.after != nil {
		query = query.Where(name+" > ?", q.after[0])
	}
	rows, err := scanTags(query.Order(name).Limit(q.limit + 1))
	if err != nil {
		return Page[Tag]{}, err
	}
	return page(q, rows, func(t Tag) []string { return []string{t.Name} }), nil
}

// SetTag sets a tag on a version of the project's line, or moves it there,
// as a compare and set. It needs Can edit. The checks, in order: the
// caller can edit the project; the name follows the tag name rule (an
// *InvalidParameterError for "tag", "latest" included); a version is
// named (an *InvalidFieldError for "version_id") and is in the line (a
// *VersionNotFoundError). Then:
//
//   - a tag that is already on the version is accepted and nothing is
//     written, whatever ExpectedVersionID says;
//   - else, unless Overwrite is set, the tag must be where
//     ExpectedVersionID says, on no version when it is nil: otherwise a
//     *TagConflictError with the tag as the project has it;
//   - the tag is then set (tag.set) or moved (tag.move) by one write that
//     is conditional on the tag being where it was compared, so two
//     writes that arrive together with the same expectation cannot both
//     pass: the second compares again and conflicts.
func (s *Service) SetTag(ctx context.Context, caller Caller, projectID uuid.UUID, req SetTagRequest) (*TagWrite, error) {
	expected := emptyAsNil(req.ExpectedVersionID)
	var out *TagWrite
	err := s.transactRetrying(ctx, func(t tx) error {
		p, _, err := authorize(t.DB, caller, projectID, RoleEdit)
		if err != nil {
			return err
		}
		if err := checkInputs(req.inputs()); err != nil {
			return err
		}
		if err := checkTagName(req.Name); err != nil {
			return err
		}
		if req.VersionID == "" {
			return invalidField("version_id", "a tag needs a version")
		}
		in, err := versionExists(t.DB, p.ID, req.VersionID)
		if err != nil {
			return err
		}
		if !in {
			return versionNotFound(p.ID, req.VersionID)
		}
		cur, err := lockedTag(t, p.ID, req.Name)
		if err != nil {
			return err
		}
		if cur != nil && cur.VersionID == req.VersionID {
			tag, err := readTag(t.DB, p.ID, req.Name)
			out = &TagWrite{Tag: tag, PreviousVersionID: &tag.VersionID}
			return err
		}
		if !req.Overwrite && !sameVersionID(tagVersion(cur), expected) {
			return tagConflict(t.DB, p.ID, req.Name, cur)
		}
		now := t.now()
		if cur == nil {
			created, err := insertUnlessExists(t.DB, &ProjectTag{ProjectID: p.ID, Name: req.Name, VersionID: req.VersionID, UpdatedBy: caller.User.ID, UpdatedAt: now})
			if err != nil {
				return err
			}
			if !created {
				return errRetry
			}
			err = writeAudit(t, caller.User.ID, ActionTagSet, projectTarget(*p), Details{
				"tag":        req.Name,
				"version_id": req.VersionID,
			})
			if err != nil {
				return err
			}
		} else {
			res := t.Model(&ProjectTag{}).
				Where("project_id = ? AND name = ? AND version_id = ?", p.ID, req.Name, cur.VersionID).
				Updates(map[string]any{"version_id": req.VersionID, "updated_by": caller.User.ID, "updated_at": now})
			if res.Error != nil {
				return res.Error
			}
			if res.RowsAffected != 1 {
				return errRetry
			}
			err := writeAudit(t, caller.User.ID, ActionTagMove, projectTarget(*p), Details{
				"tag":        req.Name,
				"version_id": Change{Old: cur.VersionID, New: req.VersionID},
			})
			if err != nil {
				return err
			}
		}
		out = &TagWrite{
			Tag:               Tag{Name: req.Name, VersionID: req.VersionID, UpdatedBy: caller.User.Ref(), UpdatedAt: now},
			Changed:           true,
			PreviousVersionID: tagVersion(cur),
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return out, nil
}

// RemoveTag removes a tag from the project, with the comparison of SetTag.
// It needs Can edit, and refuses a name that breaks the tag name rule (an
// *InvalidParameterError for "tag"). It succeeds when the project has no
// tag of that name, and then writes nothing, whatever ExpectedVersionID
// says. Else, unless Overwrite is set, the tag must be on
// ExpectedVersionID, or the answer is a *TagConflictError with the version
// it is on; the delete is conditional on the tag being where it was
// compared, and writes tag.remove. It says whether it removed a tag.
func (s *Service) RemoveTag(ctx context.Context, caller Caller, projectID uuid.UUID, req RemoveTagRequest) (bool, error) {
	expected := emptyAsNil(req.ExpectedVersionID)
	var removed bool
	err := s.transactRetrying(ctx, func(t tx) error {
		removed = false
		p, _, err := authorize(t.DB, caller, projectID, RoleEdit)
		if err != nil {
			return err
		}
		if err := checkInputs(req.inputs()); err != nil {
			return err
		}
		if err := checkTagName(req.Name); err != nil {
			return err
		}
		cur, err := lockedTag(t, p.ID, req.Name)
		if err != nil || cur == nil {
			return err
		}
		if !req.Overwrite && !sameVersionID(&cur.VersionID, expected) {
			return tagConflict(t.DB, p.ID, req.Name, cur)
		}
		res := t.Where("project_id = ? AND name = ? AND version_id = ?", p.ID, req.Name, cur.VersionID).Delete(&ProjectTag{})
		if res.Error != nil {
			return res.Error
		}
		if res.RowsAffected != 1 {
			return errRetry
		}
		removed = true
		return writeAudit(t, caller.User.ID, ActionTagRemove, projectTarget(*p), Details{
			"tag":        req.Name,
			"version_id": cur.VersionID,
		})
	})
	if err != nil {
		return false, err
	}
	return removed, nil
}

// tagConflict is the *TagConflictError of a write that found the tag at
// cur, nil for no tag, read in db.
func tagConflict(db *gorm.DB, projectID uuid.UUID, name string, cur *ProjectTag) error {
	e := &TagConflictError{Tag: name, VersionID: tagVersion(cur)}
	if cur != nil {
		tag, err := readTag(db, projectID, name)
		if err != nil {
			return err
		}
		e.Current = &tag
	}
	return e
}

// checkTagName applies the tag name rule the client applies,
// artifact.CheckTagName, as a refusal of the parameter "tag".
func checkTagName(name string) error {
	if err := artifact.CheckTagName(name); err != nil {
		return invalidParameter("tag", name, err.Error())
	}
	return nil
}

// lockedTag reads the tag, or nil, locking its row on Postgres as
// lockedPublication does.
func lockedTag(t tx, projectID uuid.UUID, name string) (*ProjectTag, error) {
	var cur ProjectTag
	err := forUpdate(t.DB).Take(&cur, "project_id = ? AND name = ?", projectID, name).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &cur, nil
}

// tagVersion is the version the tag is on, or nil for no tag.
func tagVersion(tag *ProjectTag) *string {
	if tag == nil {
		return nil
	}
	return &tag.VersionID
}

// emptyAsNil gives an empty version ID as nil: a query parameter that is
// left out.
func emptyAsNil(id *string) *string {
	if id != nil && *id == "" {
		return nil
	}
	return id
}

// sameVersionID compares two optional version IDs.
func sameVersionID(a, b *string) bool {
	return (a == nil) == (b == nil) && (a == nil || *a == *b)
}

// tagQuery reads tags with the username of who last changed each.
func tagQuery(db *gorm.DB) *gorm.DB {
	return db.Table("project_tags").
		Select("project_tags.*, users.username AS updated_by_username").
		Joins("LEFT JOIN users ON users.id = project_tags.updated_by")
}

func scanTags(q *gorm.DB) ([]Tag, error) {
	var rows []struct {
		ProjectTag        `gorm:"embedded"`
		UpdatedByUsername string
	}
	if err := q.Scan(&rows).Error; err != nil {
		return nil, err
	}
	out := make([]Tag, len(rows))
	for i, r := range rows {
		out[i] = Tag{
			Name:      r.Name,
			VersionID: r.VersionID,
			UpdatedBy: UserRef{ID: r.UpdatedBy, Username: r.UpdatedByUsername},
			UpdatedAt: r.UpdatedAt.UTC(),
		}
	}
	return out, nil
}

// readTag reads the tag, which exists.
func readTag(db *gorm.DB, projectID uuid.UUID, name string) (Tag, error) {
	rows, err := scanTags(tagQuery(db).Where("project_tags.project_id = ? AND project_tags.name = ?", projectID, name))
	if err != nil {
		return Tag{}, err
	}
	if len(rows) == 0 {
		return Tag{}, errRetry
	}
	return rows[0], nil
}
