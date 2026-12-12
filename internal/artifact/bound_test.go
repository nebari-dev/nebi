package artifact

import (
	"errors"
	"strings"
	"testing"
)

const boundHead = "[workspace]\nname = \"x\"\nchannels = [\"conda-forge\"]\nplatforms = [\"linux-64\"]\n"

// padded returns a valid manifest of exactly size bytes.
func padded(size int) string {
	pad := size - len(boundHead) - 2
	return boundHead + "#" + strings.Repeat("x", pad) + "\n"
}

// TestManifestSizeBound checks that every function that parses a pixi.toml
// refuses one larger than MaxManifestSize before decoding it, and reads one
// of exactly that size.
func TestManifestSizeBound(t *testing.T) {
	atBound, over := padded(MaxManifestSize), padded(MaxManifestSize+1)
	if len(atBound) != MaxManifestSize || len(over) != MaxManifestSize+1 {
		t.Fatalf("padding: %d, %d", len(atBound), len(over))
	}
	if _, err := ParseManifest(atBound); err != nil {
		t.Fatalf("a manifest of MaxManifestSize bytes: %v", err)
	}
	spec := Spec{Platforms: []string{"linux-64"}, Channels: []string{"conda-forge"}}
	for name, call := range map[string]func() error{
		"ParseManifest":         func() error { _, err := ParseManifest(over); return err },
		"SetWorkspaceFields":    func() error { _, err := SetWorkspaceFields(over, "y", ""); return err },
		"ApplySpec":             func() error { _, err := ApplySpec(over, spec); return err },
		"checkNothingDropped":   func() error { return checkNothingDropped(over, spec) },
		"checkSpecApplied":      func() error { return checkSpecApplied(over, spec) },
		"DiffRequirements next": func() error { _, err := DiffRequirements(boundHead, over); return err },
		"DiffRequirements base": func() error { _, err := DiffRequirements(over, boundHead); return err },
	} {
		err := call()
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "256 KiB (MaxManifestSize)") {
			t.Errorf("%s: want ErrInvalid naming the bound, got %v", name, err)
		}
	}
}

// nestedValue is a manifest whose [tool] table holds a = <open>*n 1 <close>*n.
func nestedValue(open, close string, n int) string {
	return boundHead + "[tool]\na = " + strings.Repeat(open, n) + "1" + strings.Repeat(close, n) + "\n"
}

// dottedKey is a key of n parts.
func dottedKey(n int) string { return "a" + strings.Repeat(".a", n-1) }

// nestingPixiReads are manifests at pixi's nesting limits, or with dots
// that are not key parts, which pixi 0.82.1 and 0.86.0 read
// (TestRealPixiNesting checks): nebi must read them too.
var nestingPixiReads = map[string]string{
	"128 nested arrays":       boundHead + "[tool]\na = " + strings.Repeat("[", 128) + strings.Repeat("]", 128) + "\n",
	"63 nested inline tables": nestedValue("{a=", "}", 63),
	"a key of 128 parts":      boundHead + "[tool]\n" + dottedKey(128) + " = 1\n",
	"a header of 128 parts":   boundHead + "[tool." + dottedKey(127) + "]\n",
	"an array header":         boundHead + "[[tool." + dottedKey(127) + "]]\n",
	"a quoted key of 128":     boundHead + "[tool]\n\"a\"" + strings.Repeat(".\"a\"", 127) + " = 1\n",
	"floats":                  boundHead + "[tool]\na = [" + strings.Repeat("1.5, 2.5e3, ", 200) + "]\nb = 1.5 # x.y.z\nc = 2.5\n",
	"dots in a string":        boundHead + "[tool]\na = \"" + strings.Repeat(".", 500) + "\" # " + strings.Repeat(".", 500) + "\n",
}

// nestingPixiRefuses are just past pixi's nesting limits.
var nestingPixiRefuses = map[string]string{
	"129 nested arrays":       boundHead + "[tool]\na = " + strings.Repeat("[", 129) + strings.Repeat("]", 129) + "\n",
	"64 nested inline tables": nestedValue("{a=", "}", 64),
	"a key of 129 parts":      boundHead + "[tool]\n" + dottedKey(129) + " = 1\n",
	"a header of 129 parts":   boundHead + "[tool." + dottedKey(128) + "]\n",
}

// TestManifestNestingBound checks that a manifest nested deeper than pixi
// reads is refused before it is decoded (the decoder recurses once per
// level and per key part: 131,000 of either take 128 MiB of stack), and
// that the deepest nesting pixi 0.82.1 and 0.86.0 read still parses.
func TestManifestNestingBound(t *testing.T) {
	for name, content := range nestingPixiReads {
		if _, err := ParseManifest(content); err != nil {
			t.Errorf("%s, which pixi reads: %v", name, err)
		}
	}
	for name, c := range map[string]struct{ content, says string }{
		"arrays":              {nestedValue("[", "]", MaxManifestNesting+1), "nested"},
		"inline tables":       {nestedValue("{a=", "}", MaxManifestNesting+1), "nested"},
		"unclosed":            {boundHead + "[tool]\na = " + strings.Repeat("[", 200000), "nested"},
		"dotted key":          {boundHead + "[tool]\n" + dottedKey(MaxManifestNesting+1) + " = 1\n", "dotted parts"},
		"deep dotted key":     {boundHead + "[tool]\n" + dottedKey(100000) + " = 1\n", "dotted parts"},
		"table header":        {boundHead + "[" + dottedKey(100000) + "]\n", "dotted parts"},
		"array header":        {boundHead + "[[" + dottedKey(100000) + "]]\n", "dotted parts"},
		"key in inline table": {boundHead + "[tool]\nx = {" + dottedKey(100000) + " = 1}\n", "dotted parts"},
	} {
		_, err := ParseManifest(c.content)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), c.says) || !strings.Contains(err.Error(), "MaxManifestNesting") {
			t.Errorf("%s: want ErrInvalid naming MaxManifestNesting, got %.200v", name, err)
		}
	}
}

func TestTOMLNesting(t *testing.T) {
	for content, want := range map[string][2]int{
		"a = 1\n":                                              {0, 0},
		"[t]\n[[u]]\na = [1, [2, {b = [3]}]]\n":                {4, 0},
		"a.b.c = 1.5\n[x.y]\nz = 2\n":                          {1, 3},
		"a = 1.5 # a.b.c.d.e\nb = 1\n":                         {0, 2},
		"a = \"[[[[...\"\nb = '{{{{....'\n":                    {0, 0},
		"\"a.b\".\"c\" = 1\n":                                  {0, 2},
		"a = \"\\\"[[\" # [[\nb = [\"]]\"]\n":                  {1, 0},
		"a = '''\n[[[\n'''\nb = \"\"\"\n\\\"\"\"[[[\n\"\"\"\n": {0, 0},
		"a = \"\"\"x\"\"\"\"\"\nb = [[1]]\n":                   {2, 0},
		"a = '''x'''''\nb = [[1]]\n":                           {2, 0},
		"# [[[[\n# {{{{\n":                                     {0, 0},
		"a = \"unterminated [[\nb = [[1]]\n":                   {2, 0},
		"a = ]]]] [\n":                                         {1, 0},
	} {
		if d, p := tomlNesting(content); d != want[0] || p != want[1] {
			t.Errorf("%q: got %d, %d; want %d, %d", content, d, p, want[0], want[1])
		}
	}
}
