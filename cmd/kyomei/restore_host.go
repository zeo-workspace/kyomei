package main

import (
	"context"
	"fmt"
	"slices"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/platform"
)

// restoreHostView is the versioned --json answer of `restore --host`, printed
// on exit 0 and on exit 2 (already restored).
type restoreHostView struct {
	SchemaVersion   int    `json:"schemaVersion"`
	Account         int    `json:"account"`
	ConfigDir       string `json:"configDir"`
	Backup          string `json:"backup,omitempty"`
	AlreadyRestored bool   `json:"alreadyRestored"`
	// Undelivered are the folders that stop being delivered (--force).
	Undelivered []string `json:"undelivered"`
}

// restoreHost is `kyomei restore --host REF [--force] [--json]`: the host's
// Claude Code (~/.claude, or $CLAUDE_CONFIG_DIR) gets REF's full login back,
// refresh token included, and kyomei stops renewing REF (hub
// docs/SPIKE-6.79-6.82.md, §6.79). It is `restore` because it is the inverse
// of the adoption the first `switch` made; FILE and --host do not mix.
//
// Exit 0 restored, 2 already restored, 1 refused (the host holds a login
// kyomei did not write, other folders take REF, REF has no refresh token),
// 3 a lock held past the wait, or REF exported or quarantined.
func (a *app) restoreHost(ctx context.Context, args []string) error {
	args = slices.DeleteFunc(slices.Clone(args), func(s string) bool { return s == "--host" || s == "-host" })
	ref, rest := splitRef(args)
	fs := newFlags("restore")
	force := fs.Bool("force", false, "restore even while other folders or members take REF; they stop being delivered")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := fs.Parse(rest); err != nil {
		return usageError{fmt.Sprintf("restore: %v", err)}
	}
	if ref == "" && fs.NArg() == 1 {
		ref = fs.Arg(0)
	} else if fs.NArg() != 0 {
		return usageError{fmt.Sprintf("restore: unexpected arguments %q", fs.Args())}
	}
	if ref == "" {
		return usageError{"restore --host needs REF"}
	}
	host, err := platform.ResolveTarget("", a.getenv, a.home)
	if err != nil {
		return err
	}

	restored, err := a.keyring.RestoreHost(ctx, ref, host, coordinator.RestoreHostOptions{
		Force: *force, BackupDir: a.paths.HostBackupDir, Now: a.now,
	})
	if err != nil {
		return err
	}
	if restored.Undelivered == nil {
		restored.Undelivered = []string{}
	}
	if *asJSON {
		if err := writeJSON(a.stdout, restoreHostView{
			SchemaVersion: schemaVersion, Account: restored.Account, ConfigDir: host.ConfigDir,
			Backup: restored.Backup, AlreadyRestored: restored.AlreadyRestored, Undelivered: restored.Undelivered,
		}); err != nil {
			return err
		}
	} else if !restored.AlreadyRestored {
		fmt.Fprintf(a.stdout, "%d\t%s\n", restored.Account, host.ConfigDir)
	}
	if restored.AlreadyRestored {
		fmt.Fprintf(a.stderr, "kyomei: %s already holds account %d's own login\n", host.ConfigDir, restored.Account)

		return errNothingToDo
	}
	fmt.Fprintf(a.stderr, "kyomei: %s has account %d's own login back; kyomei no longer renews it (`kyomei switch` takes it back)\n", host.ConfigDir, restored.Account)
	fmt.Fprintf(a.stderr, "kyomei: what the host held is in %s\n", restored.Backup)
	for _, dir := range restored.Undelivered {
		fmt.Fprintf(a.stderr, "kyomei: %s no longer receives account %d; its badge works until it expires\n", dir, restored.Account)
	}
	// The host may have been a team folder: the team's watch would write it.
	a.releaseFromTeam(ctx, host.ConfigDir, "")

	return nil
}
