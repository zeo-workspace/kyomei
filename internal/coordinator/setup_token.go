package coordinator

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"time"

	"github.com/lucascouts/kyomei/internal/observability"
	"github.com/lucascouts/kyomei/internal/vault"
)

// SetupTokenLife is how long a `claude setup-token` is good for, as the command itself says
// ("valid for 1 year"). Nothing in the token or in any answer states it, so it is counted from
// the day kyomei stores the token, which can only be later than the day it was minted: an
// expiry read from here may come a few days late, never early.
const SetupTokenLife = 365 * 24 * time.Hour

// ErrNotASetupToken refuses a string that is not an OAuth access token of the setup-token
// shape. Refusing here keeps a refresh token, an API key or a truncated paste out of the vault.
var ErrNotASetupToken = errors.New("coordinator: not a setup token (sk-ant-oat01-…)")

// setupTokenShape is an OAuth access token: the prefix, then the URL-safe base64 alphabet. The
// length floor rejects a truncated paste; the probe's token was 108 characters.
var setupTokenShape = regexp.MustCompile(`^sk-ant-oat01-[A-Za-z0-9_-]{80,}$`)

// AddSetupToken stores token as a long-lived account (ROADMAP 3.13) and reports whether the slot
// is new. The same token added again names the same slot: its alias moves, nothing else.
//
// The account carries no identity -- the profile endpoint refuses the token's scope (probe of
// 2026-12-06) -- so it is told apart by its alias and number only.
func (k *Keyring) AddSetupToken(ctx context.Context, token, alias string) (vault.Account, bool, error) {
	if !setupTokenShape.MatchString(token) {
		return vault.Account{}, false, ErrNotASetupToken
	}
	expiresAt := k.Renewal.Now().Add(SetupTokenLife)
	oauth, err := json.Marshal(map[string]any{
		"accessToken": token,
		"expiresAt":   expiresAt.UnixMilli(),
		"scopes":      []string{"user:inference"},
	})
	if err != nil {
		return vault.Account{}, false, fmt.Errorf("coordinator: encoding the setup token's block: %w", err)
	}

	var stored vault.Account
	var created bool
	err = k.Store.Update(ctx, func(st *vault.State) error {
		for i := range st.Accounts {
			existing := &st.Accounts[i]
			if !existing.LongLived || accessTokenIn(existing.OAuth) != token {
				continue
			}
			if alias != "" {
				if err := st.ValidateAlias(alias, existing.Number); err != nil {
					return err
				}
				existing.Alias = alias
			}
			stored = *existing

			return nil
		}
		if alias != "" {
			if err := st.ValidateAlias(alias, 0); err != nil {
				return err
			}
		}
		slot, _ := st.Upsert(vault.Account{Alias: alias, OAuth: oauth, LongLived: true})
		stored, created = *slot, true

		return nil
	})
	if err != nil {
		return vault.Account{}, false, err
	}
	if created {
		k.emit(ctx, observability.EventSetupTokenAdded, stored.Number)
	}

	return stored, created, nil
}
