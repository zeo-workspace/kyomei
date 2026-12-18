package coordinator

import (
	"context"
	"crypto/subtle"
	"errors"
	"fmt"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/platform"
)

// ActiveAccount answers which vault account the live credential at target
// belongs to (ROADMAP 1.5): the account whose current access token the file
// holds, compared in constant time. Nothing else identifies it -- an identity
// or a delivery record names who was last written there, not whose token is
// in use -- so an absent, unmatched or revoked token is nil. An unparseable
// file is an error, never a silent "no account". An exported account is
// never the active one: its token is someone else's to renew.
func (k *Keyring) ActiveAccount(ctx context.Context, target platform.ClaudeTarget) (*int, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	live, err := readDocument(target.Credentials())
	if err != nil {
		return nil, fmt.Errorf("coordinator: reading the active account of %s: %w", target.ConfigDir, err)
	}
	block, err := credential.Account(live)
	if errors.Is(err, credential.ErrNoAccount) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("coordinator: %s: %w", target.ConfigDir, err)
	}
	onDisk, err := credential.ReadTokens(block)
	if err != nil {
		return nil, fmt.Errorf("coordinator: %s: %w", target.ConfigDir, err)
	}

	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	for _, a := range state.Accounts {
		if a.ExportedAt != nil {
			// Handed out (`export`, `restore --host`): whoever holds it now
			// renews it, so it is not an account kyomei serves the host.
			continue
		}
		current, err := credential.ReadTokens(a.OAuth)
		if err != nil {
			continue
		}
		if subtle.ConstantTimeCompare([]byte(current.AccessToken), []byte(onDisk.AccessToken)) == 1 {
			number := a.Number

			return &number, nil
		}
	}

	return nil, nil
}
