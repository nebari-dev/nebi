package setup

import (
	"os"

	"github.com/nebari-dev/nebi/internal/client/sdk/registry"
)

// EnvSecretsKey is the key registry passwords are encrypted with, in a file
// in the data directory. When it is not set, they go to the OS keyring, and
// with no keyring they cannot be saved (see registry.OpenSecretStore).
const EnvSecretsKey = "NEBI_SECRETS_KEY"

// OpenSecretStore returns the store for registry passwords in dataDir,
// registry.OpenSecretStoreLazily with NEBI_SECRETS_KEY: it always returns a
// usable store, and a key that cannot be used is the returned error, for
// the caller to log, and the error of every read and write.
func OpenSecretStore(dataDir string) (registry.SecretStore, error) {
	return registry.OpenSecretStoreLazily(dataDir, os.Getenv(EnvSecretsKey))
}
