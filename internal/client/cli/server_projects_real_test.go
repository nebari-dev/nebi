package cli

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/api"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

// TestRealServerCLI: machine A pushes a project with versions, tags and a
// publication record through the SDK; machine B connects, lists, shows,
// imports and removes links through the commands; the project is deleted
// on the server and shows as gone. On each database driver.
func TestRealServerCLI(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		s := newSPServer(t, d)

		a := newSPMachine(t, s.URL(), s.aliceToken)
		p := a.createProject("analysis", "3.11.*", "first")
		v2 := a.createVersion(p, "3.12.*", "move to 3.12", "stable")
		a.refs = []sdkserver.PublishedRef{{VersionID: v2, Host: "ghcr.io", Repository: "acme/analysis", Tag: "v2", Digest: "sha256:" + strings.Repeat("a", 64)}}
		a.push(p)
		s.ids["analysis"] = spLinkOf(t, a, p.ID).ServerProjectID

		setupCLI(t)
		spConnect(t, s)

		stdout, _ := mustRun(t, "server", "project", "list")
		for _, want := range []string{"analysis", "alice", "owner", local.ShortID(v2), "move to 3.12"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("list printed %q, want %q", stdout, want)
			}
		}

		stdout, _ = mustRun(t, "server", "project", "show", "analysis", "--json")
		var sp api.ServerProject
		if err := json.Unmarshal([]byte(stdout), &sp); err != nil || sp.VersionCount != 2 || sp.LatestVersionID != v2 {
			t.Fatalf("show = %+v, %v", sp, err)
		}

		_, stderr := mustRun(t, "import", "--from-server", "analysis", "--name", "mine", "--version", "first")
		if !strings.Contains(stderr, "2 versions, 2 tags and 1 publication record\n") {
			t.Errorf("import printed %q, want the versions, tags and publication record", stderr)
		}

		mustRun(t, "import", "--from-server", s.ids["analysis"])

		for _, name := range []string{"mine", "analysis"} {
			got := showProject(t, name)
			if got.VersionCount != 2 || *got.LatestVersionID != v2 || len(got.ServerLinks) != 1 {
				t.Fatalf("%s: %+v", name, got)
			}
		}

		stdout, _ = mustRun(t, "project", "version", "list", "mine")
		for _, want := range []string{"first", "stable"} {
			if !strings.Contains(stdout, want) {
				t.Errorf("version list printed %q, want the tag %q", stdout, want)
			}
		}

		stdout, _ = mustRun(t, "server", "link", "list", "mine", "--json")
		var links api.ServerLinkList
		if err := json.Unmarshal([]byte(stdout), &links); err != nil || len(links.ServerLinks) != 1 {
			t.Fatalf("link list = %s, %v", stdout, err)
		}
		if l := links.ServerLinks[0]; !l.Active || l.Sync == nil || l.Sync.State != "in_sync" || l.ServerVersions != 2 || l.ServerProjectName != "analysis" {
			t.Fatalf("link %+v, sync %+v", l, l.Sync)
		}

		stdout, _ = mustRun(t, "server", "project", "list")
		if !strings.Contains(stdout, "analysis, mine") {
			t.Errorf("list printed %q, want both linked projects", stdout)
		}

		mustRun(t, "server", "link", "remove", "analysis", "--force")
		if got := showProject(t, "analysis"); len(got.ServerLinks) != 0 || got.VersionCount != 2 {
			t.Fatalf("after the removal: %+v", got)
		}

		// The project is deleted on the server.
		s.delete("analysis")
		_, stderr = mustRun(t, "server", "project", "list", "--refresh")
		if !strings.Contains(stderr, "Nothing is shared with you") {
			t.Errorf("list after the delete printed %q", stderr)
		}

		stdout, _ = mustRun(t, "server", "link", "list", "mine")
		if !strings.Contains(stdout, "deleted on the server, since") {
			t.Errorf("link list after the delete printed %q", stdout)
		}

		if got := showProject(t, "mine"); got.VersionCount != 2 || len(got.ServerLinks) != 1 || got.ServerLinks[0].Status != api.ServerLinkGone {
			t.Fatalf("mine after the delete: %+v", got)
		}
	})
}

// spLinkOf returns the link of machine A's project.
func spLinkOf(t *testing.T, m *spMachine, projectID uuid.UUID) sdkserver.ProjectLink {
	t.Helper()

	links, err := m.server.ListLinks(t.Context(), projectID)
	if err != nil || len(links) != 1 {
		t.Fatalf("machine A's links: %+v, %v", links, err)
	}

	return links[0].Link
}
