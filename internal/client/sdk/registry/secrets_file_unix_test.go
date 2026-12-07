//go:build unix

package registry

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"golang.org/x/sys/unix"
)

// within fails the test when op has not returned after two seconds: the
// store must not wait on a file that is not what it expects.
func within(t *testing.T, what string, op func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- op() }()
	select {
	case err := <-done:
		return err
	case <-time.After(2 * time.Second):
		t.Fatalf("%s has not returned after 2 seconds", what)
		return nil
	}
}

// TestSecretsFileMustBeARegularFile puts other things where the secrets
// file goes. None is read, waited on or followed.
func TestSecretsFileMustBeARegularFile(t *testing.T) {
	id := uuid.New()
	good := t.TempDir()
	if err := newTestFileStore(t, good, testSecretsKey).Set(id, "s3cret"); err != nil {
		t.Fatal(err)
	}
	goodFile := filepath.Join(good, secretsFileName)
	goodBytes, err := os.ReadFile(goodFile)
	if err != nil {
		t.Fatal(err)
	}

	places := map[string]func(path string) error{
		"a named pipe":                   func(path string) error { return unix.Mkfifo(path, 0o600) },
		"a directory":                    func(path string) error { return os.Mkdir(path, 0o700) },
		"a link to a device without end": func(path string) error { return os.Symlink("/dev/zero", path) },
		"a link to a good secrets file":  func(path string) error { return os.Symlink(goodFile, path) },
		"a file over the size limit": func(path string) error {
			if err := os.WriteFile(path, goodBytes, 0o600); err != nil {
				return err
			}
			return os.Truncate(path, maxSecretsFileBytes+1)
		},
	}
	for name, place := range places {
		dir := t.TempDir()
		path := filepath.Join(dir, secretsFileName)
		if err := place(path); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		before, err := os.Lstat(path)
		if err != nil {
			t.Fatal(err)
		}
		store := newTestFileStore(t, dir, testSecretsKey)
		err = within(t, name+": Get", func() error {
			got, err := store.Get(id)
			if got != "" {
				t.Errorf("%s: Get read %q", name, got)
			}
			return err
		})
		if !errors.Is(err, ErrSecretStore) {
			t.Errorf("%s: Get: got %v, want ErrSecretStore", name, err)
		}
		// Refused for what it is, not after reading it.
		if err != nil && !strings.Contains(err.Error(), "not a regular file") && !strings.Contains(err.Error(), "larger than") {
			t.Errorf("%s: Get: got %v, want it refused before it is read", name, err)
		}
		if err := within(t, name+": Set", func() error { return store.Set(id, "new") }); !errors.Is(err, ErrSecretStore) {
			t.Errorf("%s: Set: got %v, want ErrSecretStore", name, err)
		}
		if err := within(t, name+": Delete", func() error { return store.Delete(id) }); !errors.Is(err, ErrSecretStore) {
			t.Errorf("%s: Delete: got %v, want ErrSecretStore", name, err)
		}
		after, err := os.Lstat(path)
		if err != nil || after.Mode() != before.Mode() || after.Size() != before.Size() {
			t.Errorf("%s: it was replaced: %v, %v", name, after, err)
		}
	}
	if now, _ := os.ReadFile(goodFile); string(now) != string(goodBytes) {
		t.Error("the file a link pointed to was changed")
	}
}

// TestLockFileIsOpenedSafely covers a lock file that is not the plain,
// private file the store makes.
func TestLockFileIsOpenedSafely(t *testing.T) {
	t.Run("wider permissions are taken away", func(t *testing.T) {
		dir := t.TempDir()
		lock := filepath.Join(dir, secretsLockName)
		if err := os.WriteFile(lock, nil, 0o666); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(lock, 0o666); err != nil { // past the umask
			t.Fatal(err)
		}
		if err := newTestFileStore(t, dir, testSecretsKey).Set(uuid.New(), "x"); err != nil {
			t.Fatalf("Set: %v", err)
		}
		checkMode(t, lock)
	})
	t.Run("a read-only lock file works", func(t *testing.T) {
		dir := t.TempDir()
		lock := filepath.Join(dir, secretsLockName)
		if err := os.WriteFile(lock, nil, 0o400); err != nil {
			t.Fatal(err)
		}
		if err := newTestFileStore(t, dir, testSecretsKey).Set(uuid.New(), "x"); err != nil {
			t.Fatalf("Set: %v", err)
		}
		checkMode(t, lock)
	})
	t.Run("a link is not followed", func(t *testing.T) {
		dir := t.TempDir()
		outside := filepath.Join(t.TempDir(), "made-through-the-link")
		if err := os.Symlink(outside, filepath.Join(dir, secretsLockName)); err != nil {
			t.Fatal(err)
		}
		store := newTestFileStore(t, dir, testSecretsKey)
		if err := within(t, "Set", func() error { return store.Set(uuid.New(), "x") }); !errors.Is(err, ErrSecretStore) {
			t.Fatalf("Set: got %v, want ErrSecretStore", err)
		}
		if _, err := os.Lstat(outside); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the store made a file through the link: %v", err)
		}
		if _, err := os.Lstat(filepath.Join(dir, secretsFileName)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("the store wrote without its lock: %v", err)
		}
	})
	t.Run("a named pipe is not waited on", func(t *testing.T) {
		dir := t.TempDir()
		if err := unix.Mkfifo(filepath.Join(dir, secretsLockName), 0o600); err != nil {
			t.Fatal(err)
		}
		store := newTestFileStore(t, dir, testSecretsKey)
		if err := within(t, "Set", func() error { return store.Set(uuid.New(), "x") }); !errors.Is(err, ErrSecretStore) {
			t.Fatalf("Set: got %v, want ErrSecretStore", err)
		}
	})
}
