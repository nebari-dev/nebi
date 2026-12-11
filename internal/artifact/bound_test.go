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

// TestManifestNestingBound checks that a manifest nested deeper than pixi
// reads is refused before it is decoded (the decoder recurses once per
// level: 200000 levels take hundreds of MiB of stack), and that the
// deepest nesting pixi reads still parses.
func TestManifestNestingBound(t *testing.T) {
	nested := func(open, close string, n int) string {
		return boundHead + "[tool]\na = " + strings.Repeat(open, n) + "1" + strings.Repeat(close, n) + "\n"
	}
	if _, err := ParseManifest(nested("[", "]", maxManifestNesting)); err != nil {
		t.Fatalf("%d nested arrays, which pixi 0.82.1 and 0.86.0 read: %v", maxManifestNesting, err)
	}
	for name, content := range map[string]string{
		"arrays":        nested("[", "]", maxManifestNesting+1),
		"inline tables": nested("{a=", "}", maxManifestNesting+1),
		"unclosed":      boundHead + "[tool]\na = " + strings.Repeat("[", 200000),
	} {
		_, err := ParseManifest(content)
		if !errors.Is(err, ErrInvalid) || !strings.Contains(err.Error(), "nested") {
			t.Errorf("%s: want ErrInvalid for the nesting, got %v", name, err)
		}
	}
}

func TestTOMLNesting(t *testing.T) {
	for content, want := range map[string]int{
		"a = 1\n":                                              0,
		"[t]\n[[u]]\na = [1, [2, {b = [3]}]]\n":                4,
		"a = \"[[[[\"\nb = '{{{{'\n":                           0,
		"a = \"\\\"[[\" # [[\nb = [\"]]\"]\n":                  1,
		"a = '''\n[[[\n'''\nb = \"\"\"\n\\\"\"\"[[[\n\"\"\"\n": 0,
		"a = \"\"\"x\"\"\"\"\"\nb = [[1]]\n":                   2,
		"a = '''x'''''\nb = [[1]]\n":                           2,
		"# [[[[\n# {{{{\n":                                     0,
		"a = \"unterminated [[\nb = [[1]]\n":                   2,
		"a = ]]]] [\n":                                         1,
	} {
		if got := tomlNesting(content); got != want {
			t.Errorf("%q: got %d, want %d", content, got, want)
		}
	}
}
