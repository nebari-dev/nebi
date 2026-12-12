package artifact

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The tests in this file run the real pixi to check that the manifests the
// other tests say pixi loads do load. NEBI_TEST_PIXI lists the binaries to
// run them against, separated like PATH, as for the pixi runner's tests in
// internal/client/sdk/exec; without it they are skipped. They need no
// network.

func testPixis(t *testing.T) []string {
	t.Helper()
	var paths []string
	for _, p := range filepath.SplitList(os.Getenv("NEBI_TEST_PIXI")) {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	if len(paths) == 0 {
		t.Skip("set NEBI_TEST_PIXI to the pixi binaries to test against")
	}
	return paths
}

// pixiPlatformList runs `pixi workspace platform list` on a manifest and
// returns the platform names it shows, or its output when it fails.
func pixiPlatformList(t *testing.T, pixi, manifest string) ([]string, string, bool) {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(pixi, "workspace", "platform", "list", "--no-progress")
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, string(out), false
	}
	_, list, _ := strings.Cut(string(out), "Platforms:\n")
	var names []string
	for _, line := range strings.Split(list, "\n") {
		if name, _, ok := strings.Cut(line, ": "); ok && name != "" && !strings.HasPrefix(name, " ") {
			names = append(names, name)
		}
	}
	return names, string(out), true
}

// TestRealPixiLoadsTestManifests checks the manifests the tests describe as
// ones pixi loads.
func TestRealPixiLoadsTestManifests(t *testing.T) {
	for _, pixi := range testPixis(t) {
		for name, manifest := range map[string]string{
			"formsManifest":            formsManifest,
			"hostDependenciesManifest": hostDependenciesManifest,
		} {
			if _, out, ok := pixiPlatformList(t, pixi, manifest); !ok {
				t.Errorf("%s does not load %s:\n%s", pixi, name, out)
			}
		}
	}
}

// TestRealPixiPlatformNames checks the platform names ParseManifest gives
// against the ones pixi shows, and that pixi refuses what ParseManifest
// refuses. A case pixi refuses only because it spells the subdir key
// subdir, which pixi 0.82.1 does not know, is run again with platform.
func TestRealPixiPlatformNames(t *testing.T) {
	for _, pixi := range testPixis(t) {
		for _, c := range platformTableCases {
			manifest := platformsManifest(c.platforms)
			got, out, ok := pixiPlatformList(t, pixi, manifest)
			if !ok && strings.Contains(out, "'subdir' was not expected") {
				got, out, ok = pixiPlatformList(t, pixi, strings.ReplaceAll(manifest, "subdir =", "platform ="))
			}
			if !ok {
				t.Errorf("%s refuses %s:\n%s", pixi, c.platforms, out)
				continue
			}
			if !slices.Equal(got, c.want) {
				t.Errorf("%s names %s %q, want %q", pixi, c.platforms, got, c.want)
			}
		}
		for _, platforms := range refusedPlatforms {
			if _, _, ok := pixiPlatformList(t, pixi, platformsManifest(platforms)); ok {
				t.Errorf("%s loads %s, which ParseManifest refuses", pixi, platforms)
			}
		}
	}
}

// TestRealPixiNesting checks pixi's nesting limits that MaxManifestNesting
// relies on: pixi reads the manifests nebi must read at the limits, and
// refuses the ones just past them.
func TestRealPixiNesting(t *testing.T) {
	for _, pixi := range testPixis(t) {
		for name, content := range nestingPixiReads {
			if _, out, ok := pixiPlatformList(t, pixi, content); !ok {
				t.Errorf("%s refuses %s:\n%.500s", pixi, name, out)
			}
		}
		for name, content := range nestingPixiRefuses {
			if _, _, ok := pixiPlatformList(t, pixi, content); ok {
				t.Errorf("%s reads %s", pixi, name)
			}
		}
	}
}
