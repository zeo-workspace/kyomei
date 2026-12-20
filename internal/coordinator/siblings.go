package coordinator

import (
	"context"
	"errors"
	"fmt"
	"io/fs"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// redeliverAccount rewrites the stale badges of account's recorded
// directories other than except, with exactly Redeliver's judgement per
// directory: a vanished one is forgotten, one holding its own login again is
// reported and forgotten, a fresh one is left alone. It answers how many it
// rewrote. It touches no other account, so a delivery never renews or
// rewrites anything the caller did not ask about beyond its own account. A
// folder whose locks are held is skipped after a moment; the next Redeliver
// finds its badge still stale and tries again.
func (k *Keyring) redeliverAccount(ctx context.Context, account int, except string) (int, error) {
	ctx = platform.WithBriefLocks(ctx)
	state, err := k.Store.Read()
	if err != nil {
		return 0, err
	}
	host, err := k.resolve("")
	if err != nil {
		host = platform.ClaudeTarget{}
	}

	written := 0
	var errs []error
	for _, d := range state.Deliveries {
		if d.Account != account || d.ConfigDir == except {
			continue
		}
		current, err := k.Store.Read()
		if err != nil {
			return written, errors.Join(append(errs, err)...)
		}
		rewrote, err := k.redeliverOne(ctx, current, d, host)
		if err != nil {
			errs = append(errs, err)
		}
		if rewrote {
			written++
		}
	}

	return written, errors.Join(errs...)
}

// redeliverOne judges one recorded directory against state and rewrites its
// badge when stale. host is the host's own target, which goes through the
// switch sequence rather than a jail's delivery.
func (k *Keyring) redeliverOne(ctx context.Context, state *vault.State, d vault.Delivery, host platform.ClaudeTarget) (bool, error) {
	target, err := k.resolve(d.ConfigDir)
	if err != nil {
		return false, err
	}
	stale, err := k.badgeIsStale(state, d, target)
	if errors.Is(err, fs.ErrNotExist) || errors.Is(err, ErrNotDelivered) {
		var errs []error
		if err := k.forget(ctx, d.ConfigDir); err != nil {
			errs = append(errs, err)
		}
		if errors.Is(err, ErrNotDelivered) {
			errs = append(errs, fmt.Errorf("%s: %w", d.ConfigDir, err))
		}

		return false, errors.Join(errs...)
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", d.ConfigDir, err)
	}
	if !stale {
		return false, nil
	}
	// A host delivery goes through the switch sequence: its global config
	// is ~/.claude.json beside the directory, and a jail-style delivery
	// would write an identity file Claude Code never reads.
	if target == host {
		err = k.redeliverHost(ctx, d.Account, target)
	} else {
		_, _, err = k.deliverOnly(ctx, fmt.Sprint(d.Account), d.ConfigDir)
	}
	if err != nil {
		return false, fmt.Errorf("%s: %w", d.ConfigDir, err)
	}

	return true, nil
}

// accessTokenOf is account ref's access token in the vault, "" when it
// cannot be read -- the caller then simply does not know whether a renewal
// happened, and the timer's redelivery remains the backstop.
func (k *Keyring) accessTokenOf(ref string) string {
	state, err := k.Store.Read()
	if err != nil {
		return ""
	}
	account, err := state.Resolve(ref)
	if err != nil {
		return ""
	}

	return accessTokenIn(account.OAuth)
}

func accessTokenIn(block []byte) string {
	tokens, err := credential.ReadTokens(block)
	if err != nil {
		return ""
	}

	return tokens.AccessToken
}
