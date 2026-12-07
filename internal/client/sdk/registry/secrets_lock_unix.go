//go:build unix

package registry

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// errLockHeld reports that another open file holds the lock.
var errLockHeld = unix.EWOULDBLOCK

// openLockFile opens the lock file, making it when it is missing. It does
// not follow a link, and does not wait when something other than a file is
// there, such as a named pipe; checkLockFile then refuses that. Read access
// is enough to lock, so a lock file left read-only still works.
func openLockFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0o600)
}

// checkLockFile refuses a lock file that is not a regular file, and takes
// away permissions wider than 0600 that one made by something else came
// with: whoever can open the file can hold the lock.
func checkLockFile(f *os.File) error {
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return errors.New("it is not a regular file")
	}
	if info.Mode().Perm() != 0o600 {
		return f.Chmod(0o600)
	}
	return nil
}

// tryLockFile takes an exclusive flock on f without waiting. flock locks
// belong to the open file, not the process, so two opens in one process
// conflict too, and the lock goes away when the file is closed or the
// process ends.
func tryLockFile(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if errors.Is(err, unix.EAGAIN) {
			return errLockHeld
		}
		return err
	}
}

func unlockFile(f *os.File) error {
	for {
		err := unix.Flock(int(f.Fd()), unix.LOCK_UN)
		if !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

// openSecretsFile opens the secrets file for reading. It does not follow a
// link and does not wait on a named pipe; the caller checks that what it
// opened is a regular file.
func openSecretsFile(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
}

func replaceFile(from, to string) error { return os.Rename(from, to) }
