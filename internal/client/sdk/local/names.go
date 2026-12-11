package local

import (
	"context"
	"fmt"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// CheckNameFormat applies the project name rule of artifact.CheckProjectName
// without looking at the database. The error wraps both ErrInvalidName and
// artifact.ErrInvalidProjectName, and its message is the rule's.
func CheckNameFormat(name string) error {
	if err := artifact.CheckProjectName(name); err != nil {
		return invalidNameError{err}
	}
	return nil
}

// invalidNameError adds ErrInvalidName to an error of the project name rule
// without changing its message.
type invalidNameError struct{ err error }

func (e invalidNameError) Error() string   { return e.err.Error() }
func (e invalidNameError) Unwrap() []error { return []error{ErrInvalidName, e.err} }

// ValidateProjectName checks name against the project name rule and returns
// ErrNameTaken when another project already uses it, ignoring case. Pass
// the project's own ID as excludeID when renaming, so a project does not
// collide with itself.
func (s *Service) ValidateProjectName(ctx context.Context, name string, excludeID *uuid.UUID) error {
	if err := CheckNameFormat(name); err != nil {
		return err
	}
	q := s.db.WithContext(ctx).Model(&Project{}).Where("name = ? COLLATE NOCASE", name)
	if excludeID != nil {
		q = q.Where("id <> ?", *excludeID)
	}
	var count int64
	if err := q.Count(&count).Error; err != nil {
		return fmt.Errorf("checking project name: %w", err)
	}
	if count > 0 {
		return fmt.Errorf("%w: %q", ErrNameTaken, name)
	}
	return nil
}
