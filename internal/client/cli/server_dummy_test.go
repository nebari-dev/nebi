package cli

import (
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
	"github.com/nebari-dev/nebi/internal/server/servertest"
)

// TestServerConnectDummy checks acceptance criterion Client of
// https://github.com/nebari-dev/nebi/issues/744 against the real server:
// 'nebi server connect <url> --user alice' connects to a dummy server on a
// machine with no keyring and no NEBI_SECRETS_KEY, 'nebi server status'
// shows alice, a push is recorded on the server as alice's, and with
// --group naming an admin group alice is an admin. It runs on the routed
// path, whose app has no keyring.
func TestServerConnectDummy(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		setupCLI(t)
		startOwnerHelper(t, ownerHelperNoKeyringEnv+"=1")

		srv := servertest.Start(t, d, servertest.Options{Dummy: true, AdminGroups: []string{"admin"}})

		_, stderr, err := runWithStdin(t, "", "server", "connect", srv.URL, "--user", "Alice")
		if err != nil {
			t.Fatalf("connect --user Alice: %v\n%s", err, stderr)
		}

		if !strings.Contains(stderr, "Connected to "+srv.URL+", signed in as alice") {
			t.Errorf("connect printed %q", stderr)
		}

		st := serverStatus(t)
		if st.SecretStore != api.SecretStoreNone || st.Connection == nil || st.Connection.Auth != api.ServerAuthDummy || st.Connection.SignedInAs != "alice" {
			t.Fatalf("status %+v (%+v), want alice on a dummy server with no secret store", st, st.Connection)
		}

		stdout, _, err := runCLI(t, "server", "status")
		if err != nil || !strings.Contains(stdout, "Signed in as:       alice") || strings.Contains(stdout, "Tokens kept in") {
			t.Errorf("status printed %q, %v", stdout, err)
		}

		if _, stderr, err := runCLI(t, "project", "create", "demo", "-d", "First version", "--platform", "linux-64", "--channel", "conda-forge"); err != nil {
			t.Fatalf("project create: %v\n%s", err, stderr)
		}

		if _, stderr, err := runCLI(t, "push", "demo"); err != nil {
			t.Fatalf("push: %v\n%s", err, stderr)
		}

		var alice core.User
		if err := srv.DB.Take(&alice, "username = ?", "alice").Error; err != nil {
			t.Fatal(err)
		}

		var v core.ProjectVersion
		if err := srv.DB.Take(&v).Error; err != nil || v.PushedBy != alice.ID {
			t.Errorf("the pushed version %+v, %v, want it pushed by alice %s", v, err, alice.ID)
		}

		if c, err := srv.Core.LoadCaller(t.Context(), alice.ID); err != nil || c.Admin {
			t.Errorf("alice in no group: %+v, %v, want no admin", c, err)
		}

		if _, stderr, err := runCLI(t, "server", "connect", srv.URL, "--user", "alice", "--group", "admin"); err != nil {
			t.Fatalf("connect --group admin: %v\n%s", err, stderr)
		}

		if c, err := srv.Core.LoadCaller(t.Context(), alice.ID); err != nil || !c.Admin {
			t.Errorf("alice in the group admin: %+v, %v, want an admin", c, err)
		}

		// Without --user it is the OS user, dev in the tests.
		if _, stderr, err := runWithStdin(t, "", "server", "connect", srv.URL); err != nil || !strings.Contains(stderr, "signed in as dev") {
			t.Errorf("connect without --user: %v\n%s", err, stderr)
		}

		// --user with --token-stdin is a usage error.
		if _, _, err := runWithStdin(t, servertest.DummyToken("alice")+"\n", "server", "connect", srv.URL, "--token-stdin", "--user", "alice"); err == nil {
			t.Error("--token-stdin with --user succeeded")
		}

		// A pasted token works on a dummy server and is kept in the secret
		// store, of which this machine has none.
		if _, _, err := runWithStdin(t, servertest.DummyToken("carol")+"\n", "server", "connect", srv.URL, "--token-stdin"); err == nil ||
			!strings.Contains(err.Error(), "NEBI_SECRETS_KEY") {
			t.Errorf("a token with no secret store: %v", err)
		}
	})
}
