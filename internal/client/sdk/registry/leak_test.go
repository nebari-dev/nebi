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

	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

// TestSecretNeverLeaks runs every operation with a secret and checks that
// the secret appears in no returned value (as JSON or as printed), no error
// message, no log line (including GORM's SQL log) and no database file.
func TestSecretNeverLeaks(t *testing.T) {
	const secret = "pa55-leak-canary-7f3a"
	const newSecret = "pa55-leak-canary-new-91c2"

	var logs bytes.Buffer
	log.SetOutput(&logs)
	t.Cleanup(func() { log.SetOutput(os.Stderr) })
	prevSlog := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(prevSlog) })

	dbPath := filepath.Join(t.TempDir(), "nebi.db")
	db, err := gorm.Open(sqlite.Open(dbPath), &gorm.Config{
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
		t.Fatalf("local.Migrate: %v", err)
	}
	if err := Migrate(db); err != nil {
		t.Fatalf("Migrate: %v", err)
	}
	e := newTestEnvOn(t, db, realRegistries)
	svc, secretStore := e.svc, e.secrets
	ctx := context.Background()

	var returned []any
	var errs []error
	keep := func(v any, err error) {
		t.Helper()
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		returned = append(returned, v)
	}

	added, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "r", URL: "quay.io/nebari", Username: "bot", Secret: secret})
	keep(added, err)
	got, err := svc.GetRegistry(ctx, added.ID)
	keep(got, err)
	list, err := svc.ListRegistries(ctx)
	keep(list, err)
	updated, err := svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: added.ID, Name: ptr("renamed"), Secret: ptr(newSecret)})
	keep(updated, err)

	// Failures whose messages must not carry the secret.
	reg := newTestRegistry(t)
	reg.set(func(r *testRegistry) { r.user, r.pass = "bot", "something-else" })
	other, err := svc.AddRegistry(ctx, AddRegistryRequest{Name: "check", URL: "http://" + reg.host, Username: "bot", Secret: secret})
	keep(other, err)
	errs = append(errs, svc.CheckRegistry(ctx, other.ID))
	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "renamed", URL: "ghcr.io", Secret: secret})
	errs = append(errs, err)
	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "bad", URL: "ghcr.io", Namespace: "Bad", Secret: secret})
	errs = append(errs, err)
	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "in-url", URL: "https://bot:" + secret + "@ghcr.io/nebari"})
	errs = append(errs, err)
	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "in-path", URL: "https://ghcr.io/org?token=" + secret})
	errs = append(errs, err)
	secretStore.FailSet(fmt.Errorf("%w", errBroken))
	_, err = svc.AddRegistry(ctx, AddRegistryRequest{Name: "failing", URL: "ghcr.io", Secret: secret})
	errs = append(errs, err)
	_, err = svc.UpdateRegistry(ctx, UpdateRegistryRequest{ID: added.ID, Secret: ptr(secret)})
	errs = append(errs, err)
	secretStore.FailSet(nil)

	for _, v := range returned {
		js, err := json.Marshal(v)
		if err != nil {
			t.Fatalf("marshal %T: %v", v, err)
		}
		for _, s := range []string{secret, newSecret} {
			if strings.Contains(string(js), s) {
				t.Errorf("%T JSON contains the secret: %s", v, js)
			}
			if printed := fmt.Sprintf("%+v", v); strings.Contains(printed, s) {
				t.Errorf("%T prints the secret: %s", v, printed)
			}
		}
	}
	for i, e := range errs {
		if e == nil {
			t.Fatalf("failure %d returned no error", i)
		}
		for _, s := range []string{secret, newSecret} {
			if strings.Contains(e.Error(), s) {
				t.Errorf("error contains the secret: %v", e)
			}
		}
	}
	if !strings.Contains(logs.String(), "client_registries") {
		t.Fatal("the GORM SQL log was not captured, so the log check proves nothing")
	}
	for _, s := range []string{secret, newSecret} {
		if strings.Contains(logs.String(), s) {
			t.Errorf("a log line contains the secret:\n%s", logs.String())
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
		for _, s := range []string{secret, newSecret} {
			if bytes.Contains(data, []byte(s)) {
				t.Errorf("database file %s contains the secret", filepath.Base(f))
			}
		}
	}
}

// TestRequestsDoNotPrintTheSecret prints and logs the two request types,
// which hold the secret, the way a caller might, and checks that the
// secret is masked and the other fields are still shown.
func TestRequestsDoNotPrintTheSecret(t *testing.T) {
	const secret = "pa55-leak-canary-7f3a"

	add := AddRegistryRequest{Name: "my-registry", URL: "quay.io/nebari", Username: "bot", Secret: secret}
	inURL := AddRegistryRequest{Name: "my-registry", URL: "https://bot:" + secret + "@ghcr.io"}
	inQuery := AddRegistryRequest{Name: "my-registry", URL: "ghcr.io/org?token=" + secret}
	update := UpdateRegistryRequest{ID: uuid.New(), Name: ptr("my-registry"), Secret: ptr(secret)}

	var logs bytes.Buffer
	text := slog.New(slog.NewTextHandler(&logs, nil))
	js := slog.New(slog.NewJSONHandler(&logs, nil))
	var printed []string
	for _, v := range []any{add, &add, inURL, inQuery, update, &update} {
		for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
			printed = append(printed, fmt.Sprintf(verb, v))
		}
		text.Info("request", "req", v)
		js.Info("request", "req", v)
	}
	printed = append(printed, logs.String())
	for _, p := range printed {
		if strings.Contains(p, secret) {
			t.Errorf("a printed request contains the secret: %s", p)
		}
		if !strings.Contains(p, "my-registry") {
			t.Errorf("a printed request does not show the name: %s", p)
		}
	}

	// What is not a secret is still shown, and a set secret can be told
	// from one that is left alone or deleted.
	if got := fmt.Sprint(add); !strings.Contains(got, "quay.io/nebari") || !strings.Contains(got, "bot") {
		t.Errorf("AddRegistryRequest prints as %s", got)
	}
	set := fmt.Sprint(update)
	kept := fmt.Sprint(UpdateRegistryRequest{ID: update.ID, Name: update.Name})
	deleted := fmt.Sprint(UpdateRegistryRequest{ID: update.ID, Name: update.Name, Secret: ptr("")})
	if set == kept || set == deleted || kept == deleted {
		t.Errorf("a secret that is set, kept and deleted print as %s, %s and %s", set, kept, deleted)
	}
}
