//go:build unix

package platform

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// alternate keeps replacing path, by rename, with a regular file and with a
// link to target, until the returned stop is called.
func alternate(t *testing.T, path, target string) (stop func()) {
	t.Helper()
	done, finished := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(finished)
		next := path + ".next"
		for {
			select {
			case <-done:
				return
			default:
			}
			_ = os.WriteFile(next, []byte(`{"own":true}`), 0o600)
			_ = os.Rename(next, path)
			_ = os.Symlink(target, next)
			_ = os.Rename(next, path)
		}
	}()

	return func() {
		close(done)
		<-finished
	}
}

const settleFor = 700 * time.Millisecond

func TestReadFileIfRegularReadsOnlyTheNamedFile(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "other.json")
	if err := os.WriteFile(elsewhere, []byte(`{"other":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "doc.json")
	stop := alternate(t, path, elsewhere)
	defer stop()

	for end := time.Now().Add(settleFor); time.Now().Before(end); {
		raw, err := ReadFileIfRegular(path)
		if err != nil && !errors.Is(err, ErrNotRegularFile) {
			t.Fatal(err)
		}
		if bytes.Contains(raw, []byte("other")) {
			t.Fatal("read a file other than the one named")
		}
	}
}

func TestWriteOwnerLeavesOtherFilesAlone(t *testing.T) {
	elsewhere := filepath.Join(t.TempDir(), "other.json")
	want := []byte(`{"other":true}`)
	if err := os.WriteFile(elsewhere, want, 0o600); err != nil {
		t.Fatal(err)
	}
	lock := filepath.Join(t.TempDir(), "x.lock")
	stop := alternate(t, ownerPath(lock), elsewhere)
	defer stop()

	for end := time.Now().Add(settleFor); time.Now().Before(end); {
		_ = writeOwner(lock, lockOwner{PID: 1})
		if got, err := os.ReadFile(elsewhere); err != nil || !bytes.Equal(got, want) {
			t.Fatalf("another file was written: %q, %v", got, err)
		}
	}
}

// The same two calls with the link already in place when the file is opened,
// so the answer does not depend on timing.
func TestOpeningALinkIsRefused(t *testing.T) {
	dir := t.TempDir()
	elsewhere, link := filepath.Join(dir, "other.json"), filepath.Join(dir, "link")
	if err := os.WriteFile(elsewhere, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	if _, err := readRegular(link, maxFileSize); !errors.Is(err, ErrNotRegularFile) {
		t.Errorf("readRegular err = %v, want ErrNotRegularFile", err)
	}
	if err := createExclusive(link, []byte("x"), 0o600); !errors.Is(err, os.ErrExist) {
		t.Errorf("createExclusive err = %v, want ErrExist", err)
	}
	if got, _ := os.ReadFile(elsewhere); string(got) != "{}" {
		t.Errorf("the link's target holds %q", got)
	}
}

func TestReadRegularDoesNotWaitOnAPipe(t *testing.T) {
	pipe := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(pipe, 0o600); err != nil {
		t.Fatal(err)
	}
	answered := make(chan error, 1)
	go func() {
		_, err := readRegular(pipe, maxFileSize)
		answered <- err
	}()
	select {
	case err := <-answered:
		if !errors.Is(err, ErrNotRegularFile) {
			t.Errorf("err = %v, want ErrNotRegularFile", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the read waits for a writer")
	}
}

func TestReadRegularHasASizeLimit(t *testing.T) {
	path := filepath.Join(t.TempDir(), "doc")
	if err := os.WriteFile(path, []byte("12345"), 0o600); err != nil {
		t.Fatal(err)
	}
	if raw, err := readRegular(path, 5); err != nil || string(raw) != "12345" {
		t.Errorf("at the limit: %q, %v", raw, err)
	}
	if _, err := readRegular(path, 4); !errors.Is(err, ErrFileTooLarge) {
		t.Errorf("over the limit: %v, want ErrFileTooLarge", err)
	}
}

func TestTouchChangesTheNamedEntryOnly(t *testing.T) {
	dir := t.TempDir()
	elsewhere, link := filepath.Join(dir, "other"), filepath.Join(dir, "x.lock")
	if err := os.WriteFile(elsewhere, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	if err := os.Chtimes(elsewhere, old, old); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, link); err != nil {
		t.Fatal(err)
	}
	_ = touch(link, time.Now())
	if info, err := os.Stat(elsewhere); err != nil || !info.ModTime().Equal(old) {
		t.Errorf("the link's target was touched: %v, %v", info.ModTime(), err)
	}

	lock := filepath.Join(dir, "real.lock")
	if err := os.Mkdir(lock, 0o700); err != nil {
		t.Fatal(err)
	}
	now := time.Now().Add(time.Minute)
	if err := touch(lock, now); err != nil {
		t.Fatal(err)
	}
	if info, _ := os.Stat(lock); info.ModTime().Sub(now).Abs() > time.Second {
		t.Errorf("a held lock was not refreshed: %v, want %v", info.ModTime(), now)
	}
}

// A lock's age is its own entry's, not that of a file a link names.
func TestALinkInALocksPlaceIsJudgedByItsOwnAge(t *testing.T) {
	dir := t.TempDir()
	old := filepath.Join(dir, "old")
	if err := os.Mkdir(old, 0o700); err != nil {
		t.Fatal(err)
	}
	past := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old, past, past); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "x.lock")
	if err := os.Symlink(old, path); err != nil {
		t.Fatal(err)
	}
	if _, err := shortWaitLock(path).Acquire(context.Background()); !errors.Is(err, ErrLockTimeout) {
		t.Errorf("err = %v, want ErrLockTimeout", err)
	}
}
