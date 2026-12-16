package main

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
)

const manifest = `[workspace]
name = "demo"
channels = ["conda-forge"]
platforms = ["linux-64", "osx-arm64"]

[dependencies]
python = "3.12.*"
numpy = ">=2.0"
rich = "*"
`

// The lock the stand-in writes is one nebi reads: the screens that show
// resolved packages depend on it.
func TestLockForIsReadable(t *testing.T) {
	content, err := lockFor(manifest)
	if err != nil {
		t.Fatal(err)
	}
	lock, err := artifact.ReadLock(content, "")
	if err != nil {
		t.Fatalf("ReadLock: %v\n%s", err, content)
	}
	if lock.Version != 6 || len(lock.Platforms) != 2 || len(lock.Packages) != 2 {
		t.Fatalf("lock = %+v", lock)
	}
	versions := map[string]string{}
	unknownSize := 0
	for _, p := range lock.Packages[0].Packages {
		versions[p.Name] = p.Version
		if p.Size == nil {
			unknownSize++
		}
	}
	want := map[string]string{"python": "3.12.0", "numpy": "2.0.0", "rich": "1.0.0", "libfake": "1.0.0", "openssl": "3.6.5"}
	for name, version := range want {
		if versions[name] != version {
			t.Errorf("%s = %q, want %q (all: %v)", name, versions[name], version, versions)
		}
	}
	if len(versions) != len(want) || unknownSize != 1 {
		t.Errorf("packages %v, %d without a size; want %d packages and one without a size", versions, unknownSize, len(want))
	}

	again, _ := lockFor(manifest)
	if again != content {
		t.Error("the same pixi.toml got two locks")
	}
}

// An install writes a conda-meta record for each conda package of the
// lock, named as conda installers name them, so nebi's install progress
// counts them.
func TestInstallWritesRecords(t *testing.T) {
	t.Chdir(t.TempDir())
	content, err := lockFor(manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("pixi.lock", []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	if code := install(); code != 0 {
		t.Fatalf("install = %d", code)
	}
	entries, err := os.ReadDir(filepath.Join(".pixi", "envs", "default", "conda-meta"))
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	want := []string{
		"libfake-1.0.0-h0000000_0.json", "numpy-2.0.0-h0000000_0.json", "openssl-3.6.5-h0000000_0.json",
		"python-3.12.0-h0000000_0.json", "rich-1.0.0-h0000000_0.json",
	}
	if !slices.Equal(got, want) {
		t.Errorf("records = %v, want %v", got, want)
	}
}
