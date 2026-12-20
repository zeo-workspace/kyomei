package platform

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
)

// maxFileSize bounds what ReadFileIfRegular loads. The largest file kyomei
// reads is .claude.json, which carries Claude Code's project history and
// stays far below this.
const maxFileSize = 64 << 20

// ErrFileTooLarge reports a file past the size ReadFileIfRegular accepts.
var ErrFileTooLarge = errors.New("platform: the file is too large")

// readRegular opens path once and decides on the open file, so the answer and
// the bytes are always about the same one.
func readRegular(path string, limit int64) ([]byte, error) {
	file, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = file.Close() }()

	info, err := file.Stat()
	if err != nil {
		return nil, fmt.Errorf("platform: inspecting %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%w: %s is %s", ErrNotRegularFile, path, info.Mode().Type())
	}
	// Read to one byte past the limit: the file may grow after the Stat.
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, fmt.Errorf("platform: reading %s: %w", path, err)
	}
	if int64(len(data)) > limit {
		return nil, fmt.Errorf("%w: %s is over %d bytes", ErrFileTooLarge, path, limit)
	}

	return data, nil
}

// createExclusive writes data to a path that must not exist.
func createExclusive(path string, data []byte, perm fs.FileMode) error {
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, perm)
	if err != nil {
		return fmt.Errorf("platform: creating %s: %w", path, err)
	}
	_, writeErr := file.Write(data)
	if err := errors.Join(writeErr, file.Close()); err != nil {
		return fmt.Errorf("platform: writing %s: %w", path, err)
	}

	return nil
}
