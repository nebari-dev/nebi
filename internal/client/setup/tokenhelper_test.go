package setup

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// writeHelper writes an executable shell script and returns its path.
func writeHelper(t *testing.T, body string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the helper scripts of this test are shell scripts")
	}
	path := filepath.Join(t.TempDir(), "helper")
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+body+"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestServerTokenSourceUnset(t *testing.T) {
	for _, value := range []string{"", "   "} {
		t.Setenv(EnvServerTokenHelper, value)
		if ServerTokenSource() != nil {
			t.Errorf("%s=%q gave a token source", EnvServerTokenHelper, value)
		}
	}
}

func TestServerTokenSourceRunsTheHelper(t *testing.T) {
	// The helper sees the environment of the process, and the white space
	// around what it prints is dropped.
	t.Setenv("HELPER_TEST_TOKEN", "a.b.c")
	t.Setenv(EnvServerTokenHelper, writeHelper(t, `printf '  %s\n\n' "$HELPER_TEST_TOKEN"`))
	source := ServerTokenSource()
	if source == nil {
		t.Fatal("no token source")
	}
	token, err := source(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if token != "a.b.c" {
		t.Errorf("token = %q", token)
	}
}

func TestServerTokenHelperFailures(t *testing.T) {
	for _, tc := range []struct {
		name, body, want string
	}{
		{"exit status", "echo 'the hub said no' >&2\nexit 3", "the hub said no"},
		{"no output", "exit 0", "printed no token"},
		{"only white space", "echo '   '", "printed no token"},
		{"too much output", "head -c 70000 /dev/zero | tr '\\0' 'a'", "printed more than"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := runServerTokenHelper(context.Background(), writeHelper(t, tc.body))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
			if !strings.Contains(err.Error(), EnvServerTokenHelper) {
				t.Errorf("the error does not name %s: %v", EnvServerTokenHelper, err)
			}
		})
	}
}

func TestServerTokenHelperErrorHidesTheOutput(t *testing.T) {
	// What the helper printed before it failed may be a token.
	_, err := runServerTokenHelper(context.Background(), writeHelper(t, "echo secret-token\nexit 1"))
	if err == nil || strings.Contains(err.Error(), "secret-token") {
		t.Fatalf("err = %v", err)
	}
}

func TestServerTokenHelperNotFound(t *testing.T) {
	_, err := runServerTokenHelper(context.Background(), filepath.Join(t.TempDir(), "missing"))
	if err == nil || !strings.Contains(err.Error(), "failed") {
		t.Fatalf("err = %v", err)
	}
}

func TestServerTokenHelperStopsWithTheContext(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := runServerTokenHelper(ctx, writeHelper(t, "sleep 30")); err == nil {
		t.Fatal("a helper run with a cancelled context returned a token")
	}
}
