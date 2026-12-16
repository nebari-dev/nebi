package artifact

import (
	"encoding/json"
	"errors"
	"reflect"
	"testing"
)

func TestDiffRequirements(t *testing.T) {
	base := `[workspace]
channels = ["conda-forge"]
platforms = ["linux-64"]

[dependencies]
python = "3.12.*"
numpy = ">=1.26"
pandas = "*"
scipy = { version = ">=1.13" }
matplotlib = "*"
"ruamel.yaml" = "*"

[pypi-dependencies]
requests = ">=2.31"
Some_Name = "*"
idna = { git = "https://github.com/kjd/idna.git", tag = "v3.9" }
oldpy = "*"
`
	next := `[workspace]
channels = ["conda-forge", "bioconda"]
platforms = ["linux-64", "osx-arm64"]

[dependencies]
python = "3.12.*"
numpy = ">=2"
pandas = "<3"
scipy = ">=1.13"
seaborn = "*"
statsmodels = { version = ">=0.14", channel = "conda-forge" }
"ruamel.yaml" = { version = "*", build = "py312*" }

[pypi-dependencies]
requests = { version = ">=2.31", extras = ["socks"] }
some-name = "*"
idna = { git = "https://github.com/kjd/idna.git", tag = "v3.10" }
numpy = ">=2"

[feature.test.dependencies]
pytest = "*"
`
	got, err := DiffRequirements(base, next)
	if err != nil {
		t.Fatal(err)
	}
	want := RequirementChanges{
		Added: []string{
			"seaborn",
			"statsmodels >=0.14 channel=conda-forge",
			// A PyPI package is not the conda package of the same name.
			"numpy >=2 (pypi)",
		},
		Removed: []string{
			"matplotlib",
			"oldpy (pypi)",
		},
		// scipy is unchanged: a table with only a version is the same
		// requirement as the string. Some_Name and some-name are the same
		// PyPI package. Channels, platforms and other features are not
		// compared.
		Changed: []string{
			"numpy >=1.26 -> >=2",
			"pandas * -> <3",
			"ruamel.yaml * -> build=py312*",
			"idna git=https://github.com/kjd/idna.git tag=v3.9 -> git=https://github.com/kjd/idna.git tag=v3.10 (pypi)",
			"requests >=2.31 -> >=2.31 extras=socks (pypi)",
		},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n %#v\nwant\n %#v", got, want)
	}
	if got.Empty() {
		t.Error("Empty is true")
	}
}

// The lists are sorted by normalized name, conda first, whatever order the
// two files list their packages in (Manifest.Dependencies keeps the file's
// order), and a reorder alone changes nothing.
func TestDiffRequirementsSortsByName(t *testing.T) {
	base := "[workspace]\n[pypi-dependencies]\nzz-old = \"*\"\nAA_old = \"*\"\n[dependencies]\nzlib = \"1\"\nyaml = \"*\"\nbzip2 = \"1\"\nold-b = \"*\"\nold-a = \"*\"\n"
	next := "[workspace]\n[pypi-dependencies]\nzz-new = \"*\"\nAA_new = \"*\"\n[dependencies]\nnew-b = \"*\"\nbzip2 = \"2\"\nyaml = \"*\"\nzlib = \"2\"\nnew-a = \"*\"\n"
	got, err := DiffRequirements(base, next)
	if err != nil {
		t.Fatal(err)
	}
	want := RequirementChanges{
		Added:   []string{"new-a", "new-b", "AA_new (pypi)", "zz-new (pypi)"},
		Removed: []string{"old-a", "old-b", "AA_old (pypi)", "zz-old (pypi)"},
		Changed: []string{"bzip2 1 -> 2", "zlib 1 -> 2"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got\n %#v\nwant\n %#v", got, want)
	}

	reordered := "[workspace]\n[dependencies]\nold-a = \"*\"\nold-b = \"*\"\nbzip2 = \"1\"\nyaml = \"*\"\nzlib = \"1\"\n[pypi-dependencies]\nAA_old = \"*\"\nzz-old = \"*\"\n"
	if got, err := DiffRequirements(base, reordered); err != nil || !got.Empty() {
		t.Errorf("a reorder alone: %#v, %v; want no change", got, err)
	}
}

func TestDiffRequirementsFirstVersion(t *testing.T) {
	got, err := DiffRequirements("", "[workspace]\n[dependencies]\npython = \"3.12.*\"\nzlib = \"*\"\n[pypi-dependencies]\nsix = \">=1.16\"\n")
	if err != nil {
		t.Fatal(err)
	}
	want := RequirementChanges{Added: []string{"python 3.12.*", "zlib", "six >=1.16 (pypi)"}, Removed: []string{}, Changed: []string{}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %#v, want %#v", got, want)
	}
}

func TestDiffRequirementsNoChange(t *testing.T) {
	m := "[workspace]\n[dependencies]\npython = \"3.12.*\"\n"
	got, err := DiffRequirements(m, m+"\n[tasks]\nx = \"y\"\n")
	if err != nil {
		t.Fatal(err)
	}
	if !got.Empty() {
		t.Errorf("got %#v", got)
	}
	// Lists are [] in JSON, never null.
	b, _ := json.Marshal(got)
	if string(b) != `{"added":[],"removed":[],"changed":[]}` {
		t.Errorf("JSON %s", b)
	}
}

func TestDiffRequirementsInvalid(t *testing.T) {
	good := "[workspace]\n"
	for name, c := range map[string][2]string{
		"bad version": {good, "not toml = ="},
		"bad base":    {"[dependencies]\n", good},
	} {
		if _, err := DiffRequirements(c[0], c[1]); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: want ErrInvalid, got %v", name, err)
		}
	}
}
