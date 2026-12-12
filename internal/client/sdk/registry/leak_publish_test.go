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
	"gorm.io/gorm"
	"gorm.io/gorm/logger"

	"github.com/nebari-dev/nebi/internal/client/jobs"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// TestPublishSecretNeverLeaks publishes and unpublishes through the OCI
// implementation with a secret, through registries that accept it, refuse
// it and refuse deletes, and checks that the secret is in no job log, job,
// publication row (as JSON or as printed), returned error, log line
// (GORM's SQL log included) or database file.
func TestPublishSecretNeverLeaks(t *testing.T) {
	const secret = "pa55-publish-canary-5d1e"

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prevSlog) })

	dbPath := filepath.Join(t.TempDir(), "nebi.db")
	// Opened as setup.OpenDatabase opens the client database: the job and
	// the service write at the same time.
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
	ctx := context.Background()
	p, v := e.createProject("env")

	// Accepts the secret and deletes; accepts it and refuses deletes;
	// refuses it, with basic auth and with a token server.
	ok := newTestRegistry(t)
	ok.set(func(r *testRegistry) { r.user, r.pass = "bot", secret })
	noDelete := newTestRegistry(t)
	noDelete.set(func(r *testRegistry) { r.user, r.pass, r.deletesDisabled = "bot", secret, true })
	wrong := newTestRegistry(t)
	wrong.set(func(r *testRegistry) { r.user, r.pass = "bot", "something-else" })
	wrongBearer := newTestRegistry(t)
	wrongBearer.set(func(r *testRegistry) { r.user, r.pass, r.bearer = "bot", "something-else", true })

	var targets []PublishTarget
	for i, reg := range []*testRegistry{ok, noDelete, wrong, wrongBearer} {
		saved := e.addRegistry(AddRegistryRequest{Name: fmt.Sprintf("r%d", i), URL: "http://" + reg.host, Username: "bot", Secret: secret})
		targets = append(targets, PublishTarget{RegistryID: saved.ID, Repository: "team/env", Tag: "v1"})
	}

	var jobIDs []jobs.Job
	var errs []error
	pubJob := e.publish(p.ID, v.ID, targets...)
	if pubJob.Status != jobs.StatusFailed || !strings.Contains(pubJob.Error, CodeAuthFailed) {
		t.Fatalf("publish = %s: %s\n%s", pubJob.Status, pubJob.Error, e.logs(pubJob.ID))
	}
	jobIDs = append(jobIDs, pubJob)
	for _, target := range targets[:2] {
		pub := e.row(p.ID, v.ID, target.RegistryID)
		jobIDs = append(jobIDs, e.unpublish(pub.ID))
	}
	// Refused before a job starts: the registry refused deletes.
	_, err = e.svc.Unpublish(ctx, e.row(p.ID, v.ID, targets[1].RegistryID).ID)
	errs = append(errs, err)
	// Refused before a job starts: the request names a registry twice.
	_, err = e.svc.Publish(ctx, PublishRequest{ProjectID: p.ID, VersionID: v.ID, Targets: []PublishTarget{targets[0], targets[0]}})
	errs = append(errs, err)

	list, err := e.svc.ListPublications(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	defaults, err := e.svc.PublishDefaults(ctx, p.ID, v.ID)
	if err != nil {
		t.Fatal(err)
	}
	var codes []string
	for _, row := range list {
		codes = append(codes, row.ErrorCode)
	}
	if fmt.Sprint(codes) != fmt.Sprint([]string{CodeUnpublishUnsupported, CodeAuthFailed, CodeAuthFailed}) {
		t.Errorf("the rows end with codes %v", codes)
	}

	var texts []string
	for _, j := range jobIDs {
		texts = append(texts, e.logs(j.ID))
		js, _ := json.Marshal(j)
		texts = append(texts, string(js), fmt.Sprintf("%+v", j))
	}
	for _, v := range []any{list, defaults} {
		js, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		texts = append(texts, string(js), fmt.Sprintf("%+v", v))
	}
	for i, err := range errs {
		if err == nil {
			t.Fatalf("refusal %d returned no error", i)
		}
		texts = append(texts, err.Error(), fmt.Sprintf("%+v", err))
	}
	if !strings.Contains(logs.String(), "client_publications") {
		t.Fatal("the GORM SQL log was not captured, so the log check proves nothing")
	}
	texts = append(texts, logs.String())
	for _, text := range texts {
		if strings.Contains(text, secret) {
			t.Errorf("the secret leaked into: %s", text)
		}
	}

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
