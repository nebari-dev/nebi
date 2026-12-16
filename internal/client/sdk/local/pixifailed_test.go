package local

import (
	"errors"
	"fmt"
	"strings"
	"testing"
)

// ranAndFailed stands for sdk/exec's CommandError of a pixi that ran and
// exited with an error.
type ranAndFailed struct{ ran bool }

func (e ranAndFailed) Error() string    { return "No candidates were found for foo (exit status 1)" }
func (e ranAndFailed) PixiFailed() bool { return e.ran }

// TestPixiFailed: a step whose pixi ran and failed wraps the step's
// sentinel, which gives a failed job its code; an error from a pixi that
// did not start, or that is not pixi's, keeps the step's label only.
func TestPixiFailed(t *testing.T) {
	err := pixiFailed(fmt.Errorf("wrapped: %w", ranAndFailed{ran: true}), ErrInstallFailed, "pixi install")
	if !errors.Is(err, ErrInstallFailed) || !strings.Contains(err.Error(), "No candidates were found for foo") {
		t.Errorf("a pixi that failed: %v", err)
	}
	for _, cause := range []error{ranAndFailed{ran: false}, errors.New("exec: \"pixi\": executable file not found in $PATH")} {
		err := pixiFailed(cause, ErrLockFailed, "pixi lock")
		if errors.Is(err, ErrLockFailed) || !strings.HasPrefix(err.Error(), "pixi lock: ") {
			t.Errorf("not a pixi failure %v: got %v", cause, err)
		}
	}
}
