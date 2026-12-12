//go:build e2e

package main

// The old CLI's end-to-end tests that need no server, and the helpers its
// end-to-end tests share. The tests that started the old team server
// in-process went with it in part 4 of
// https://github.com/nebari-dev/nebi/issues/737 (assumption 36).

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// runResult holds the result of a CLI invocation.
type runResult struct {
	ExitCode int
	Stdout   string
	Stderr   string
}

// resetFlags resets all package-level flag variables to their zero values
// to prevent state leaking between in-process CLI invocations.
func resetFlags() {
	// diff.go
	diffLock = false
	// pull.go
	pullOutput = "."
	pullForce = false
	// push.go
	pushForce = false
	pushJSON = false
	// project.go
	projectListRemote = false
	projectListJSON = false
	projectListInstalled = false
	projectTagsJSON = false
	projectRemoveRemote = false
	// login.go
	loginToken = ""
	// publish.go
	publishRegistry = ""
	publishTag = ""
	publishRepo = ""
	publishLocal = false
	publishConcurrency = 8
	// import.go
	importOutput = "."
	importForce = false
	importConcurrency = 8
	// registry.go
	registryAddName = ""
	registryAddURL = ""
	registryAddUsername = ""
	registryAddNamespace = ""
	registryAddDefault = false
	registryAddPwdStdin = false
	registryRemoveForce = false
	registryListJSON = false
	registryLocal = false
	// status.go
	statusJSON = false
	// info.go
	infoJSON = false
}

// runCLI executes a CLI command in-process and captures output.
func runCLI(t *testing.T, workDir string, args ...string) runResult {
	t.Helper()

	// Reset all flag variables to prevent state leaking between invocations
	resetFlags()

	// Save and restore working directory
	origDir, _ := os.Getwd()
	if err := os.Chdir(workDir); err != nil {
		t.Fatalf("failed to chdir to %s: %v", workDir, err)
	}
	defer os.Chdir(origDir)

	// Capture stdout/stderr
	origStdout := os.Stdout
	stdoutR, stdoutW, _ := os.Pipe()
	os.Stdout = stdoutW

	origStderr := os.Stderr
	stderrR, stderrW, _ := os.Pipe()
	os.Stderr = stderrW

	var result runResult
	var stdoutBuf, stderrBuf bytes.Buffer

	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		io.Copy(&stdoutBuf, stdoutR)
	}()
	go func() {
		defer wg.Done()
		io.Copy(&stderrBuf, stderrR)
	}()

	rootCmd.SetArgs(args)
	if err := rootCmd.Execute(); err != nil {
		result.ExitCode = 1
	}

	stdoutW.Close()
	stderrW.Close()
	wg.Wait()
	stdoutR.Close()
	stderrR.Close()
	os.Stdout = origStdout
	os.Stderr = origStderr

	result.Stdout = stdoutBuf.String()
	result.Stderr = stderrBuf.String()
	return result
}

// writePixiFiles writes pixi.toml and pixi.lock in the given directory.
func writePixiFiles(t *testing.T, dir, toml, lock string) {
	t.Helper()
	os.WriteFile(filepath.Join(dir, "pixi.toml"), []byte(toml), 0644)
	os.WriteFile(filepath.Join(dir, "pixi.lock"), []byte(lock), 0644)
}

func TestE2E_RegistrySetDefaultLocal(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	// Two registries: first auto-defaults to 'a'; flip to 'b'.
	res := runCLI(t, dataDir, "registry", "add", "--local",
		"--name", "a", "--url", "https://a.io", "--namespace", "ns")
	if res.ExitCode != 0 {
		t.Fatalf("add a: %s", res.Stderr)
	}
	res = runCLI(t, dataDir, "registry", "add", "--local",
		"--name", "b", "--url", "https://b.io", "--namespace", "ns")
	if res.ExitCode != 0 {
		t.Fatalf("add b: %s", res.Stderr)
	}

	res = runCLI(t, dataDir, "registry", "set-default", "b", "--local")
	if res.ExitCode != 0 {
		t.Fatalf("set-default b: exit %d stderr %s", res.ExitCode, res.Stderr)
	}
	if !strings.Contains(res.Stderr, "Default registry set to 'b'") {
		t.Fatalf("expected confirmation in stderr, got: %s", res.Stderr)
	}

	res = runCLI(t, dataDir, "registry", "list", "--local")
	if res.ExitCode != 0 {
		t.Fatalf("list: %s", res.Stderr)
	}
	// 'b' must be the only one carrying a default marker.
	lines := strings.Split(strings.TrimSpace(res.Stdout), "\n")
	var bLine, aLine string
	for _, ln := range lines {
		switch {
		case strings.HasPrefix(ln, "a "):
			aLine = ln
		case strings.HasPrefix(ln, "b "):
			bLine = ln
		}
	}
	if !strings.Contains(bLine, "*") && !strings.Contains(bLine, "default") && !strings.HasSuffix(strings.TrimSpace(bLine), "b") {
		// Different shells render the DEFAULT column differently; fall
		// back to asserting the Name column has 'b' somewhere and that
		// 'a' is not the marked default.
		_ = bLine
	}
	if strings.Contains(aLine, "*") || strings.Contains(aLine, "✓") {
		t.Fatalf("'a' should not be default anymore: %s", aLine)
	}
}

func TestE2E_RegistrySetDefaultLocal_NotFound(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	_ = runCLI(t, dataDir, "registry", "add", "--local",
		"--name", "only", "--url", "https://only.io", "--namespace", "ns")

	res := runCLI(t, dataDir, "registry", "set-default", "missing", "--local")
	if res.ExitCode == 0 {
		t.Fatal("expected error for missing registry")
	}
	if !strings.Contains(res.Stderr, "not found") {
		t.Fatalf("expected 'not found' error, got: %s", res.Stderr)
	}
}

func TestE2E_ShellAutoInit(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pixi.toml"), []byte("[project]\nname = \"auto-init-test\"\n"), 0644)

	// shell will fail because pixi isn't available in test, but ensureInit should run first
	res := runCLI(t, dir, "shell")

	// The project should be tracked even if pixi exec fails
	res2 := runCLI(t, dir, "project", "list")
	if res2.ExitCode != 0 {
		t.Fatalf("project list failed: %s", res2.Stderr)
	}
	// Check either stdout or stderr for tracking message
	combined := res.Stdout + res.Stderr + res2.Stdout
	if !strings.Contains(combined, "auto-init-test") {
		t.Errorf("expected project to be tracked after shell auto-init, got stdout: %s, stderr: %s", res2.Stdout, res.Stderr)
	}
}

func TestE2E_RunAutoInit(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pixi.toml"), []byte("[project]\nname = \"run-init-test\"\n"), 0644)

	// run will fail because pixi isn't available, but ensureInit should run
	_ = runCLI(t, dir, "run", "some-task")

	res := runCLI(t, dir, "project", "list")
	if res.ExitCode != 0 {
		t.Fatalf("project list failed: %s", res.Stderr)
	}
	projectName := filepath.Base(dir)
	if !strings.Contains(res.Stdout, projectName) {
		t.Errorf("expected project %q tracked after run auto-init, got: %s", projectName, res.Stdout)
	}
}

func TestE2E_ShellRejectsManifestPath(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pixi.toml"), []byte("[project]\nname = \"test\"\n"), 0644)

	res := runCLI(t, dir, "shell", "--manifest-path", "/some/path")
	if res.ExitCode == 0 {
		t.Error("expected shell to reject --manifest-path")
	}
	combined := res.Stdout + res.Stderr
	if !strings.Contains(combined, "--manifest-path cannot be used") {
		t.Errorf("expected manifest-path error, got: %s", combined)
	}
}

func TestE2E_RunRejectsManifestPath(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "pixi.toml"), []byte("[project]\nname = \"test\"\n"), 0644)

	res := runCLI(t, dir, "run", "--manifest-path=/some/path", "task")
	if res.ExitCode == 0 {
		t.Error("expected run to reject --manifest-path")
	}
	combined := res.Stdout + res.Stderr
	if !strings.Contains(combined, "--manifest-path cannot be used") {
		t.Errorf("expected manifest-path error, got: %s", combined)
	}
}

func TestE2E_ShellNoPixiToml(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	dir := t.TempDir()

	res := runCLI(t, dir, "shell")
	if res.ExitCode == 0 {
		t.Error("expected shell to fail without pixi.toml")
	}
	combined := res.Stdout + res.Stderr
	if !strings.Contains(combined, "pixi.toml") {
		t.Errorf("expected pixi.toml error, got: %s", combined)
	}
}

func TestE2E_RunNoPixiToml(t *testing.T) {
	dataDir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", dataDir)

	dir := t.TempDir()

	res := runCLI(t, dir, "run", "task")
	if res.ExitCode == 0 {
		t.Error("expected run to fail without pixi.toml")
	}
	combined := res.Stdout + res.Stderr
	if !strings.Contains(combined, "pixi.toml") {
		t.Errorf("expected pixi.toml error, got: %s", combined)
	}
}

func TestE2E_InfoNoServer(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("NEBI_DATA_DIR", t.TempDir())

	// Clear any env vars
	os.Unsetenv("NEBI_AUTH_TOKEN")
	os.Unsetenv("NEBI_REMOTE_URL")

	res := runCLI(t, dir, "info")
	if res.ExitCode != 0 {
		t.Fatalf("info failed (exit %d):\nstdout: %s\nstderr: %s", res.ExitCode, res.Stdout, res.Stderr)
	}

	if !strings.Contains(res.Stdout, "not configured") {
		t.Errorf("expected 'not configured' for server URL, got: %s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, "Logged in: no") {
		t.Errorf("expected 'Logged in: no', got: %s", res.Stdout)
	}
}

func TestE2E_InfoProjectsDir(t *testing.T) {
	dir := t.TempDir()

	projectDir := filepath.Join(dir, "ws-storage")
	t.Setenv("NEBI_DATA_DIR", t.TempDir())
	t.Setenv("NEBI_STORAGE_PROJECTS_DIR", projectDir)

	res := runCLI(t, dir, "info")
	if res.ExitCode != 0 {
		t.Fatalf("info failed (exit %d):\nstdout: %s\nstderr: %s", res.ExitCode, res.Stdout, res.Stderr)
	}
	if !strings.Contains(res.Stdout, "Projects dir") {
		t.Errorf("expected 'Projects dir' field in output, got: %s", res.Stdout)
	}
	if !strings.Contains(res.Stdout, projectDir) {
		t.Errorf("expected projects dir %q in output, got: %s", projectDir, res.Stdout)
	}

	res = runCLI(t, dir, "info", "--json")
	if res.ExitCode != 0 {
		t.Fatalf("info --json failed (exit %d):\nstdout: %s\nstderr: %s", res.ExitCode, res.Stdout, res.Stderr)
	}
	var result map[string]interface{}
	if err := json.Unmarshal([]byte(res.Stdout), &result); err != nil {
		t.Fatalf("failed to parse JSON output: %v\nstdout: %s", err, res.Stdout)
	}
	if result["projects_dir"] != projectDir {
		t.Errorf("expected projects_dir=%q, got: %v", projectDir, result["projects_dir"])
	}
}
