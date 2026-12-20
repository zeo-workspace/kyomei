//go:build !unix

package platform

import (
	"fmt"
	"os"
	"time"
)

// No O_NOFOLLOW here: the path is checked by name first. kyomei ships for
// Linux; this file keeps the other targets building.

func openNoFollow(path string) (*os.File, error) {
	if err := RequireRegularOrAbsent(path); err != nil {
		return nil, err
	}
	file, err := os.Open(path)
	if err != nil {
		return nil, fmt.Errorf("platform: opening %s: %w", path, err)
	}

	return file, nil
}

func touch(path string, now time.Time) error {
	if _, err := os.Lstat(path); err != nil {
		return fmt.Errorf("platform: touching %s: %w", path, err)
	}
	if err := os.Chtimes(path, now, now); err != nil {
		return fmt.Errorf("platform: touching %s: %w", path, err)
	}

	return nil
}
