package main

import (
	"bytes"
	"net"
	"net/http"
	"os"
	osexec "os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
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

// TestServeAndStopOnSignal runs the binary with only auth.type none and a
// database file set, and stops it with SIGTERM.
func TestServeAndStopOnSignal(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGTERM on Windows")
	}
	bin := build(t)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()

	dir := t.TempDir()
	var logs bytes.Buffer
	cmd := osexec.Command(bin, "--host", "127.0.0.1", "--port", strconv.Itoa(port))
	cmd.Dir = dir // no config.yaml
	cmd.Env = environ("NEBI_AUTH_TYPE=none", "NEBI_DATABASE_DSN="+filepath.Join(dir, "nebi.db"))
	cmd.Stdout = &logs
	cmd.Stderr = &logs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() { _ = cmd.Process.Kill() })

	url := "http://127.0.0.1:" + strconv.Itoa(port) + "/api/v1/health"
	deadline := time.Now().Add(20 * time.Second)
	for {
		resp, err := http.Get(url)
		if err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				t.Fatalf("health: %d", resp.StatusCode)
			}
			break
		}
		select {
		case err := <-exited:
			t.Fatalf("nebi-server exited: %v\n%s", err, logs.String())
		case <-time.After(50 * time.Millisecond):
		}
		if time.Now().After(deadline) {
			t.Fatalf("nebi-server did not answer within 20s")
		}
	}

	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-exited:
		if err != nil {
			t.Errorf("nebi-server after SIGTERM: %v", err)
		}
	case <-time.After(20 * time.Second):
		t.Fatal("nebi-server did not stop within 20s of SIGTERM")
	}
}
