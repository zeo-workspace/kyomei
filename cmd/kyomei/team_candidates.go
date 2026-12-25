package main

import (
	"encoding/json"
	"strconv"
	"time"

	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// teamCandidates is the team's accounts as this member's swap decision sees
// them: the coordinator's answer, and what the member chose for its own
// machine, which neither the coordinator nor the other members are told
// (docs/ACCOUNTS-SYNC-PROPOSAL.md).
func teamCandidates(accounts []mesh.AccountQuota, team []teamAccount, placement *strategy.PlacementFile, now time.Time) []strategy.Candidate {
	disabled, ends := teamDisabled(placement, team), teamPlanEnds(placement, team)
	candidates := make([]strategy.Candidate, 0, len(accounts))
	for _, account := range accounts {
		c := strategy.Candidate{
			Account: account.Account, Eligible: account.Eligible && !disabled[account.Account], Plan: account.Plan,
			Sessions: account.Sessions, Ended: account.PlanEnded, EndsAt: account.PlanEndsAt,
		}
		// A date that passed says nothing, so it does not hide the coordinator's.
		if own := ends[account.Account]; own.After(now) {
			c.EndsAt = own
		}
		if len(account.Reading) > 0 {
			var reading quota.Reading
			if err := json.Unmarshal(account.Reading, &reading); err == nil {
				c.Reading = &reading
			}
		}
		candidates = append(candidates, c)
	}

	return candidates
}

// teamPlanEnds is when this member said the plans of the team's accounts end.
func teamPlanEnds(placement *strategy.PlacementFile, team []teamAccount) map[int]time.Time {
	out := map[int]time.Time{}
	for _, t := range team {
		if at, ok := placement.PlanEnd("t"+strconv.Itoa(t.Number), "", t.Email); ok {
			out[t.Number] = at
		}
	}

	return out
}

// teamDisabled is the team's accounts this member holds out of its own swap,
// each checked against the e-mail it was disabled with.
func teamDisabled(placement *strategy.PlacementFile, team []teamAccount) map[int]bool {
	out := map[int]bool{}
	for _, t := range team {
		if entry, ok := placement.DisabledEntry("t" + strconv.Itoa(t.Number)); ok && entry.Identifies("", t.Email) {
			out[t.Number] = true
		}
	}

	return out
}
