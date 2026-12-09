package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/quota"
	"github.com/lucascouts/kyomei/internal/strategy"
)

// teamSwapPass moves each team folder that has a policy to another of this
// member's team accounts when its account's usage crosses the folder's
// threshold (docs/TEAM-MEMBER-PROPOSAL.md §6). The decision is
// strategy.Decide, the one a local folder gets; what differs is where the
// numbers come from -- the coordinator's /v1/quota, never the provider -- and
// what "another account" means: one the operator assigned this member.
//
// It costs one request per pass, and none when no team folder has a policy.
func (a *app) teamSwapPass(ctx context.Context, client *mesh.Client, state *memberState) {
	if a.keyring.Policies == nil || len(state.Folders) == 0 {
		return
	}
	policies, err := a.keyring.Policies.Read()
	if err != nil {
		a.log.WarnContext(ctx, "team swap: reading the policies", slog.String("error", err.Error()))

		return
	}
	var dirs []string
	for dir := range state.Folders {
		if _, ok := policies.Dirs[dir]; ok {
			dirs = append(dirs, dir)
		}
	}
	if len(dirs) == 0 {
		return
	}
	slices.Sort(dirs)
	usage, err := client.Quota(ctx)
	if err != nil {
		a.log.WarnContext(ctx, "team swap: asking the coordinator for usage", slog.String("error", err.Error()))

		return
	}
	candidates := make([]strategy.Candidate, 0, len(usage.Accounts))
	for _, account := range usage.Accounts {
		c := strategy.Candidate{Account: account.Account, Eligible: account.Eligible, Plan: account.Plan}
		if len(account.Reading) > 0 {
			var reading quota.Reading
			if err := json.Unmarshal(account.Reading, &reading); err == nil {
				c.Reading = &reading
			}
		}
		candidates = append(candidates, c)
	}

	var fetched *fetchedBadges
	results := make([]coordinator.SwapResult, 0, len(dirs))
	for _, dir := range dirs {
		entry, current := policies.Dirs[dir], state.Folders[dir]
		d := strategy.Decide(entry.Policy, current, candidates, a.now(), entry.LastSwapAt)
		result := coordinator.SwapResult{ConfigDir: dir, From: current, Reason: d.Reason, Window: d.Window, Percent: d.Percent, Exhausted: d.Exhausted}
		attrs := []any{slog.String("configDir", dir), slog.Int("from", current), slog.String("window", d.Window), slog.Float64("percent", d.Percent)}
		switch {
		case d.Swap:
			result.To = d.To
			if err := a.swapTeamFolder(ctx, client, state, &fetched, dir, d.To); err != nil {
				result.Error = err.Error()
				a.log.WarnContext(ctx, "team folder not swapped", append(attrs, slog.Int("to", d.To), slog.String("error", err.Error()))...)

				break
			}
			result.Swapped = true
			a.log.InfoContext(ctx, "team folder swapped to another assigned account", append(attrs, slog.Int("to", d.To))...)
		case d.Exhausted && entry.ExhaustedAt.IsZero():
			a.log.WarnContext(ctx, "a team folder's account is at its limit and no other assigned account has room", attrs...)
		}
		results = append(results, result)
	}
	if err := a.keyring.RecordSwaps(ctx, results); err != nil {
		a.log.WarnContext(ctx, "team swap: recording the swaps", slog.String("error", err.Error()))
	}
}

// swapTeamFolder writes account to's badge into dir. The badges are fetched
// once per pass, on the first folder that needs them.
func (a *app) swapTeamFolder(ctx context.Context, client *mesh.Client, state *memberState, fetched **fetchedBadges, dir string, to int) error {
	if *fetched == nil {
		f, err := a.fetchBadges(ctx, client, state)
		if err != nil {
			return err
		}
		*fetched = &f
	}
	target, err := a.pullTarget(dir)
	if err != nil {
		return err
	}
	_, err = a.writeFolder(ctx, state, **fetched, target, strconv.Itoa(to), false)

	return err
}

// teamPool reads --pool for a team folder: the accounts it may move among.
// Empty, "team" and "all" are every account the member is assigned. Mixing
// with the member's own accounts spends their own quota to cover the team's,
// and is not built yet: it is refused, never silently read as "team".
func teamPool(raw string, team []teamAccount) ([]int, error) {
	if raw == "" || raw == "team" || raw == "all" {
		return nil, nil
	}
	var numbers []int
	for _, ref := range strings.Split(raw, ",") {
		ref = strings.TrimSpace(ref)
		if ref == "own" {
			return nil, fmt.Errorf("--pool: mixing a team folder with your own accounts is not built yet; use --pool team")
		}
		number, ok := teamSlot(ref)
		if !ok {
			var err error
			if number, err = strconv.Atoi(ref); err != nil {
				return nil, usageError{fmt.Sprintf("--pool: %q is not a team account (t1, t2, ...) on a team folder", ref)}
			}
		}
		if !slices.ContainsFunc(team, func(t teamAccount) bool { return t.Number == number }) {
			return nil, fmt.Errorf("--pool: this member does not receive team account %d", number)
		}
		if !slices.Contains(numbers, number) {
			numbers = append(numbers, number)
		}
	}

	return numbers, nil
}

// teamFolder answers whether dir is one of this machine's team folders, and
// what the team offers.
func (a *app) teamFolder(dir string) (bool, []teamAccount) {
	target, err := a.pullTarget(dir)
	if err != nil {
		return false, nil
	}
	state, ok, err := a.readMemberFile()
	if err != nil || !ok {
		return false, nil
	}
	_, registered := state.Folders[target.ConfigDir]

	return registered, state.Team
}
