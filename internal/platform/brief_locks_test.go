package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// holdForever takes a lock the way a program that never lets go would: its
// mtime is kept ahead, so it never reads as abandoned.
func holdForever(t *testing.T, path string) {
	t.Helper()
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	ahead := time.Now().Add(time.Hour)
	if err := os.Chtimes(path, ahead, ahead); err != nil {
		t.Fatal(err)
	}
}

func TestBriefLocksGiveUpWithinASecondOrSoOnEachLock(t *testing.T) {
	t.Parallel()
	for i, name := range []string{"first", "second", "third"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			target := ClaudeTarget{ConfigDir: filepath.Join(t.TempDir(), "claude")}
			if err := os.MkdirAll(target.ConfigDir, 0o700); err != nil {
				t.Fatal(err)
			}
			target.GlobalConfig = filepath.Join(target.ConfigDir, ".claude.json")
			locks := target.Locks()
			holdForever(t, locks[i].Path)

			start := time.Now()
			_, err := AcquireAll(WithBriefLocks(context.Background()), locks)
			if !errors.Is(err, ErrLockTimeout) {
				t.Fatalf("err = %v, want ErrLockTimeout", err)
			}
			if waited := time.Since(start); waited > 3*time.Second {
				t.Errorf("gave up after %s, want about a second", waited)
			}
			for j, l := range locks {
				if _, err := os.Stat(l.Path); j != i && !os.IsNotExist(err) {
					t.Errorf("lock %d left behind", j)
				}
			}
		})
	}
}

func TestBriefLocksStillTakeALockThatIsLetGoInTime(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	locks := []DirLock{{Path: filepath.Join(dir, "a"), Stale: time.Minute}, {Path: filepath.Join(dir, "b"), Stale: time.Minute}}
	holdForever(t, locks[0].Path)
	time.AfterFunc(200*time.Millisecond, func() { _ = os.Remove(locks[0].Path) })
	release, err := AcquireAll(WithBriefLocks(context.Background()), locks)
	if err != nil {
		t.Fatal(err)
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
}

func TestOnlyAMarkedContextShortensTheWait(t *testing.T) {
	t.Parallel()
	locks := []DirLock{{}, {Wait: 100 * time.Millisecond}}
	if got := briefly(context.Background(), locks); got[0].wait() != lockWait {
		t.Errorf("an unmarked context waits %s, want %s", got[0].wait(), lockWait)
	}
	got := briefly(WithBriefLocks(context.Background()), locks)
	if got[0].wait() != briefLockWait || got[1].wait() != 100*time.Millisecond {
		t.Errorf("waits = %s, %s", got[0].wait(), got[1].wait())
	}
	if locks[0].Wait != 0 {
		t.Error("the caller's locks were changed")
	}
}
