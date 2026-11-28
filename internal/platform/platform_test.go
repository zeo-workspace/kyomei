package platform

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestWriteFileAtomicReplacesAndKeepsTheMode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "f.json")
	if err := WriteFileAtomic(path, []byte("one"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(path, []byte("two"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(path)
	info, _ := os.Stat(path)
	if string(got) != "two" || info.Mode().Perm() != 0o600 {
		t.Errorf("content %q mode %o", got, info.Mode().Perm())
	}
	leftovers, _ := filepath.Glob(filepath.Join(filepath.Dir(path), ".f.json.kyomei-*"))
	if len(leftovers) != 0 {
		t.Errorf("temporary files left behind: %v", leftovers)
	}
}

func TestWriteFileAtomicRefusesASymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "real")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if err := WriteFileAtomic(link, []byte("x"), 0o600); !errors.Is(err, ErrNotRegularFile) {
		t.Fatalf("err = %v, want ErrNotRegularFile", err)
	}
	if got, _ := os.ReadFile(target); string(got) != "keep" {
		t.Errorf("the symlink's target was written: %q", got)
	}
}

func TestEnsurePrivateDirRefusesASymlinkedDir(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "real")
	_ = os.Mkdir(real, 0o700)
	link := filepath.Join(dir, "link")
	_ = os.Symlink(real, link)
	if err := EnsurePrivateDir(link); err == nil {
		t.Error("a symlinked directory was accepted")
	}
	fresh := filepath.Join(dir, "a", "b")
	if err := EnsurePrivateDir(fresh); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(fresh); info.Mode().Perm() != 0o700 {
		t.Errorf("mode %o, want 0700", info.Mode().Perm())
	}
}

func TestClaudeLocksAreClaudeCodesOrder(t *testing.T) {
	locks := ClaudeLocks("/x/claude/")
	want := []string{"/x/claude/.oauth_refresh.lock", "/x/claude.lock", "/x/claude/.claude.json.lock"}
	for i, l := range locks {
		if l.Path != want[i] {
			t.Errorf("lock %d = %s, want %s", i, l.Path, want[i])
		}
	}
}

func TestAcquireAllTakesAndReleasesInOrder(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "claude")
	_ = os.Mkdir(dir, 0o700)
	release, err := AcquireAll(context.Background(), ClaudeLocks(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range ClaudeLocks(dir) {
		if info, err := os.Stat(l.Path); err != nil || !info.IsDir() {
			t.Errorf("%s not held as a directory: %v", l.Path, err)
		}
	}
	if err := release(); err != nil {
		t.Fatal(err)
	}
	for _, l := range ClaudeLocks(dir) {
		if _, err := os.Stat(l.Path); !os.IsNotExist(err) {
			t.Errorf("%s still exists after release", l.Path)
		}
	}
}

func TestAHeldLockTimesOutAsBlocked(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "claude")
	_ = os.Mkdir(dir, 0o700)
	locks := ClaudeLocks(dir)
	// Someone else -- Claude Code -- holds the middle lock and keeps it fresh.
	if err := os.Mkdir(locks[1].Path, 0o700); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 700*time.Millisecond)
	defer cancel()
	_, err := AcquireAll(ctx, locks)
	if !errors.Is(err, ErrLockTimeout) {
		t.Fatalf("err = %v, want ErrLockTimeout", err)
	}
	if _, err := os.Stat(locks[0].Path); !os.IsNotExist(err) {
		t.Error("the first lock was not released after the second timed out")
	}
	if _, err := os.Stat(locks[1].Path); err != nil {
		t.Error("someone else's live lock was removed")
	}
}

func TestAStaleLockIsTakenOver(t *testing.T) {
	path := filepath.Join(t.TempDir(), "x.lock")
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Minute)
	_ = os.Chtimes(path, old, old)
	held, err := DirLock{Path: path, Stale: 10 * time.Second}.Acquire(context.Background())
	if err != nil {
		t.Fatalf("a stale lock was not taken over: %v", err)
	}
	_ = held.Release()
}

func TestDefaultPathsKeepTheKeyApartFromTheVault(t *testing.T) {
	env := map[string]string{}
	paths, err := DefaultPaths(func(k string) string { return env[k] }, "/home/u")
	if err != nil {
		t.Fatal(err)
	}
	if paths.VaultFile != "/home/u/.local/share/kyomei/vault.json" || paths.KeyFile != "/home/u/.config/kyomei/vault.key" {
		t.Errorf("paths = %+v", paths)
	}
	if filepath.Dir(paths.VaultFile) == filepath.Dir(paths.KeyFile) {
		t.Error("key and vault share a directory")
	}
}
