//go:build unix

package platform

import (
	"errors"
	"fmt"
	"os"
	"time"

	"golang.org/x/sys/unix"
)

// openNoFollow opens path for reading: never through a link in its last
// element, and without waiting for a pipe's writer.
func openNoFollow(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK, 0)
	switch {
	case err == nil:
		return file, nil
	case errors.Is(err, unix.ELOOP), errors.Is(err, unix.EMLINK), errors.Is(err, unix.ENXIO):
		// A link (FreeBSD answers EMLINK) or a socket.
		return nil, fmt.Errorf("%w: %s: %w", ErrNotRegularFile, path, err)
	default:
		return nil, fmt.Errorf("platform: opening %s: %w", path, err)
	}
}

// touch sets path's own times to now; a link is not followed.
func touch(path string, now time.Time) error {
	ts, err := unix.TimeToTimespec(now)
	if err != nil {
		return fmt.Errorf("platform: touching %s: %w", path, err)
	}
	if err := unix.UtimesNanoAt(unix.AT_FDCWD, path, []unix.Timespec{ts, ts}, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return fmt.Errorf("platform: touching %s: %w", path, err)
	}

	return nil
}
