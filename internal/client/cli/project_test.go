package cli

import (
	"fmt"
	"slices"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
)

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

		// Several packages in one value: split at a comma followed by a letter or '_'.
		{in: []string{"numpy,scipy"}, want: []artifact.Package{{Name: "numpy"}, {Name: "scipy"}}},
		{in: []string{"numpy, scipy>=1"}, want: []artifact.Package{{Name: "numpy"}, {Name: "scipy", Operator: ">=", Constraint: "1"}}},
		{in: []string{"numpy>=1,scipy"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1"}, {Name: "scipy"}}},
		{in: []string{"numpy>=1,scipy>=1"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1"}, {Name: "scipy", Operator: ">=", Constraint: "1"}}},
		{in: []string{"numpy>=1,<2,scipy"}, want: []artifact.Package{{Name: "numpy", Operator: ">=", Constraint: "1,<2"}, {Name: "scipy"}}},
		{in: []string{"a,_b,C"}, want: []artifact.Package{{Name: "a"}, {Name: "_b"}, {Name: "C"}}},

		// A comma not followed by a letter or '_' is not split: passed on, the SDK rejects the name.
		{in: []string{"numpy,"}, want: []artifact.Package{{Name: "numpy,"}}},
		{in: []string{"numpy,7zip"}, want: []artifact.Package{{Name: "numpy,7zip"}}},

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

		// Several packages in one value, a later one bad: the error names the whole value.
		{in: []string{"numpy,scipy>="}, wantErr: `invalid --package value "numpy,scipy>=": invalid pixi.toml: package "scipy": operator ">=" needs a version`},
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
