// Package wire holds what every process that owns the client database
// builds the same way: the migrations of the SDKs that keep tables in it,
// and the local SDK with the hooks that tie the registry and server SDKs to
// it. boot (nebi-web and the desktop app) and the CLI both call it, so the
// two cannot drift apart. The order each root opens, recovers and closes
// things in stays in that root.
package wire

import (
	"fmt"

	"gorm.io/gorm"

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// Migrate runs the migration of every SDK that keeps tables in the client
// database. dbPath names the database in the error.
func Migrate(db *gorm.DB, dbPath string) error {
	for _, migrate := range []func(*gorm.DB) error{local.Migrate, registry.Migrate, sdkserver.Migrate} {
		if err := migrate(db); err != nil {
			return fmt.Errorf("migrating %s: %w", dbPath, err)
		}
	}
	return nil
}

// NewLocal builds the local SDK service from opts, with the hooks of the
// registry and server SDKs, replacing any opts holds.
//
// A project's publications and server links go in the transaction that
// deletes the project, and a version's publications in the one that
// deletes it, which a published version needs confirmed. A version on a
// server is not deleted, and that check runs first: a version that is on
// a server and published is refused as on the server, so the user is not
// asked to unpublish a version that then cannot be deleted (unpublishing
// cannot be undone). TestDeleteChecksServerFirst, in boot and in cli,
// tests the order.
func NewLocal(opts local.Options) (*local.Service, error) {
	opts.DeleteHooks = []local.DeleteHook{registry.DeletePublications, sdkserver.DeleteLinks}
	opts.VersionDeleteChecks = []local.VersionDeleteCheck{sdkserver.CheckVersionDelete, registry.CheckVersionDelete}
	opts.VersionHooks = []local.VersionHook{registry.MovePublications, sdkserver.VersionChanged}
	return local.New(opts)
}
