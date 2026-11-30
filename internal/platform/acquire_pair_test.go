package platform

// Story 003, task 1.3 -- release lock 1 on contention of lock 2 (R2.3, R2.2),
// and DirLock.Wait (task 1.1's ToDo: the harness shortens the wait without
// changing AcquireAll's signature).
//
// Claude Code's CKi, finding the legacy lock 2 held, releases lock 1 and
// retries the pair (briefing 13 §5.1). Holding 1 while waiting on 2 deadlocks
// against a session that holds 2 and waits on 1.

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// pairLocks are Claude Code's three locks for a CLAUDE_CONFIG_DIR-shaped dir,
// written out literally so this test does not depend on the resolver.
func pairLocks(t *testing.T, wait time.Duration) (string, []DirLock) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "claude")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}

	return dir, []DirLock{
		{Path: filepath.Join(dir, ".oauth_refresh.lock"), Stale: 60 * time.Second, Wait: wait},
		{Path: dir + ".lock", Stale: 60 * time.Second, Wait: wait},
		{Path: filepath.Join(dir, ".claude.json.lock"), Stale: 10 * time.Second, Wait: wait},
	}
}

func lockExists(path string) bool {
	info, err := os.Stat(path)

	return err == nil && info.IsDir()
}

type acquireResult struct {
	release func() error
	err     error
}

// The deadlock this rule exists for: a live session holds lock 2 and wants
// lock 1, which kyomei took first. Kyomei must let go of lock 1 while it waits,
// so the session can finish and release both.
func TestAcquireAllReleasesLockOneSoASessionWaitingOnItProceeds(t *testing.T) {
	_, locks := pairLocks(t, 0)
	if err := os.Mkdir(locks[1].Path, 0o700); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	done := make(chan acquireResult, 1)
	go func() {
		release, err := AcquireAll(ctx, locks)
		done <- acquireResult{release, err}
	}()

	tookLockOne := false
	for deadline := time.Now().Add(2 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if lockExists(locks[0].Path) {
			tookLockOne = true

			break
		}
	}
	if !tookLockOne {
		_ = os.Remove(locks[1].Path)
		<-done
		t.Fatal("AcquireAll never took lock 1, so the contention on lock 2 was never reached")
	}

	// The session now asks for lock 1, the way Claude Code does: mkdir, retry.
	sessionGotLockOne := false
	for deadline := time.Now().Add(2500 * time.Millisecond); time.Now().Before(deadline); time.Sleep(20 * time.Millisecond) {
		if os.Mkdir(locks[0].Path, 0o700) == nil {
			sessionGotLockOne = true

			break
		}
	}

	// The session releases in reverse, whatever happened, so kyomei can finish.
	_ = os.Remove(locks[1].Path)
	if sessionGotLockOne {
		_ = os.Remove(locks[0].Path)
	}
	result := <-done

	if !sessionGotLockOne {
		t.Errorf("a session holding lock 2 could not take lock 1 within 2.5 s: AcquireAll held lock 1 " +
			"while waiting on lock 2, which is the deadlock briefing 13 §5.1 describes")
	}
	if result.err != nil {
		t.Fatalf("AcquireAll did not finish once the session released both locks: %v", result.err)
	}
	for i, l := range locks {
		if !lockExists(l.Path) {
			t.Errorf("lock %d (%s) is not held after AcquireAll returned", i+1, l.Path)
		}
	}
	if err := result.release(); err != nil {
		t.Fatal(err)
	}
	for i, l := range locks {
		if lockExists(l.Path) {
			t.Errorf("lock %d (%s) still exists after release", i+1, l.Path)
		}
	}
}

// R2.4 at this layer: a lock 2 that never frees ends in ErrLockTimeout within
// the per-lock wait, with lock 1 released and the other holder's lock 2 intact.
func TestAcquireAllTimesOutOnAContendedSecondLockWithinItsWait(t *testing.T) {
	_, locks := pairLocks(t, 800*time.Millisecond)
	if err := os.Mkdir(locks[1].Path, 0o700); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err := AcquireAll(context.Background(), locks)
	elapsed := time.Since(start)

	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout", err)
	}
	if elapsed > 4*time.Second {
		t.Errorf("AcquireAll gave up after %s; with an 800 ms Wait per lock it must give up within a few "+
			"seconds, not the 9 s default", elapsed.Round(time.Millisecond))
	}
	if lockExists(locks[0].Path) {
		t.Error("lock 1 was left held after the timeout")
	}
	if !lockExists(locks[1].Path) {
		t.Error("the other holder's lock 2 was removed")
	}
	if lockExists(locks[2].Path) {
		t.Error("lock 3 was taken although lock 2 never was")
	}
}

// DirLock.Wait: zero means the 9 s default, anything else bounds the wait.
func TestAcquireAllHonoursEachLocksWait(t *testing.T) {
	path := filepath.Join(t.TempDir(), "held.lock")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	_, err := AcquireAll(context.Background(), []DirLock{{Path: path, Stale: 60 * time.Second, Wait: 300 * time.Millisecond}})
	elapsed := time.Since(start)

	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout", err)
	}
	if elapsed > 2*time.Second {
		t.Errorf("a lock with a 300 ms Wait was waited on for %s", elapsed.Round(time.Millisecond))
	}
	if !lockExists(path) {
		t.Error("someone else's live lock was removed")
	}
}
