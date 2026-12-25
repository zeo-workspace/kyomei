package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// A kyomei killed inside its locks (Zeo drops a launch and kills the child,
// 2026-12-03) left Claude Code's lock directories behind, fresh enough to block
// every delivery for the 60 s of their staleness. The owner file beside a lock
// lets the next kyomei see the holder is gone and take the lock at once.

func shortWaitLock(path string) DirLock {
	return DirLock{Path: path, Stale: time.Minute, Wait: 700 * time.Millisecond}
}

// writeOwnerFor records owner as the holder of the lock at path, the way a
// held lock does, and returns the record written.
func writeOwnerFor(t *testing.T, path string, owner lockOwner) {
	t.Helper()
	if err := writeOwner(path, owner); err != nil {
		t.Fatal(err)
	}
}

func freshLockDir(t *testing.T) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "claude.lock")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}

	return path
}

func TestAHeldLockNamesItsOwnerAndReleaseRemovesIt(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	held, err := shortWaitLock(path).Acquire(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	owner, err := readOwner(path)
	if err != nil {
		t.Fatalf("no owner file beside a held lock: %v", err)
	}
	if owner.PID != os.Getpid() {
		t.Errorf("owner pid = %d, want %d", owner.PID, os.Getpid())
	}
	if err := held.Release(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(ownerPath(path)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the owner file outlived the lock: %v", err)
	}
}

func TestALockWhoseKyomeiDiedIsTakenAtOnce(t *testing.T) {
	path := freshLockDir(t)
	owner, err := ownerOfLock(path, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	owner.Start++ // the same pid, another process: the holder is gone
	writeOwnerFor(t, path, owner)

	held, err := shortWaitLock(path).Acquire(context.Background())
	if err != nil {
		t.Fatalf("a lock whose holder died was not taken: %v", err)
	}
	_ = held.Release()
}

func TestALockWhoseKyomeiLivesIsKept(t *testing.T) {
	path := freshLockDir(t)
	owner, err := ownerOfLock(path, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	writeOwnerFor(t, path, owner)

	_, err = shortWaitLock(path).Acquire(context.Background())
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout for a live holder", err)
	}
}

// After a suspend every lock looks old, also one whose kyomei is in the middle
// of a renewal: it is given the time to show that it is there.
func TestALockOfAKyomeiThatJustWokeIsKept(t *testing.T) {
	path := freshLockDir(t)
	owner, err := ownerOfLock(path, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	writeOwnerFor(t, path, owner)
	asleep := time.Now().Add(-time.Hour)
	for _, p := range []string{path, ownerPath(path)} {
		if err := os.Chtimes(p, asleep, asleep); err != nil {
			t.Fatal(err)
		}
	}

	_, err = shortWaitLock(path).Acquire(context.Background())
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout: the lock of a running kyomei was taken", err)
	}
}

// One that runs and never refreshes its lock is stuck. It blocks nobody for
// longer than the time a woken one needs.
func TestALockOfAStuckKyomeiIsStillTaken(t *testing.T) {
	t.Parallel()
	path := freshLockDir(t)
	owner, err := ownerOfLock(path, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	writeOwnerFor(t, path, owner)
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(path, old, old); err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	held, err := DirLock{Path: path, Stale: time.Minute}.Acquire(context.Background())
	if err != nil {
		t.Fatalf("a stuck kyomei's lock was never taken: %v", err)
	}
	_ = held.Release()
	if waited := time.Since(start); waited < wakeGrace {
		t.Errorf("taken after %s, before a woken kyomei would have refreshed it", waited)
	}
}

func TestAnOwnerFileOfAnEarlierLockIsIgnored(t *testing.T) {
	path := freshLockDir(t)
	owner, err := ownerOfLock(path, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	owner.Start++
	owner.Inode++ // recorded for a lock directory that is no longer this one
	writeOwnerFor(t, path, owner)

	_, err = shortWaitLock(path).Acquire(context.Background())
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout: someone else's lock was taken", err)
	}
}

func TestALockTouchedAfterItsOwnerDiedIsKept(t *testing.T) {
	path := freshLockDir(t)
	owner, err := ownerOfLock(path, os.Getpid())
	if err != nil {
		t.Fatal(err)
	}
	owner.Start++
	writeOwnerFor(t, path, owner)
	// The owner file was last refreshed a while ago; the lock was refreshed
	// since, so someone alive keeps it.
	old := time.Now().Add(-20 * time.Second)
	if err := os.Chtimes(ownerPath(path), old, old); err != nil {
		t.Fatal(err)
	}

	_, err = shortWaitLock(path).Acquire(context.Background())
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout for a lock refreshed after its owner died", err)
	}
}

func TestWriteFileAtomicSweepsTemporaryFilesAKilledWriterLeft(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, ".claude.json")
	old := filepath.Join(dir, "..claude.json.kyomei-111")
	fresh := filepath.Join(dir, "..claude.json.kyomei-222")
	for _, name := range []string{old, fresh} {
		if err := os.WriteFile(name, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	past := time.Now().Add(-2 * time.Minute)
	_ = os.Chtimes(old, past, past)

	if err := WriteFileAtomic(path, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(old); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a temporary file two minutes old was left: %v", err)
	}
	if _, err := os.Lstat(fresh); err != nil {
		t.Errorf("a temporary file another writer may still own was removed: %v", err)
	}
}
