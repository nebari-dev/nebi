package registry

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/glebarez/sqlite"
	"github.com/google/uuid"
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// TestImportSecretNeverLeaks runs inspect, import and browse with a stored
// secret, through the OCI implementation and a registry that needs it, and
// checks that the secret appears in no returned value, no error, no job
// log, no log line (GORM's SQL log included), no row and no database file.
// Fetch progress does reach the job log.
func TestImportSecretNeverLeaks(t *testing.T) {
	const secret = "pa55-import-canary-5e1d"
	ctx := context.Background()

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prevSlog) })

	dbPath := filepath.Join(t.TempDir(), "nebi.db")
	db, err := gorm.Open(sqlite.Open(dbPath+"?_pragma=busy_timeout(10000)&_pragma=foreign_keys(ON)&_txlock=immediate"), &gorm.Config{
		Logger: logger.New(log.New(&logs, "", 0), logger.Config{LogLevel: logger.Info}),
	})
	if err != nil {
		t.Fatalf("open db: %v", err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { sqlDB.Close() })
	if err := local.Migrate(db); err != nil {
		t.Fatal(err)
	}
	if err := Migrate(db); err != nil {
		t.Fatal(err)
	}
	e := newTestEnvOn(t, db, realRegistries)

	reg := newTestRegistry(t)
	reg.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "bot", secret, true })
	saved := e.addRegistry(AddRegistryRequest{Name: "private", URL: "http://" + reg.host + "/team", Username: "bot", Secret: secret})
	storeForImport(t, reg, "bot", secret, "team/env", "v1", importBundle("env"))

	var returned []any
	var errs []error
	var jobIDs []uuid.UUID
	keep := func(v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		returned = append(returned, v)
	}

	info, err := e.svc.InspectBundle(ctx, reg.host+"/team/env:v1", nil)
	keep(info, err)
	repos, err := e.svc.ListRepositories(ctx, saved.ID)
	keep(repos, err)
	tags, err := e.svc.ListTags(ctx, saved.ID, "team/env")
	keep(tags, err)
	p, job, err := e.svc.ImportProject(ctx, ImportProjectRequest{Reference: reg.host + "/team/env:v1", Name: "env"})
	keep(p, err)
	done := e.wait(job)
	keep(done, nil)
	if done.Status != jobs.StatusCompleted {
		t.Fatalf("import: %+v\n%s", done, e.logs(done.ID))
	}
	jobIDs = append(jobIDs, done.ID)
	jobLog := e.logs(done.ID)
	for _, want := range []string{"reading " + reg.host + "/team/env:v1", "resolved", "fetched pixi.toml"} {
		if !strings.Contains(jobLog, want) {
			t.Errorf("the job log lacks the fetch progress %q:\n%s", want, jobLog)
		}
	}

	// The registry now refuses the secret: every call fails with it in
	// play.
	reg.set(func(r *testRegistry) { r.pass = "something-else" })
	_, err = e.svc.InspectBundle(ctx, reg.host+"/team/env:v1", nil)
	errs = append(errs, err)
	_, err = e.svc.ListRepositories(ctx, saved.ID)
	errs = append(errs, err)
	_, err = e.svc.ListTags(ctx, saved.ID, "team/env")
	errs = append(errs, err)
	_, job, err = e.svc.ImportProject(ctx, ImportProjectRequest{Reference: reg.host + "/team/env:v1", Name: "refused"})
	if err != nil {
		t.Fatal(err)
	}
	failed := e.wait(job)
	if failed.Status != jobs.StatusFailed {
		t.Fatalf("import with a refused secret: %+v", failed)
	}
	errs = append(errs, fmt.Errorf("%s", failed.Error))
	jobIDs = append(jobIDs, failed.ID)
	returned = append(returned, failed)

	var pubs []Publication
	if err := db.Find(&pubs).Error; err != nil {
		t.Fatal(err)
	}
	returned = append(returned, pubs)

	for _, v := range returned {
		js, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %T: %v", v, err)
		}
		if strings.Contains(string(js), secret) {
			t.Errorf("%T JSON contains the secret: %s", v, js)
		}
		if printed := fmt.Sprintf("%+v", v); strings.Contains(printed, secret) {
			t.Errorf("%T prints the secret: %s", v, printed)
		}
	}
	for i, err := range errs {
		if err == nil {
			t.Fatalf("failure %d returned no error", i)
		}
		if strings.Contains(fmt.Sprintf("%v %+v", err, err), secret) {
			t.Errorf("error contains the secret: %v", err)
		}
	}
	for _, id := range jobIDs {
		if text := e.logs(id); strings.Contains(text, secret) {
			t.Errorf("job %s log contains the secret:\n%s", id, text)
		}
	}
	if !strings.Contains(logs.String(), "client_publications") {
		t.Fatal("the GORM SQL log was not captured, so the log check proves nothing")
	}
	if strings.Contains(logs.String(), secret) {
		t.Errorf("a log line contains the secret:\n%s", logs.String())
	}

	e.runner.Close()
	e.local.Close()
	sqlDB.Close()
	files, _ := filepath.Glob(dbPath + "*")
	if len(files) == 0 {
		t.Fatal("no database files found")
	}
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if bytes.Contains(data, []byte(secret)) {
			t.Errorf("database file %s contains the secret", filepath.Base(f))
		}
	}
}
