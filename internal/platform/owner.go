package platform

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"time"
)

// lockOwner is what kyomei writes BESIDE a lock it holds, in
// "<lock>.kyomei-owner": the holding process and the lock directory it made.
//
// The 2026-12-03 incident: Zeo killed a `kyomei deliver` inside Claude Code's
// locks (a dropped launch, kill_on_drop), and the directories it left blocked
// every delivery into that folder until they went stale -- 60 s. With this
// record the next kyomei sees the holder is gone and takes the lock at once.
//
// The file sits beside the lock, never inside: Claude Code's proper-lockfile
// releases with rmdir, which fails on a directory that is not empty.
type lockOwner struct {
	PID int `json:"pid"`
	// Start is the process's start time in clock ticks since boot
	// (/proc/<pid>/stat field 22): a pid alone may be reused by another process.
	Start uint64 `json:"start"`
	// Inode and Device name the lock directory this record was written for:
	// after a takeover the same path is another directory, held by someone
	// this file says nothing about.
	Inode  uint64 `json:"inode"`
	Device uint64 `json:"device"`
}

// ownerSuffix names the record beside a lock.
const ownerSuffix = ".kyomei-owner"

// ownerSlack is how much later than its owner file a lock may have been
// touched and still count as untouched since: the two are refreshed one after
// the other, the lock first.
const ownerSlack = time.Second

func ownerPath(lockPath string) string {
	return lockPath + ownerSuffix
}

func writeOwner(lockPath string, owner lockOwner) error {
	data, err := json.Marshal(owner)
	if err != nil {
		return fmt.Errorf("platform: encoding the owner of %s: %w", lockPath, err)
	}
	path := ownerPath(lockPath)
	if err := RequireRegularOrAbsent(path); err != nil {
		return err
	}
	// A new file each time, never an existing one reopened.
	if err := removeOwner(lockPath); err != nil {
		return err
	}

	return createExclusive(path, data, 0o600)
}

func readOwner(lockPath string) (lockOwner, error) {
	raw, err := ReadFileIfRegular(ownerPath(lockPath))
	if err != nil {
		return lockOwner{}, err
	}
	if raw == nil {
		return lockOwner{}, fs.ErrNotExist
	}
	var owner lockOwner
	if err := json.Unmarshal(raw, &owner); err != nil {
		return lockOwner{}, fmt.Errorf("platform: reading the owner of %s: %w", lockPath, err)
	}

	return owner, nil
}

// recordOwner writes this process as the holder of the lock just created at
// lockPath. A failure only costs the fast takeover: the lock still goes stale
// by its mtime, as before.
func recordOwner(lockPath string) {
	owner, err := ownerOfLock(lockPath, os.Getpid())
	if err != nil {
		return
	}
	_ = writeOwner(lockPath, owner)
}

func removeOwner(lockPath string) error {
	if err := os.Remove(ownerPath(lockPath)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("platform: removing the owner of %s: %w", lockPath, err)
	}

	return nil
}

// abandonedByKyomei answers whether the lock at lockPath was made by a kyomei
// process that no longer runs and nobody has refreshed it since. Every doubt
// answers false: the lock then waits for its staleness, as before.
func abandonedByKyomei(lockPath string, lock fs.FileInfo) bool {
	owner, ok := ownerOfThis(lockPath, lock)
	if !ok {
		return false
	}
	ownerInfo, err := os.Lstat(ownerPath(lockPath))
	if err != nil || lock.ModTime().After(ownerInfo.ModTime().Add(ownerSlack)) {
		return false
	}

	return !processRuns(owner.PID, owner.Start)
}

// heldByRunningKyomei answers whether a kyomei that still runs made the lock at
// lockPath. Every doubt answers false.
func heldByRunningKyomei(lockPath string, lock fs.FileInfo) bool {
	owner, ok := ownerOfThis(lockPath, lock)

	return ok && processRuns(owner.PID, owner.Start)
}

// ownerOfThis answers the owner recorded for the lock directory lock, and not
// for an earlier one at the same path.
func ownerOfThis(lockPath string, lock fs.FileInfo) (lockOwner, bool) {
	owner, err := readOwner(lockPath)
	if err != nil {
		return lockOwner{}, false
	}
	inode, device, ok := fileIdentity(lock)

	return owner, ok && inode == owner.Inode && device == owner.Device
}

// ownerOfLock describes process pid as the holder of the lock at lockPath.
func ownerOfLock(lockPath string, pid int) (lockOwner, error) {
	info, err := os.Lstat(lockPath)
	if err != nil {
		return lockOwner{}, fmt.Errorf("platform: inspecting lock %s: %w", lockPath, err)
	}
	inode, device, ok := fileIdentity(info)
	if !ok {
		return lockOwner{}, fmt.Errorf("platform: no file identity for %s on this system", lockPath)
	}
	start, err := processStart(pid)
	if err != nil {
		return lockOwner{}, err
	}

	return lockOwner{PID: pid, Start: start, Inode: inode, Device: device}, nil
}
