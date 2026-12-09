package coordinator

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// ErrBackupOff reports that no backup is configured (`kyomei backup setup`).
var ErrBackupOff = errors.New("coordinator: no backup is configured; run `kyomei backup setup --to REMOTE --passphrase-file FILE`")

// ErrNoBackupYet reports a drill with nothing on the remote to restore.
var ErrNoBackupYet = errors.New("coordinator: the remote holds no kyomei backup yet")

// Backup objects are named so that they sort by time and so that pruning can
// tell kyomei's files from anything else in the same directory.
const (
	backupPrefix = "kyomei-backup-"
	backupSuffix = ".json"
	backupStamp  = "20060102T150405Z"
)

// DefaultBackupKeep is how many backups stay on the remote. Only the newest
// restores a live login -- each renewal kills the refresh tokens in the ones
// before it -- so the rest are there for a newest one that turns out damaged.
const DefaultBackupKeep = 5

// BackupRemote is where backups go. platform.Rclone is the real one.
type BackupRemote interface {
	Put(ctx context.Context, remote, name string, data []byte) error
	List(ctx context.Context, remote string) ([]string, error)
	Get(ctx context.Context, remote, name string) ([]byte, error)
	Delete(ctx context.Context, remote, name string) error
}

// Backup copies the vault, encrypted under a passphrase, to a remote after
// each change worth keeping (docs/TEAM-MEMBER-PROPOSAL.md §9). It follows
// renewals instead of a clock: a refresh token is single-use, so a copy taken
// before the last renewal restores a login that is already dead.
type Backup struct {
	Store  *vault.Store
	File   *BackupStore
	Remote BackupRemote
	Now    func() time.Time
}

// BackupResult is what one Run did.
type BackupResult struct {
	// Skipped: the vault holds what the last backup holds.
	Skipped  bool   `json:"skipped"`
	Object   string `json:"object,omitempty"`
	Remote   string `json:"remote"`
	Accounts int    `json:"accounts"`
	Members  int    `json:"members"`
	// Pruned are the older backups removed to keep the configured number;
	// PruneError is why some could not be. Neither undoes the backup.
	Pruned     []string `json:"pruned,omitempty"`
	PruneError string   `json:"pruneError,omitempty"`
}

// DrillResult is what a restore drill found.
type DrillResult struct {
	Object   string `json:"object"`
	Accounts int    `json:"accounts"`
	Members  int    `json:"members"`
	Epoch    uint64 `json:"epoch"`
	// Current: the backup holds exactly what the vault holds now. False means
	// something changed since -- a renewal -- and the next Run will replace it.
	Current bool `json:"current"`
}

// Configure validates and stores the configuration. It does not run a backup.
func (b *Backup) Configure(ctx context.Context, cfg BackupConfig) error {
	if err := platform.ValidRemote(cfg.Remote); err != nil {
		return err
	}
	if cfg.Keep == 0 {
		cfg.Keep = DefaultBackupKeep
	}
	if cfg.Keep < 1 {
		return errors.New("coordinator: a backup keeps at least one copy")
	}
	if _, err := readBackupPassphrase(cfg.PassphraseFile); err != nil {
		return err
	}

	return b.File.Update(ctx, func(f *BackupFile) error {
		if f.Config == nil || f.Config.Remote != cfg.Remote {
			// Another remote holds none of this vault's backups: what was
			// true of the old one says nothing here.
			f.Status = BackupStatus{}
		}
		f.Config = &cfg

		return nil
	})
}

// Run takes a backup when the vault holds something the last one does not,
// or always with force. A failure is recorded in the status file and
// returned; the next Run tries again.
func (b *Backup) Run(ctx context.Context, force bool) (BackupResult, error) {
	file, err := b.File.Read()
	if err != nil {
		return BackupResult{}, err
	}
	if file.Config == nil {
		return BackupResult{}, ErrBackupOff
	}
	cfg := *file.Config
	state, err := b.Store.Read()
	if err != nil {
		return BackupResult{}, err
	}
	now := b.Now().UTC()
	bundle := state.Backup(now)
	fingerprint := vault.BundleFingerprint(bundle)
	result := BackupResult{Remote: cfg.Remote, Accounts: len(bundle.Accounts), Members: len(bundle.Team.Members)}
	if !force && fingerprint != "" && fingerprint == file.Status.Fingerprint {
		result.Skipped = true

		return result, nil
	}

	name := backupPrefix + now.Format(backupStamp) + backupSuffix
	if err := b.upload(ctx, cfg, name, bundle); err != nil {
		recordErr := b.File.Update(ctx, func(f *BackupFile) error {
			f.Status.LastError, f.Status.LastErrorAt = err.Error(), &now

			return nil
		})

		return result, errors.Join(err, recordErr)
	}
	result.Object = name
	result.Pruned, err = b.prune(ctx, cfg)
	if err != nil {
		result.PruneError = err.Error()
	}

	return result, b.File.Update(ctx, func(f *BackupFile) error {
		f.Status.Fingerprint, f.Status.LastBackupAt, f.Status.LastObject = fingerprint, &now, name
		f.Status.LastError, f.Status.LastErrorAt = "", nil

		return nil
	})
}

// upload seals the bundle, stores it and reads it back: a remote that took
// the upload and kept something else has not made a backup.
func (b *Backup) upload(ctx context.Context, cfg BackupConfig, name string, bundle vault.Bundle) error {
	passphrase, err := readBackupPassphrase(cfg.PassphraseFile)
	if err != nil {
		return err
	}
	sealed, err := vault.SealBundle(passphrase, bundle)
	if err != nil {
		return err
	}
	if err := b.Remote.Put(ctx, cfg.Remote, name, sealed); err != nil {
		return fmt.Errorf("coordinator: uploading the backup to %s: %w", cfg.Remote, err)
	}
	stored, err := b.Remote.Get(ctx, cfg.Remote, name)
	if err != nil {
		return fmt.Errorf("coordinator: reading the backup back from %s: %w", cfg.Remote, err)
	}
	if !bytes.Equal(stored, sealed) {
		return fmt.Errorf("coordinator: %s kept %d bytes of a %d-byte backup; it is not a backup", cfg.Remote, len(stored), len(sealed))
	}

	return nil
}

// prune removes the oldest backups beyond cfg.Keep. Only objects with
// kyomei's own name pattern are ever candidates.
func (b *Backup) prune(ctx context.Context, cfg BackupConfig) ([]string, error) {
	ours, err := b.list(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if len(ours) <= cfg.Keep {
		return nil, nil
	}
	var pruned []string
	for _, name := range ours[:len(ours)-cfg.Keep] {
		if err := b.Remote.Delete(ctx, cfg.Remote, name); err != nil {
			return pruned, fmt.Errorf("coordinator: pruning %s: %w", name, err)
		}
		pruned = append(pruned, name)
	}

	return pruned, nil
}

// list answers kyomei's backups on the remote, oldest first.
func (b *Backup) list(ctx context.Context, cfg BackupConfig) ([]string, error) {
	names, err := b.Remote.List(ctx, cfg.Remote)
	if err != nil {
		return nil, fmt.Errorf("coordinator: listing %s: %w", cfg.Remote, err)
	}
	var ours []string
	for _, name := range names {
		stamp, ok := strings.CutPrefix(name, backupPrefix)
		if !ok {
			continue
		}
		if stamp, ok = strings.CutSuffix(stamp, backupSuffix); !ok {
			continue
		}
		if _, err := time.Parse(backupStamp, stamp); err == nil {
			ours = append(ours, name)
		}
	}
	slices.Sort(ours)

	return ours, nil
}

// Drill proves the newest backup restores: it downloads it, opens it with the
// configured passphrase and restores it into an empty vault in memory -- the
// live vault is not touched -- then records the date. A backup never restored
// proves nothing (ROADMAP 3.3).
func (b *Backup) Drill(ctx context.Context) (DrillResult, error) {
	file, err := b.File.Read()
	if err != nil {
		return DrillResult{}, err
	}
	if file.Config == nil {
		return DrillResult{}, ErrBackupOff
	}
	cfg := *file.Config
	ours, err := b.list(ctx, cfg)
	if err != nil {
		return DrillResult{}, err
	}
	if len(ours) == 0 {
		return DrillResult{}, ErrNoBackupYet
	}
	name := ours[len(ours)-1]
	raw, err := b.Remote.Get(ctx, cfg.Remote, name)
	if err != nil {
		return DrillResult{}, fmt.Errorf("coordinator: downloading %s: %w", name, err)
	}
	passphrase, err := readBackupPassphrase(cfg.PassphraseFile)
	if err != nil {
		return DrillResult{}, err
	}
	bundle, err := vault.OpenBundle(passphrase, raw)
	if err != nil {
		return DrillResult{}, fmt.Errorf("%s: %w", name, err)
	}
	var scratch vault.State
	restored, team, err := scratch.RestoreBackup(bundle)
	if err != nil {
		return DrillResult{}, fmt.Errorf("%s: %w", name, err)
	}
	result := DrillResult{Object: name, Accounts: len(restored), Members: team.MembersAdded, Epoch: team.Epoch}
	if state, err := b.Store.Read(); err == nil {
		result.Current = vault.BundleFingerprint(state.Backup(time.Time{})) == vault.BundleFingerprint(bundle)
	}
	now := b.Now().UTC()

	return result, b.File.Update(ctx, func(f *BackupFile) error {
		f.Status.LastDrillAt, f.Status.LastDrillObject = &now, name

		return nil
	})
}

// readBackupPassphrase reads the passphrase a backup is sealed under. The
// file must be the operator's alone: a passphrase others can read protects
// nothing once the backup is somewhere they can reach too.
func readBackupPassphrase(path string) ([]byte, error) {
	if path == "" {
		return nil, errors.New("coordinator: the backup needs a passphrase file")
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, fmt.Errorf("coordinator: the backup passphrase file: %w", err)
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("coordinator: %s is not a regular file", path)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return nil, fmt.Errorf("coordinator: %s is readable by others (mode %04o); chmod 600 it", path, info.Mode().Perm())
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("coordinator: reading the backup passphrase: %w", err)
	}
	raw = bytes.TrimRight(raw, "\r\n")
	if len([]rune(string(raw))) < vault.MinPassphraseLen {
		return nil, fmt.Errorf("%s: %w", path, vault.ErrPassphraseTooShort)
	}

	return raw, nil
}
