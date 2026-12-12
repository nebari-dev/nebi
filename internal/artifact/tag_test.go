package artifact

import (
	"errors"
	"strings"
	"testing"
)

func TestCheckTagName(t *testing.T) {
	valid := []string{
		"v1", "stable", "Prod", "_x", "a.b-c_d", "0", "latest2", "my-latest", "sha", "shax-1",
		strings.Repeat("a", 128),
		// 63 and 65 hex digits are not a version ID.
		strings.Repeat("a", 63), strings.Repeat("a", 65),
	}
	invalid := []string{
		"", ".x", "-x", "a b", "a/b", "a:b", "ä", "x\n",
		strings.Repeat("a", 129),
		"latest", "Latest", "LATEST",
		"sha-1", "SHA-abc", "sha-",
		strings.Repeat("ab", 32), strings.Repeat("AB", 32),
	}
	for _, n := range valid {
		if err := CheckTagName(n); err != nil {
			t.Errorf("%q should be valid: %v", n, err)
		}
	}
	for _, n := range invalid {
		if err := CheckTagName(n); !errors.Is(err, ErrInvalidTagName) {
			t.Errorf("%q: want ErrInvalidTagName, got %v", n, err)
		}
	}
}

func TestCheckTagNameMessage(t *testing.T) {
	for name, want := range map[string]string{
		"a b":    `invalid tag: "a b": use up to 128 letters, digits, '_', '.' and '-', not starting with '.' or '-'`,
		"Latest": `invalid tag: "Latest" is reserved: it always names the latest version`,
		"sha-1":  `invalid tag: "sha-1": the "sha-" prefix is reserved for content-hash tags`,
	} {
		if err := CheckTagName(name); err == nil || err.Error() != want {
			t.Errorf("%q:\n got %v\nwant %s", name, err, want)
		}
	}
}
