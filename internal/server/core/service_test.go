package core_test

import (
	"context"
	"testing"

	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

func TestAuthDisabled(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		on, _ := d.Service(t, core.Options{})
		if on.AuthDisabled() {
			t.Error("AuthDisabled() = true for a service with authentication enabled")
		}
		off, _ := d.Service(t, core.Options{AuthDisabled: true})
		if !off.AuthDisabled() {
			t.Error("AuthDisabled() = false for a service with authentication disabled")
		}
	})
}

func TestPing(t *testing.T) {
	coretest.EachDriver(t, func(t *testing.T, d coretest.Database) {
		t.Parallel()
		svc, db := d.Service(t, core.Options{})
		if err := svc.Ping(context.Background()); err != nil {
			t.Fatalf("Ping on an open database: %v", err)
		}
		sqlDB, err := db.DB()
		if err != nil {
			t.Fatal(err)
		}
		if err := sqlDB.Close(); err != nil {
			t.Fatal(err)
		}
		if err := svc.Ping(context.Background()); err == nil {
			t.Fatal("Ping on a closed database succeeded")
		}
	})
}
