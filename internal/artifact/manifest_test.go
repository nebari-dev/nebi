package artifact

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestRenderManifest(t *testing.T) {
	got, err := RenderManifest("my-analysis", "Q3 sales analysis", Spec{
		Platforms: []string{"osx-arm64", "linux-64"},
		Channels:  []string{"conda-forge"},
		Packages: []Package{
			{Name: "numpy", Operator: ">=", Constraint: "1.26"},
			{Name: "pandas", Operator: "==", Constraint: "2.2"},
			{Name: "python"},
			{Name: "scipy", Constraint: "1.13.*"},
			{Name: "ruamel.yaml"},
		},
	})
	if err != nil {
		t.Fatalf("RenderManifest: %v", err)
	}
	want := `[workspace]
name = "my-analysis"
description = "Q3 sales analysis"
channels = ["conda-forge"]
platforms = ["osx-arm64", "linux-64"]

[dependencies]
numpy = ">=1.26"
pandas = "==2.2"
python = "*"
scipy = "1.13.*"
"ruamel.yaml" = "*"
`
	if got != want {
		t.Fatalf("rendered manifest mismatch\n--- got ---\n%s\n--- want ---\n%s", got, want)
	}
}

func TestRenderManifestOmitsEmptyDescription(t *testing.T) {
	got, err := RenderManifest("demo", "", Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}})
	if err != nil {
		t.Fatalf("RenderManifest: %v", err)
	}
	if strings.Contains(got, "description") {
		t.Fatalf("empty description should be left out:\n%s", got)
	}
}

func TestRenderManifestEscapesStrings(t *testing.T) {
	desc := "line one\nsays \"hi\" \\ tab\there \x01"
	out, err := RenderManifest("demo", desc, Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}})
	if err != nil {
		t.Fatalf("RenderManifest: %v", err)
	}
	m, err := ParseManifest(out)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if m.Description != desc {
		t.Fatalf("description round trip: got %q, want %q", m.Description, desc)
	}
}

func TestRenderManifestRejectsBadSpecs(t *testing.T) {
	cf := []string{"conda-forge"}
	linux := []string{"linux-64"}
	cases := map[string]Spec{
		"no platform":           {Channels: cf},
		"empty platform":        {Platforms: []string{" "}, Channels: cf},
		"duplicate platform":    {Platforms: []string{"linux-64", "linux-64"}, Channels: cf},
		"no channel":            {Platforms: linux},
		"empty channel":         {Platforms: linux, Channels: []string{""}},
		"duplicate channel":     {Platforms: linux, Channels: []string{"conda-forge", "conda-forge"}},
		"bad package name":      {Platforms: linux, Channels: cf, Packages: []Package{{Name: "bad name"}}},
		"empty package name":    {Platforms: linux, Channels: cf, Packages: []Package{{Name: ""}}},
		"duplicate package":     {Platforms: linux, Channels: cf, Packages: []Package{{Name: "numpy"}, {Name: "NumPy"}}},
		"unknown operator":      {Platforms: linux, Channels: cf, Packages: []Package{{Name: "numpy", Operator: "=>", Constraint: "1"}}},
		"operator without vers": {Platforms: linux, Channels: cf, Packages: []Package{{Name: "numpy", Operator: ">="}}},
		"operator twice":        {Platforms: linux, Channels: cf, Packages: []Package{{Name: "numpy", Operator: ">=", Constraint: ">=1"}}},
	}
	for name, spec := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := RenderManifest("demo", "", spec)
			if !errors.Is(err, ErrInvalid) {
				t.Fatalf("want ErrInvalid, got %v", err)
			}
		})
	}
	if _, err := RenderManifest(" ", "", Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}}); !errors.Is(err, ErrInvalid) {
		t.Fatalf("empty name: want ErrInvalid, got %v", err)
	}
}

func TestParseManifest(t *testing.T) {
	t.Run("workspace table", func(t *testing.T) {
		m, err := ParseManifest("[workspace]\nname = \"a\"\ndescription = \"d\"\nplatforms = [\"linux-64\", \"osx-arm64\"]\n")
		if err != nil {
			t.Fatal(err)
		}
		want := &Manifest{
			Name: "a", Description: "d", Platforms: []string{"linux-64", "osx-arm64"},
			Channels: []Channel{}, Dependencies: []Requirement{}, UnreadTables: []string{},
		}
		if !reflect.DeepEqual(m, want) {
			t.Fatalf("got %+v, want %+v", m, want)
		}
	})
	t.Run("legacy project table", func(t *testing.T) {
		m, err := ParseManifest("[project]\nname = \"old\"\nplatforms = [\"win-64\"]\n")
		if err != nil {
			t.Fatal(err)
		}
		if m.Name != "old" || !reflect.DeepEqual(m.Platforms, []string{"win-64"}) {
			t.Fatalf("got %+v", m)
		}
	})
	t.Run("no platforms", func(t *testing.T) {
		m, err := ParseManifest("[workspace]\nname = \"a\"\n")
		if err != nil {
			t.Fatal(err)
		}
		if len(m.Platforms) != 0 {
			t.Fatalf("want no platforms, got %v", m.Platforms)
		}
	})
	bad := map[string]string{
		"not toml":             "this is = = not toml",
		"no workspace table":   "[dependencies]\nnumpy = \"*\"\n",
		"platforms not a list": "[workspace]\nplatforms = \"linux-64\"\n",
		"platform not string":  "[workspace]\nplatforms = [1]\n",
		"platform table bad":   "[workspace]\nplatforms = [{ cuda = \"12\" }]\n",
		"name not string":      "[workspace]\nname = 3\nplatforms = [\"linux-64\"]\n",
	}
	for name, content := range bad {
		t.Run(name, func(t *testing.T) {
			if _, err := ParseManifest(content); !errors.Is(err, ErrInvalid) {
				t.Fatalf("want ErrInvalid, got %v", err)
			}
		})
	}
}

// platformTableCases are platforms values that write some platforms as
// tables, and the names pixi 0.82.1 and 0.86.0 show for them with
// `pixi workspace platform list` (TestRealPixiPlatformNames checks them;
// 0.82.1 takes platform where 0.86.0 also takes subdir).
var platformTableCases = []struct {
	platforms string
	want      []string
}{
	{`["osx-arm64", { platform = "linux-64", cuda = "12" }]`, []string{"osx-arm64", "linux-64-cuda-12"}},
	{`[{ name = "gpu", platform = "linux-64", cuda = "12" }]`, []string{"gpu"}},
	{`[{ name = "Gpu-1", platform = "linux-64", cuda = "12" }, "linux-64"]`, []string{"Gpu-1", "linux-64"}},
	{`[{ name = "linux-64" }]`, []string{"linux-64"}},
	{`[{ platform = "linux-64" }]`, []string{"linux-64"}},
	{`[{ subdir = "linux-64", cuda = { driver = "12.0", arch = "8.6" } }]`, []string{"linux-64-cuda-12-0-cuda-arch-8-6"}},
	{`[{ platform = "linux-64", cuda = { driver = "12.0" }, __foo = "1" }]`, []string{"linux-64-cuda-12-0-foo-1"}},
	{`[{ platform = "linux-64", cuda = { driver = "12.0", arch = "8.6" }, amdgpu = true }]`, []string{"linux-64-cuda-12-0-amdgpu-0-cuda-arch-8-6"}},
	{
		`[{ platform = "osx-arm64", macos = "14.0" }, { platform = "linux-64", amdgpu = "gfx90a" }, { platform = "linux-64", amdgpu = true }]`,
		[]string{"osx-arm64-macos-14-0", "linux-64-amdgpu-0-amdgpu-arch-9-0-10", "linux-64-amdgpu-0"},
	},
	{
		`[{ subdir = "linux-64", amdgpu = "gfx1100" }, { platform = "linux-64", amdgpu = "gfx90a", cuda = "12" }, { platform = "linux-aarch64", archspec = "armv8.2a", cuda = "12.8" }]`,
		[]string{"linux-64-amdgpu-0-amdgpu-arch-11-0-0", "linux-64-cuda-12-amdgpu-0-amdgpu-arch-9-0-10", "linux-aarch64-cuda-12-8-archspec-armv8-2a"},
	},
	{`[{ platform = "osx-arm64", macos = "11.0" }, { platform = "osx-arm64", osx = "15" }]`, []string{"osx-arm64-macos-11-0", "osx-arm64-macos-15"}},
	{`[{ platform = "win-64", windows = "10.0.1" }, { platform = "linux-64", linux = "6.1" }]`, []string{"win-64-windows-10-0-1", "linux-64-linux-6-1"}},
	{`[{ platform = "linux-64", cuda = "12", windows = "10", __zz = "1", __aa = "2" }]`, []string{"linux-64-cuda-12-windows-10-aa-2-zz-1"}},
	{
		`[{ platform = "linux-64", cuda = "12.00" }, { platform = "linux-64", cuda = "012.0.0" }, { platform = "linux-64", cuda = "12.1a" }]`,
		[]string{"linux-64-cuda-12-0", "linux-64-cuda-12-0-0", "linux-64-cuda-12-1a"},
	},
	{
		`[{ platform = "linux-64", cuda = "1.01a" }, { platform = "linux-64", cuda = "12.1A" }, { platform = "linux-64", cuda = "1!2.0" }, { platform = "linux-64", cuda = "2.0+abc" }, { platform = "linux-64", cuda = "2.0_1" }, { platform = "linux-64", __foo = "01=x_y" }, { platform = "linux-64", __foo = "3=0" }]`,
		[]string{"linux-64-cuda-1-1a", "linux-64-cuda-12-1a", "linux-64-cuda-1-2-0", "linux-64-cuda-2-0-abc", "linux-64-cuda-2-0-1", "linux-64-foo-1-x-y", "linux-64-foo-3"},
	},
}

// platformsManifest is a manifest with the given platforms value.
func platformsManifest(platforms string) string {
	return "[workspace]\nname = \"x\"\nchannels = [\"conda-forge\"]\nplatforms = " + platforms + "\n"
}

// TestParseManifestPlatformTables checks the names ParseManifest gives the
// platforms of a manifest that writes some as tables.
func TestParseManifestPlatformTables(t *testing.T) {
	for _, c := range platformTableCases {
		m, err := ParseManifest(platformsManifest(c.platforms))
		if err != nil {
			t.Errorf("%s: %v", c.platforms, err)
			continue
		}
		if !reflect.DeepEqual(m.Platforms, c.want) {
			t.Errorf("%s:\n got %q\nwant %q", c.platforms, m.Platforms, c.want)
		}
		if len(m.UnreadTables) != 0 {
			t.Errorf("%s: unread %q", c.platforms, m.UnreadTables)
		}
	}
}

// refusedPlatforms are platforms values that make a manifest invalid.
// pixi 0.82.1 and 0.86.0 refuse each too (TestRealPixiPlatformNames).
var refusedPlatforms = []string{
	`"linux-64"`,
	`[1]`,
	`[{}]`,
	`[{ cuda = "12" }]`,
	`[{ name = 1 }]`,
	`[{ platform = 1 }]`,
	`[{ platform = "linux-64", cuda = 12 }]`,
	`[{ platform = "linux-64", cuda = { arch = "8.6" } }]`,
	`[{ platform = "linux-64", glibc = true }]`,
	`[{ platform = "linux-64", __foo = 1 }]`,
}

// TestParseManifestRefusesPlatformsPixiRefuses checks the platform entries
// that make a manifest invalid.
func TestParseManifestRefusesPlatformsPixiRefuses(t *testing.T) {
	for _, platforms := range refusedPlatforms {
		_, err := ParseManifest(platformsManifest(platforms))
		if !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", platforms, err)
		}
	}
}

func TestPackageVersionSpec(t *testing.T) {
	cases := []struct {
		pkg  Package
		want string
	}{
		{Package{Name: "a"}, "*"},
		{Package{Name: "a", Constraint: ">=1,<2"}, ">=1,<2"},
		{Package{Name: "a", Operator: "==", Constraint: "1.0"}, "==1.0"},
		{Package{Name: "a", Operator: " ~= ", Constraint: " 1.4 "}, "~=1.4"},
	}
	for _, c := range cases {
		got, err := c.pkg.VersionSpec()
		if err != nil || got != c.want {
			t.Errorf("%+v: got %q, %v; want %q", c.pkg, got, err, c.want)
		}
	}
}

// TestParseManifestLeavesChannelsToPixi checks that channels are read but
// not checked: any form, including one pixi would reject, parses, pixi
// lock reports the problem, and what cannot be read is named in
// UnreadTables.
func TestParseManifestLeavesChannelsToPixi(t *testing.T) {
	one := int64(1)
	for name, c := range map[string]struct {
		content  string
		channels []Channel
		unread   []string
	}{
		"names and tables":      {"[workspace]\nchannels = [\"conda-forge\", { channel = \"bioconda\", priority = 1 }]\nplatforms = [\"linux-64\"]\n", []Channel{{Name: "conda-forge"}, {Name: "bioconda", Priority: &one}}, []string{}},
		"empty":                 {"[workspace]\nchannels = []\nplatforms = [\"linux-64\"]\n", []Channel{}, []string{}},
		"channels not a list":   {"[workspace]\nchannels = \"conda-forge\"\nplatforms = [\"linux-64\"]\n", []Channel{}, []string{"workspace.channels"}},
		"channel table no name": {"[workspace]\nchannels = [{ priority = 1 }, \"conda-forge\"]\nplatforms = [\"linux-64\"]\n", []Channel{{Name: "conda-forge"}}, []string{"workspace.channels"}},
		"channel not a string":  {"[project]\nchannels = [3]\nplatforms = [\"linux-64\"]\n", []Channel{}, []string{"project.channels"}},
		// pixi 0.82.1 and 0.86.0 take exclude-newer in a channel table.
		"channel exclude-newer": {"[workspace]\nchannels = [{ channel = \"conda-forge\", priority = 1, exclude-newer = \"2024-01-01\" }]\nplatforms = [\"linux-64\"]\n", []Channel{{Name: "conda-forge", Priority: &one}}, []string{"workspace.channels"}},
		"priority not an int":   {"[workspace]\nchannels = [{ channel = \"conda-forge\", priority = 1.5 }]\nplatforms = [\"linux-64\"]\n", []Channel{{Name: "conda-forge"}}, []string{"workspace.channels"}},
		"unknown channel key":   {"[workspace]\nchannels = [\"bioconda\", { channel = \"conda-forge\", later = true }]\nplatforms = [\"linux-64\"]\n", []Channel{{Name: "bioconda"}, {Name: "conda-forge"}}, []string{"workspace.channels"}},
	} {
		m, err := ParseManifest(c.content)
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if !reflect.DeepEqual(m.Platforms, []string{"linux-64"}) {
			t.Errorf("%s: platforms = %v", name, m.Platforms)
		}
		if !reflect.DeepEqual(m.Channels, c.channels) || !reflect.DeepEqual(m.UnreadTables, c.unread) {
			t.Errorf("%s: channels = %+v, unread = %q; want %+v, %q", name, m.Channels, m.UnreadTables, c.channels, c.unread)
		}
	}
}

func TestManifestValidate(t *testing.T) {
	// Platform names are not checked against a list: these are newer than
	// some pixi releases, and pixi lock decides which it supports.
	for name, m := range map[string]*Manifest{
		"common platforms": {Platforms: []string{"linux-64", "osx-arm64", "win-64"}},
		"newer platforms":  {Platforms: []string{"linux-64", "linux-loongarch64", "freebsd-64", "noarch", "linux-ppc", "ios-arm64", "android-arm64"}},
		"no platforms":     {},
	} {
		if err := m.Validate(); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	dup := &Manifest{Platforms: []string{"osx-64", "osx-64"}}
	if err := dup.Validate(); !errors.Is(err, ErrInvalid) {
		t.Errorf("duplicate platform: want ErrInvalid, got %v", err)
	}
}

func TestRenderManifestLeavesPlatformNamesToPixi(t *testing.T) {
	out, err := RenderManifest("demo", "", Spec{Platforms: []string{"linux-64", "freebsd-64"}, Channels: []string{"conda-forge"}})
	if err != nil {
		t.Fatalf("RenderManifest: %v", err)
	}
	if !strings.Contains(out, `platforms = ["linux-64", "freebsd-64"]`) {
		t.Fatalf("platforms not rendered as given:\n%s", out)
	}
}
