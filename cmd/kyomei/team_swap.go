package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strconv"
	"strings"

	"github.com/lucascouts/kyomei/internal/coordinator"
	"github.com/lucascouts/kyomei/internal/mesh"
	"github.com/lucascouts/kyomei/internal/platform"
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
	// A folder following the active account moves with it (followHostSwap),
	// never on a policy of its own.
	followers, held := a.followers(), a.heldFolders()
	var dirs []string
	for dir := range state.Folders {
		if _, ok := policies.Dirs[dir]; ok && !followers[dir] && held[dir].IsZero() {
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
	// A team account this member disabled is no target here; the coordinator
	// and the other members are not told (docs/ACCOUNTS-SYNC-PROPOSAL.md).
	disabled := map[int]bool{}
	if placement, err := a.placement().Read(); err == nil {
		disabled = teamDisabled(placement, state.Team)
	}
	candidates := make([]strategy.Candidate, 0, len(usage.Accounts))
	for _, account := range usage.Accounts {
		c := strategy.Candidate{Account: account.Account, Eligible: account.Eligible && !disabled[account.Account], Plan: account.Plan, Sessions: account.Sessions}
		if len(account.Reading) > 0 {
			var reading quota.Reading
			if err := json.Unmarshal(account.Reading, &reading); err == nil {
				c.Reading = &reading
			}
		}
		candidates = append(candidates, c)
	}

	// A mixed folder also weighs this machine's own accounts, read by this
	// machine's own kyomei. They are numbered below zero here: the team's
	// account 4 and the member's own slot 4 are different accounts.
	var mixedCandidates []strategy.Candidate
	if len(state.Mixed) > 0 {
		own, err := a.keyring.Candidates()
		if err != nil {
			a.log.WarnContext(ctx, "team swap: reading this machine's own accounts", slog.String("error", err.Error()))
		}
		mixedCandidates = slices.Clone(candidates)
		for _, c := range own {
			c.Account = -c.Account
			mixedCandidates = append(mixedCandidates, c)
		}
	}

	var fetched *fetchedBadges
	results := make([]coordinator.SwapResult, 0, len(dirs))
	for _, dir := range dirs {
		entry, current := policies.Dirs[dir], state.Folders[dir]
		pool, policy := candidates, entry.Policy
		if own, mixed := state.Mixed[dir]; mixed {
			pool = mixedCandidates
			if own != 0 {
				current = -own
			}
			// Mixing was asked for by name, across whatever plans the two
			// sides are on: a pool is taken as written.
			policy.Pool = make([]int, 0, len(pool))
			for _, c := range pool {
				policy.Pool = append(policy.Pool, c.Account)
			}
		}
		d := strategy.Decide(policy, current, pool, a.now(), entry.LastSwapAt)
		result := coordinator.SwapResult{ConfigDir: dir, From: current, Reason: d.Reason, Window: d.Window, Percent: d.Percent, Exhausted: d.Exhausted, Held: d.Held}
		attrs := []any{slog.String("configDir", dir), slog.Int("from", current), slog.String("window", d.Window), slog.Float64("percent", d.Percent)}
		switch {
		case d.Swap:
			result.To = d.To
			if err := a.moveFolder(platform.WithBriefLocks(ctx), client, state, &fetched, dir, current, d.To); err != nil {
				result.Error = err.Error()
				a.log.WarnContext(ctx, "team folder not swapped", append(attrs, slog.Int("to", d.To), slog.String("error", err.Error()))...)

				break
			}
			result.Swapped = true
			a.log.InfoContext(ctx, "team folder swapped to another assigned account", append(attrs, slog.Int("to", d.To))...)
		case d.Exhausted && entry.ExhaustedAt.IsZero():
			a.log.WarnContext(ctx, "a team folder's account is at its limit and no other assigned account has room", append(attrs, slog.String("held", d.Held))...)
		}
		results = append(results, result)
	}
	if err := a.keyring.RecordSwaps(ctx, results); err != nil {
		a.log.WarnContext(ctx, "team swap: recording the swaps", slog.String("error", err.Error()))
	}
	a.followHostSwap(ctx, results)
}

// moveFolder carries out one swap. Between two team accounts it is a badge
// rewritten. Across the line it also moves the folder's owner, in the order
// that never leaves two writers: onto the member's own account, the delivery
// is recorded by the same call that writes the badge and the watch skips the
// folder from then on; back to the team, the member's delivery is dropped
// before the team's badge is written.
func (a *app) moveFolder(ctx context.Context, client *mesh.Client, state *memberState, fetched **fetchedBadges, dir string, from, to int) error {
	setOwn := func(own int) error {
		if state.Mixed == nil {
			state.Mixed = map[string]int{}
		}
		state.Mixed[dir] = own

		return a.updateMemberFile(ctx, func(onDisk *memberState) {
			if _, mixed := onDisk.Mixed[dir]; mixed {
				onDisk.Mixed[dir] = own
			}
		})
	}
	if to < 0 {
		if _, err := a.keyring.Deliver(ctx, strconv.Itoa(-to), dir); err != nil {
			return err
		}

		return setOwn(-to)
	}
	if from < 0 {
		if _, _, err := a.keyring.Forget(ctx, dir); err != nil {
			return err
		}
		if err := setOwn(0); err != nil {
			return err
		}
	}

	return a.swapTeamFolder(ctx, client, state, fetched, dir, to)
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

// teamPool reads --pool for a team folder: the team accounts it may move
// among, and whether the member's own accounts are in it too. Empty, "team"
// and "all" are every account the member is assigned; "own" beside them makes
// the folder a mixed one.
func teamPool(raw string, team []teamAccount) (numbers []int, mixed bool, err error) {
	if raw == "" || raw == "team" || raw == "all" {
		return nil, false, nil
	}
	for _, ref := range strings.Split(raw, ",") {
		ref = strings.TrimSpace(ref)
		switch ref {
		case "own":
			mixed = true

			continue
		case "team", "all":
			continue
		}
		number, ok := teamSlot(ref)
		if !ok {
			if number, err = strconv.Atoi(ref); err != nil {
				return nil, false, usageError{fmt.Sprintf("--pool: %q is not a team account (t1, t2, ...), \"team\" or \"own\"", ref)}
			}
		}
		if !slices.ContainsFunc(team, func(t teamAccount) bool { return t.Number == number }) {
			return nil, false, fmt.Errorf("--pool: this member does not receive team account %d", number)
		}
		if !slices.Contains(numbers, number) {
			numbers = append(numbers, number)
		}
	}

	return numbers, mixed, nil
}

// setMixed turns mixing on or off for a team folder. Turning it off while the
// folder is on one of the member's own accounts hands it back to the team:
// the member's delivery is dropped and the next pull writes the team's badge.
func (a *app) setMixed(ctx context.Context, dir string, mixed bool) error {
	if !mixed {
		a.backOnTheTeam(ctx, dir)

		return a.updateMemberFile(ctx, func(onDisk *memberState) { delete(onDisk.Mixed, dir) })
	}
	if host, err := a.pullTarget(""); err == nil && host.ConfigDir == dir {
		return errors.New("mixing is for a project's folder: the host's own Claude Code changes account with `kyomei switch`, under its own rules")
	}

	return a.updateMemberFile(ctx, func(onDisk *memberState) {
		if onDisk.Mixed == nil {
			onDisk.Mixed = map[string]int{}
		}
		if _, already := onDisk.Mixed[dir]; !already {
			onDisk.Mixed[dir] = 0
		}
	})
}

// backOnTheTeam ends a mixed folder's stay on one of the member's own
// accounts: a pull typed by hand, or mixing turned off, means the team writes
// it again.
func (a *app) backOnTheTeam(ctx context.Context, dir string) {
	state, ok, err := a.readMemberFile()
	if err != nil || !ok || state.Mixed[dir] == 0 {
		return
	}
	_, _, _ = a.keyring.Forget(ctx, dir)
	_ = a.updateMemberFile(ctx, func(onDisk *memberState) {
		if _, mixed := onDisk.Mixed[dir]; mixed {
			onDisk.Mixed[dir] = 0
		}
	})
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
