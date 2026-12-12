package core

import (
	"context"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// DBOf exposes a Service's database handle to the tests of package
// core_test, which cannot be internal: they use coretest, which imports
// core.
func DBOf(s *Service) *gorm.DB { return s.db }

// WriteAudit runs writeAudit in a transaction of its own.
func WriteAudit(s *Service, actor uuid.UUID, action Action, kind, id, name string, details Details) error {
	return s.transact(context.Background(), func(t tx) error {
		return writeAudit(t, actor, action, auditTarget{Kind: kind, ID: id, Name: name}, details)
	})
}

// IsDuplicateKey exposes isDuplicateKey.
func IsDuplicateKey(err error) bool { return isDuplicateKey(err) }

// InsertUnlessExists exposes insertUnlessExists.
func InsertUnlessExists(db *gorm.DB, v any) (bool, error) { return insertUnlessExists(db, v) }

// IdentitySuffix exposes identitySuffix.
func IdentitySuffix(issuer, subject string) string { return identitySuffix(issuer, subject) }

// CreateShare runs createShare in a transaction of its own.
func CreateShare(s *Service, projectID uuid.UUID, kind string, subjectID uuid.UUID, role Role, by uuid.UUID) (ProjectShare, error) {
	var sh ProjectShare
	err := s.transact(context.Background(), func(t tx) error {
		var err error
		sh, err = createShare(t, projectID, kind, subjectID, role, by)
		return err
	})
	return sh, err
}

// ProjectOwners exposes projectOwners.
func ProjectOwners(s *Service, projectIDs []uuid.UUID) (map[uuid.UUID][]UserRef, error) {
	return projectOwners(s.db, projectIDs)
}

// AuthorizeInTransaction runs authorize on a transaction, as a first push
// does.
func AuthorizeInTransaction(s *Service, caller Caller, projectID uuid.UUID, need Role) (*Project, Role, error) {
	var (
		p    *Project
		role Role
	)
	err := s.transact(context.Background(), func(t tx) error {
		var err error
		p, role, err = authorize(t.DB, caller, projectID, need)
		return err
	})
	return p, role, err
}

// StringLeaves exposes stringLeaves.
var StringLeaves = stringLeaves
