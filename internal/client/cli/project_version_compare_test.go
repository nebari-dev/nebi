package cli

import (
	"bytes"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/client/api"
)

func bytesPtr(n int64) *int64 { return &n }

// sizeChangeText words a change in download size by the rules of
// https://github.com/nebari-dev/nebi/issues/736: "at least" only when it is
// a lower bound, the packages left out counted, and no number when no
// package that differs has a size.
func TestSizeChangeText(t *testing.T) {
	sized := func(n int64) api.ResolvedPackage {
		return api.ResolvedPackage{Name: "p", Kind: "conda", Size: bytesPtr(n)}
	}
	unsized := api.ResolvedPackage{Name: "q", Kind: "pypi"}

	for _, tt := range []struct {
		what string
		pc   api.PlatformChanges
		want string
	}{
		{"nothing differs", api.PlatformChanges{}, "download size unchanged"},
		{"all sizes, larger", api.PlatformChanges{
			Added: []api.ResolvedPackage{sized(3 << 20)}, Counts: api.ChangeCounts{Added: 1}, DownloadSizeChange: 3 << 20,
		}, "download size +3.0 MiB"},
		{"all sizes, smaller", api.PlatformChanges{
			Removed: []api.ResolvedPackage{sized(512)}, Counts: api.ChangeCounts{Removed: 1}, DownloadSizeChange: -512,
		}, "download size -512 B"},
		{"an added package with no size", api.PlatformChanges{
			Added: []api.ResolvedPackage{sized(2048), unsized}, Counts: api.ChangeCounts{Added: 2},
			DownloadSizeChange: 2048, UnknownSizes: 1, DownloadSizeChangeIsLowerBound: true,
		}, "download size at least +2.0 KiB (1 of 2 packages that differ have no size in pixi.lock)"},
		{"a removed package with no size", api.PlatformChanges{
			Added: []api.ResolvedPackage{sized(2048)}, Removed: []api.ResolvedPackage{unsized}, Counts: api.ChangeCounts{Added: 1, Removed: 1},
			DownloadSizeChange: 2048, UnknownSizes: 1, DownloadSizeChangeIsLowerBound: true,
		}, "download size +2.0 KiB, not counting 1 of 2 packages that differ, which have no size in pixi.lock"},
		{"a changed package with no size", api.PlatformChanges{
			Added:   []api.ResolvedPackage{sized(1024)},
			Changed: []api.ResolvedChange{{Name: "q", Kind: "pypi", Base: unsized, To: unsized}}, Counts: api.ChangeCounts{Added: 1, Changed: 1},
			DownloadSizeChange: 1024, UnknownSizes: 1, DownloadSizeChangeIsLowerBound: true,
		}, "download size +1.0 KiB, not counting 1 of 2 packages that differ, which have no size in pixi.lock"},
		{"no size at all", api.PlatformChanges{
			Removed: []api.ResolvedPackage{unsized}, Counts: api.ChangeCounts{Removed: 1, Unchanged: 4},
			UnknownSizes: 1, DownloadSizeChangeIsLowerBound: true,
		}, "download size change not recorded (pixi.lock has no size for the packages that differ)"},
	} {
		if got := sizeChangeText(tt.pc); got != tt.want {
			t.Errorf("%s: %q, want %q", tt.what, got, tt.want)
		}
	}
}

// The resolved part lists each package that differs, marks a change of
// build only, and passes every value from a lock through terminalSafe.
func TestPrintResolvedComparison(t *testing.T) {
	r := api.ResolvedComparison{Platforms: []api.PlatformChanges{{
		Environment: "default", Platform: "linux-64", Status: api.PlatformBoth,
		Added:   []api.ResolvedPackage{{Name: "scipy", Kind: "conda", Version: "1.14.1", Build: "py312_0", Size: bytesPtr(1 << 20)}},
		Removed: []api.ResolvedPackage{{Name: "evil\x1b[2J", Kind: "pypi", Version: "1.0"}},
		Changed: []api.ResolvedChange{
			{Name: "numpy", Kind: "conda", Base: api.ResolvedPackage{Version: "1.26.4", Build: "py312_0"}, To: api.ResolvedPackage{Version: "2.1.3", Build: "py312_0"}},
			{Name: "openssl", Kind: "conda", Base: api.ResolvedPackage{Version: "3.4.0", Build: "h1"}, To: api.ResolvedPackage{Version: "3.4.0", Build: "h2"}, BuildOnly: true},
		},
		Counts: api.ChangeCounts{Added: 1, Removed: 1, Changed: 2, Unchanged: 10}, DownloadSizeChange: 1 << 20, UnknownSizes: 3, DownloadSizeChangeIsLowerBound: true,
	}}}

	var out bytes.Buffer
	if err := printResolvedComparison(&out, r, ""); err != nil {
		t.Fatal(err)
	}

	got := out.String()
	wantContains(t, "resolved", got,
		"default on linux-64: 1 added, 1 removed, 2 changed, 10 unchanged; download size +1.0 MiB, not counting 3 of 4 packages that differ",
		`evil\x1b[2J`)
	wantFields(t, "resolved", got, true, "added", "scipy", "conda", "-", "1.14.1", "py312_0")
	wantFields(t, "resolved", got, true, "changed", "numpy", "conda", "1.26.4", "py312_0", "2.1.3", "py312_0")
	wantFields(t, "resolved", got, true, "build", "only", "openssl", "conda", "3.4.0", "h1", "3.4.0", "h2")

	if strings.Contains(got, "\x1b") {
		t.Errorf("a control character from the lock reached the output: %q", got)
	}
}
