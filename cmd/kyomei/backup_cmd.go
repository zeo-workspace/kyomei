package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/vault"
)

// backup copies the vault, encrypted, to an rclone remote, and proves the
// copy restores (docs/TEAM-MEMBER-PROPOSAL.md §9):
//
//	backup setup --to REMOTE --passphrase-file FILE [--keep N]
//	backup [--force] [--json]     exit 2: the last backup is still current
//	backup status [--json]
//	backup drill [--json]
//	backup off
//
// kyomeid and `kyomei tick` run the same backup after each renewal; the
// command is for setting it up, checking it and forcing one.
func (a *app) backupCmd(ctx context.Context, args []string) error {
	sub, rest := splitRef(args)
	switch sub {
	case "":
		return a.backupRun(ctx, rest)
	case "setup":
		return a.backupSetup(ctx, rest)
	case "status":
		return a.backupStatus(rest)
	case "drill":
		return a.backupDrill(ctx, rest)
	case "off":
		return a.backupOff(ctx, rest)
	default:
		return usageError{fmt.Sprintf("unknown backup subcommand %q", sub)}
	}
}

func (a *app) backupSetup(ctx context.Context, args []string) error {
	flags := newFlags("backup setup")
	to := flags.String("to", "", "an rclone remote and path, e.g. gdrive:kyomei (make it with `rclone config`)")
	passFile := flags.String("passphrase-file", "", "a file only you can read, holding the passphrase the backups are sealed under")
	keep := flags.Int("keep", coordinator.DefaultBackupKeep, "how many backups to keep on the remote")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	if *to == "" || *passFile == "" {
		return usageError{"backup setup needs --to REMOTE and --passphrase-file FILE"}
	}
	if err := a.backup.Configure(ctx, coordinator.BackupConfig{Remote: *to, Keep: *keep, PassphraseFile: *passFile}); err != nil {
		return err
	}
	// The first backup runs now: a remote that refuses, or an rclone that is
	// not set up, should fail in front of the operator and not in a log.
	result, err := a.backup.Run(ctx, true)
	if err != nil {
		return fmt.Errorf("the backup is configured, and its first run failed: %w", err)
	}
	fmt.Fprintf(a.stderr, "kyomei: backed up %d account(s) and %d member(s) to %s; a new backup follows each renewal\n", result.Accounts, result.Members, result.Remote)
	fmt.Fprintf(a.stderr, "kyomei: keep a copy of the passphrase somewhere other than this machine -- without it no backup opens\n")
	fmt.Fprintf(a.stderr, "kyomei: prove it restores with `kyomei backup drill`\n")
	fmt.Fprintln(a.stdout, result.Object)

	return nil
}

func (a *app) backupRun(ctx context.Context, args []string) error {
	flags := newFlags("backup")
	force := flags.Bool("force", false, "take a backup even when the last one is still current")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	result, err := a.backup.Run(ctx, *force)
	if err != nil {
		return err
	}
	if *asJSON {
		if err := writeJSON(a.stdout, struct {
			SchemaVersion int `json:"schemaVersion"`
			coordinator.BackupResult
		}{schemaVersion, result}); err != nil {
			return err
		}
	}
	if result.Skipped {
		return errNothingToDo
	}
	if result.PruneError != "" {
		fmt.Fprintln(a.stderr, "kyomei: the backup is stored; older ones were not pruned:", result.PruneError)
	}
	if !*asJSON {
		fmt.Fprintln(a.stdout, result.Object)
	}

	return nil
}

// backupStatusView is the --json answer of `backup status`.
type backupStatusView struct {
	SchemaVersion int    `json:"schemaVersion"`
	Configured    bool   `json:"configured"`
	Remote        string `json:"remote,omitempty"`
	Keep          int    `json:"keep,omitempty"`
	// Current: the vault holds exactly what the last backup holds. False
	// after a renewal that no backup has followed yet.
	Current         bool       `json:"current"`
	LastBackupAt    *time.Time `json:"lastBackupAt,omitempty"`
	LastObject      string     `json:"lastObject,omitempty"`
	LastError       string     `json:"lastError,omitempty"`
	LastErrorAt     *time.Time `json:"lastErrorAt,omitempty"`
	LastDrillAt     *time.Time `json:"lastDrillAt,omitempty"`
	LastDrillObject string     `json:"lastDrillObject,omitempty"`
}

func (a *app) backupStatus(args []string) error {
	flags := newFlags("backup status")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	file, err := a.backup.File.Read()
	if err != nil {
		return err
	}
	view := backupStatusView{SchemaVersion: schemaVersion, Configured: file.Config != nil}
	if file.Config != nil {
		st := file.Status
		view.Remote, view.Keep = file.Config.Remote, file.Config.Keep
		view.LastBackupAt, view.LastObject = st.LastBackupAt, st.LastObject
		view.LastError, view.LastErrorAt = st.LastError, st.LastErrorAt
		view.LastDrillAt, view.LastDrillObject = st.LastDrillAt, st.LastDrillObject
		if state, err := a.store.Read(); err == nil {
			view.Current = st.Fingerprint != "" && st.Fingerprint == vault.BundleFingerprint(state.Backup(time.Time{}))
		}
	}
	if *asJSON {
		return writeJSON(a.stdout, view)
	}
	if !view.Configured {
		fmt.Fprintln(a.stdout, "backup      off (kyomei backup setup --to REMOTE --passphrase-file FILE)")

		return nil
	}
	fmt.Fprintf(a.stdout, "remote      %s (keeps %d)\n", view.Remote, view.Keep)
	switch {
	case view.LastBackupAt == nil:
		fmt.Fprintln(a.stdout, "last backup never")
	case view.Current:
		fmt.Fprintf(a.stdout, "last backup %s  %s  current\n", view.LastBackupAt.Format(time.RFC3339), view.LastObject)
	default:
		fmt.Fprintf(a.stdout, "last backup %s  %s  BEHIND the vault (something changed since)\n", view.LastBackupAt.Format(time.RFC3339), view.LastObject)
	}
	if view.LastDrillAt == nil {
		fmt.Fprintln(a.stdout, "last drill  never -- a backup never restored proves nothing: kyomei backup drill")
	} else {
		fmt.Fprintf(a.stdout, "last drill  %s  %s\n", view.LastDrillAt.Format(time.RFC3339), view.LastDrillObject)
	}
	if view.LastError != "" {
		fmt.Fprintf(a.stdout, "last error  %s  %s\n", view.LastErrorAt.Format(time.RFC3339), view.LastError)
	}

	return nil
}

func (a *app) backupDrill(ctx context.Context, args []string) error {
	flags := newFlags("backup drill")
	asJSON := flags.Bool("json", false, "print the versioned JSON contract")
	if err := parse(flags, args, 0); err != nil {
		return err
	}
	result, err := a.backup.Drill(ctx)
	if err != nil {
		return err
	}
	if *asJSON {
		return writeJSON(a.stdout, struct {
			SchemaVersion int `json:"schemaVersion"`
			coordinator.DrillResult
		}{schemaVersion, result})
	}
	fmt.Fprintf(a.stderr, "kyomei: %s downloaded, opened and restored into a scratch vault: %d account(s), %d member(s), epoch %d\n",
		result.Object, result.Accounts, result.Members, result.Epoch)
	if !result.Current {
		fmt.Fprintln(a.stderr, "kyomei: it is behind the vault -- something changed since; `kyomei backup` takes a new one")
	}
	fmt.Fprintln(a.stdout, result.Object)

	return nil
}

func (a *app) backupOff(ctx context.Context, args []string) error {
	if err := parse(newFlags("backup off"), args, 0); err != nil {
		return err
	}
	was := false
	if err := a.backup.File.Update(ctx, func(f *coordinator.BackupFile) error {
		was = f.Config != nil
		f.Config = nil

		return nil
	}); err != nil {
		return err
	}
	if !was {
		return errNothingToDo
	}
	fmt.Fprintln(a.stderr, "kyomei: backups are off; the ones already on the remote are left there")

	return nil
}

// backupAfterTick is the timer's share of the backup, for a machine that
// runs no kyomeid: the same run the coordinator makes after its check. It
// never changes the tick's exit code.
func (a *app) backupAfterTick(ctx context.Context) {
	result, err := a.backup.Run(ctx, false)
	switch {
	case errors.Is(err, coordinator.ErrBackupOff):
	case err != nil:
		a.log.WarnContext(ctx, "the vault backup failed; the newest backup on the remote predates the last renewal", slog.String("error", err.Error()))
	case !result.Skipped:
		a.log.InfoContext(ctx, "vault backed up", slog.String("remote", result.Remote), slog.String("object", result.Object))
	}
}
