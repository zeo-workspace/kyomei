package main

import (
	"context"
	"errors"
	"fmt"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/platform"
)

// switchView is the versioned --json answer of `kyomei switch`, printed on
// exit 0 and on exit 2 (already active).
type switchView struct {
	SchemaVersion int  `json:"schemaVersion"`
	Account       int  `json:"account"`
	Adopted       *int `json:"adopted"`
	AlreadyActive bool `json:"alreadyActive"`
}

// switchHost logs the host's Claude Code in as REF (ROADMAP 0.8): the host
// keeps a badge, and its own login -- the first time -- moves into the vault.
// Exit 2 when it already held REF's current token, 3 on a lock a live session
// kept past the wait.
func (a *app) switchHost(ctx context.Context, args []string) error {
	ref, rest := splitRef(args)
	fs := newFlags("switch")
	asJSON := fs.Bool("json", false, "print the versioned JSON contract")
	if err := parse(fs, rest, 0); err != nil {
		return err
	}
	if ref == "" {
		return usageError{"switch needs REF"}
	}
	host, err := platform.ResolveTarget("", a.getenv, a.home)
	if err != nil {
		return err
	}

	switched, err := a.keyring.Switch(ctx, ref, host)
	if errors.Is(err, coordinator.ErrDeliveryNotRecorded) {
		return fmt.Errorf("switched to %d, but the host delivery was not recorded; run `kyomei switch %s` again: %w", switched.Account, ref, err)
	}
	if err != nil {
		return err
	}

	if *asJSON {
		if err := writeJSON(a.stdout, switchView{
			SchemaVersion: schemaVersion,
			Account:       switched.Account,
			Adopted:       switched.Adopted,
			AlreadyActive: switched.AlreadyActive,
		}); err != nil {
			return err
		}
	} else {
		if switched.Adopted != nil {
			fmt.Fprintf(a.stdout, "adopted the host's login as account %d\n", *switched.Adopted)
		}
		fmt.Fprintf(a.stdout, "%d\t%s\n", switched.Account, host.ConfigDir)
	}
	if switched.AlreadyActive {
		fmt.Fprintf(a.stderr, "kyomei: the host already holds account %d\n", switched.Account)

		return errNothingToDo
	}

	return nil
}
