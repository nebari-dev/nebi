//go:build windows

package registry

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// errLockHeld reports that another handle holds the lock.
var errLockHeld = windows.ERROR_LOCK_VIOLATION

// openLockFile opens the lock file, making it when it is missing.
func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
}

// checkLockFile refuses a lock file that is not a regular file. Unix
// permissions do not apply on Windows: the directory's access list decides
// who can open it.
func checkLockFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("it is not a regular file")
	}
	return nil
}

// tryLockFile takes an exclusive LockFileEx lock on the first byte of f
// without waiting, as internal/client/jobs does. The lock belongs to the
// handle, so two handles in one process conflict too, and Windows releases
// it when the handle is closed or the process ends. The caller opens the
// file again for every try, so a handle that reported ERROR_IO_PENDING is
// given up, never asked again.
func tryLockFile(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) || errors.Is(err, windows.ERROR_IO_PENDING) {
		return errLockHeld
	}
	return err
}

func unlockFile(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, new(windows.Overlapped))
}

// Windows refuses to rename over or open a file that another handle has
// open without FILE_SHARE_DELETE, which Go does not pass. Readers do not
// take the lock, so a reader and a writer can collide for the moment the
// reader holds the file open, and these retry such errors briefly. As in
// internal/client/jobs, the refusal can also be ERROR_ACCESS_DENIED, which
// gets a shorter budget because a real permission problem reports it too.
const (
	shareRetryFor        = 2 * time.Second
	accessDeniedRetryFor = 500 * time.Millisecond
)

func retryShared(op func() error) error {
	start := time.Now()
	for {
		err := op()
		var budget time.Duration
		switch {
		case errors.Is(err, windows.ERROR_SHARING_VIOLATION), errors.Is(err, windows.ERROR_LOCK_VIOLATION):
			budget = shareRetryFor
		case errors.Is(err, windows.ERROR_ACCESS_DENIED):
			budget = accessDeniedRetryFor
		}
		if err == nil || time.Since(start) >= budget {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// openSecretsFile opens the secrets file for reading; the caller checks
// that what it opened is a regular file.
func openSecretsFile(path string) (*os.File, error) {
	var file *os.File
	err := retryShared(func() error {
		var err error
		file, err = os.Open(path)
		return err
	})
	return file, err
}

func replaceFile(from, to string) error {
	return retryShared(func() error { return os.Rename(from, to) })
}
