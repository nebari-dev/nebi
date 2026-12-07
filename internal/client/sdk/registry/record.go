// Package registry is the client SDK for the OCI registries this machine
// publishes to and pulls from: the list of registries and the storage of
// their credentials (issue #717).
//
// Registry credentials stay on this machine. A registry's password or token
// is kept in a SecretStore, never in the database, and no read returns it.
//
// The SDK owns its table in the client database (nebi-client.db) and
// shares none with the server models in internal/models.
package registry

import (
	"fmt"
	"time"

	"github.com/google/uuid"
	"gorm.io/gorm"
)

// RegistryRecord is a saved registry: an OCI registry this machine can
// publish to and pull from. It is the database row, not the Registry
// interface of https://github.com/nebari-dev/nebi/issues/724 that the
// service reaches a registry through.
type RegistryRecord struct {
	ID uuid.UUID `gorm:"type:text;primaryKey" json:"id"`
	// Name is what the user calls it, for example "GitHub Container Registry".
	Name string `gorm:"not null;uniqueIndex" json:"name"`
	// Host is host[:port] with no scheme, for example "ghcr.io".
	Host string `gorm:"not null" json:"host"`
	// PlainHTTP is true for a registry added with an http:// URL.
	PlainHTTP bool `gorm:"not null" json:"plain_http"`
	// Namespace is the organisation or user that default repositories go
	// under, for example "nebari-dev". It may be empty.
	Namespace string `json:"namespace"`
	// Username is empty for anonymous access.
	Username  string    `json:"username"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// TableName keeps the client table apart from the server's registry tables.
func (RegistryRecord) TableName() string { return "client_registries" }

// RegistrySummary is what reads return.
type RegistrySummary struct {
	RegistryRecord
	// HasSecret reports whether a password or token is stored. The secret
	// itself is never returned. It is also false when one is stored but
	// cannot be read because its entry in the store is damaged: the
	// registry then needs its secret entered again.
	HasSecret bool `json:"has_secret"`
}

// Migrate creates the client_registries table when it is missing. It is
// idempotent.
func Migrate(db *gorm.DB) error {
	if db.Migrator().HasTable(&RegistryRecord{}) {
		return nil
	}
	if err := db.Migrator().CreateTable(&RegistryRecord{}); err != nil {
		return fmt.Errorf("migrating client registry table: %w", err)
	}
	return nil
}
