package artifact

import (
	"encoding/json"
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"
)

func readCompareSide(t *testing.T, dir string) Side {
	t.Helper()
	m, err := os.ReadFile("testdata/compare/" + dir + "/pixi.toml")
	if err != nil {
		t.Fatal(err)
	}
	l, err := os.ReadFile("testdata/compare/" + dir + "/pixi.lock")
	if err != nil {
		t.Fatal(err)
	}
	return Side{Manifest: string(m), Lock: string(l)}
}

func mustCompare(t *testing.T, base, next Side) *Comparison {
	t.Helper()
	c, err := Compare(base, next)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// specs returns "name kind base-spec -> to-spec" for each change, with
// "-" for a side that does not request the package.
func specs(changes []RequirementChange) []string {
	out := []string{}
	for _, c := range changes {
		side := func(r *Requirement) string {
			if r == nil {
				return "-"
			}
			return specOrAny(r.Spec)
		}
		out = append(out, c.Name+" "+string(c.Kind)+" "+side(c.Base)+" -> "+side(c.To))
	}
	return out
}

func TestCompareRequested(t *testing.T) {
	base := `[workspace]
channels = ["conda-forge", { channel = "bioconda", priority = 1 }, "old"]
platforms = ["linux-64", "osx-64"]

[dependencies]
python = "3.12.*"
numpy = ">=1.26"
matplotlib = "*"

[pypi-dependencies]
requests = ">=2.31"
Some_Name = "*"
oldpy = "*"
`
	next := `[workspace]
channels = ["conda-forge", { channel = "bioconda", priority = 1 }, "pytorch"]
platforms = ["linux-64", { subdir = "linux-64", cuda = "12" }, "osx-arm64"]

[dependencies]
python = "3.12.*"
numpy = ">=2"
seaborn = { version = ">=0.13", channel = "conda-forge" }

[pypi-dependencies]
requests = { version = ">=2.31", extras = ["socks"] }
some-name = "*"
numpy = ">=2"
`
	c := mustCompare(t, Side{Manifest: base}, Side{Manifest: next})
	r := c.Requested
	if got, want := specs(r.Added), []string{
		"seaborn conda - -> >=0.13 channel=conda-forge",
		// The PyPI numpy is not the conda numpy.
		"numpy pypi - -> >=2",
	}; !reflect.DeepEqual(got, want) {
		t.Errorf("added %q, want %q", got, want)
	}
	if got, want := specs(r.Removed), []string{"matplotlib conda * -> -", "oldpy pypi * -> -"}; !reflect.DeepEqual(got, want) {
		t.Errorf("removed %q, want %q", got, want)
	}
	if got, want := specs(r.Changed), []string{"numpy conda >=1.26 -> >=2", "requests pypi >=2.31 -> >=2.31 extras=socks"}; !reflect.DeepEqual(got, want) {
		t.Errorf("changed %q, want %q", got, want)
	}
	// The requirement on each side is the whole entry, not only its Spec.
	if seaborn := r.Added[0].To; seaborn.Version != ">=0.13" || seaborn.Channel != "conda-forge" || r.Added[0].Base != nil {
		t.Errorf("seaborn %+v", r.Added[0])
	}
	// python and some-name (Some_Name) are unchanged.
	if want := (ChangeCounts{Added: 2, Removed: 2, Changed: 2, Unchanged: 2}); r.Counts != want {
		t.Errorf("counts %+v, want %+v", r.Counts, want)
	}
	for name, lists := range map[string][2][]string{
		"channels added":    {r.ChannelsAdded, {"pytorch"}},
		"channels removed":  {r.ChannelsRemoved, {"old"}},
		"platforms added":   {r.PlatformsAdded, {"linux-64-cuda-12", "osx-arm64"}},
		"platforms removed": {r.PlatformsRemoved, {"osx-64"}},
	} {
		if !reflect.DeepEqual(lists[0], lists[1]) {
			t.Errorf("%s %q, want %q", name, lists[0], lists[1])
		}
	}
	// The files differ only in what the diff reads.
	if r.OtherChanges {
		t.Error("OtherChanges is true")
	}
}

// TestCompareRequestedSortsByName checks that the requested packages that
// differ are sorted by normalized name, conda first, whatever order the
// files list them in, and that a reorder alone is no change, not even an
// other change.
func TestCompareRequestedSortsByName(t *testing.T) {
	base := "[workspace]\n[pypi-dependencies]\nzz-old = \"*\"\nAA_old = \"*\"\n[dependencies]\nzlib = \"1\"\nbzip2 = \"1\"\nold-b = \"*\"\nold-a = \"*\"\n"
	next := "[workspace]\n[pypi-dependencies]\nzz-new = \"*\"\nAA_new = \"*\"\n[dependencies]\nnew-b = \"*\"\nbzip2 = \"2\"\nzlib = \"2\"\nnew-a = \"*\"\n"
	r := mustCompare(t, Side{Manifest: base}, Side{Manifest: next}).Requested
	if got, want := specs(r.Added), []string{"new-a conda - -> *", "new-b conda - -> *", "AA_new pypi - -> *", "zz-new pypi - -> *"}; !reflect.DeepEqual(got, want) {
		t.Errorf("added %q, want %q", got, want)
	}
	if got, want := specs(r.Removed), []string{"old-a conda * -> -", "old-b conda * -> -", "AA_old pypi * -> -", "zz-old pypi * -> -"}; !reflect.DeepEqual(got, want) {
		t.Errorf("removed %q, want %q", got, want)
	}
	if got, want := specs(r.Changed), []string{"bzip2 conda 1 -> 2", "zlib conda 1 -> 2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("changed %q, want %q", got, want)
	}

	reordered := "[workspace]\n[dependencies]\nold-a = \"*\"\nold-b = \"*\"\nbzip2 = \"1\"\nzlib = \"1\"\n[pypi-dependencies]\nAA_old = \"*\"\nzz-old = \"*\"\n"
	same := mustCompare(t, Side{Manifest: base}, Side{Manifest: reordered}).Requested
	if want := (ChangeCounts{Unchanged: 6}); same.Counts != want || same.OtherChanges {
		t.Errorf("a reorder alone: counts %+v, other changes %v; want %+v and none", same.Counts, same.OtherChanges, want)
	}
}

// TestCompareRequestedMatchesDiffRequirements checks that the lines of a
// refused push (DiffRequirements, pinned in TestDiffRequirements) and the
// structured diff name the same packages.
func TestCompareRequestedMatchesDiffRequirements(t *testing.T) {
	base := readCompareSide(t, "base")
	next := readCompareSide(t, "to")
	lines, err := DiffRequirements(base.Manifest, next.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	r := mustCompare(t, base, next).Requested
	want := RequirementChanges{
		Added:   []string{"newpkg", "six", "flask (pypi)"},
		Removed: []string{"oldpkg", "requests >=2.31 (pypi)", "six (pypi)"},
		Changed: []string{"numpy <2 -> >=2"},
	}
	if !reflect.DeepEqual(lines, want) {
		t.Errorf("lines %#v, want %#v", lines, want)
	}
	if len(r.Added) != len(lines.Added) || len(r.Removed) != len(lines.Removed) || len(r.Changed) != len(lines.Changed) {
		t.Fatalf("structured %d/%d/%d, lines %d/%d/%d", len(r.Added), len(r.Removed), len(r.Changed), len(lines.Added), len(lines.Removed), len(lines.Changed))
	}
	for i, c := range r.Added {
		if requirementLine(*c.To) != lines.Added[i] {
			t.Errorf("added %d: %q and %q", i, requirementLine(*c.To), lines.Added[i])
		}
	}
	for i, c := range r.Removed {
		if requirementLine(*c.Base) != lines.Removed[i] {
			t.Errorf("removed %d: %q and %q", i, requirementLine(*c.Base), lines.Removed[i])
		}
	}
	for i, c := range r.Changed {
		if changeLine(*c.Base, *c.To) != lines.Changed[i] {
			t.Errorf("changed %d: %q and %q", i, changeLine(*c.Base, *c.To), lines.Changed[i])
		}
	}
	// The feature and environment of the fixture changed too.
	if !r.OtherChanges {
		t.Error("OtherChanges is false")
	}
}

func TestCompareOtherChanges(t *testing.T) {
	const base = `[workspace]
name = "demo"
channels = ["conda-forge", { channel = "bioconda", priority = 1 }]
platforms = ["linux-64"]

[dependencies]
python = "3.12.*"

[pypi-dependencies]
Some_Name = "*"

[feature.test.dependencies]
pytest = "*"

[tasks]
test = "pytest"
`
	cases := []struct {
		name  string
		next  string
		other bool
	}{
		{"same file", base, false},
		{"comments, formatting and order", `# a comment
[tasks]
test   =   "pytest"

[feature.test.dependencies]
pytest = "*"

[pypi-dependencies]
some-name = "*"

[dependencies]
python = '3.12.*'

[workspace]
platforms = [ "linux-64" ]
channels = ["conda-forge", { priority = 1, channel = "bioconda" }]
name = "demo"
`, false},
		{"legacy project table", strings.Replace(base, "[workspace]", "[project]", 1), false},
		{"an empty table added", base + "\n[activation]\n", false},
		{"only what is read", strings.NewReplacer(`python = "3.12.*"`, "python = \"3.13.*\"\nnumpy = \"*\"", `["linux-64"]`, `["linux-64", "osx-arm64"]`, `"conda-forge", `, `"conda-forge", "pytorch", `).Replace(base), false},
		{"tasks", strings.Replace(base, `test = "pytest"`, `test = "pytest -x"`, 1), true},
		{"a feature's dependencies", strings.Replace(base, `pytest = "*"`, `pytest = ">=8"`, 1), true},
		{"an environment", base + "\n[environments]\ntest = [\"test\"]\n", true},
		{"per-platform dependencies", base + "\n[target.linux-64.dependencies]\nlibgcc = \"*\"\n", true},
		{"the workspace description", strings.Replace(base, `name = "demo"`, "name = \"demo\"\ndescription = \"x\"", 1), true},
		{"a workspace setting", strings.Replace(base, `name = "demo"`, "name = \"demo\"\nchannel-priority = \"disabled\"", 1), true},
		{"channel order", strings.Replace(base, `["conda-forge", { channel = "bioconda", priority = 1 }]`, `[{ channel = "bioconda", priority = 1 }, "conda-forge"]`, 1), true},
		{"channel priority", strings.Replace(base, "priority = 1", "priority = 2", 1), true},
		{"a channel setting not read", strings.Replace(base, "priority = 1", `priority = 1, exclude-newer = "2026-01-01"`, 1), true},
		{"a dependency entry not read", strings.Replace(base, `python = "3.12.*"`, "python = \"3.12.*\"\nbad = 1", 1), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := mustCompare(t, Side{Manifest: base}, Side{Manifest: tc.next}).Requested
			if r.OtherChanges != tc.other {
				t.Errorf("OtherChanges = %v, want %v", r.OtherChanges, tc.other)
			}
			if tc.other && (r.Counts != ChangeCounts{Unchanged: 2} || len(r.ChannelsAdded)+len(r.ChannelsRemoved)+len(r.PlatformsAdded)+len(r.PlatformsRemoved) > 0) {
				t.Errorf("a change outside what is read is reported: %+v", r)
			}
			// Both ways.
			if back := mustCompare(t, Side{Manifest: tc.next}, Side{Manifest: base}).Requested; back.OtherChanges != tc.other {
				t.Errorf("the other way, OtherChanges = %v", back.OtherChanges)
			}
		})
	}
}

func TestCompareResolvedFixture(t *testing.T) {
	c := mustCompare(t, readCompareSide(t, "base"), readCompareSide(t, "to"))
	r := c.Resolved
	if r.Problems.Base != nil || r.Problems.To != nil {
		t.Fatalf("problems %+v %+v", r.Problems.Base, r.Problems.To)
	}
	type entry struct {
		environment, platform string
		status                PlatformStatus
	}
	var got []entry
	for _, pc := range r.Platforms {
		got = append(got, entry{pc.Environment, pc.Platform, pc.Status})
		if pc.Status != PlatformBoth && (len(pc.Added)+len(pc.Removed)+len(pc.Changed) > 0 || pc.Counts != ChangeCounts{} || pc.DownloadSizeChange != 0) {
			t.Errorf("%s/%s is %s and has a package list: %+v", pc.Environment, pc.Platform, pc.Status, pc)
		}
	}
	want := []entry{
		{"default", "linux-64", PlatformBoth},
		{"default", "osx-arm64", PlatformRemoved},
		{"default", "win-64", PlatformAdded},
		{"docs", "linux-64", PlatformAdded},
		{"test", "linux-64", PlatformRemoved},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("entries %v, want %v", got, want)
	}

	pc := r.Platforms[0]
	ids := func(pkgs []ResolvedPackage) []string {
		out := []string{}
		for _, p := range pkgs {
			out = append(out, string(p.Kind)+":"+p.Name+"="+p.Version)
		}
		return out
	}
	if got, want := ids(pc.Added), []string{"pypi:flask=3.0.0", "conda:newpkg=0.1", "conda:six=1.16.0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("added %q, want %q", got, want)
	}
	if got, want := ids(pc.Removed), []string{"conda:oldpkg=1.0", "pypi:requests=2.31.0", "pypi:six=1.16.0"}; !reflect.DeepEqual(got, want) {
		t.Errorf("removed %q, want %q", got, want)
	}
	// An added or removed package carries the size its lock records, or
	// none.
	if s := pc.Added[2].Size; s == nil || *s != 3 {
		t.Errorf("conda six size %v", s)
	}
	if pc.Added[0].Size != nil || pc.Added[0].Index != "https://pypi.org/simple" {
		t.Errorf("flask %+v", pc.Added[0])
	}
	numpy := ResolvedChange{
		Name: "numpy", Kind: KindConda,
		Base: ResolvedPackage{Name: "numpy", Version: "1.26.4", Build: "py312h1_0", Kind: KindConda, Channel: "https://conda.anaconda.org/conda-forge/", Location: "https://conda.anaconda.org/conda-forge/linux-64/numpy-1.26.4-py312h1_0.conda", Size: int64p(50)},
		To:   ResolvedPackage{Name: "numpy", Version: "2.1.0", Build: "py312h1_0", Kind: KindConda, Channel: "https://conda.anaconda.org/conda-forge/", Location: "https://conda.anaconda.org/conda-forge/linux-64/numpy-2.1.0-py312h1_0.conda", Size: int64p(60)},
	}
	// Build only: openssl keeps its version and changes its build.
	openssl := ResolvedChange{
		Name: "openssl", Kind: KindConda, BuildOnly: true,
		Base: ResolvedPackage{Name: "openssl", Version: "3.3.0", Build: "h3_0", Kind: KindConda, Channel: "https://conda.anaconda.org/conda-forge/", Location: "https://conda.anaconda.org/conda-forge/linux-64/openssl-3.3.0-h3_0.conda", Size: int64p(20)},
		To:   ResolvedPackage{Name: "openssl", Version: "3.3.0", Build: "h4_0", Kind: KindConda, Channel: "https://conda.anaconda.org/conda-forge/", Location: "https://conda.anaconda.org/conda-forge/linux-64/openssl-3.3.0-h4_0.conda", Size: int64p(22)},
	}
	if !reflect.DeepEqual(pc.Changed, []ResolvedChange{numpy, openssl}) {
		t.Errorf("changed %+v", pc.Changed)
	}
	// python, zlib and the PyPI numpy are unchanged; the conda numpy's
	// change does not touch the PyPI numpy, and the PyPI six is not the
	// conda six.
	if want := (ChangeCounts{Added: 3, Removed: 3, Changed: 2, Unchanged: 3}); pc.Counts != want {
		t.Errorf("counts %+v, want %+v", pc.Counts, want)
	}
	// Sizes: +7 (newpkg) +3 (six) -5 (oldpkg) +10 (numpy) +2 (openssl);
	// flask, requests and the PyPI six have none. Two of those were
	// removed, so the change is not a lower bound.
	if pc.DownloadSizeChange != 17 || pc.UnknownSizes != 3 || pc.DownloadSizeChangeIsLowerBound {
		t.Errorf("size change %d, %d unknown, lower bound %v", pc.DownloadSizeChange, pc.UnknownSizes, pc.DownloadSizeChangeIsLowerBound)
	}
}

// lockOf returns a format 7 lock of one environment on linux-64 with the
// given package entries, each a conda URL file name and a size ("" for
// none), or "pypi:<name>==<version>".
func lockOf(entries ...[2]string) string {
	var sel, pkgs strings.Builder
	for _, e := range entries {
		if name, ok := strings.CutPrefix(e[0], "pypi:"); ok {
			n, v, _ := strings.Cut(name, "==")
			url := "https://files.example.com/" + n + "-" + v + "-py3-none-any.whl"
			sel.WriteString("      - pypi: " + url + "\n")
			pkgs.WriteString("- pypi: " + url + "\n  name: " + n + "\n  version: " + v + "\n")
			continue
		}
		url := "https://conda.anaconda.org/conda-forge/linux-64/" + e[0]
		sel.WriteString("      - conda: " + url + "\n")
		pkgs.WriteString("- conda: " + url + "\n")
		if e[1] != "" {
			pkgs.WriteString("  size: " + e[1] + "\n")
		}
	}
	return "version: 7\nplatforms:\n- name: linux-64\nenvironments:\n  default:\n    channels: []\n    packages:\n      linux-64:\n" + sel.String() + "packages:\n" + pkgs.String()
}

func TestCompareSizes(t *testing.T) {
	const m = "[workspace]\n"
	cases := []struct {
		name       string
		base, next string
		change     int64
		unknown    int
		lowerBound bool
	}{
		{"every size known", lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"b-1-0.conda", "40"}, [2]string{"c-1-0.conda", "5"}),
			lockOf([2]string{"a-2-0.conda", "130"}, [2]string{"c-1-0.conda", "5"}, [2]string{"d-1-0.conda", "1"}), -9, 0, false},
		{"an added package with no size", lockOf([2]string{"a-1-0.conda", "100"}),
			lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"b-1-0.conda", ""}), 0, 1, true},
		{"a removed PyPI package", lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"pypi:x==1", ""}),
			lockOf([2]string{"a-1-0.conda", "100"}), 0, 1, false},
		{"an unchanged package with a size on one side only", lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"b-1-0.conda", "7"}),
			lockOf([2]string{"a-1-0.conda", ""}, [2]string{"b-1-0.conda", "7"}, [2]string{"c-1-0.conda", "3"}), 3, 0, false},
		{"an unchanged package with no size", lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"pypi:x==1", ""}),
			lockOf([2]string{"a-2-0.conda", "90"}, [2]string{"pypi:x==1", ""}), -10, 0, false},
		{"a changed PyPI package", lockOf([2]string{"pypi:x==1", ""}),
			lockOf([2]string{"pypi:x==2", ""}), 0, 1, false},
		{"an added and a removed package with no size", lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"pypi:x==1", ""}),
			lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"pypi:y==1", ""}, [2]string{"c-1-0.conda", "3"}), 3, 2, false},
		{"two added packages with no size", lockOf([2]string{"a-1-0.conda", "100"}, [2]string{"b-1-0.conda", "7"}),
			lockOf([2]string{"a-2-0.conda", "110"}, [2]string{"pypi:x==1", ""}, [2]string{"pypi:y==1", ""}), 3, 2, true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := mustCompare(t, Side{m, tc.base}, Side{m, tc.next})
			if len(c.Resolved.Platforms) != 1 {
				t.Fatalf("resolved %+v", c.Resolved)
			}
			pc := c.Resolved.Platforms[0]
			if pc.DownloadSizeChange != tc.change || pc.UnknownSizes != tc.unknown || pc.DownloadSizeChangeIsLowerBound != tc.lowerBound {
				t.Errorf("change %d, %d unknown, lower bound %v; want %d, %d, %v", pc.DownloadSizeChange, pc.UnknownSizes, pc.DownloadSizeChangeIsLowerBound, tc.change, tc.unknown, tc.lowerBound)
			}
		})
	}
	// A changed package whose size one lock does not record is left out
	// of the change, which is then not a lower bound: the package may have
	// shrunk.
	c := mustCompare(t, Side{m, lockOf([2]string{"a-1-0.conda", "100"})}, Side{m, lockOf([2]string{"a-2-0.conda", ""})})
	if pc := c.Resolved.Platforms[0]; pc.UnknownSizes != 1 || pc.DownloadSizeChangeIsLowerBound || pc.DownloadSizeChange != 0 {
		t.Errorf("a changed package without a size: %+v", pc)
	}
}

// emptyLock is the pixi.lock pixi (0.82.1 and 0.87.0) writes for a project
// with no dependencies: the environment and the platforms are there, with
// no packages.
const emptyLock = `version: 7
platforms:
- name: linux-64
  virtual-packages:
  - __unix=0=0
- name: osx-arm64
  virtual-packages:
  - __unix=0=0
environments:
  default:
    channels:
    - url: https://conda.anaconda.org/conda-forge/
    packages: {}
packages: []
`

// A side whose environment resolves to no packages still has the
// environment and the platform: the other side's packages are added or
// removed, and the platform is not reported as only in one lock.
func TestCompareWithAnEmptyEnvironment(t *testing.T) {
	const m = "[workspace]\n"
	full := lockOf([2]string{"zlib-1.3-0.conda", "100"}, [2]string{"libzlib-1.3-0.conda", "40"})

	c := mustCompare(t, Side{m, emptyLock}, Side{m, full})
	if len(c.Resolved.Platforms) != 1 {
		t.Fatalf("resolved %+v", c.Resolved)
	}
	pc := c.Resolved.Platforms[0]
	if pc.Environment != DefaultEnvironment || pc.Platform != "linux-64" || pc.Status != PlatformBoth {
		t.Errorf("%s on %s is %q, want both", pc.Environment, pc.Platform, pc.Status)
	}
	if len(pc.Added) != 2 || len(pc.Removed) != 0 || len(pc.Changed) != 0 || pc.DownloadSizeChange != 140 {
		t.Errorf("added %d, removed %d, changed %d, size %d; want 2 added and 140 bytes", len(pc.Added), len(pc.Removed), len(pc.Changed), pc.DownloadSizeChange)
	}

	c = mustCompare(t, Side{m, full}, Side{m, emptyLock})
	pc = c.Resolved.Platforms[0]
	if len(c.Resolved.Platforms) != 1 || pc.Status != PlatformBoth || len(pc.Removed) != 2 || len(pc.Added) != 0 || pc.DownloadSizeChange != -140 {
		t.Errorf("the other way round: %+v", c.Resolved.Platforms)
	}

	// A platform a lock does not name at all is still only in the other.
	other := strings.ReplaceAll(emptyLock, "- name: linux-64\n  virtual-packages:\n  - __unix=0=0\n", "")
	c = mustCompare(t, Side{m, other}, Side{m, full})
	if len(c.Resolved.Platforms) != 1 || c.Resolved.Platforms[0].Status != PlatformAdded {
		t.Errorf("a platform the base lock does not name: %+v", c.Resolved.Platforms)
	}

	// Two empty locks differ in nothing.
	if c = mustCompare(t, Side{m, emptyLock}, Side{m, emptyLock}); len(c.Resolved.Platforms) != 0 {
		t.Errorf("two empty locks: %+v", c.Resolved.Platforms)
	}
}

// twoEnvironmentLock is a format 7 lock in which the default environment
// is on osx-arm64 and the environment e is on linux-64, and, when
// eOnOSX is true, on osx-arm64 as well.
func twoEnvironmentLock(eOnOSX bool) string {
	const osx = "https://conda.anaconda.org/conda-forge/osx-arm64/"
	const linux = "https://conda.anaconda.org/conda-forge/linux-64/"
	s := "version: 7\nplatforms:\n- name: linux-64\n- name: osx-arm64\nenvironments:\n" +
		"  default:\n    channels: []\n    packages:\n      osx-arm64:\n      - conda: " + osx + "a-1-0.conda\n" +
		"  e:\n    channels: []\n    packages:\n      linux-64:\n      - conda: " + linux + "b-1-0.conda\n"
	if eOnOSX {
		s += "      osx-arm64:\n      - conda: " + osx + "b-1-0.conda\n"
	}
	s += "packages:\n- conda: " + osx + "a-1-0.conda\n  size: 1\n- conda: " + linux + "b-1-0.conda\n  size: 2\n"
	if eOnOSX {
		s += "- conda: " + osx + "b-1-0.conda\n  size: 3\n"
	}
	return s
}

// A platform added to or removed from one environment is reported without
// a package list, even when the lock without it names the environment and,
// for another environment, the platform.
func TestCompareWithAPlatformOfOneEnvironment(t *testing.T) {
	const m = "[workspace]\n"
	for _, tc := range []struct {
		name       string
		base, next string
		status     PlatformStatus
	}{
		{"added", twoEnvironmentLock(false), twoEnvironmentLock(true), PlatformAdded},
		{"removed", twoEnvironmentLock(true), twoEnvironmentLock(false), PlatformRemoved},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := mustCompare(t, Side{m, tc.base}, Side{m, tc.next})
			if p := c.Resolved.Problems; p.Base != nil || p.To != nil {
				t.Fatalf("problems %+v %+v", p.Base, p.To)
			}
			var found bool
			for _, pc := range c.Resolved.Platforms {
				if pc.Environment != "e" || pc.Platform != "osx-arm64" {
					if pc.Status != PlatformBoth || pc.Counts.Unchanged != 1 {
						t.Errorf("%s on %s: %+v", pc.Environment, pc.Platform, pc)
					}
					continue
				}
				found = true
				if pc.Status != tc.status || len(pc.Added)+len(pc.Removed)+len(pc.Changed) > 0 || pc.Counts != (ChangeCounts{}) || pc.DownloadSizeChange != 0 {
					t.Errorf("e on osx-arm64 is %q with %+v, want %q without packages", pc.Status, pc, tc.status)
				}
			}
			if !found || len(c.Resolved.Platforms) != 3 {
				t.Errorf("resolved %+v", c.Resolved.Platforms)
			}
		})
	}
}

func TestCompareUnreadableLock(t *testing.T) {
	good := readCompareSide(t, "base")
	next := readCompareSide(t, "to")
	unsupported := "version: 5\nmetadata: {}\npackage: []\n"
	cases := []struct {
		name               string
		baseLock, nextLock string
		base, to           string
	}{
		{"no lock on the base", "", next.Lock, LockMissing, ""},
		{"no lock on either side", "", "", LockMissing, LockMissing},
		{"an unsupported lock on the to side", good.Lock, unsupported, "", LockUnsupportedVersion},
		{"an invalid lock on the to side", good.Lock, "version: [", "", LockInvalid},
		{"an empty lock file", good.Lock, "\n", "", LockInvalid},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c := mustCompare(t, Side{good.Manifest, tc.baseLock}, Side{next.Manifest, tc.nextLock})
			// The requested diff is still returned.
			if c.Requested.Counts.Added != 3 || !c.Requested.OtherChanges {
				t.Errorf("requested %+v", c.Requested)
			}
			code := func(p *LockProblem) string {
				if p == nil {
					return ""
				}
				if p.Message == "" {
					t.Error("a problem has no message")
				}
				return p.Code
			}
			if code(c.Resolved.Problems.Base) != tc.base || code(c.Resolved.Problems.To) != tc.to {
				t.Errorf("problems %+v, %+v", c.Resolved.Problems.Base, c.Resolved.Problems.To)
			}
			if c.Resolved.Platforms == nil || len(c.Resolved.Platforms) != 0 {
				t.Errorf("platforms %+v", c.Resolved.Platforms)
			}
		})
	}
	c := mustCompare(t, good, Side{next.Manifest, unsupported})
	if p := c.Resolved.Problems.To; p.LockVersion != 5 || !reflect.DeepEqual(p.SupportedLockVersions, SupportedLockVersions) {
		t.Errorf("unsupported details %+v", p)
	}
}

func TestCompareSelf(t *testing.T) {
	side := readCompareSide(t, "to")
	c := mustCompare(t, side, side)
	r := c.Requested
	if len(r.Added)+len(r.Removed)+len(r.Changed)+len(r.ChannelsAdded)+len(r.ChannelsRemoved)+len(r.PlatformsAdded)+len(r.PlatformsRemoved) > 0 || r.OtherChanges {
		t.Errorf("requested %+v", r)
	}
	if r.Counts != (ChangeCounts{Unchanged: 6}) {
		t.Errorf("requested counts %+v", r.Counts)
	}
	if len(c.Resolved.Platforms) != 3 {
		t.Fatalf("resolved %+v", c.Resolved.Platforms)
	}
	for _, pc := range c.Resolved.Platforms {
		if pc.Status != PlatformBoth || pc.Counts.Added+pc.Counts.Removed+pc.Counts.Changed > 0 || pc.Counts.Unchanged == 0 || pc.DownloadSizeChange != 0 || pc.UnknownSizes != 0 {
			t.Errorf("%s/%s: %+v", pc.Environment, pc.Platform, pc)
		}
	}
}

func TestCompareInvalidManifest(t *testing.T) {
	good := Side{Manifest: "[workspace]\n"}
	for name, c := range map[string]struct {
		base, next Side
		side       string
	}{
		"base":       {Side{Manifest: "not toml = ="}, good, "base: "},
		"to":         {good, Side{Manifest: "[dependencies]\n"}, "to: "},
		"empty base": {Side{}, good, "base: "},
	} {
		got, err := Compare(c.base, c.next)
		if !errors.Is(err, ErrInvalid) || got != nil || !strings.HasPrefix(err.Error(), c.side) {
			t.Errorf("%s: got %v, %v", name, got, err)
		}
	}
}

// TestCompareJSON pins the field names of the document the client API and
// the CLI's --json return, and that no list is null.
func TestCompareJSON(t *testing.T) {
	base := Side{Manifest: "[workspace]\nchannels = [\"a\"]\n[dependencies]\nx = \"1\"\n", Lock: lockOf([2]string{"x-1-0.conda", "10"})}
	next := Side{Manifest: "[workspace]\nchannels = [\"a\"]\n[dependencies]\nx = \"2\"\n", Lock: lockOf([2]string{"x-2-0.conda", "12"})}
	b, err := json.Marshal(mustCompare(t, base, next))
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"requested":{"added":[],"removed":[],"changed":[{"name":"x","kind":"conda",` +
		`"base":{"name":"x","kind":"conda","version":"1","spec":"1"},"to":{"name":"x","kind":"conda","version":"2","spec":"2"}}],` +
		`"counts":{"added":0,"removed":0,"changed":1,"unchanged":0},` +
		`"channels_added":[],"channels_removed":[],"platforms_added":[],"platforms_removed":[],"other_changes":false},` +
		`"resolved":{"problems":{"base":null,"to":null},"platforms":[{"environment":"default","platform":"linux-64","status":"both",` +
		`"added":[],"removed":[],"changed":[{"name":"x","kind":"conda",` +
		`"base":{"name":"x","version":"1","build":"0","kind":"conda","channel":"https://conda.anaconda.org/conda-forge/","location":"https://conda.anaconda.org/conda-forge/linux-64/x-1-0.conda","size":10},` +
		`"to":{"name":"x","version":"2","build":"0","kind":"conda","channel":"https://conda.anaconda.org/conda-forge/","location":"https://conda.anaconda.org/conda-forge/linux-64/x-2-0.conda","size":12},"build_only":false}],` +
		`"counts":{"added":0,"removed":0,"changed":1,"unchanged":0},"download_size_change":2,"unknown_sizes":0,"download_size_change_is_lower_bound":false}]}}`
	if string(b) != want {
		t.Errorf("JSON\n%s\nwant\n%s", b, want)
	}

	b, err = json.Marshal(mustCompare(t, base, Side{Manifest: next.Manifest, Lock: "version: 5\n"}).Resolved)
	if err != nil {
		t.Fatal(err)
	}
	const wantProblem = `{"problems":{"base":null,"to":{"code":"unsupported_lock_version","message":"unsupported pixi.lock version 5: nebi reads versions 6 and 7","lock_version":5,"supported_lock_versions":[6,7]}},"platforms":[]}`
	if string(b) != wantProblem {
		t.Errorf("JSON\n%s\nwant\n%s", b, wantProblem)
	}
}
