package coordinator

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
)

const backupFileVersion = 1

// BackupConfig is the operator's choice, made with `kyomei backup setup`.
type BackupConfig struct {
	// Remote is an rclone remote and path, e.g. "gdrive:kyomei".
	Remote string `json:"remote"`
	// Keep is how many backups stay on the remote.
	Keep int `json:"keep"`
	// PassphraseFile holds the passphrase the backups are sealed under. Until
	// the Secret Service holds it (proposal M1) it is a 0600 file, like the
	// vault key beside it; the operator keeps a copy off this machine, since a
	// backup whose passphrase died with the disk restores nothing.
	PassphraseFile string `json:"passphraseFile"`
}

// BackupStatus is what the last runs did. It holds no secret: the fingerprint
// is a hash, the object a file name.
type BackupStatus struct {
	Fingerprint     string     `json:"fingerprint,omitempty"`
	LastBackupAt    *time.Time `json:"lastBackupAt,omitempty"`
	LastObject      string     `json:"lastObject,omitempty"`
	LastError       string     `json:"lastError,omitempty"`
	LastErrorAt     *time.Time `json:"lastErrorAt,omitempty"`
	LastDrillAt     *time.Time `json:"lastDrillAt,omitempty"`
	LastDrillObject string     `json:"lastDrillObject,omitempty"`
}

// BackupFile is the backup's configuration and status on disk. It lives
// outside the vault for the reason the policy file does: a vault field an
// older kyomei does not know is dropped when that kyomei writes.
type BackupFile struct {
	Version int           `json:"version"`
	Config  *BackupConfig `json:"config,omitempty"`
	Status  BackupStatus  `json:"status"`
}

// BackupStore is the backup file on disk.
type BackupStore struct {
	Path string
}

// Read returns the backup file; an absent one reads as not configured.
func (s *BackupStore) Read() (*BackupFile, error) {
	raw, err := platform.ReadFileIfRegular(s.Path)
	if err != nil {
		return nil, err
	}
	file := &BackupFile{Version: backupFileVersion}
	if raw == nil {
		return file, nil
	}
	if err := json.Unmarshal(raw, file); err != nil {
		return nil, fmt.Errorf("coordinator: reading %s: %w", s.Path, err)
	}
	if file.Version != backupFileVersion {
		return nil, fmt.Errorf("coordinator: %s has format %d, this kyomei reads %d", s.Path, file.Version, backupFileVersion)
	}

	return file, nil
}

// Update runs fn on the backup file under its lock and writes it back.
func (s *BackupStore) Update(ctx context.Context, fn func(*BackupFile) error) error {
	if err := platform.EnsurePrivateDir(filepath.Dir(s.Path)); err != nil {
		return err
	}
	held, err := platform.DirLock{Path: s.Path + ".lock", Stale: 60 * time.Second}.Acquire(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = held.Release() }()

	file, err := s.Read()
	if err != nil {
		return err
	}
	if err := fn(file); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(file, "", "  ")
	if err != nil {
		return err
	}

	return platform.WriteFileAtomic(s.Path, raw, 0o600)
}
