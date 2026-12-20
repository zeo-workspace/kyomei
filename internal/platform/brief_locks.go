package platform

import (
	"context"
	"time"
)

// briefLockWait is how long a pass over many folders waits for one folder's
// locks: enough for two retries of sleepJitter, so a write in progress is
// waited out, while a lock nobody lets go of costs a second and not nine.
const briefLockWait = time.Second

type briefLocksKey struct{}

// WithBriefLocks marks ctx as a pass over many folders: AcquireAll gives up on
// a folder whose locks stay held after briefLockWait, and the pass goes on to
// the next one. It does not touch locks taken with Acquire -- the vault's, the
// policy file's -- which every writer of them releases promptly.
func WithBriefLocks(ctx context.Context) context.Context {
	return context.WithValue(ctx, briefLocksKey{}, true)
}

// briefly returns locks with each wait cut to briefLockWait when ctx asks for
// it. The caller's slice is left as it is.
func briefly(ctx context.Context, locks []DirLock) []DirLock {
	if brief, _ := ctx.Value(briefLocksKey{}).(bool); !brief {
		return locks
	}
	cut := make([]DirLock, len(locks))
	for i, l := range locks {
		l.Wait = min(l.wait(), briefLockWait)
		cut[i] = l
	}

	return cut
}
