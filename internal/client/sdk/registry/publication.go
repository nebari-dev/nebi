package registry

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// PublicationStatus is where a publication is in its life cycle.
type PublicationStatus string

const (
	// PublicationPublishing: a publish job has the target and has not
	// finished it.
	PublicationPublishing PublicationStatus = "publishing"
	// PublicationPublished: the version is in the registry under the
	// reference, and Digest is set. ErrorCode is set as well when a later
	// publish again or unpublish of it failed.
	PublicationPublished PublicationStatus = "published"
	// PublicationFailed: the last publish of the target failed; see
	// ErrorCode and Error.
	PublicationFailed PublicationStatus = "failed"
	// PublicationUnpublishing: an unpublish job is deleting the object.
	PublicationUnpublishing PublicationStatus = "unpublishing"
)

// Publication records that one version was sent to one reference
// (issue #718). The rows are the per-registry results of a publish: the job
// runner drops old jobs, and the rows stay for as long as the project does.
//
// There is at most one publication per project, version and registry, and
// one per reference (Host, Repository, Tag), so two versions cannot claim
// the same tag. The project is part of the first key because the same
// version ID can be in two local projects.
type Publication struct {
	ID        uuid.UUID `gorm:"type:text;primaryKey" json:"id"`
	ProjectID uuid.UUID `gorm:"type:text;not null;index;uniqueIndex:idx_client_publications_target,priority:1" json:"project_id"`
	VersionID string    `gorm:"type:text;not null;index;uniqueIndex:idx_client_publications_target,priority:2" json:"version_id"`
	// RegistryID is nil once the registry has been removed, and for a
	// version imported from a registry that is not saved. SQLite treats
	// NULLs as distinct in a unique index, so several publications of one
	// version can outlive their registries.
	RegistryID *uuid.UUID `gorm:"type:text;index;uniqueIndex:idx_client_publications_target,priority:3" json:"registry_id,omitempty"`
	// Host, Repository and Tag are the reference. They are copied here so
	// the record still reads correctly after the registry is removed. Host
	// is the store's address as shown to the user: for OCI, the registry
	// host.
	Host       string `gorm:"not null;uniqueIndex:idx_client_publications_reference,priority:1" json:"host"`
	Repository string `gorm:"not null;uniqueIndex:idx_client_publications_reference,priority:2" json:"repository"`
	Tag        string `gorm:"not null;uniqueIndex:idx_client_publications_reference,priority:3" json:"tag"`
	// Digest is the registry's ID of the stored object (Object.ID). For OCI
	// it is the manifest digest. It is set when Status is published.
	Digest string            `json:"digest,omitempty"`
	Status PublicationStatus `gorm:"not null" json:"status"`
	// ErrorCode and Error say why the last publish or unpublish failed.
	ErrorCode string `json:"error_code,omitempty"`
	Error     string `json:"error,omitempty"`
	// JobID is the job that last wrote the row.
	JobID     *uuid.UUID `gorm:"type:text" json:"job_id,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
}

// TableName keeps the client table apart from the server's tables.
func (Publication) TableName() string { return "client_publications" }

// DeletePublications deletes the publication rows of a project. It is a
// local.DeleteHook: the composition roots pass it in
// local.Options.DeleteHooks, so the rows go in the transaction that deletes
// the project. What was published stays in the registries.
func DeletePublications(tx *gorm.DB, projectID uuid.UUID) error {
	if err := tx.Delete(&Publication{}, "project_id = ?", projectID).Error; err != nil {
		return fmt.Errorf("deleting the project's publications: %w", err)
	}
	return nil
}
