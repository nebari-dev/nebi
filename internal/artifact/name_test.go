package artifact

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckProjectName(t *testing.T) {
	valid := []string{
		"a", "0", "demo", "my-analysis", "data.v2_final", "0abc", "a__b", "a--b", "a---b", "a.b.c", "x1_y2",
		strings.Repeat("a", MaxProjectNameLen),
	}
	invalid := []string{
		"", "MyEnv", "Demo", "my env", "-x", ".x", "_x", "a/b", `a\b`, "a:b", "ä", "x\n", " demo", "demo ",
		strings.Repeat("a", MaxProjectNameLen+1), "..", ".",
		// OCI separators: never at the ends, never next to each other,
		// and at most two underscores.
		"a-", "x_", "a.", "a..b", "a._b", "a-.b", "a_-b", "a___b", "a__", "__a",
	}
	for _, n := range valid {
		if err := CheckProjectName(n); err != nil {
			t.Errorf("%q should be valid: %v", n, err)
		}
	}
	for _, n := range invalid {
		if err := CheckProjectName(n); !errors.Is(err, ErrInvalidProjectName) {
			t.Errorf("%q: want ErrInvalidProjectName, got %v", n, err)
		}
	}
}

func TestCheckProjectNameMessage(t *testing.T) {
	err := CheckProjectName("Bad Name")
	want := `invalid project name: "Bad Name": use up to 63 lowercase letters and digits, separated by '.', '_', '__' or '-', starting and ending with a letter or digit`
	if err == nil || err.Error() != want {
		t.Fatalf("message:\n got %v\nwant %s", err, want)
	}
}
