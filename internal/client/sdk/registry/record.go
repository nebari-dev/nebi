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
	// Kind picks the Registry implementation. It is always "oci" for now.
	Kind Kind `gorm:"not null;default:oci" json:"kind"`
	// Host is host[:port] with no scheme, for example "ghcr.io".
	Host string `gorm:"not null" json:"host"`
	// PlainHTTP is true for a registry added with an http:// URL.
	PlainHTTP bool `gorm:"not null" json:"plain_http"`
	// Namespace is the organisation or user that default repositories go
	// under, for example "nebari-dev". It may be empty.
	Namespace string `json:"namespace"`
	// Username is empty for anonymous access.
	Username string `json:"username"`
	// Settings holds what only one kind needs, and no secrets. It is empty
	// for OCI.
	Settings map[string]string `gorm:"serializer:json" json:"settings,omitempty"`
	// Unpublish says whether this registry can delete a published object.
	// AddRegistry sets it from the implementation's table of known hosts
	// (Capabilities().Delete), so it starts unknown for most registries. An
	// unpublish that succeeds sets it to supported, and one the registry
	// refuses as unsupported sets it to unsupported, after which Unpublish
	// is refused without asking the registry. UpdateRegistry can set it
	// back to unknown, for a registry whose settings changed.
	Unpublish Support   `gorm:"not null;default:unknown" json:"unpublish"`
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

// Migrate creates the client_registries and client_publications tables
// when they are missing. It is idempotent.
func Migrate(db *gorm.DB) error {
	for _, model := range []any{&RegistryRecord{}, &Publication{}} {
		if db.Migrator().HasTable(model) {
			continue
		}
		if err := db.Migrator().CreateTable(model); err != nil {
			return fmt.Errorf("migrating client registry tables: %w", err)
		}
	}
	return nil
}
