package boot

import (
	"context"
	"errors"
	"log/slog"
	"sync/atomic"
	"testing"

	"github.com/google/uuid"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
	"github.com/nebari-dev/nebi/internal/client/setup"
	"github.com/nebari-dev/nebi/internal/server/api/apigen"
	"github.com/nebari-dev/nebi/internal/server/api/apitest"
)

// syncServer is a server with authentication disabled, an empty project
// list and empty lines, that counts the requests for the list and for a
// project's tags.
type syncServer struct {
	url           string
	projectLists  atomic.Int32
	tagLists      atomic.Int32
	versionsLists atomic.Int32
}

func newSyncServer(t *testing.T) *syncServer {
	t.Helper()
	s := &syncServer{}
	srv := apitest.NewServer(t, &apitest.Stub{
		GetAuthConfigFunc: func(context.Context, apigen.GetAuthConfigRequestObject) (apigen.GetAuthConfigResponseObject, error) {
			return apigen.GetAuthConfig200JSONResponse{Type: apigen.AuthTypeNone}, nil
		},
		GetCurrentUserFunc: func(context.Context, apigen.GetCurrentUserRequestObject) (apigen.GetCurrentUserResponseObject, error) {
			return apigen.GetCurrentUser200JSONResponse{ID: "00000000-0000-0000-0000-000000000001", Username: "anonymous", Admin: true}, nil
		},
		ListProjectsFunc: func(context.Context, apigen.ListProjectsRequestObject) (apigen.ListProjectsResponseObject, error) {
			s.projectLists.Add(1)
			return apigen.ListProjects200JSONResponse{Projects: []apigen.Project{}}, nil
		},
		ListTagsFunc: func(context.Context, apigen.ListTagsRequestObject) (apigen.ListTagsResponseObject, error) {
			s.tagLists.Add(1)
			return apigen.ListTags200JSONResponse{Tags: []apigen.Tag{}}, nil
		},
		ListPublicationsFunc: func(context.Context, apigen.ListPublicationsRequestObject) (apigen.ListPublicationsResponseObject, error) {
			return apigen.ListPublications200JSONResponse{Publications: []apigen.Publication{}}, nil
		},
		ListVersionsFunc: func(context.Context, apigen.ListVersionsRequestObject) (apigen.ListVersionsResponseObject, error) {
			s.versionsLists.Add(1)
			return apigen.ListVersions200JSONResponse{Versions: []apigen.Version{}}, nil
		},
	})
	s.url = srv.URL
	return s
}

// watchSync wraps runSync to count the starts and the returns of the
// owner's background work, which still runs as it does in the app.
func watchSync(t *testing.T) (starts, returns *atomic.Int32) {
	t.Helper()
	starts, returns = &atomic.Int32{}, &atomic.Int32{}
	orig := runSync
	runSync = func(ctx context.Context, conn *sdkserver.Service, logger *slog.Logger) {
		starts.Add(1)
		defer returns.Add(1)
		orig(ctx, conn, logger)
	}
	t.Cleanup(func() { runSync = orig })
	return starts, returns
}

// The owner starts the background work with the server: when it starts
// with a stored connection, it refreshes the server project list and the
// automatic pull refreshes the linked projects. A second instance, which
// does not get the lock, starts none of it. Shutdown stops it and waits
// for it.
func TestOwnerRunsAutomaticPull(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	starts, returns := watchSync(t)
	dir := t.TempDir()
	srv := newSyncServer(t)

	// A first run of the app connects, and links a project.
	first := start(t, testOptions(t, jobs.OwnerWeb, dir))
	if _, err := first.conn.Connect(context.Background(), sdkserver.ConnectRequest{URL: srv.url}); err != nil {
		t.Fatal(err)
	}
	projectID := createProject(t, first, "demo")
	conn, err := first.conn.GetConnection(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	link := sdkserver.ProjectLink{ID: uuid.New(), ProjectID: projectID, ServerURL: conn.URL, ServerProjectID: uuid.NewString(), Status: "ok"}
	if err := first.db.Create(&link).Error; err != nil {
		t.Fatal(err)
	}
	if err := first.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if starts.Load() != 1 || returns.Load() != 1 {
		t.Fatalf("after the first run: %d starts and %d returns of the background work, want 1 and 1", starts.Load(), returns.Load())
	}

	// The next start, with the connection stored.
	lists, tags := srv.projectLists.Load(), srv.tagLists.Load()
	inst := start(t, testOptions(t, jobs.OwnerWeb, dir))
	eventually(t, "the server project list to be refreshed at start", func() bool { return srv.projectLists.Load() > lists })
	// The list does not hold the linked project, so its refresh refreshes
	// the link once; the automatic pull's first round refreshes it again.
	eventually(t, "the automatic pull to refresh the linked project", func() bool { return srv.tagLists.Load() >= tags+2 })

	_, err = Start(context.Background(), testOptions(t, jobs.OwnerWeb, dir))
	var running *RunningError
	if !errors.As(err, &running) {
		t.Fatalf("second Start = %v, want a *RunningError", err)
	}
	if starts.Load() != 2 {
		t.Fatalf("%d starts of the background work, want 2: the second instance started it", starts.Load())
	}

	if err := inst.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if returns.Load() != 2 {
		t.Fatalf("Shutdown returned before the background work: %d returns", returns.Load())
	}
}

// The owner starts the background work with no connection stored, and
// makes no call to a server.
func TestOwnerRunsWithoutConnection(t *testing.T) {
	t.Setenv(setup.EnvSecretsKey, "")
	starts, returns := watchSync(t)
	inst := start(t, testOptions(t, jobs.OwnerDesktop, t.TempDir()))
	eventually(t, "the background work to start", func() bool { return starts.Load() == 1 })
	if err := inst.Shutdown(context.Background()); err != nil {
		t.Fatal(err)
	}
	if returns.Load() != 1 {
		t.Fatalf("%d returns of the background work after Shutdown, want 1", returns.Load())
	}
}
