package platform

import (
	"fmt"
	"os"
)

// OpenRegular opens path for reading, for a file too large to load whole: a
// link, a pipe or a socket is refused (ErrNotRegularFile) and never waited on.
func OpenRegular(path string) (*os.File, error) {
	file, err := openNoFollow(path)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		_ = file.Close()

		return nil, fmt.Errorf("platform: inspecting %s: %w", path, err)
	}
	if !info.Mode().IsRegular() {
		_ = file.Close()

		return nil, fmt.Errorf("%w: %s is %s", ErrNotRegularFile, path, info.Mode().Type())
	}

	return file, nil
}
