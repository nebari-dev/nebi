//go:build windows

package registry

import (
	"errors"
	"os"
	"time"

	"golang.org/x/sys/windows"
)

// lockFile takes an exclusive LockFileEx lock on the first byte of f,
// waiting for another holder to let go. The lock belongs to the handle, so
// two handles in one process wait for each other too, and Windows releases
// it when the handle is closed or the process ends.
//
// It asks without waiting and tries again, as internal/client/jobs asks:
// a waiting LockFileEx only waits on a handle opened for synchronous I/O,
// and reports ERROR_IO_PENDING on any other.
func lockFile(f *os.File) error {
	for {
		err := windows.LockFileEx(windows.Handle(f.Fd()),
			windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
		if !errors.Is(err, windows.ERROR_LOCK_VIOLATION) && !errors.Is(err, windows.ERROR_IO_PENDING) {
			return err
		}
		time.Sleep(10 * time.Millisecond)
	}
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

func replaceFile(from, to string) error {
	return retryShared(func() error { return os.Rename(from, to) })
}

func readFile(path string) ([]byte, error) {
	var data []byte
	err := retryShared(func() error {
		var err error
		data, err = os.ReadFile(path)
		return err
	})
	return data, err
}
