package main

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strconv"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/vault"
)

// revokeSetupToken is what kyomei cannot do for a `claude setup-token`: it is
// valid for a year, whatever kyomei deletes here.
const revokeSetupToken = "kyomei: account %d is a setup token: it stays valid until you revoke it in your Claude account's settings\n"

// remove drops an account from the vault, and its badge from the folders that
// held it. The account goes whatever the folders answer: one that cannot be
// cleaned is named, and the exit code is not 0.
func (a *app) remove(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	if err := parse(newFlags("remove"), rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{"remove needs REF"}
	}

	var removed vault.Account
	var dirs []string
	err := a.store.Update(ctx, func(st *vault.State) error {
		account, err := st.Resolve(ref)
		if err != nil {
			return err
		}
		if err := st.CheckNotShared(account.Number); err != nil {
			return err
		}
		removed, dirs = *account, nil
		for _, d := range st.Deliveries {
			if d.Account == removed.Number {
				dirs = append(dirs, d.ConfigDir)
			}
		}
		st.Remove(removed.Number)

		return nil
	})
	if err != nil {
		return err
	}
	a.forgetAccount(ctx, removed.Number)

	var errs []error
	cleared := 0
	for _, dir := range dirs {
		did, err := a.keyring.ClearBadge(ctx, dir, func(st *vault.State, _ string) bool {
			// Another account delivered there since is not this one's badge.
			return !delivered(st, dir)
		})
		if did {
			cleared++
		}
		switch {
		case errors.Is(err, coordinator.ErrHostBadge):
			fmt.Fprintf(a.stderr, "kyomei: %s is the host's own Claude Code; it keeps the account until its badge expires, or until `kyomei switch REF`\n", dir)
		case err != nil:
			errs = append(errs, badgeLeft(dir, err))
		}
	}
	fmt.Fprintf(a.stderr, "kyomei: removed account %d, and its badge from %d folder(s)\n", removed.Number, cleared)
	if removed.LongLived {
		fmt.Fprintf(a.stderr, revokeSetupToken, removed.Number)
	}

	return errors.Join(errs...)
}

// leaveToOwnLogin stops every delivery to dir and takes kyomei's badge out of
// it, so the folder is logged in as what it logs in as. state is the vault
// from before the binding changed.
func (a *app) leaveToOwnLogin(ctx context.Context, state *vault.State, dir string) error {
	held := a.folderHolds(state, dir)
	if held {
		if _, _, err := a.keyring.Forget(ctx, dir); err != nil {
			return err
		}
		a.releaseFromTeam(ctx, dir, "")
	}
	// Asked even when dir is on no list, which a first try that failed
	// leaves behind: a token the vault knows is kyomei's all the same.
	cleared, err := a.keyring.ClearBadge(ctx, dir, func(st *vault.State, token string) bool {
		return held || coordinator.HoldsToken(st, token)
	})
	if err != nil {
		return badgeLeft(dir, err)
	}
	if cleared {
		fmt.Fprintf(a.stderr, "kyomei: %s keeps its own login from now on; kyomei took its badge out, so log in there\n", dir)
	}
	for _, d := range state.Deliveries {
		if d.ConfigDir != dir {
			continue
		}
		if account, err := state.Resolve(strconv.Itoa(d.Account)); err == nil && account.LongLived {
			fmt.Fprintf(a.stderr, revokeSetupToken, account.Number)
		}
	}

	return nil
}

func badgeLeft(dir string, err error) error {
	return fmt.Errorf("%s still holds its badge; delete .credentials.json there: %w", dir, err)
}

func delivered(st *vault.State, dir string) bool {
	return slices.ContainsFunc(st.Deliveries, func(d vault.Delivery) bool { return d.ConfigDir == dir })
}
