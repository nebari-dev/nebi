package cli

import (
	"errors"
	"slices"
	"testing"
)

// realOpenBrowser is openBrowser before any test replaces it.
var realOpenBrowser = openBrowser

// TestBrowserCommand: each operating system's opener gets only an http or
// https URL with a host, never as an option; anything else is refused
// before a program runs.
func TestBrowserCommand(t *testing.T) {
	const page = "https://idp.example.com/device?user_code=WDJB-MJHT"

	for goos, want := range map[string][]string{
		"darwin":  {"open", "--", page},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", page},
		"linux":   {"xdg-open", page},
		"freebsd": {"xdg-open", page},
	} {
		name, args, err := browserCommand(goos, page)
		if err != nil || !slices.Equal(append([]string{name}, args...), want) {
			t.Errorf("%s: %s %v, %v; want %v", goos, name, args, err, want)
		}

		if _, args, err := browserCommand(goos, "http://localhost:8080/device"); err != nil || args[len(args)-1] != "http://localhost:8080/device" {
			t.Errorf("%s: plain http: %v, %v", goos, args, err)
		}

		for _, bad := range []string{
			"", "-a", "--args", "-W https://x", "file:///Applications/Calculator.app", "file:///tmp/a.command",
			"/Applications/Calculator.app", `\\attacker\share\a.exe`, `C:\Windows\System32\calc.exe`,
			"javascript:alert(1)", "mailto:a@example.com", "https:///device", "https://user:pw@idp.example.com/",
			"https://idp.example.com/\x1b[2J", "https://idp.example.com/ a", "https://idp.example.com/\u009b31m",
			"//idp.example.com/device", "ftp://idp.example.com/",
		} {
			if name, args, err := browserCommand(goos, bad); !errors.Is(err, errUnsafePage) || name != "" || args != nil {
				t.Errorf("%s: %q gives %s %v, %v; want errUnsafePage", goos, bad, name, args, err)
			}
		}
	}
}

// TestOpenBrowserRefusesUnsafePage: openBrowser runs nothing for a page it
// refuses, also when a display is there.
func TestOpenBrowserRefusesUnsafePage(t *testing.T) {
	t.Setenv("SSH_CONNECTION", "")
	t.Setenv("SSH_TTY", "")
	t.Setenv("DISPLAY", ":0")

	for _, bad := range []string{"-zzz-nebi-test", "file:///nonexistent/nebi-test"} {
		if err := realOpenBrowser(bad); !errors.Is(err, errUnsafePage) {
			t.Errorf("%q: %v, want errUnsafePage", bad, err)
		}
	}
}
