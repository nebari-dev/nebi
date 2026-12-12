//go:build !windows

package cli

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A downloaded archive has the mode any new file gets, 0o666 less the
// umask, so a user whose umask keeps files private gets a private
// archive. Not parallel: the umask is the process's.
func TestVersionDownloadFollowsUmask(t *testing.T) {
	setupCLI(t)
	createDemo(t, "demo")

	dir := t.TempDir()

	for _, umask := range []int{0o077, 0o027, 0o022, 0o002} {
		out := filepath.Join(dir, fmt.Sprintf("umask-%03o.zip", umask))

		old := syscall.Umask(umask)
		_, _, _, err := runCLIFull(t, t.Context(), strings.NewReader(""), "project", "version", "download", "latest", "demo", "-o", out)
		syscall.Umask(old)

		if err != nil {
			t.Fatalf("umask %03o: %v", umask, err)
		}

		info, err := os.Stat(out)
		if err != nil {
			t.Fatal(err)
		}

		if got, want := info.Mode().Perm(), os.FileMode(0o666&^umask); got != want {
			t.Errorf("umask %03o: mode %03o, want %03o", umask, got, want)
		}
	}
}
