//go:build !linux

package platform

import (
	"errors"
	"io/fs"
)

// Elsewhere no lock is ever judged abandoned by its owner: it waits for its
// staleness, as it did before owner files.

func fileIdentity(fs.FileInfo) (inode, device uint64, ok bool) {
	return 0, 0, false
}

func processStart(int) (uint64, error) {
	return 0, errors.New("platform: process start time is read on Linux only")
}

func processRuns(int, uint64) bool {
	return true
}
