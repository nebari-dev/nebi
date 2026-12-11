package cli

import (
	"errors"
	"os"
	"os/exec"
	"runtime"
)

// errNoBrowser: there is no browser to open on this machine's display.
var errNoBrowser = errors.New("no display to open a browser on")

// openBrowser opens url in the user's browser and does not wait for it. It
// returns errNoBrowser when there is nothing to show it on. Tests replace
// it: none opens a browser.
var openBrowser = func(url string) error {
	if !hasDisplay() {
		return errNoBrowser
	}

	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}

	if err := cmd.Start(); err != nil {
		return err
	}

	// The opener returns at once on every platform; reap it.
	go func() { _ = cmd.Wait() }()

	return nil
}

// hasDisplay reports whether a browser opened from here would be seen: not
// over SSH, where it would open on the far machine's screen or fail, and,
// outside macOS and Windows, only with an X11 or Wayland display.
func hasDisplay() bool {
	if os.Getenv("SSH_CONNECTION") != "" || os.Getenv("SSH_TTY") != "" {
		return false
	}

	switch runtime.GOOS {
	case "darwin", "windows":
		return true
	default:
		return os.Getenv("DISPLAY") != "" || os.Getenv("WAYLAND_DISPLAY") != ""
	}
}
