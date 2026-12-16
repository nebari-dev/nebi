package exec

import (
	"runtime"
	"testing"
)

func TestPlatformOf(t *testing.T) {
	tests := []struct {
		goos, goarch string
		translated   bool
		want         string
	}{
		{"darwin", "arm64", false, "osx-arm64"},
		{"darwin", "amd64", false, "osx-64"},
		// An amd64 build under Rosetta is on Apple silicon.
		{"darwin", "amd64", true, "osx-arm64"},
		{"linux", "amd64", false, "linux-64"},
		{"linux", "arm64", false, "linux-aarch64"},
		{"linux", "ppc64le", false, "linux-ppc64le"},
		{"windows", "amd64", false, "win-64"},
		{"windows", "arm64", false, "win-arm64"},
		{"freebsd", "amd64", false, ""},
		{"linux", "mips", false, ""},
	}
	for _, tt := range tests {
		if got := platformOf(tt.goos, tt.goarch, tt.translated); got != tt.want {
			t.Errorf("platformOf(%s, %s, %v) = %q, want %q", tt.goos, tt.goarch, tt.translated, got, tt.want)
		}
	}
}

// TestPlatform: this machine has a platform, and a native build reports
// its own.
func TestPlatform(t *testing.T) {
	got := Platform()
	if got == "" {
		t.Fatalf("Platform() is empty on %s/%s", runtime.GOOS, runtime.GOARCH)
	}
	if !translated() && got != platformOf(runtime.GOOS, runtime.GOARCH, false) {
		t.Fatalf("Platform() = %q for a native %s/%s build", got, runtime.GOOS, runtime.GOARCH)
	}
}
