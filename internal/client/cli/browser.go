package cli

import (
	"errors"
	"net/url"
	"os"
	"os/exec"
	"runtime"
)

// errNoBrowser: there is no browser to open on this machine's display.
var errNoBrowser = errors.New("no display to open a browser on")

// errUnsafePage: a page that is not an http or https URL a browser can be
// trusted to open. The error never quotes it.
var errUnsafePage = errors.New("the page is not an http or https URL, and is not opened")

// openBrowser opens page in the user's browser and does not wait for it.
// It returns errNoBrowser when there is nothing to show it on, and
// errUnsafePage, without running anything, for a page that checkPage
// refuses. Tests replace it: none opens a browser.
var openBrowser = func(page string) error {
	if !hasDisplay() {
		return errNoBrowser
	}

	name, args, err := browserCommand(runtime.GOOS, page)
	if err != nil {
		return err
	}

	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}

	// The opener returns at once on every platform; reap it.
	go func() { _ = cmd.Wait() }()

	return nil
}

// browserCommand returns the program and arguments that open page in a
// browser on goos. The page comes from the identity provider the server
// names, so it is checked again here, whatever checked it before: each of
// these programs also opens files and starts applications, and
// rundll32's FileProtocolHandler runs executables and UNC paths. After
// checkPage, the page starts with http:// or https://, so no program
// reads it as an option; open also gets "--" before it. xdg-open takes no
// "--": it refuses any argument that starts with '-'.
func browserCommand(goos, page string) (string, []string, error) {
	if err := checkPage(page); err != nil {
		return "", nil, err
	}

	switch goos {
	case "darwin":
		return "open", []string{"--", page}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", page}, nil
	default:
		return "xdg-open", []string{page}, nil
	}
}

// checkPage returns errUnsafePage unless page is an absolute http or https
// URL with a host and no user info, written in printable ASCII with no
// spaces, so it is also safe to print.
func checkPage(page string) error {
	if !printableASCII(page, false) {
		return errUnsafePage
	}

	u, err := url.Parse(page)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Opaque != "" || u.Hostname() == "" || u.User != nil {
		return errUnsafePage
	}

	return nil
}

// printableASCII reports whether s is not empty and holds only printable
// ASCII, with spaces only when spaces is set: text that a terminal shows
// as it is, with no control sequence.
func printableASCII(s string, spaces bool) bool {
	if s == "" {
		return false
	}

	for i := range len(s) {
		c := s[i]
		if c < ' ' || c > '~' || (c == ' ' && !spaces) {
			return false
		}
	}

	return true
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
