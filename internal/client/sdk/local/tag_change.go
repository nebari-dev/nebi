package local

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// ChangeTagRequest sets, moves or removes one tag, on the condition that it
// is where the caller read it.
type ChangeTagRequest struct {
	ProjectID uuid.UUID
	Name      string
	// From is the full ID of the version the caller read the tag on, ""
	// when it read no tag of that name.
	From string
	// To is the full ID of the version to put the tag on, "" to remove it.
	To string
	// Then, when set, runs in the transaction that changes the tag, after
	// the change. An error from it undoes the change. It reads and writes
	// through tx only, and must not call a method of this Service that
	// writes a version, a tag or a project row: that method would wait for
	// the lock the change holds.
	Then func(tx *gorm.DB) error
}

// ChangeTag puts the tag on req.To, or removes it when req.To is empty, in
// one transaction that first checks the tag is still on req.From. It is
// for a caller that decided the change from what it read, such as a pull
// that brings a server's tag changes down
// (https://github.com/nebari-dev/nebi/issues/733, "Pull", step 5): a tag
// that another call set, moved or removed meanwhile is left as it is. A
// change that is already made (From and To the same) changes nothing, and
// still runs Then.
//
// It returns ErrTagChanged when the tag is not on req.From, ErrNotFound
// for an unknown project or for a req.To that is not a version of it,
// ErrInvalidTag for a name that cannot be set (ValidateTagName) or, on a
// removal, that cannot be deleted (ValidateTagDelete), and a *BusyError
// while the project's import has not ended (see checkNotImporting). It
// writes no file and submits no job.
func (s *Service) ChangeTag(ctx context.Context, req ChangeTagRequest) error {
	check := ValidateTagDelete
	if req.To != "" {
		check = ValidateTagName
	}
	if err := check(req.Name); err != nil {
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
		var existing []ProjectTag
		if err := tx.Where("project_id = ? AND name = ?", req.ProjectID, req.Name).Find(&existing).Error; err != nil {
			return fmt.Errorf("reading tag %q: %w", req.Name, err)
		}
		now := ""
		if len(existing) > 0 {
			now = existing[0].VersionID
		}
		if now != req.From {
			return fmt.Errorf("%w: tag %q of project %s is on %s, not %s", ErrTagChanged, req.Name, p.Name, tagPlace(now), tagPlace(req.From))
		}
		switch {
		case now == req.To:
		case req.To == "":
			if err := tx.Where("project_id = ? AND name = ? AND version_id = ?", req.ProjectID, req.Name, now).Delete(&ProjectTag{}).Error; err != nil {
				return fmt.Errorf("deleting tag %q: %w", req.Name, err)
			}
		default:
			if _, err := versionByIDCols(tx, req.ProjectID, req.To); err != nil {
				return err
			}
			if now == "" {
				err = tx.Create(&ProjectTag{ProjectID: req.ProjectID, Name: req.Name, VersionID: req.To}).Error
			} else {
				err = tx.Model(&ProjectTag{}).Where("project_id = ? AND name = ?", req.ProjectID, req.Name).
					Updates(map[string]any{"version_id": req.To, "updated_at": time.Now()}).Error
			}
			if err != nil {
				return fmt.Errorf("setting tag %q: %w", req.Name, err)
			}
		}
		if req.Then != nil {
			return req.Then(tx)
		}
		return nil
	})
}

// tagPlace names where a tag is in a message: a version, or nowhere.
func tagPlace(versionID string) string {
	if versionID == "" {
		return "no version"
	}
	return "version " + ShortID(versionID)
}
