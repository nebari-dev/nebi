package apiconv

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
	sdkserver "github.com/nebari-dev/nebi/internal/client/sdk/server"
)

// fullManifest sets every field a requested package and a channel can
// have.
const fullManifest = `[workspace]
name = "full"
description = "every field"
channels = ["conda-forge", { channel = "bioconda", priority = 1 }]
platforms = ["linux-64", { subdir = "linux-64", cuda = "12" }]

[dependencies]
python = "3.12.*"
numpy = { version = ">=2", build = "py312*", channel = "conda-forge", build-number = 1 }
mine = { path = "./mine" }

[pypi-dependencies]
requests = { version = ">=2", extras = ["socks"], index = "https://pypi.example/simple" }
idna = { git = "https://github.com/kjd/idna.git", branch = "main", subdirectory = "src" }
local = { path = "./local", editable = true }

[tasks]
hello = "echo hi"
`

// asJSONObject returns v encoded as JSON and decoded into generic values.
func asJSONObject(t *testing.T, v any) map[string]any {
	t.Helper()
	data, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The body of GET .../spec is artifact.Manifest as JSON, with the
// version's ID: no field is lost or renamed on the way.
func TestVersionSpecIsTheManifest(t *testing.T) {
	m, err := artifact.ParseManifest(fullManifest)
	if err != nil {
		t.Fatal(err)
	}
	got, err := VersionSpec(&sdkserver.VersionFiles{VersionID: "abc", Manifest: fullManifest})
	if err != nil {
		t.Fatal(err)
	}
	body := asJSONObject(t, got)
	if body["version_id"] != "abc" {
		t.Errorf("version_id %v", body["version_id"])
	}
	delete(body, "version_id")
	if want := asJSONObject(t, m); !reflect.DeepEqual(body, want) {
		t.Errorf("spec\n%v\nwant the manifest\n%v", body, want)
	}
	// The packages keep the order pixi.toml lists them in, conda first.
	var names []string
	for _, d := range got.Dependencies {
		names = append(names, d.Name)
	}
	if want := []string{"python", "numpy", "mine", "requests", "idna", "local"}; !reflect.DeepEqual(names, want) {
		t.Errorf("packages %q, want %q", names, want)
	}

	_, err = VersionSpec(&sdkserver.VersionFiles{VersionID: strings.Repeat("a", 64), Manifest: "[workspace"})
	if !errors.Is(err, artifact.ErrInvalid) || !strings.HasPrefix(err.Error(), "pixi.toml of version aaaaaaa: invalid pixi.toml") {
		t.Errorf("invalid pixi.toml: %v", err)
	}
}

// The body of GET .../packages is artifact.Lock as JSON, with the
// version's ID and each entry's lower-bound flag.
func TestVersionPackagesIsTheLock(t *testing.T) {
	for _, fixture := range []string{"v7-pixi-0.82.1", "v7-pixi-0.86.0-two-envs", "v6-pixi-0.67.2-two-envs"} {
		data, err := os.ReadFile(filepath.Join("../../artifact/testdata/locks", fixture, artifact.LockFile))
		if err != nil {
			t.Fatal(err)
		}
		lock, err := artifact.ReadLock(string(data), "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := VersionPackages(&sdkserver.VersionFiles{VersionID: "abc", Lock: string(data)}, "")
		if err != nil {
			t.Fatal(err)
		}
		body := asJSONObject(t, got)
		delete(body, "version_id")
		for i, entry := range body["packages"].([]any) {
			e := entry.(map[string]any)
			if e["download_size_is_lower_bound"] != lock.Packages[i].SizeIsLowerBound() {
				t.Errorf("%s entry %d: lower bound %v", fixture, i, e["download_size_is_lower_bound"])
			}
			delete(e, "download_size_is_lower_bound")
		}
		if want := asJSONObject(t, lock); !reflect.DeepEqual(body, want) {
			t.Errorf("%s: packages\n%v\nwant the lock\n%v", fixture, body, want)
		}
	}
}

// VersionPackages' refusals: a lock nebi does not read, a lock it cannot
// read, an empty one, and a platform the lock does not hold.
func TestVersionPackagesRefusals(t *testing.T) {
	id := strings.Repeat("b", 64)
	for lock, want := range map[string]error{
		"version: 5\nenvironments: {}\n": artifact.ErrUnsupportedLockVersion,
		"version: 6\n":                   artifact.ErrInvalidLock,
		"":                               artifact.ErrInvalidLock,
	} {
		_, err := VersionPackages(&sdkserver.VersionFiles{VersionID: id, Lock: lock}, "")
		if !errors.Is(err, want) || !strings.HasPrefix(err.Error(), "pixi.lock of version bbbbbbb: ") {
			t.Errorf("lock %q: %v, want %v", lock, err, want)
		}
	}
	var lv *artifact.LockVersionError
	if _, err := VersionPackages(&sdkserver.VersionFiles{VersionID: id, Lock: "version: 5\n"}, ""); !errors.As(err, &lv) || lv.Version != 5 {
		t.Errorf("format 5: %v", err)
	}

	lock := "version: 6\nenvironments:\n  default:\n    packages:\n      linux-64: []\n"
	_, err := VersionPackages(&sdkserver.VersionFiles{VersionID: id, Lock: lock}, "win-64")
	if !errors.Is(err, local.ErrNotFound) || !strings.Contains(err.Error(), `the pixi.lock of version bbbbbbb has no platform "win-64"; it has linux-64`) {
		t.Errorf("unknown platform: %v", err)
	}
	got, err := VersionPackages(&sdkserver.VersionFiles{VersionID: id, Lock: lock}, "linux-64")
	if err != nil || len(got.Packages) != 1 || got.Packages[0].Packages == nil || got.Packages[0].DownloadSizeIsLowerBound {
		t.Errorf("a platform with no packages: %+v, %v", got, err)
	}
}
