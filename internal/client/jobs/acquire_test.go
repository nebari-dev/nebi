package jobs

import (
	"context"
	"errors"
	"fmt"
	"time"
)

// lockPollInterval is how often AcquireOwner retries a held lock.
const lockPollInterval = 50 * time.Millisecond

// AcquireOwner takes the owner lock for dir, waiting until it is free or ctx
// ends. On ctx ending it returns an error that wraps ctx.Err(). A relative
// dir is resolved once, before waiting, so a change of working directory
// while it waits does not make it lock a different directory. Only tests
// wait for the lock: every nebi process tries it once.
func AcquireOwner(ctx context.Context, dir string) (*Owner, error) {
	dir, err := resolveOwnerDir(dir)
	if err != nil {
		return nil, err
	}
	t := time.NewTicker(lockPollInterval)
	defer t.Stop()
	for {
		if err := ctx.Err(); err != nil {
			return nil, fmt.Errorf("waiting for job runner owner lock: %w", err)
		}
		o, err := TryAcquireOwner(dir)
		if !errors.Is(err, ErrOwnerLockHeld) {
			return o, err
		}
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("waiting for job runner owner lock: %w", ctx.Err())
		case <-t.C:
		}
	}
}
