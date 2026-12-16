package artifact

import (
	"encoding/json"
	"reflect"
	"testing"
)

// formsManifest uses every dependency form of pixi.toml that
// ParseManifest reads. pixi 0.82.1 and 0.86.0 both load it (checked with
// `pixi workspace platform list`; conda source dependencies need the
// pixi-build preview). With that preview, both refuse a top-level
// [host-dependencies] table, so TestParseManifestUnreadTables covers that
// one in a manifest without it.
const formsManifest = `"$schema" = "https://pixi.sh/latest/schema/manifest/schema.json"

[workspace]
name = "forms"
version = "0.1.0"
authors = ["Someone <someone@example.com>"]
channels = ["conda-forge", { channel = "bioconda", priority = -1 }, "https://prefix.dev/my-channel"]
platforms = ["linux-64", "osx-arm64"]
preview = ["pixi-build"]
channel-priority = "strict"

[workspace.pypi-options]
index-url = "https://pypi.org/simple"

[dependencies]
python = "3.12.*"
numpy = { version = ">=2", build = "py312*", channel = "conda-forge" }
pkgbn = { version = "1.0", build-number = ">=1", subdir = "linux-64", md5 = "0123456789abcdef0123456789abcdef" }
anyver = { channel = "conda-forge" }
star = "*"
"ruamel.yaml" = ">=0.18"
localconda = { path = "./localconda" }
gitconda = { git = "https://github.com/example/repo.git", branch = "main", subdirectory = "recipe" }
urlconda = { url = "https://conda.anaconda.org/conda-forge/noarch/tzdata-2026e-h5d301ff_0.conda" }
flagged = { version = ">=1", flags = ["cuda", "mkl"] }

[pypi-dependencies]
requests = { version = ">=2.31", extras = ["socks", "security"] }
six = ">=1.16"
flask = "*"
torch = { version = "==2.5", index = "https://download.pytorch.org/whl/cpu" }
localpy = { path = "./localpy", editable = true }
gitpy = { git = "https://github.com/kjd/idna.git", tag = "v3.10" }
gitrev = { git = "https://github.com/kjd/idna.git", rev = "729225d" }
urlpy = { url = "https://files.pythonhosted.org/packages/six-1.17.0-py2.py3-none-any.whl" }
Some_Name = "*"

[target.linux-64.dependencies]
glibc = "*"

[target.unix.activation]
scripts = ["a.sh"]

[feature.test.dependencies]
pytest = "*"

[feature.empty]

[environments]
test = ["test"]

[tasks]
hello = "echo hi"

[system-requirements]
cuda = "12"

[activation]
scripts = ["a.sh"]

[pypi-options]
no-build-isolation = ["x"]

[tool.other]
setting = true
`

// hostDependenciesManifest has top-level host and build dependencies,
// which pixi 0.82.1 and 0.86.0 load without the pixi-build preview.
const hostDependenciesManifest = `[workspace]
channels = ["conda-forge"]
platforms = ["linux-64"]

[host-dependencies]
setuptools = "*"

[build-dependencies]
cmake = "*"
`

func TestParseManifestSpecification(t *testing.T) {
	m, err := ParseManifest(formsManifest)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	minusOne := int64(-1)
	wantChannels := []Channel{{Name: "conda-forge"}, {Name: "bioconda", Priority: &minusOne}, {Name: "https://prefix.dev/my-channel"}}
	if !reflect.DeepEqual(m.Channels, wantChannels) {
		t.Errorf("channels = %+v, want %+v", m.Channels, wantChannels)
	}

	// In the order pixi.toml lists them, conda packages first.
	want := []Requirement{
		{Name: "python", Kind: KindConda, Version: "3.12.*", Spec: "3.12.*"},
		{Name: "numpy", Kind: KindConda, Version: ">=2", Build: "py312*", Channel: "conda-forge", Spec: ">=2 build=py312* channel=conda-forge"},
		{Name: "pkgbn", Kind: KindConda, Version: "1.0", Other: map[string]string{"build-number": ">=1", "subdir": "linux-64", "md5": "0123456789abcdef0123456789abcdef"},
			Spec: "1.0 build-number=>=1 md5=0123456789abcdef0123456789abcdef subdir=linux-64"},
		{Name: "anyver", Kind: KindConda, Version: "*", Channel: "conda-forge", Spec: "channel=conda-forge"},
		{Name: "star", Kind: KindConda, Version: "*", Spec: ""},
		{Name: "ruamel.yaml", Kind: KindConda, Version: ">=0.18", Spec: ">=0.18"},
		{Name: "localconda", Kind: KindConda, Source: &Source{Kind: SourcePath, Location: "./localconda"}, Spec: "path=./localconda"},
		{Name: "gitconda", Kind: KindConda, Source: &Source{Kind: SourceGit, Location: "https://github.com/example/repo.git", Branch: "main", Subdirectory: "recipe"},
			Spec: "git=https://github.com/example/repo.git branch=main subdirectory=recipe"},
		{Name: "urlconda", Kind: KindConda, Source: &Source{Kind: SourceURL, Location: "https://conda.anaconda.org/conda-forge/noarch/tzdata-2026e-h5d301ff_0.conda"},
			Spec: "url=https://conda.anaconda.org/conda-forge/noarch/tzdata-2026e-h5d301ff_0.conda"},
		{Name: "flagged", Kind: KindConda, Version: ">=1", Other: map[string]string{"flags": `["cuda","mkl"]`}, Spec: `>=1 flags=["cuda","mkl"]`},
		{Name: "requests", Kind: KindPyPI, Version: ">=2.31", Extras: []string{"socks", "security"}, Spec: ">=2.31 extras=socks,security"},
		{Name: "six", Kind: KindPyPI, Version: ">=1.16", Spec: ">=1.16"},
		{Name: "flask", Kind: KindPyPI, Version: "*", Spec: ""},
		{Name: "torch", Kind: KindPyPI, Version: "==2.5", Index: "https://download.pytorch.org/whl/cpu", Spec: "==2.5 index=https://download.pytorch.org/whl/cpu"},
		{Name: "localpy", Kind: KindPyPI, Source: &Source{Kind: SourcePath, Location: "./localpy", Editable: true}, Spec: "path=./localpy editable"},
		{Name: "gitpy", Kind: KindPyPI, Source: &Source{Kind: SourceGit, Location: "https://github.com/kjd/idna.git", Tag: "v3.10"}, Spec: "git=https://github.com/kjd/idna.git tag=v3.10"},
		{Name: "gitrev", Kind: KindPyPI, Source: &Source{Kind: SourceGit, Location: "https://github.com/kjd/idna.git", Rev: "729225d"}, Spec: "git=https://github.com/kjd/idna.git rev=729225d"},
		{Name: "urlpy", Kind: KindPyPI, Source: &Source{Kind: SourceURL, Location: "https://files.pythonhosted.org/packages/six-1.17.0-py2.py3-none-any.whl"},
			Spec: "url=https://files.pythonhosted.org/packages/six-1.17.0-py2.py3-none-any.whl"},
		{Name: "Some_Name", Kind: KindPyPI, Version: "*", Spec: ""},
	}
	if len(m.Dependencies) != len(want) {
		t.Fatalf("got %d dependencies, want %d: %+v", len(m.Dependencies), len(want), m.Dependencies)
	}
	for i := range want {
		if !reflect.DeepEqual(m.Dependencies[i], want[i]) {
			t.Errorf("dependency %d:\n got %+v (source %+v)\nwant %+v (source %+v)", i, m.Dependencies[i], m.Dependencies[i].Source, want[i], want[i].Source)
		}
	}

	wantUnread := []string{
		"activation", "environments", "feature.test", "pypi-options",
		"system-requirements", "target.linux-64", "target.unix", "tasks", "tool", "workspace.pypi-options",
	}
	if !reflect.DeepEqual(m.UnreadTables, wantUnread) {
		t.Errorf("unread tables =\n %q\nwant\n %q", m.UnreadTables, wantUnread)
	}
}

func TestParseManifestUnreadTables(t *testing.T) {
	cases := map[string]struct {
		content string
		want    []string
	}{
		"nothing else":                {"[workspace]\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n[dependencies]\npython = \"*\"\n", []string{}},
		"host and build dependencies": {hostDependenciesManifest, []string{"build-dependencies", "host-dependencies"}},
		"empty tables are not listed": {
			"[workspace]\nplatforms = []\n[tasks]\n[feature.x]\n[environments]\n[dependencies]\n[pypi-dependencies]\n",
			[]string{},
		},
		"legacy project table": {
			"[project]\nname = \"p\"\n[project.pypi-options]\nindex-url = \"x\"\n[tasks]\na = \"b\"\n",
			[]string{"project.pypi-options", "tasks"},
		},
		"project next to workspace": {
			"[workspace]\nname = \"w\"\n[project]\nname = \"p\"\n",
			[]string{"project"},
		},
		"channels as array of tables are read": {
			"[workspace]\nchannels = [{ channel = \"a\" }, { channel = \"b\", priority = 2 }]\n",
			[]string{},
		},
		"workspace dependency pool and targets": {
			"[workspace]\n[workspace.dependencies]\nnumpy = \"*\"\n[workspace.target.linux-64.dependencies]\nx = \"*\"\n",
			[]string{"workspace.dependencies", "workspace.target"},
		},
		"array of tables": {
			"[workspace]\n[[something]]\na = 1\n[[something]]\na = 2\n",
			[]string{"something"},
		},
		"keys that are not tables are not listed": {
			"\"$schema\" = \"x\"\n[workspace]\nversion = \"1\"\nauthors = [\"a\"]\n",
			[]string{},
		},
		"feature and target that are not tables": {
			"feature = { odd = 3 }\ntarget = { \"win\" = { dependencies = { a = \"*\" } } }\n[workspace]\n",
			[]string{"feature.odd", "target.win"},
		},
		"a feature name that is not a bare key": {
			"[workspace]\n[feature.\"py3.12\".dependencies]\npython = \"3.12.*\"\n",
			[]string{`feature."py3.12"`},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			m, err := ParseManifest(c.content)
			if err != nil {
				t.Fatalf("ParseManifest: %v", err)
			}
			if !reflect.DeepEqual(m.UnreadTables, c.want) {
				t.Errorf("unread tables = %q, want %q", m.UnreadTables, c.want)
			}
		})
	}
}

// TestParseManifestUnreadableDependencies checks that a dependency entry or
// table that cannot be read is named in UnreadTables, never refused: the
// server checks pushed manifests with ParseManifest and leaves the
// judgement to pixi.
func TestParseManifestUnreadableDependencies(t *testing.T) {
	content := `pypi-dependencies = "not a table"

[workspace]
platforms = ["linux-64"]

[dependencies]
good = ">=1"
number = 3
badversion = { version = 3 }
twosources = { path = "./a", git = "https://example.com/a.git" }
"ruamel.yaml" = []
`
	m, err := ParseManifest(content)
	if err != nil {
		t.Fatalf("ParseManifest: %v", err)
	}
	if len(m.Dependencies) != 1 || m.Dependencies[0].Name != "good" {
		t.Errorf("dependencies = %+v, want only good", m.Dependencies)
	}
	want := []string{`dependencies."ruamel.yaml"`, "dependencies.badversion", "dependencies.number", "dependencies.twosources", "pypi-dependencies"}
	if !reflect.DeepEqual(m.UnreadTables, want) {
		t.Errorf("unread tables = %q, want %q", m.UnreadTables, want)
	}

	for name, entry := range map[string]string{
		"extras not a list":     `x = { extras = "socks" }`,
		"extra not a string":    `x = { extras = [1] }`,
		"editable not a bool":   `x = { path = "./x", editable = "yes" }`,
		"path not a string":     `x = { path = 1 }`,
		"array as dependency":   `x = ["1"]`,
		"boolean as dependency": `x = true`,
	} {
		m, err := ParseManifest("[workspace]\n[pypi-dependencies]\n" + entry + "\n")
		if err != nil {
			t.Errorf("%s: %v", name, err)
			continue
		}
		if len(m.Dependencies) != 0 || !reflect.DeepEqual(m.UnreadTables, []string{"pypi-dependencies.x"}) {
			t.Errorf("%s: dependencies %+v, unread %q", name, m.Dependencies, m.UnreadTables)
		}
	}
}

// TestParseManifestSourceKeysWithoutSource checks that git reference keys
// and editable without a path, git or url are kept as Other settings
// rather than dropped.
func TestParseManifestSourceKeysWithoutSource(t *testing.T) {
	m, err := ParseManifest("[workspace]\n[pypi-dependencies]\nx = { version = \">=1\", branch = \"main\", editable = true }\n")
	if err != nil {
		t.Fatal(err)
	}
	want := Requirement{Name: "x", Kind: KindPyPI, Version: ">=1", Other: map[string]string{"branch": "main", "editable": "true"}, Spec: ">=1 branch=main editable=true"}
	if len(m.Dependencies) != 1 || !reflect.DeepEqual(m.Dependencies[0], want) {
		t.Errorf("got %+v, want %+v", m.Dependencies, want)
	}
}

// TestParseManifestKeepsFileOrder checks the order of Dependencies: conda
// first, then PyPI, each in the order pixi.toml lists them, whatever form
// the key that first names a package takes.
func TestParseManifestKeepsFileOrder(t *testing.T) {
	for _, tt := range []struct {
		name, manifest string
		want           []string
	}{
		{
			name:     "PyPI table first, names not sorted",
			manifest: "[workspace]\n[pypi-dependencies]\nZeta = \"*\"\nalpha_beta = \"*\"\nAlpha-Alpha = \"*\"\n[dependencies]\nzlib = \"*\"\nBzip2 = \"*\"\n",
			want:     []string{"conda:zlib", "conda:Bzip2", "pypi:Zeta", "pypi:alpha_beta", "pypi:Alpha-Alpha"},
		},
		{
			name:     "the prototype's order",
			manifest: "[workspace]\n[dependencies]\npython = \"3.12.*\"\nnumpy = \">=2\"\njupyterlab = \"*\"\npandas = \"*\"\nmatplotlib = \"*\"\n",
			want:     []string{"conda:python", "conda:numpy", "conda:jupyterlab", "conda:pandas", "conda:matplotlib"},
		},
		{
			name:     "dotted keys under the header",
			manifest: "[workspace]\n[dependencies]\nzlib = \"*\"\nnumpy.version = \">=2\"\nabc = \"*\"\nnumpy.build = \"py*\"\n",
			want:     []string{"conda:zlib", "conda:numpy", "conda:abc"},
		},
		{
			name:     "dotted keys at the top level",
			manifest: "dependencies.zlib = \"*\"\npypi-dependencies.six = \"*\"\ndependencies.abc.version = \"1\"\npypi-dependencies.attrs = \"*\"\n[workspace]\n",
			want:     []string{"conda:zlib", "conda:abc", "pypi:six", "pypi:attrs"},
		},
		{
			name:     "inline tables",
			manifest: "dependencies = { zlib = \"*\", abc = { version = \"1\" }, mid.version = \"2\" }\npypi-dependencies = { six = \"*\", attrs = \"*\" }\n[workspace]\n",
			want:     []string{"conda:zlib", "conda:abc", "conda:mid", "pypi:six", "pypi:attrs"},
		},
		{
			name:     "sub-tables",
			manifest: "[workspace]\n[dependencies]\nzlib = \"*\"\n[dependencies.numpy]\nversion = \">=2\"\n[dependencies.abc]\nversion = \"1\"\n[pypi-dependencies.six]\nversion = \"*\"\n[pypi-dependencies]\nattrs = \"*\"\n",
			want:     []string{"conda:zlib", "conda:numpy", "conda:abc", "pypi:six", "pypi:attrs"},
		},
		{
			name:     "a sub-table before the table's header",
			manifest: "[workspace]\n[dependencies.numpy]\nversion = \">=2\"\n[dependencies]\nzlib = \"*\"\n",
			want:     []string{"conda:numpy", "conda:zlib"},
		},
		{
			name:     "quoted keys, as decoded",
			manifest: "[workspace]\n[dependencies]\n\"zz.top\" = \"*\"\n'mm' = \"*\"\n\"a\\u0062c\" = \"*\"\naa = \"*\"\n",
			want:     []string{"conda:zz.top", "conda:mm", "conda:abc", "conda:aa"},
		},
		{
			name:     "features and targets do not count",
			manifest: "[workspace]\n[feature.x.dependencies]\nzeta = \"*\"\n[target.linux-64.dependencies]\nalpha = \"*\"\n[feature.x.pypi-dependencies]\nmid = \"*\"\n[dependencies]\nb = \"*\"\nalpha = \"*\"\nzeta = \"*\"\n",
			want:     []string{"conda:b", "conda:alpha", "conda:zeta"},
		},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// Go randomizes map order, so parse more than once: the order
			// must be the same every time.
			for range 20 {
				m, err := ParseManifest(tt.manifest)
				if err != nil {
					t.Fatal(err)
				}
				var got []string
				for _, r := range m.Dependencies {
					got = append(got, string(r.Kind)+":"+r.Name)
				}
				if !reflect.DeepEqual(got, tt.want) {
					t.Fatalf("order = %q, want %q", got, tt.want)
				}
			}
		})
	}
}

// TestManifestJSON checks the JSON the client API serves: lists are []
// rather than null, and a channel's priority and a requirement's optional
// fields are left out when unset.
func TestManifestJSON(t *testing.T) {
	m, err := ParseManifest("[workspace]\nname = \"a\"\nchannels = [\"conda-forge\"]\n[dependencies]\npython = \"3.12.*\"\n")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	want := `{"name":"a","description":"","platforms":[],"channels":[{"name":"conda-forge"}],` +
		`"dependencies":[{"name":"python","kind":"conda","version":"3.12.*","spec":"3.12.*"}],"unread_tables":[]}`
	if string(b) != want {
		t.Errorf("JSON =\n %s\nwant\n %s", b, want)
	}
}
