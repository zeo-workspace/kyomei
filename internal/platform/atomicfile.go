package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"
)

// ErrNotRegularFile reports a write target that exists and is not a regular
// file: a symlink, a directory, a FIFO. I-7 -- a symlinked credential file is
// the setup that destroys a target (ROADMAP 0.2.2), so the writer refuses it
// rather than follow it.
var ErrNotRegularFile = errors.New("platform: the target exists and is not a regular file")

// WriteFileAtomic replaces path with data so that a reader sees either the old
// file or the new one, never a truncated mix (I-5): a temporary file in the
// same directory -- a rename across directories is not atomic -- then fsync,
// rename, and an fsync of the directory so the rename itself survives a crash.
func WriteFileAtomic(path string, data []byte, perm fs.FileMode) error {
	if err := RequireRegularOrAbsent(path); err != nil {
		return err
	}

	dir := filepath.Dir(path)
	sweepTemporaries(dir, filepath.Base(path))
	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".kyomei-*")
	if err != nil {
		return fmt.Errorf("platform: creating a temporary file beside %s: %w", path, err)
	}
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = tmp.Close()
			_ = os.Remove(tmpName)
		}
	}()

	if err := tmp.Chmod(perm); err != nil {
		return fmt.Errorf("platform: setting the mode of %s: %w", tmpName, err)
	}
	if _, err := tmp.Write(data); err != nil {
		return fmt.Errorf("platform: writing %s: %w", tmpName, err)
	}
	if err := tmp.Sync(); err != nil {
		return fmt.Errorf("platform: syncing %s: %w", tmpName, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("platform: closing %s: %w", tmpName, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		return fmt.Errorf("platform: renaming over %s: %w", path, err)
	}
	committed = true

	return syncDir(dir)
}

// RequireRegularOrAbsent answers nil when path does not exist or is a regular
// file, and ErrNotRegularFile otherwise. Lstat, so a symlink is seen as one.
func RequireRegularOrAbsent(path string) error {
	info, err := os.Lstat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("platform: inspecting %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return fmt.Errorf("%w: %s is %s", ErrNotRegularFile, path, info.Mode().Type())
	}

	return nil
}

// ReadFileIfRegular reads path, answering (nil, nil) when it does not exist
// and ErrNotRegularFile when it is not a regular file.
func ReadFileIfRegular(path string) ([]byte, error) {
	if err := RequireRegularOrAbsent(path); err != nil {
		return nil, err
	}
	data, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("platform: reading %s: %w", path, err)
	}

	return data, nil
}

// EnsurePrivateDir creates dir (and its parents) as 0700 when absent, and
// refuses a dir that is a symlink: a credential directory that points
// elsewhere would receive a token on someone else's path.
func EnsurePrivateDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, fs.ErrNotExist) {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			return fmt.Errorf("platform: creating %s: %w", dir, err)
		}

		return nil
	}
	if err != nil {
		return fmt.Errorf("platform: inspecting %s: %w", dir, err)
	}
	if !info.IsDir() {
		return fmt.Errorf("platform: %s exists and is not a directory (%s)", dir, info.Mode().Type())
	}

	return nil
}

func syncDir(dir string) error {
	handle, err := os.Open(dir)
	if err != nil {
		return fmt.Errorf("platform: opening %s to sync it: %w", dir, err)
	}
	defer func() { _ = handle.Close() }()

	if err := handle.Sync(); err != nil {
		return fmt.Errorf("platform: syncing %s: %w", dir, err)
	}

	return nil
}

// temporaryAbandonedAfter is the age past which a temporary file beside a
// target is taken as left by a writer that was killed (2026-12-03: a deliver
// killed by Zeo left "..claude.json.kyomei-*"). A live write takes
// milliseconds; a minute leaves room for a slow disk.
const temporaryAbandonedAfter = time.Minute

// sweepTemporaries removes the regular files ".<base>.kyomei-*" in dir older
// than temporaryAbandonedAfter. Best effort: a file it cannot remove stays.
func sweepTemporaries(dir, base string) {
	matches, err := filepath.Glob(filepath.Join(dir, "."+base+".kyomei-*"))
	if err != nil {
		return
	}
	for _, match := range matches {
		info, err := os.Lstat(match)
		if err != nil || !info.Mode().IsRegular() || time.Since(info.ModTime()) < temporaryAbandonedAfter {
			continue
		}
		_ = os.Remove(match)
	}
}
