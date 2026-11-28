package platform

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

// ErrLockTimeout reports a lock that stayed held by someone else past the
// wait. The CLI maps it to exit 3, "blocked" (ROADMAP 0.4.2): a stuck lock is
// neither a failure of ours nor "nothing to do".
var ErrLockTimeout = errors.New("platform: timed out waiting for a lock")

// DirLock is one lock in Claude Code's own format: a DIRECTORY created with
// mkdir, kept fresh by touching its mtime, and judged stale by that mtime
// (proper-lockfile; measured in briefing 13 §5.1). A flock(2) would be
// invisible to Claude Code, which never calls flock -- the two would each
// believe they held the file.
type DirLock struct {
	Path string

	// Stale is the age past which a lock nobody refreshes is taken as
	// abandoned: 60 s for the two outer locks, 10 s for .claude.json's.
	Stale time.Duration
}

// Held is a lock this process owns until Release.
type Held struct {
	path string
	stop chan struct{}
	done sync.WaitGroup
}

// touchEvery is how often a held lock's mtime is refreshed. Claude Code
// refreshes every 5 s against a 10 s staleness; refreshing at the same pace
// keeps the shortest lock (10 s) from ever looking abandoned to it.
const touchEvery = 5 * time.Second

// lockWait bounds the wait for one lock. Claude Code gives up after about
// 9 s per lock, so a longer wait would only mean holding the earlier locks
// while it is already retrying around us.
const lockWait = 9 * time.Second

// Acquire takes the lock, removing it first when it is stale, and retries
// with 250-500 ms of jitter until lockWait or ctx ends.
func (l DirLock) Acquire(ctx context.Context) (*Held, error) {
	ctx, cancel := context.WithTimeout(ctx, lockWait)
	defer cancel()

	for {
		err := os.Mkdir(l.Path, 0o700)
		if err == nil {
			return startHolding(l.Path), nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("platform: creating lock %s: %w", l.Path, err)
		}
		if l.removeIfStale() {
			continue
		}

		// The jitter only has to keep two waiters from retrying in step, so
		// the clock's nanoseconds are enough; it is no secret.
		wait := 250*time.Millisecond + time.Duration(time.Now().UnixNano()%int64(250*time.Millisecond))
		select {
		case <-ctx.Done():
			return nil, fmt.Errorf("%w: %s", ErrLockTimeout, l.Path)
		case <-time.After(wait):
		}
	}
}

func (l DirLock) removeIfStale() bool {
	info, err := os.Stat(l.Path)
	if err != nil {
		// Gone between the mkdir and the stat: the holder released it.
		return errors.Is(err, fs.ErrNotExist)
	}
	if time.Since(info.ModTime()) <= l.Stale {
		return false
	}

	return os.Remove(l.Path) == nil
}

func startHolding(path string) *Held {
	held := &Held{path: path, stop: make(chan struct{})}
	held.done.Go(func() {
		ticker := time.NewTicker(touchEvery)
		defer ticker.Stop()
		for {
			select {
			case <-held.stop:
				return
			case now := <-ticker.C:
				_ = os.Chtimes(path, now, now)
			}
		}
	})

	return held
}

// Release stops refreshing the lock and removes it.
func (h *Held) Release() error {
	if h == nil {
		return nil
	}
	close(h.stop)
	h.done.Wait()
	if err := os.Remove(h.path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("platform: releasing lock %s: %w", h.path, err)
	}

	return nil
}

// ClaudeLocks is the set of three locks Claude Code takes around a credential
// write, in its order (I-3): .oauth_refresh.lock inside the config dir, the
// config dir's own "<dir>.lock" beside it, then .claude.json.lock.
func ClaudeLocks(configDir string) []DirLock {
	clean := filepath.Clean(configDir)

	return []DirLock{
		{Path: filepath.Join(clean, ".oauth_refresh.lock"), Stale: 60 * time.Second},
		{Path: clean + ".lock", Stale: 60 * time.Second},
		{Path: filepath.Join(clean, ".claude.json.lock"), Stale: 10 * time.Second},
	}
}

// AcquireAll takes locks in order and returns a release that frees them in
// reverse. On a failure the locks already taken are released before returning.
func AcquireAll(ctx context.Context, locks []DirLock) (func() error, error) {
	held := make([]*Held, 0, len(locks))
	release := func() error {
		var errs []error
		for _, h := range slices.Backward(held) {
			errs = append(errs, h.Release())
		}

		return errors.Join(errs...)
	}

	for _, lock := range locks {
		h, err := lock.Acquire(ctx)
		if err != nil {
			return nil, errors.Join(err, release())
		}
		held = append(held, h)
	}

	return release, nil
}
