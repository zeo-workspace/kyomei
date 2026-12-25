package coordinator

import (
	"strconv"

	"github.com/lucascouts/kyomei/internal/credential"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
	"github.com/lucascouts/kyomei/internal/vault"
)

// Candidates is this machine's own accounts as a swap decision sees them,
// with their last usage reading: what a member's mixed folder weighs against
// the team's accounts.
func (k *Keyring) Candidates() ([]strategy.Candidate, error) {
	state, err := k.Store.Read()
	if err != nil {
		return nil, err
	}
	cache := &quota.Cache{}
	if k.QuotaStore != nil {
		if cache, err = k.QuotaStore.Read(); err != nil {
			return nil, err
		}
	}

	return candidatesOf(state, cache, k.placed(), k.liveSessions(state)), nil
}

// placed is the operator's choices about accounts and folders. An unreadable
// placement file holds none -- a swap is not stopped by it; `kyomei list` is
// where it is reported, on stderr.
func (k *Keyring) placed() *strategy.PlacementFile {
	if k.Placement != nil {
		if placement, err := k.Placement.Read(); err == nil {
			return placement
		}
	}

	return &strategy.PlacementFile{}
}

// candidatesOf is every vault account as the strategy sees it. What the
// operator chose for a slot counts only for the account it was chosen for: a
// later login that took the slot is another one.
func candidatesOf(state *vault.State, cache *quota.Cache, placement *strategy.PlacementFile, sessions map[int]int) []strategy.Candidate {
	candidates := make([]strategy.Candidate, 0, len(state.Accounts))
	for _, a := range state.Accounts {
		c := strategy.Candidate{Account: a.Number, Sessions: sessions[a.Number]}
		if plan := credential.ReadPlan(a.OAuth); plan != (credential.Plan{}) {
			c.Plan = plan.Subscription + "/" + plan.Tier
		}
		usage, _ := cache.Of(a.Number)
		c.Reading, c.Ended = usage.Reading, usage.Plan.Ended()
		ref := strconv.Itoa(a.Number)
		c.EndsAt, _ = placement.PlanEnd(ref, a.AccountUUID, a.Email)
		disabled, chosen := placement.DisabledEntry(ref)
		switch {
		case a.Quarantined:
			c.Out = strategy.OutQuarantined
		case a.ExportedAt != nil:
			c.Out = strategy.OutExported
		case a.Copy.IsBehind():
			// Another machine renewed it: what is here may be revoked.
			c.Out = strategy.OutBehind
		case usage.Paused():
			// Its login is refused: no directory is moved there on its own.
			c.Out = strategy.OutPaused
		case chosen && disabled.Identifies(a.AccountUUID, a.Email):
			c.Out = strategy.OutDisabled
		}
		c.Eligible = c.Out == ""
		candidates = append(candidates, c)
	}

	return candidates
}
