//go:build e2e

package teamserver

import (
	"os"
	"os/signal"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// urlFileEnv names the file TestTeamServer writes the server's URL to. The
// test runs only when it is set, so go test ./... skips it.
const urlFileEnv = "NEBI_E2E_TEAMSERVER_URL_FILE"

// TestTeamServer serves a dummy team server until the process gets SIGINT
// or SIGTERM. Users connect to it with any user name; "admin" is the admin
// group.
func TestTeamServer(t *testing.T) {
	urlFile := os.Getenv(urlFileEnv)
	if urlFile == "" {
		t.Skipf("%s is not set: this test serves the e2e tests' team server", urlFileEnv)
	}

	srv := servertest.Start(t, coretest.Database{Options: core.DatabaseOptions{
		Driver: core.DriverSQLite,
		DSN:    filepath.Join(t.TempDir(), "nebi-server.db"),
	}}, servertest.Options{Dummy: true, AdminGroups: []string{"admin"}})

	// Written whole, then renamed, so a reader never sees half a URL.
	tmp := urlFile + ".tmp"
	if err := os.WriteFile(tmp, []byte(srv.URL), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, urlFile); err != nil {
		t.Fatal(err)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
}
