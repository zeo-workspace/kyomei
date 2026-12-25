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

	// Wait bounds how long Acquire waits for someone else's live lock. Zero
	// is Claude Code's own 9 s; a test sets less so a deadlock fails in
	// seconds instead of minutes.
	Wait time.Duration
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

// wakeGrace is how long a lock that looks abandoned is left to a kyomei that
// still runs. After a suspend every lock looks old, its holder may be in the
// middle of a renewal, and it refreshes the lock within touchEvery of waking.
// One that does not in this time is stuck, and its lock is taken as before.
const wakeGrace = touchEvery + time.Second

// staleLock is when a wait first saw a running kyomei's lock look abandoned.
// The time carries Go's monotonic clock, which stands still during a suspend.
type staleLock struct {
	touched, seen time.Time
}

// lockWait bounds the wait for one lock. Claude Code gives up after about
// 9 s per lock, so a longer wait would only mean holding the earlier locks
// while it is already retrying around us.
const lockWait = 9 * time.Second

func (l DirLock) wait() time.Duration {
	if l.Wait > 0 {
		return l.Wait
	}

	return lockWait
}

// Acquire takes the lock, removing it first when it is stale, and retries
// with 250-500 ms of jitter until the lock's wait or ctx ends.
func (l DirLock) Acquire(ctx context.Context) (*Held, error) {
	ctx, cancel := context.WithTimeout(ctx, l.wait())
	defer cancel()

	var stale staleLock
	for {
		held, err := l.try(&stale)
		if err != nil || held != nil {
			return held, err
		}
		if err := sleepJitter(ctx); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrLockTimeout, l.Path)
		}
	}
}

// try makes one attempt: the lock, or nil when someone else holds it live.
func (l DirLock) try(stale *staleLock) (*Held, error) {
	for {
		err := os.Mkdir(l.Path, 0o700)
		if err == nil {
			return startHolding(l.Path), nil
		}
		if !errors.Is(err, fs.ErrExist) {
			return nil, fmt.Errorf("platform: creating lock %s: %w", l.Path, err)
		}
		if !l.removeIfStale(stale) {
			return nil, nil
		}
	}
}

// sleepJitter waits 250-500 ms, or returns ctx's error first. The jitter only
// has to keep two waiters from retrying in step, so the clock's nanoseconds
// are enough; it is no secret.
func sleepJitter(ctx context.Context) error {
	wait := 250*time.Millisecond + time.Duration(time.Now().UnixNano()%int64(250*time.Millisecond))
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(wait):
		return nil
	}
}

func (l DirLock) removeIfStale(stale *staleLock) bool {
	info, err := os.Lstat(l.Path)
	if err != nil {
		// Gone between the mkdir and the stat: the holder released it.
		return errors.Is(err, fs.ErrNotExist)
	}
	if !abandonedByKyomei(l.Path, info) {
		if time.Since(info.ModTime()) <= l.Stale {
			return false
		}
		if heldByRunningKyomei(l.Path, info) {
			if stale.seen.IsZero() || !stale.touched.Equal(info.ModTime()) {
				*stale = staleLock{touched: info.ModTime(), seen: time.Now()}
			}
			if time.Since(stale.seen) < wakeGrace {
				return false
			}
		}
	}
	if os.Remove(l.Path) != nil {
		return false
	}
	// The owner file described the directory just removed; a new holder
	// writes its own.
	_ = removeOwner(l.Path)

	return true
}

func startHolding(path string) *Held {
	recordOwner(path)
	held := &Held{path: path, stop: make(chan struct{})}
	held.done.Go(func() {
		ticker := time.NewTicker(touchEvery)
		defer ticker.Stop()
		for {
			select {
			case <-held.stop:
				return
			case now := <-ticker.C:
				// The lock first, then its owner file: abandonedByKyomei
				// reads a lock newer than its owner file as someone else's.
				_ = touch(path, now)
				_ = touch(ownerPath(path), now)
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

	return removeOwner(h.path)
}

// ClaudeLocks is the set of three locks Claude Code takes around a credential
// write, in its order (I-3): .oauth_refresh.lock inside the config dir, the
// config dir's own "<dir>.lock" beside it, then .claude.json.lock.
//
// Deprecated: use ClaudeTarget.Locks, which places lock 3 beside the global
// config -- ~/.claude.json.lock on the host, which this function gets wrong.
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
//
// Locks 1 and 2 are taken as a pair the way Claude Code's CKi takes them: when
// lock 2 is held by someone else, lock 1 is released before waiting and the
// pair retried (briefing 13 §5.1). Holding lock 1 while waiting on lock 2
// deadlocks against a session that holds 2 and waits on 1.
//
// Under WithBriefLocks each wait is cut short.
func AcquireAll(ctx context.Context, locks []DirLock) (func() error, error) {
	locks = briefly(ctx, locks)
	held := make([]*Held, 0, len(locks))
	release := func() error {
		var errs []error
		for _, h := range slices.Backward(held) {
			errs = append(errs, h.Release())
		}
		held = held[:0]

		return errors.Join(errs...)
	}

	rest := locks
	if len(locks) >= 2 {
		pair, err := acquirePair(ctx, locks[0], locks[1])
		if err != nil {
			return nil, err
		}
		held = append(held, pair...)
		rest = locks[2:]
	}
	for _, lock := range rest {
		h, err := lock.Acquire(ctx)
		if err != nil {
			return nil, errors.Join(err, release())
		}
		held = append(held, h)
	}

	return release, nil
}

// acquirePair takes first then second, letting go of first whenever second is
// contended, until second's wait runs out.
func acquirePair(ctx context.Context, first, second DirLock) ([]*Held, error) {
	ctx, cancel := context.WithTimeout(ctx, second.wait())
	defer cancel()

	var stale staleLock
	for {
		h1, err := first.Acquire(ctx)
		if err != nil {
			return nil, err
		}
		// One jittered retry while holding first, as CKi does, then let go:
		// a session waiting on first gets its window during the sleep below.
		h2, err := second.try(&stale)
		if err == nil && h2 == nil && sleepJitter(ctx) == nil {
			h2, err = second.try(&stale)
		}
		if err != nil {
			return nil, errors.Join(err, h1.Release())
		}
		if h2 != nil {
			return []*Held{h1, h2}, nil
		}
		if err := h1.Release(); err != nil {
			return nil, err
		}
		if err := sleepJitter(ctx); err != nil {
			return nil, fmt.Errorf("%w: %s", ErrLockTimeout, second.Path)
		}
	}
}
