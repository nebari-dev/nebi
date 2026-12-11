package artifact

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func readFixture(t testing.TB, dir string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/locks/" + dir + "/pixi.lock")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func int64p(n int64) *int64 { return &n }

// findResolved returns the package of the given kind and name in pp.
func findResolved(t *testing.T, pp PlatformPackages, kind PackageKind, name string) ResolvedPackage {
	t.Helper()
	for _, p := range pp.Packages {
		if p.Kind == kind && p.Name == name {
			return p
		}
	}
	t.Fatalf("%s/%s: no %s package %q", pp.Environment, pp.Platform, kind, name)
	return ResolvedPackage{}
}

// checkTotals checks the order of pp's packages and that its totals add up.
func checkTotals(t *testing.T, pp PlatformPackages) {
	t.Helper()
	var sum int64
	unknown := 0
	for i, p := range pp.Packages {
		if i > 0 && !lessResolved(pp.Packages[i-1], p) {
			t.Errorf("%s/%s: %q is not sorted after %q", pp.Environment, pp.Platform, p.Name, pp.Packages[i-1].Name)
		}
		if p.Size == nil {
			unknown++
		} else {
			sum += *p.Size
		}
	}
	if pp.DownloadSize != sum || pp.UnknownSizes != unknown || pp.SizeIsLowerBound() != (unknown > 0) {
		t.Errorf("%s/%s: totals %d, %d unknown; packages add up to %d, %d unknown", pp.Environment, pp.Platform, pp.DownloadSize, pp.UnknownSizes, sum, unknown)
	}
}

// python3_12_16 is the conda python package every fixture resolves on
// osx-arm64.
var python3_12_16 = ResolvedPackage{
	Name: "python", Version: "3.12.16", Build: "hd05a0c4_0_cpython", Kind: KindConda,
	Channel:  "https://conda.anaconda.org/conda-forge/",
	Location: "https://conda.anaconda.org/conda-forge/osx-arm64/python-3.12.16-hd05a0c4_0_cpython.conda",
	Size:     int64p(11668532),
}

var six1_17_0 = ResolvedPackage{
	Name: "six", Version: "1.17.0", Kind: KindPyPI, Index: "https://pypi.org/simple",
	Location: "https://files.pythonhosted.org/packages/b7/ce/149a00dd41f10bc29e5921b496af8b574d8413afcd5e30dfa0ed46c2cc5e/six-1.17.0-py2.py3-none-any.whl",
}

const idnaGit = "git+https://github.com/kjd/idna.git?tag=v3.10#729225d8b0c58bc66bb38d1d0faf281a757ece59"

// TestReadLockFixtures reads each real lock file. The package counts and
// the sums of the conda sizes are what `pixi list --json --frozen` of
// pixi 0.82.1 reports for the same lock. pixi list also shows a size for
// some PyPI packages, from its own cache; the lock records none.
func TestReadLockFixtures(t *testing.T) {
	cases := []struct {
		dir          string
		version      int
		environments []string
		counts       map[string]int   // "<env>/<platform>" to package count
		sizes        map[string]int64 // "<env>/<platform>" to DownloadSize
		unknown      map[string]int
		localVersion string // version of the PyPI path package, if any
	}{
		{
			dir: "v7-pixi-0.82.1", version: 7, environments: []string{"default"},
			counts:  map[string]int{"default/linux-64": 25, "default/osx-arm64": 17},
			sizes:   map[string]int64{"default/linux-64": 44885878, "default/osx-arm64": 22604320},
			unknown: map[string]int{"default/linux-64": 3, "default/osx-arm64": 3},
		},
		{
			dir: "v7-pixi-0.86.0-two-envs", version: 7, environments: []string{"default", "test"},
			counts:  map[string]int{"default/linux-64": 23, "default/osx-arm64": 15, "test/linux-64": 32, "test/osx-arm64": 24},
			sizes:   map[string]int64{"default/linux-64": 44885878, "default/osx-arm64": 22604320, "test/linux-64": 46465918, "test/osx-arm64": 24184360},
			unknown: map[string]int{"default/linux-64": 1, "default/osx-arm64": 1, "test/linux-64": 1, "test/osx-arm64": 1},
		},
		{
			dir: "v6-pixi-0.67.2-two-envs", version: 6, environments: []string{"default", "test"},
			counts:       map[string]int{"default/linux-64": 25, "default/osx-arm64": 17, "test/linux-64": 34, "test/osx-arm64": 26},
			sizes:        map[string]int64{"default/linux-64": 44885878, "default/osx-arm64": 22604320, "test/linux-64": 46465918, "test/osx-arm64": 24184360},
			unknown:      map[string]int{"default/linux-64": 3, "default/osx-arm64": 3, "test/linux-64": 3, "test/osx-arm64": 3},
			localVersion: "0.1.0",
		},
	}
	for _, c := range cases {
		t.Run(c.dir, func(t *testing.T) {
			lock, err := ReadLock(readFixture(t, c.dir), "")
			if err != nil {
				t.Fatalf("ReadLock: %v", err)
			}
			if lock.Version != c.version || !reflect.DeepEqual(lock.Environments, c.environments) ||
				!reflect.DeepEqual(lock.Platforms, []string{"linux-64", "osx-arm64"}) {
				t.Fatalf("version %d, environments %q, platforms %q", lock.Version, lock.Environments, lock.Platforms)
			}
			var order []string
			for _, pp := range lock.Packages {
				key := pp.Environment + "/" + pp.Platform
				order = append(order, key)
				if len(pp.Packages) != c.counts[key] {
					t.Errorf("%s: %d packages, want %d", key, len(pp.Packages), c.counts[key])
				}
				if want, ok := c.sizes[key]; ok && pp.DownloadSize != want {
					t.Errorf("%s: download size %d, want %d", key, pp.DownloadSize, want)
				}
				if pp.UnknownSizes != c.unknown[key] {
					t.Errorf("%s: %d unknown sizes, want %d", key, pp.UnknownSizes, c.unknown[key])
				}
				checkTotals(t, pp)
				for _, p := range pp.Packages {
					if p.Kind == KindConda && (p.Size == nil || p.Channel != "https://conda.anaconda.org/conda-forge/" || p.Version == "" || p.Build == "") {
						t.Errorf("%s: conda package %+v lacks a field the lock records", key, p)
					}
					if p.Kind == KindPyPI && p.Size != nil {
						t.Errorf("%s: PyPI package %s has a size the lock does not record", key, p.Name)
					}
				}
				if pp.Platform == "osx-arm64" {
					if got := findResolved(t, pp, KindConda, "python"); !reflect.DeepEqual(got, python3_12_16) {
						t.Errorf("%s: python = %+v", key, got)
					}
					if got := findResolved(t, pp, KindPyPI, "six"); !reflect.DeepEqual(got, six1_17_0) {
						t.Errorf("%s: six = %+v", key, got)
					}
				}
			}
			if len(order) != len(c.counts) {
				t.Errorf("entries %q, want %d", order, len(c.counts))
			}
			for i := 1; i < len(order); i++ {
				if order[i-1] >= order[i] {
					t.Errorf("entries not in order: %q", order)
				}
			}
			if c.dir == "v7-pixi-0.86.0-two-envs" {
				return
			}
			pp := lock.Packages[0]
			idna := findResolved(t, pp, KindPyPI, "idna")
			if idna.Version != "3.10" || idna.Index != "" || idna.Location != idnaGit || idna.Size != nil {
				t.Errorf("idna from git = %+v", idna)
			}
			local := findResolved(t, pp, KindPyPI, "localpkg")
			if local.Version != c.localVersion || local.Index != "" || local.Location != "./localpkg" {
				t.Errorf("localpkg from a path = %+v, want version %q", local, c.localVersion)
			}
		})
	}
}

// TestReadLockArchiveNames checks names, versions and builds taken from
// file names with dashes in the name or build.
func TestReadLockArchiveNames(t *testing.T) {
	lock, err := ReadLock(readFixture(t, "v7-pixi-0.82.1"), "linux-64")
	if err != nil {
		t.Fatal(err)
	}
	ld := findResolved(t, lock.Packages[0], KindConda, "ld_impl_linux-64")
	if ld.Version != "2.46.1" || ld.Build != "default_hbd61a6d_103" {
		t.Errorf("ld_impl_linux-64 = %+v", ld)
	}
	for loc, want := range map[string][3]string{
		"https://conda.anaconda.org/conda-forge/linux-64/tk-8.6.13-noxft_h1df4ec4_4.conda":   {"tk", "8.6.13", "noxft_h1df4ec4_4"},
		"https://repo.anaconda.com/pkgs/main/linux-64/python-dateutil-2.9.0-py312_0.tar.bz2": {"python-dateutil", "2.9.0", "py312_0"},
		"https://example.com/c/noarch/a-1-b.conda?token=x":                                   {"a", "1", "b"},
		"https://example.com/c/noarch/not-an-archive.whl":                                    {"", "", ""},
		"https://example.com/c/noarch/onepart.conda":                                         {"", "", ""},
		"./local/path": {"", "", ""},
	} {
		n, v, b := archiveIdentity(loc)
		if [3]string{n, v, b} != want {
			t.Errorf("%s: got %q %q %q, want %q", loc, n, v, b, want)
		}
	}
}

func TestReadLockPlatformFilter(t *testing.T) {
	content := readFixture(t, "v7-pixi-0.86.0-two-envs")
	lock, err := ReadLock(content, "osx-arm64")
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.Packages) != 2 || lock.Packages[0].Environment != "default" || lock.Packages[1].Environment != "test" {
		t.Fatalf("entries %+v", lock.Packages)
	}
	for _, pp := range lock.Packages {
		if pp.Platform != "osx-arm64" {
			t.Errorf("platform %q kept", pp.Platform)
		}
	}
	// Platforms and environments list the whole lock whatever the filter,
	// so a caller can tell an unknown platform from one with no packages.
	if !reflect.DeepEqual(lock.Platforms, []string{"linux-64", "osx-arm64"}) || !reflect.DeepEqual(lock.Environments, []string{"default", "test"}) {
		t.Errorf("platforms %q, environments %q", lock.Platforms, lock.Environments)
	}

	none, err := ReadLock(content, "win-64")
	if err != nil {
		t.Fatal(err)
	}
	if len(none.Packages) != 0 || none.Packages == nil || len(none.Platforms) != 2 {
		t.Errorf("unknown platform: %+v", none)
	}
}

// TestReadLockUnsupportedVersions checks that a lock format ReadLock does
// not know is a typed error, never an empty list.
func TestReadLockUnsupportedVersions(t *testing.T) {
	// The layout of format 5: packages carry a kind and are listed per
	// environment by URL, which ReadLock does not read.
	v5 := `version: 5
environments:
  default:
    channels:
    - url: https://conda.anaconda.org/conda-forge/
    packages:
      linux-64:
      - conda: https://conda.anaconda.org/conda-forge/linux-64/tk-8.6.13-noxft_h1df4ec4_4.conda
packages:
- kind: conda
  name: tk
  version: 8.6.13
  build: noxft_h1df4ec4_4
  subdir: linux-64
  url: https://conda.anaconda.org/conda-forge/linux-64/tk-8.6.13-noxft_h1df4ec4_4.conda
`
	for name, c := range map[string]struct {
		content string
		version int
	}{
		"format 5":          {v5, 5},
		"format 1":          {"version: 1\nmetadata: {}\npackage: []\n", 1},
		"format 8":          {strings.Replace(readFixture(t, "v7-pixi-0.82.1"), "version: 7", "version: 8", 1), 8},
		"format 8, nothing": {"version: 8\n", 8},
	} {
		lock, err := ReadLock(c.content, "")
		var verr *LockVersionError
		if lock != nil || !errors.As(err, &verr) || verr.Version != c.version || !errors.Is(err, ErrUnsupportedLockVersion) {
			t.Errorf("%s: got %+v, %v; want a LockVersionError for %d", name, lock, err, c.version)
		}
		if errors.Is(err, ErrInvalidLock) {
			t.Errorf("%s: an unsupported version is not an invalid lock", name)
		}
	}
	if err := (&LockVersionError{Version: 5}); err.Error() != "unsupported pixi.lock version 5: nebi reads versions 6 and 7" {
		t.Errorf("message %q", err.Error())
	}
}

func TestReadLockInvalid(t *testing.T) {
	for name, content := range map[string]string{
		"empty":                   "",
		"not YAML":                "version: [7\n",
		"not a mapping":           "- a\n- b\n",
		"no version":              "environments: {}\npackages: []\n",
		"version not an integer":  "version: seven\nenvironments: {}\n",
		"version a list":          "version: [7]\nenvironments: {}\n",
		"no environments":         "version: 7\npackages: []\n",
		"environments a list":     "version: 7\nenvironments: [default]\n",
		"environments null":       "version: 7\nenvironments:\npackages: []\n",
		"packages a mapping":      "version: 7\nenvironments: {}\npackages: {}\n",
		"package with no key":     "version: 7\nenvironments: {}\npackages:\n- name: x\n",
		"package with two keys":   "version: 7\nenvironments: {}\npackages:\n- conda: a\n  pypi: b\n",
		"selector with no key":    "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - name: x\npackages: []\n",
		"missing package":         "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - conda: https://c.org/ch/linux-64/a-1-b.conda\npackages: []\n",
		"conda with no name":      "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - conda: ./src\npackages:\n- conda: ./src\n",
		"pypi with no name":       "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - pypi: ./src\npackages:\n- pypi: ./src\n",
		"bad source identifier":   "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - conda_source: pkg\npackages:\n- conda_source: pkg\n",
		"channel not a string":    "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - conda: https://c.org/ch/linux-64/a-1-b.conda\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  channel: [x]\n",
		"size not a number":       "version: 7\nenvironments: {}\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  size: big\n",
		"size negative":           "version: 7\nenvironments: {}\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  size: -1\n",
		"size not whole":          "version: 7\nenvironments: {}\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  size: 1.9\n",
		"size past int64":         "version: 7\nenvironments: {}\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  size: 9223372036854775808\n",
		"version null":            "version: null\nenvironments: {}\n",
		"version empty":           "version:\nenvironments: {}\n",
		"version a float":         "version: 7.0\nenvironments: {}\n",
		"version a string":        "version: '7'\nenvironments: {}\n",
		"two documents":           "version: 7\nenvironments: {}\npackages: []\n---\nversion: 7\nenvironments: {}\npackages: []\n",
		"empty second document":   "version: 7\nenvironments: {}\npackages: []\n---\n",
		"sizes add up past int64": "version: 7\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - conda: https://c.org/ch/linux-64/a-1-b.conda\n      - conda: https://c.org/ch/linux-64/c-1-b.conda\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  size: 9223372036854775807\n- conda: https://c.org/ch/linux-64/c-1-b.conda\n  size: 1\n",
		"ambiguous format 6 path": "version: 6\nenvironments:\n  default:\n    packages:\n      linux-64:\n      - conda: .\npackages:\n- conda: .\n  name: a\n  version: '1'\n  build: b\n- conda: .\n  name: c\n  version: '1'\n  build: b\n",
	} {
		lock, err := ReadLock(content, "")
		if lock != nil || !errors.Is(err, ErrInvalidLock) {
			t.Errorf("%s: got %+v, %v; want ErrInvalidLock", name, lock, err)
		}
	}
}

// TestReadLockRecordedFields covers what the fixtures do not: a conda
// package with no size, explicit name, version, build and channel fields,
// a channel recorded as null, a conda package built from source (format
// 7), a PyPI package with its own index, and packages that share a
// location in format 6.
func TestReadLockRecordedFields(t *testing.T) {
	v7 := `version: 7
platforms:
- name: linux-64
environments:
  default:
    channels:
    - url: https://conda.anaconda.org/conda-forge/
    indexes:
    - https://mirror.example.com/simple
    - https://pypi.org/simple
    packages:
      linux-64:
      - conda: https://conda.anaconda.org/conda-forge/linux-64/nosize-1.0-h0_0.conda
      - conda: https://files.example.com/download/renamed.conda
      - conda: file:///opt/channel/linux-64/local-2.0-0.tar.bz2
      - conda: https://conda.anaconda.org/conda-forge/noarch/nochannel-1-0.conda
      - conda_source: mypkg[a1b2c3d4] @ ./recipes/mypkg
      - pypi: https://download.pytorch.org/whl/cpu/torch-2.5.0-cp312-none-linux_x86_64.whl
      - pypi: https://files.pythonhosted.org/packages/x/flask-3.0.0-py3-none-any.whl
      - pypi: https://files.pythonhosted.org/packages/x/flask-3.0.0-py3-none-any.whl
packages:
- conda: https://conda.anaconda.org/conda-forge/linux-64/nosize-1.0-h0_0.conda
- conda: https://files.example.com/download/renamed.conda
  name: renamed
  version: 4.0.1
  build: py_0
  channel: https://conda.anaconda.org/other/
  size: 100
- conda: file:///opt/channel/linux-64/local-2.0-0.tar.bz2
  size: 50
- conda: https://conda.anaconda.org/conda-forge/noarch/nochannel-1-0.conda
  channel: null
  size: 7
- conda_source: mypkg[a1b2c3d4] @ ./recipes/mypkg
  version: 0.3.0
  build: hbuild_0
  subdir: linux-64
- pypi: https://download.pytorch.org/whl/cpu/torch-2.5.0-cp312-none-linux_x86_64.whl
  name: torch
  version: 2.5.0
  index: https://download.pytorch.org/whl/cpu
- pypi: https://files.pythonhosted.org/packages/x/flask-3.0.0-py3-none-any.whl
  name: flask
  version: 3.0.0
`
	lock, err := ReadLock(v7, "")
	if err != nil {
		t.Fatal(err)
	}
	pp := lock.Packages[0]
	want := []ResolvedPackage{
		{Name: "flask", Version: "3.0.0", Kind: KindPyPI, Index: "https://mirror.example.com/simple", Location: "https://files.pythonhosted.org/packages/x/flask-3.0.0-py3-none-any.whl"},
		{Name: "local", Version: "2.0", Build: "0", Kind: KindConda, Channel: "file:///opt/channel/", Location: "file:///opt/channel/linux-64/local-2.0-0.tar.bz2", Size: int64p(50)},
		{Name: "mypkg", Version: "0.3.0", Build: "hbuild_0", Kind: KindConda, Location: "./recipes/mypkg"},
		{Name: "nochannel", Version: "1", Build: "0", Kind: KindConda, Location: "https://conda.anaconda.org/conda-forge/noarch/nochannel-1-0.conda", Size: int64p(7)},
		{Name: "nosize", Version: "1.0", Build: "h0_0", Kind: KindConda, Channel: "https://conda.anaconda.org/conda-forge/", Location: "https://conda.anaconda.org/conda-forge/linux-64/nosize-1.0-h0_0.conda"},
		{Name: "renamed", Version: "4.0.1", Build: "py_0", Kind: KindConda, Channel: "https://conda.anaconda.org/other/", Location: "https://files.example.com/download/renamed.conda", Size: int64p(100)},
		{Name: "torch", Version: "2.5.0", Kind: KindPyPI, Index: "https://download.pytorch.org/whl/cpu", Location: "https://download.pytorch.org/whl/cpu/torch-2.5.0-cp312-none-linux_x86_64.whl"},
	}
	if !reflect.DeepEqual(pp.Packages, want) {
		for i := range pp.Packages {
			t.Logf("got %+v", pp.Packages[i])
		}
		t.Fatalf("packages differ from\n%+v", want)
	}
	if pp.DownloadSize != 157 || pp.UnknownSizes != 4 || !pp.SizeIsLowerBound() {
		t.Errorf("totals %d bytes, %d unknown", pp.DownloadSize, pp.UnknownSizes)
	}

	// Format 6 keys platforms by subdir and can record several packages
	// built from one source path, told apart by the selector's name.
	v6 := `version: 6
environments:
  default:
    channels:
    - url: https://conda.anaconda.org/conda-forge/
    indexes:
    - https://a.example.com/simple
    - https://b.example.com/simple
    packages:
      linux-64:
      - conda: .
        name: first
      - pypi: https://files.example.com/x-1-py3-none-any.whl
packages:
- conda: .
  name: first
  version: '1.0'
  build: hb_0
  subdir: linux-64
- conda: .
  name: second
  version: '1.0'
  build: hb_0
  subdir: linux-64
- pypi: https://files.example.com/x-1-py3-none-any.whl
  name: x
  version: '1'
`
	lock, err = ReadLock(v6, "")
	if err != nil {
		t.Fatal(err)
	}
	want = []ResolvedPackage{
		{Name: "first", Version: "1.0", Build: "hb_0", Kind: KindConda, Location: "."},
		// Format 6 records no index per package; with two in the
		// environment, which one served it is unknown.
		{Name: "x", Version: "1", Kind: KindPyPI, Location: "https://files.example.com/x-1-py3-none-any.whl"},
	}
	if got := lock.Packages[0].Packages; !reflect.DeepEqual(got, want) {
		t.Errorf("format 6 packages = %+v, want %+v", got, want)
	}
	if !reflect.DeepEqual(lock.Platforms, []string{"linux-64"}) {
		t.Errorf("format 6 platforms %q", lock.Platforms)
	}
}

// TestLockJSON checks the JSON the client API serves: an unknown size is
// null, never 0.
func TestLockJSON(t *testing.T) {
	lock, err := ReadLock("version: 7\nplatforms:\n- name: linux-64\nenvironments:\n  default:\n    channels: []\n    packages:\n      linux-64:\n      - pypi: ./x\n      - conda: https://c.org/ch/linux-64/a-1-b.conda\npackages:\n- conda: https://c.org/ch/linux-64/a-1-b.conda\n  size: 0\n- pypi: ./x\n  name: x\n", "")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(lock)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"lock_version":7,"environments":["default"],"platforms":["linux-64"],"packages":[{"environment":"default","platform":"linux-64","packages":[` +
		`{"name":"a","version":"1","build":"b","kind":"conda","channel":"https://c.org/ch/","location":"https://c.org/ch/linux-64/a-1-b.conda","size":0},` +
		`{"name":"x","version":"","kind":"pypi","location":"./x","size":null}],"download_size":0,"unknown_sizes":1}]}`
	if string(b) != want {
		t.Errorf("JSON =\n %s\nwant\n %s", b, want)
	}
}

// bigLock returns a format 7 lock with n conda packages and n PyPI
// packages in each of two environments on two platforms.
func bigLock(n int) string {
	var b strings.Builder
	b.WriteString("version: 7\nplatforms:\n- name: linux-64\n- name: osx-arm64\nenvironments:\n")
	for _, env := range []string{"default", "test"} {
		fmt.Fprintf(&b, "  %s:\n    channels:\n    - url: https://conda.anaconda.org/conda-forge/\n    indexes:\n    - https://pypi.org/simple\n    packages:\n", env)
		for _, platform := range []string{"linux-64", "osx-arm64"} {
			fmt.Fprintf(&b, "      %s:\n", platform)
			for i := range n {
				fmt.Fprintf(&b, "      - conda: https://conda.anaconda.org/conda-forge/%s/pkg%d-1.%d-h%08x_0.conda\n", platform, i, i, i)
				fmt.Fprintf(&b, "      - pypi: https://files.pythonhosted.org/packages/py%d-1.%d-py3-none-any.whl\n", i, i)
			}
		}
	}
	b.WriteString("packages:\n")
	for _, platform := range []string{"linux-64", "osx-arm64"} {
		for i := range n {
			fmt.Fprintf(&b, "- conda: https://conda.anaconda.org/conda-forge/%s/pkg%d-1.%d-h%08x_0.conda\n  sha256: %064x\n  md5: %032x\n  depends:\n  - python >=3.12\n  - libzlib >=1.3\n  license: MIT\n  size: %d\n  timestamp: 1770939786096\n", platform, i, i, i, i, i, 1000+i)
		}
	}
	for i := range n {
		fmt.Fprintf(&b, "- pypi: https://files.pythonhosted.org/packages/py%d-1.%d-py3-none-any.whl\n  name: py%d\n  version: 1.%d\n  sha256: %064x\n  requires_python: '>=3.9'\n", i, i, i, i, i)
	}
	return b.String()
}

// TestReadLockLarge reads a lock of several MiB, more than a large real
// environment. TestReadLockScalesLinearly checks the time it takes.
func TestReadLockLarge(t *testing.T) {
	const n = 5000
	content := bigLock(n)
	if len(content) < 4<<20 {
		t.Fatalf("lock is only %d bytes", len(content))
	}
	lock, err := ReadLock(content, "")
	if err != nil {
		t.Fatal(err)
	}
	if len(lock.Packages) != 4 {
		t.Fatalf("%d entries", len(lock.Packages))
	}
	for _, pp := range lock.Packages {
		if len(pp.Packages) != 2*n || pp.UnknownSizes != n {
			t.Errorf("%s/%s: %d packages, %d unknown sizes", pp.Environment, pp.Platform, len(pp.Packages), pp.UnknownSizes)
		}
	}
}

// TestReadLockScalesLinearly checks that nothing in ReadLock is quadratic
// in the number of packages, as a lookup that scans the package list for
// each environment entry would be. A lock with 8 times the packages takes
// about 8 times as long to read with a linear reader (8.0 to 8.9 measured,
// with and without -race), and up to 64 times with a quadratic one: such a
// scan in findPackage measured about 40. The bound, 24, sits between the
// two. Each size is timed as the best of three reads, so a pause of the
// machine or the garbage collector during one read does not count.
func TestReadLockScalesLinearly(t *testing.T) {
	const small, factor, bound = 250, 8, 24
	best := func(content string) time.Duration {
		var fastest time.Duration
		for i := range 3 {
			start := time.Now()
			if _, err := ReadLock(content, ""); err != nil {
				t.Fatal(err)
			}
			if d := time.Since(start); i == 0 || d < fastest {
				fastest = d
			}
		}
		return fastest
	}
	smallLock, largeLock := bigLock(small), bigLock(small*factor)
	best(smallLock) // warm up
	ratio := float64(best(largeLock)) / float64(best(smallLock))
	t.Logf("reading %d times the packages took %.1f times as long", factor, ratio)
	if ratio > bound {
		t.Errorf("reading %d times the packages took %.1f times as long, more than %d: ReadLock is not linear", factor, ratio, bound)
	}
}

func BenchmarkReadLock(b *testing.B) {
	content := bigLock(5000)
	b.SetBytes(int64(len(content)))
	for b.Loop() {
		if _, err := ReadLock(content, ""); err != nil {
			b.Fatal(err)
		}
	}
}

// TestParseManifestFixtures parses the pixi.toml of each lock fixture,
// which pixi locked.
func TestParseManifestFixtures(t *testing.T) {
	paths, err := filepath.Glob("testdata/locks/*/pixi.toml")
	if err != nil || len(paths) == 0 {
		t.Fatalf("no fixtures: %v", err)
	}
	for _, p := range paths {
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		m, err := ParseManifest(string(b))
		if err != nil {
			t.Errorf("%s: %v", p, err)
			continue
		}
		if len(m.Dependencies) == 0 || len(m.Channels) != 1 || len(m.Platforms) != 2 {
			t.Errorf("%s: %+v", p, m)
		}
	}
}
