package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
	"github.com/nebari-dev/nebi/internal/client/sdk/local"
)

func TestParsePackage(t *testing.T) {
	testcases := []struct {
		in        string
		want      artifact.Package
		wantErr   string
		wantErrIs error
	}{
		// Name only.
		{in: "numpy", want: artifact.Package{Name: "numpy"}},
		{in: "  numpy  ", want: artifact.Package{Name: "numpy"}},

		// Name, operator and version.
		{in: "numpy>=1.26", want: artifact.Package{Name: "numpy", Operator: ">=", Constraint: "1.26"}},
		{in: "numpy >=1.26", want: artifact.Package{Name: "numpy", Operator: ">=", Constraint: "1.26"}},
		{in: "numpy   >=   1.26", want: artifact.Package{Name: "numpy", Operator: ">=", Constraint: "1.26"}},
		{in: "numpy==1.26", want: artifact.Package{Name: "numpy", Operator: "==", Constraint: "1.26"}},
		{in: "numpy~=1.26", want: artifact.Package{Name: "numpy", Operator: "~=", Constraint: "1.26"}},

		// Version without operator.
		{in: "numpy 1.26", want: artifact.Package{Name: "numpy", Constraint: "1.26"}},

		// No name.
		{in: "", wantErr: "missing package name"},
		{in: "   ", wantErr: "missing package name"},
		{in: ">=1.0", wantErr: "missing package name"},

		// Not a version operator.
		{in: "numpy~1", wantErrIs: artifact.ErrInvalid},
		{in: "numpy!1", wantErrIs: artifact.ErrInvalid},
		{in: "numpy=<1", wantErrIs: artifact.ErrInvalid},
		{in: "numpy>=>1", wantErrIs: artifact.ErrInvalid},

		// Operator without version.
		{in: "numpy>=", wantErrIs: artifact.ErrInvalid},
		{in: "numpy >= ", wantErrIs: artifact.ErrInvalid},
	}

	for _, tc := range testcases {
		t.Run(fmt.Sprintf("%q", tc.in), func(t *testing.T) {
			got, err := parsePackage(tc.in)
			if tc.wantErr != "" || tc.wantErrIs != nil {
				if err == nil {
					t.Fatalf("parsePackage(%q): want error, got %+v", tc.in, got)
				}

				if tc.wantErr != "" && err.Error() != tc.wantErr {
					t.Errorf("parsePackage(%q): error %q, want %q", tc.in, err, tc.wantErr)
				}

				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Errorf("parsePackage(%q): error %q, want %v", tc.in, err, tc.wantErrIs)
				}

				return
			}

			if err != nil {
				t.Fatalf("parsePackage(%q): unexpected error: %v", tc.in, err)
			} else if got != tc.want {
				t.Errorf("parsePackage(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParsePackages(t *testing.T) {
	testcases := []struct {
		in      []string
		want    []artifact.Package
		wantErr string
	}{
		// No packages.
		{in: nil, want: nil},

		// Name only.
		{in: []string{"numpy"}, want: []artifact.Package{{Name: "numpy"}}},
		{in: []string{"  numpy  "}, want: []artifact.Package{{Name: "numpy"}}},
		{in: []string{"NumPy"}, want: []artifact.Package{{Name: "NumPy"}}},
		{in: []string{"ruamel.yaml"}, want: []artifact.Package{{Name: "ruamel.yaml"}}},
		{in: []string{"_libgcc_mutex"}, want: []artifact.Package{{Name: "_libgcc_mutex"}}},
		{in: []string{"nosuchpkg_xyz"}, want: []artifact.Package{{Name: "nosuchpkg_xyz"}}}, // pixi lock fails later

		// Name, operator and version.
		{in: []string{"numpy>=1.26"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1.26"}}},
		{in: []string{"numpy>1"}, want: []artifact.Package{{Name: "numpy", Operator: ">", Constraint: "1"}}},
		{in: []string{"numpy<2"}, want: []artifact.Package{{Name: "numpy", Operator: "<", Constraint: "2"}}},
		{in: []string{"numpy<=2"}, want: []artifact.Package{{Name: "numpy", Operator: "<=", Constraint: "2"}}},
		{in: []string{"numpy==1.26.4"}, want: []artifact.Package{{Name: "numpy", Operator: "==", Constraint: "1.26.4"}}},
		{in: []string{"numpy=1.26"}, want: []artifact.Package{{Name: "numpy", Operator: "=", Constraint: "1.26"}}},
		{in: []string{"numpy!=1.26"}, want: []artifact.Package{{Name: "numpy", Operator: "!=", Constraint: "1.26"}}},
		{in: []string{"numpy~=1.26"}, want: []artifact.Package{{Name: "numpy", Operator: "~=", Constraint: "1.26"}}},
		{in: []string{"numpy>=999"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "999"}}}, // pixi lock fails later

		// Spaces around the operator.
		{in: []string{"numpy >=1.26"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1.26"}}},
		{in: []string{"numpy >= 1.26"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1.26"}}},

		// Version without operator.
		{in: []string{"numpy 1.26.*"}, want: []artifact.Package{{Name: "numpy", Constraint: "1.26.*"}}},

		// Compound versions: the first operator is split off, the rest is kept as written.
		{in: []string{"numpy>=1,<2"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1,<2"}}},
		{in: []string{"numpy>=1, <2"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1, <2"}}},
		{in: []string{"numpy>=1,<=2"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1,<=2"}}},
		{in: []string{"numpy>=1|<0.5"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1|<0.5"}}},

		// Bad names: passed on, the SDK rejects them.
		{in: []string{"numpy*"}, want: []artifact.Package{{Name: "numpy*"}}},
		{in: []string{"numpy@1.0"}, want: []artifact.Package{{Name: "numpy@1.0"}}},
		{in: []string{"conda-forge::numpy"}, want: []artifact.Package{{Name: "conda-forge::numpy"}}},
		{in: []string{`numpy[version=">=1"]`}, want: []artifact.Package{{Name: "numpy[version", Operator: "=", Constraint: `">=1"]`}}},

		// Not valid in pixi.toml, but passes VersionSpec: pixi lock fails later.
		{in: []string{"numpy=1.26.*"}, want: []artifact.Package{{Name: "numpy", Operator: "=", Constraint: "1.26.*"}}},
		{in: []string{"numpy=1.26=py312*"}, want: []artifact.Package{{Name: "numpy", Operator: "=", Constraint: "1.26=py312*"}}},
		{in: []string{"numpy 1.26 py312*"}, want: []artifact.Package{{Name: "numpy", Constraint: "1.26 py312*"}}},
		{in: []string{"numpy 1.26 extra junk"}, want: []artifact.Package{{Name: "numpy", Constraint: "1.26 extra junk"}}},

		// Several values: kept in the given order.
		{
			in: []string{"numpy>=1.26", "python 3.12.*", "scipy"},
			want: []artifact.Package{
				{Name: "numpy", Operator: ">=", Constraint: "1.26"},
				{Name: "python", Constraint: "3.12.*"},
				{Name: "scipy"},
			},
		},

		// A value is one package: a comma never splits it. Repeat --package
		// for several packages. A comma in the name is passed on, and the
		// SDK rejects the name; one after the operator is part of the
		// version.
		{in: []string{"numpy,scipy"}, want: []artifact.Package{{Name: "numpy,scipy"}}},
		{in: []string{"numpy, scipy>=1"}, want: []artifact.Package{{Name: "numpy,", Constraint: "scipy>=1"}}},
		{in: []string{"numpy>=1,scipy"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1,scipy"}}},
		{in: []string{"numpy>=1,<2,scipy"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1,<2,scipy"}}},
		{in: []string{"python>=3.12,7zip"}, want: []artifact.Package{{Name: "python", Operator: ">=", Constraint: "3.12,7zip"}}},
		{in: []string{"numpy,"}, want: []artifact.Package{{Name: "numpy,"}}},
		{in: []string{"numpy,7zip"}, want: []artifact.Package{{Name: "numpy,7zip"}}},
		{in: []string{", numpy"}, want: []artifact.Package{{Name: ",", Constraint: "numpy"}}},

		// No name.
		{in: []string{""}, wantErr: `invalid --package value "": missing package name`},
		{in: []string{">=1.0"}, wantErr: `invalid --package value ">=1.0": missing package name`},

		// Rejected by VersionSpec.
		{in: []string{"numpy>=>1"}, wantErr: `invalid --package value "numpy>=>1": invalid pixi.toml: package "numpy": unknown version operator ">=>"`},
		{in: []string{"numpy>="}, wantErr: `invalid --package value "numpy>=": invalid pixi.toml: package "numpy": operator ">=" needs a version`},
		{in: []string{"numpy="}, wantErr: `invalid --package value "numpy=": invalid pixi.toml: package "numpy": operator "=" needs a version`},
		{in: []string{"numpy> =1"}, wantErr: `invalid --package value "numpy> =1": invalid pixi.toml: package "numpy": version "=1" already has an operator; leave Operator empty or drop it from the version`},

		// Several values, a later one bad: the error names that value.
		{in: []string{"numpy", "scipy>="}, wantErr: `invalid --package value "scipy>=": invalid pixi.toml: package "scipy": operator ">=" needs a version`},
	}

	for _, tc := range testcases {
		t.Run(fmt.Sprintf("%q", tc.in), func(t *testing.T) {
			got, err := parsePackages(tc.in)
			if tc.wantErr != "" {
				if err == nil {
					t.Fatalf("parsePackages(%q): want error %q, got %+v", tc.in, tc.wantErr, got)
				} else if err.Error() != tc.wantErr {
					t.Fatalf("parsePackages(%q): error %q, want %q", tc.in, err, tc.wantErr)
				}

				return
			}

			if err != nil {
				t.Fatalf("parsePackages(%q): unexpected error: %v", tc.in, err)
			} else if !slices.Equal(got, tc.want) {
				t.Errorf("parsePackages(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
		})
	}
}

func TestParseCreateProjectFlags(t *testing.T) {
	const manifest = "[workspace]\nname = \"x\"\nplatforms = [\"linux-64\"]\n"

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "pixi.toml"), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}

	if err := os.Mkdir(filepath.Join(dir, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile(filepath.Join(dir, "empty.toml"), []byte(" \n"), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)

	const (
		errCombined = "--from-file cannot be combined with --platform, --channel or --package"
		errNoInput  = "either --from-file, or --platform and --channel (and optionally --package), is required"
		errReadFile = "unable to read manifest file: "
	)

	testcases := []struct {
		name         string
		platforms    []string
		channels     []string
		packages     []string
		fromFile     string
		wantManifest string
		wantSpec     *artifact.Spec
		wantErr      string // the error starts with this
		wantErrIs    error
	}{
		// --from-file: the file content is the manifest, no spec.
		{name: "from-file", fromFile: "pixi.toml", wantManifest: manifest},
		{name: "from-file missing", fromFile: "missing.toml", wantErr: errReadFile, wantErrIs: fs.ErrNotExist},
		{name: "from-file is a directory", fromFile: "sub", wantErr: errReadFile},
		{name: "from-file is empty", fromFile: "empty.toml", wantErr: errReadFile + "read empty.toml: file is empty"},

		// --from-file with any spec flag; reported before the file is read.
		{name: "from-file and platform", fromFile: "pixi.toml", platforms: []string{"linux-64"}, wantErr: errCombined},
		{name: "from-file and channel", fromFile: "pixi.toml", channels: []string{"conda-forge"}, wantErr: errCombined},
		{name: "from-file and package", fromFile: "pixi.toml", packages: []string{"numpy"}, wantErr: errCombined},
		{name: "missing from-file and platform", fromFile: "missing.toml", platforms: []string{"linux-64"}, wantErr: errCombined},

		// Spec flags: the spec holds them, no manifest.
		{
			name:      "platform and channel",
			platforms: []string{"linux-64"},
			channels:  []string{"conda-forge"},
			wantSpec:  &artifact.Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}},
		},
		{
			name:      "platforms, channels and packages",
			platforms: []string{"linux-64", "osx-arm64"},
			channels:  []string{"conda-forge", "bioconda"},
			packages:  []string{"numpy>=1.26", "python 3.12.*", "scipy", "pandas"},
			wantSpec: &artifact.Spec{
				Platforms: []string{"linux-64", "osx-arm64"},
				Channels:  []string{"conda-forge", "bioconda"},
				Packages: []artifact.Package{
					{Name: "numpy", Operator: ">=", Constraint: "1.26"},
					{Name: "python", Constraint: "3.12.*"},
					{Name: "scipy"},
					{Name: "pandas"},
				},
			},
		},

		// Bad package.
		{name: "bad package", platforms: []string{"linux-64"}, channels: []string{"conda-forge"}, packages: []string{"numpy>="}, wantErr: `invalid --package value "numpy>=": `, wantErrIs: artifact.ErrInvalid},
		{name: "empty package", platforms: []string{"linux-64"}, channels: []string{"conda-forge"}, packages: []string{""}, wantErr: `invalid --package value "": missing package name`},

		// Neither --from-file nor spec flags.
		{name: "no flags", wantErr: errNoInput},
		{name: "empty flag lists", platforms: []string{}, channels: []string{}, packages: []string{}, wantErr: errNoInput},
	}

	for _, tc := range testcases {
		t.Run(tc.name, func(t *testing.T) {
			// As newProjectCreateCmd builds it.
			cfg := local.CreateProjectRequest{Description: "First version", Spec: &artifact.Spec{Platforms: tc.platforms, Channels: tc.channels}}

			err := parseCreateProjectFlags(&cfg, tc.packages, tc.fromFile)
			if tc.wantErr != "" || tc.wantErrIs != nil {
				if err == nil {
					t.Fatalf("want error, got %+v", cfg)
				}

				if !strings.HasPrefix(err.Error(), tc.wantErr) {
					t.Errorf("error %q, want it to start with %q", err, tc.wantErr)
				}

				if tc.wantErrIs != nil && !errors.Is(err, tc.wantErrIs) {
					t.Errorf("error %q, want %v", err, tc.wantErrIs)
				}

				return
			}

			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}

			if cfg.Manifest != tc.wantManifest {
				t.Errorf("Manifest = %q, want %q", cfg.Manifest, tc.wantManifest)
			}

			if !equalSpec(cfg.Spec, tc.wantSpec) {
				t.Errorf("Spec = %+v, want %+v", cfg.Spec, tc.wantSpec)
			}
		})
	}
}

func TestVersionText(t *testing.T) {
	// A version ID is a hash, 64 hex characters; the table and show print
	// its short form.
	const id = "9f2c1e7ab4d05c3688f1a0b7e2d4c6f8a1b3c5d7e9f00112233445566778899a"

	testcases := []struct {
		in   *string
		want string
	}{
		{in: nil, want: "-"},
		{in: new(id), want: "9f2c1e7"},
		{in: new("9f2c"), want: "9f2c"},
	}

	for _, tc := range testcases {
		if got := versionText(tc.in); got != tc.want {
			t.Errorf("versionText(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

// equalSpec reports whether a and b hold the same platforms, channels and
// packages; a nil list and an empty one are the same.
func equalSpec(a, b *artifact.Spec) bool {
	if a == nil || b == nil {
		return a == b
	}

	return slices.Equal(a.Platforms, b.Platforms) &&
		slices.Equal(a.Channels, b.Channels) &&
		slices.Equal(a.Packages, b.Packages)
}

// TestParseCreateProjectFlagsAbsolutePath: the request always carries an
// absolute path, resolved against the working directory of the command. The
// process that creates the project may be another one, an app that owns
// the database, with another working directory, and the client API refuses
// a path that is not absolute. No --path stays empty: the SDK then uses
// its default.
func TestParseCreateProjectFlagsAbsolutePath(t *testing.T) {
	t.Chdir(t.TempDir())

	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	if err := os.WriteFile("pixi.toml", []byte("[workspace]\nname = \"x\"\nplatforms = [\"linux-64\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	absolute := filepath.Join(t.TempDir(), "elsewhere")

	testcases := []struct {
		name string
		path string
		want string
	}{
		{name: "no path", path: "", want: ""},
		{name: "relative", path: "proj", want: filepath.Join(cwd, "proj")},
		{name: "dot", path: ".", want: cwd},
		{name: "relative, not clean", path: filepath.Join(".", "a", "..", "proj"), want: filepath.Join(cwd, "proj")},
		{name: "parent", path: "..", want: filepath.Dir(cwd)},
		{name: "absolute", path: absolute, want: absolute},
	}

	for _, tc := range testcases {
		for _, fromFile := range []string{"", "pixi.toml"} {
			t.Run(fmt.Sprintf("%s, from-file %q", tc.name, fromFile), func(t *testing.T) {
				cfg := local.CreateProjectRequest{Description: "First version", Path: tc.path, Spec: &artifact.Spec{}}
				if fromFile == "" {
					cfg.Spec.Platforms, cfg.Spec.Channels = []string{"linux-64"}, []string{"conda-forge"}
				}

				if err := parseCreateProjectFlags(&cfg, nil, fromFile); err != nil {
					t.Fatal(err)
				}

				if cfg.Path != tc.want {
					t.Errorf("Path = %q, want %q", cfg.Path, tc.want)
				}
			})
		}
	}
}
