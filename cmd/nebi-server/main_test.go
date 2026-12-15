package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/nebari-dev/nebi/internal/server/api"
	"github.com/nebari-dev/nebi/internal/server/core"
	"github.com/nebari-dev/nebi/internal/server/core/coretest"
)

const module = "github.com/nebari-dev/nebi"

func goTool(t *testing.T) string {
	t.Helper()
	// go test puts its own GOROOT/bin first in PATH.
	goBin, err := osexec.LookPath("go")
	if err != nil {
		t.Fatalf("go command: %v", err)
	}
	return goBin
}

// build builds nebi-server with the version v9.9.9 and returns its path.
func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "nebi-server")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	cmd := osexec.Command(goTool(t), "build", "-ldflags", "-X main.Version=v9.9.9", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// environ is the environment of the test without its NEBI_ variables,
// plus extra.
func environ(extra ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "NEBI_") {
			env = append(env, kv)
		}
	}
	return append(env, extra...)
}

func TestVersionCommand(t *testing.T) {
	out, err := osexec.Command(build(t), "version").CombinedOutput()
	if err != nil {
		t.Fatalf("nebi-server version: %v\n%s", err, out)
	}
	if got := strings.TrimSpace(string(out)); got != "nebi-server version v9.9.9" {
		t.Errorf("nebi-server version printed %q", got)
	}
}

func TestHelpNamesNoWorker(t *testing.T) {
	var out bytes.Buffer
	rootCmd.SetOut(&out)
	rootCmd.SetArgs([]string{"--help"})
	defer rootCmd.SetArgs(nil)
	if err := rootCmd.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, gone := range []string{"worker", "ENCRYPTION_KEY", "registry"} {
		if strings.Contains(out.String(), gone) {
			t.Errorf("the help still mentions %q:\n%s", gone, out.String())
		}
	}
}

// TestNoOldServerPackage checks the acceptance criterion "Removal" of
// https://github.com/nebari-dev/nebi/issues/737: nebi-server depends on
// none of the old server's packages, on none of the packages that stay
// only for cmd/nebi-cli, and on none of the modules only they used.
func TestNoOldServerPackage(t *testing.T) {
	out, err := osexec.Command(goTool(t), "list", "-deps", ".").CombinedOutput()
	if err != nil {
		t.Fatalf("go list: %v\n%s", err, out)
	}
	forbidden := []string{
		// Removed in part 4.
		module + "/internal/api",
		module + "/internal/service",
		module + "/internal/db",
		module + "/internal/queue",
		module + "/internal/worker",
		module + "/internal/executor",
		module + "/internal/logstream",
		module + "/internal/metrics",
		module + "/internal/utils",
		module + "/internal/logger",
		module + "/internal/netguard",
		module + "/internal/swagger",
		// Kept for cmd/nebi-cli until part 5.
		module + "/internal/auth",
		module + "/internal/rbac",
		module + "/internal/models",
		module + "/internal/audit",
		module + "/internal/store",
		module + "/internal/cliclient",
		module + "/internal/config",
		module + "/internal/crypto",
		// No UI is served until the server UI issue.
		module + "/internal/frontend",
		"github.com/casbin/casbin",
		"github.com/swaggo",
		"github.com/gin-gonic/gin",
	}
	for dep := range strings.Lines(string(out)) {
		dep = strings.TrimSpace(dep)
		for _, f := range forbidden {
			if dep == f || strings.HasPrefix(dep, f+"/") {
				t.Errorf("nebi-server depends on %s", dep)
			}
		}
	}
}

// served is a nebi-server running with auth.type dummy and a SQLite
// database in a directory of its own.
type served struct {
	cmd    *osexec.Cmd
	exited chan error
	url    string // the API's URL
	dbPath string
	logs   *syncBuffer
}

// serve starts nebi-server and waits until it answers.
func serve(t *testing.T) *served {
	t.Helper()
	bin := build(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dir := t.TempDir()
	s := &served{
		exited: make(chan error, 1),
		url:    "http://127.0.0.1:" + strconv.Itoa(port) + "/api/v1",
		dbPath: filepath.Join(dir, "nebi.db"),
		logs:   &syncBuffer{},
	}
	s.cmd = osexec.Command(bin, "--host", "127.0.0.1", "--port", strconv.Itoa(port))
	s.cmd.Dir = dir // no config.yaml
	s.cmd.Env = environ("NEBI_AUTH_TYPE=dummy", "NEBI_DATABASE_DSN="+s.dbPath)
	s.cmd.Stdout = s.logs
	s.cmd.Stderr = s.logs
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { s.exited <- s.cmd.Wait() }()
	t.Cleanup(func() { _ = s.cmd.Process.Kill() })

	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(s.url + "/health")
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("health: %d", resp.StatusCode)
			}
			return s
		}
		select {
		case err := <-s.exited:
			t.Fatalf("nebi-server exited: %v\n%s", err, s.logs)
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("nebi-server did not answer within 20s")
		}
	}
}

// TestServeAndStopOnSignal runs the binary with only auth.type dummy and a
// database file set, and stops it with SIGTERM.
func TestServeAndStopOnSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	s := serve(t)
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-s.exited:
		if err != nil {
			t.Errorf("nebi-server after SIGTERM: %v\n%s", err, s.logs)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nebi-server did not stop within 20s of SIGTERM")
	}
}

// TestSecondSignalEndsTheProcess sends SIGTERM while a request waits on
// the database, so the server waits for it, and then SIGTERM again: the
// second signal ends the process at once.
func TestSecondSignalEndsTheProcess(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	s := serve(t)

	// Hold SQLite's write lock (Begin is BEGIN IMMEDIATE) so the first
	// push of a project waits, up to the busy timeout of 10 seconds.
	db, err := core.Open(core.DatabaseOptions{Driver: core.DriverSQLite, DSN: s.dbPath})
	if err != nil {
		t.Fatal(err)
	}
	sqlDB, err := db.DB()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = sqlDB.Close() })
	tx := db.Begin()
	if tx.Error != nil {
		t.Fatal(tx.Error)
	}
	t.Cleanup(func() { tx.Rollback() })

	v := coretest.NewVersion(nil, coretest.Manifest("held", 0), coretest.Lock(0), "author", coretest.VersionTime(0))
	body, err := json.Marshal(map[string]any{
		"name": "held",
		"version": map[string]any{
			"id": v.ID, "content_hash": v.ContentHash, "author": v.Author,
			"created_at": v.CreatedAt, "manifest": v.Manifest, "lock": v.Lock,
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequest(http.MethodPost, s.url+"/projects", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+api.DummyToken("held", nil))
	go func() {
		resp, err := http.DefaultClient.Do(req)
		if err == nil {
			_ = resp.Body.Close()
		}
	}()
	time.Sleep(500 * time.Millisecond) // for the push to wait on the lock

	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(5 * time.Second)
	for !strings.Contains(s.logs.String(), "stopping: no new requests") {
		if time.Now().After(deadline) {
			t.Fatalf("nebi-server did not start stopping\n%s", s.logs)
		}
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond) // for main to stop catching signals
	if err := s.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-s.exited:
		var exit *osexec.ExitError
		if !errors.As(err, &exit) || exit.ProcessState.Sys().(syscall.WaitStatus).Signal() != syscall.SIGTERM {
			t.Errorf("nebi-server after a second SIGTERM: %v, want it ended by SIGTERM\n%s", err, s.logs)
		}
	case <-time.After(5 * time.Second):
		t.Fatalf("nebi-server still runs 5s after a second SIGTERM\n%s", s.logs)
	}
}

// syncBuffer is a bytes.Buffer the process's output may be written to
// while the test reads it.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}
