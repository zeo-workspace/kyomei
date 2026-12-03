package platform

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strconv"
	"strings"
	"syscall"
)

// fileIdentity is the inode and device of info's file.
func fileIdentity(info fs.FileInfo) (inode, device uint64, ok bool) {
	st, isStat := info.Sys().(*syscall.Stat_t)
	if !isStat {
		return 0, 0, false
	}

	return st.Ino, st.Dev, true
}

// processStart reads pid's start time, field 22 of /proc/<pid>/stat, in clock
// ticks since boot. The command name (field 2) may hold spaces and
// parentheses, so the fields are counted after its last ')'.
func processStart(pid int) (uint64, error) {
	raw, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return 0, fmt.Errorf("platform: reading process %d: %w", pid, err)
	}
	stat := string(raw)
	end := strings.LastIndexByte(stat, ')')
	if end < 0 {
		return 0, fmt.Errorf("platform: process %d: unreadable stat", pid)
	}
	// After ") " comes field 3 (state); field 22 is the 20th from there.
	fields := strings.Fields(stat[end+1:])
	const startField = 22 - 3
	if len(fields) <= startField {
		return 0, fmt.Errorf("platform: process %d: short stat", pid)
	}
	start, err := strconv.ParseUint(fields[startField], 10, 64)
	if err != nil {
		return 0, fmt.Errorf("platform: process %d: start time: %w", pid, err)
	}

	return start, nil
}

// processRuns answers whether process pid, started at start, still runs. A pid
// that cannot be read for any reason but its absence counts as running.
func processRuns(pid int, start uint64) bool {
	now, err := processStart(pid)
	if errors.Is(err, fs.ErrNotExist) {
		return false
	}
	if err != nil {
		return true
	}

	return now == start
}
