package coordinator

import (
	"context"
	"strconv"

	"github.com/lucascouts/kyomei/internal/platform"
	"github.com/lucascouts/kyomei/internal/vault"
)

// replaceLogin writes account's badge into target, storing a login of the
// directory's own in the vault first. The caller holds target's locks. It
// answers whether there was one, the slot it got when it was new to the vault,
// and the account as written: the stored login may be a newer one of that same
// account, and then the badge comes from it.
func (k *Keyring) replaceLogin(ctx context.Context, target platform.ClaudeTarget, account vault.Account) (bool, *int, vault.Account, error) {
	live, err := readDocument(target.Credentials())
	if err != nil {
		return false, nil, account, err
	}
	if !ownLogin(live) {
		return false, nil, account, writeBadge(target, account)
	}
	adopted, err := k.keepOwnLogin(ctx, target, live)
	if err != nil {
		return false, nil, account, err
	}
	state, err := k.Store.Read()
	if err != nil {
		return false, nil, account, err
	}
	if stored, err := state.Resolve(strconv.Itoa(account.Number)); err == nil {
		if left, err := k.Renewal.Remaining(stored.OAuth); err == nil && left >= neverIssueBelow {
			account = *stored
		}
	}

	return true, adopted, account, writeBadge(target, account)
}
