package local

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nebari-dev/nebi/internal/artifact"
)

// TestNameFormat checks that CheckNameFormat applies artifact's rule and
// keeps both sentinels and the rule's message. The rule's table of names is
// tested in internal/artifact.
func TestNameFormat(t *testing.T) {
	for _, n := range []string{"demo", "data.v2_final", strings.Repeat("a", 63)} {
		if err := CheckNameFormat(n); err != nil {
			t.Errorf("%q should be valid: %v", n, err)
		}
	}
	for _, n := range []string{"", "Bad Name", "a..b", strings.Repeat("a", 64)} {
		err := CheckNameFormat(n)
		if !errors.Is(err, ErrInvalidName) || !errors.Is(err, artifact.ErrInvalidProjectName) {
			t.Errorf("%q: want ErrInvalidName and artifact.ErrInvalidProjectName, got %v", n, err)
			continue
		}
		if want := artifact.CheckProjectName(n).Error(); err.Error() != want {
			t.Errorf("%q: message %q, want the rule's %q", n, err, want)
		}
	}
}

func TestValidateProjectName(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	demo, _ := h.mustCreate(specRequest("demo"))

	if err := h.svc.ValidateProjectName(ctx, "demo", nil); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("demo vs existing demo: want ErrNameTaken, got %v", err)
	}
	if err := h.svc.ValidateProjectName(ctx, "demo", &demo.ID); err != nil {
		t.Fatalf("excluding the project's own ID: %v", err)
	}
	other := demo.ID
	other[0] ^= 0xff
	if err := h.svc.ValidateProjectName(ctx, "demo", &other); !errors.Is(err, ErrNameTaken) {
		t.Fatalf("excluding another ID: want ErrNameTaken, got %v", err)
	}
	if err := h.svc.ValidateProjectName(ctx, "demo-2", nil); err != nil {
		t.Fatalf("free name: %v", err)
	}
	if err := h.svc.ValidateProjectName(ctx, "Bad Name", nil); !errors.Is(err, ErrInvalidName) {
		t.Fatalf("want ErrInvalidName, got %v", err)
	}
}
