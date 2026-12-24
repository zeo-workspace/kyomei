package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// ReadSmallFile is ReadFileIfRegular with the caller's own limit, for a file
// another process may have written: a jailed session can write anything into
// its configuration directory.
func ReadSmallFile(path string, limit int64) ([]byte, error) {
	data, err := readRegular(path, limit)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}

	return data, err
}

// RemoveFile removes path, a link itself and never what it points to. A path
// that is already gone is no error.
func RemoveFile(path string) error {
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("platform: removing %s: %w", path, err)
	}

	return nil
}

// ModTime is when the file at path was last written; a link is not followed.
func ModTime(path string) (time.Time, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return time.Time{}, fmt.Errorf("platform: inspecting %s: %w", path, err)
	}

	return info.ModTime(), nil
}
